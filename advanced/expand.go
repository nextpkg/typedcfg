package advanced

import (
	"fmt"
	"net/netip"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var envNameRE = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

func expandEnvironment(s string) (string, error) {
	if !strings.Contains(s, "${") {
		return s, nil
	}
	var out strings.Builder
	for len(s) > 0 {
		idx := strings.Index(s, "${")
		if idx < 0 {
			out.WriteString(s)
			return out.String(), nil
		}
		if idx > 0 && s[idx-1] == '$' {
			out.WriteString(s[:idx-1])
			out.WriteString("${")
			s = s[idx+2:]
			continue
		}
		out.WriteString(s[:idx])
		tail := s[idx+2:]
		spec, rest, closed := strings.Cut(tail, "}")
		if !closed {
			return "", fmt.Errorf("invalid environment placeholder")
		}
		name, fallback, hasFallback := strings.Cut(spec, ":-")
		if !envNameRE.MatchString(name) {
			return "", fmt.Errorf("invalid environment placeholder")
		}
		value, ok := os.LookupEnv(name)
		if !ok || value == "" {
			if hasFallback {
				value = fallback
			} else {
				return "", fmt.Errorf("empty or unset environment variable %s", name)
			}
		}
		out.WriteString(value)
		s = rest
	}
	return out.String(), nil
}

type pendingDefault struct {
	field reflect.Value
	err   error
}

func applyDefaultsWithEnv(ptr any) ([]pendingDefault, error) {
	v := reflect.ValueOf(ptr)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil, nil
	}
	var pending []pendingDefault
	visiting := map[reflect.Type]bool{v.Elem().Type(): true}
	if err := applyStructDefaults(v.Elem(), visiting, &pending); err != nil {
		return nil, err
	}
	return pending, nil
}

func applyStructDefaults(v reflect.Value, visiting map[reflect.Type]bool, pending *[]pendingDefault) error {
	t := v.Type()
	for i := range v.NumField() {
		field := v.Field(i)
		fieldType := t.Field(i)
		if field.Kind() == reflect.Struct {
			if !field.CanSet() && !fieldType.Anonymous {
				continue
			}
			if err := applyStructDefaults(field, visiting, pending); err != nil {
				return err
			}
			continue
		}
		if !field.CanSet() {
			continue
		}
		defaultValue, ok := fieldType.Tag.Lookup("default")
		if !ok || !field.IsZero() {
			continue
		}
		if err := assignDefaultWithEnv(field, fieldType.Name, defaultValue, visiting, pending); err != nil {
			return fmt.Errorf("default for %s: %w", fieldType.Name, err)
		}
	}
	return nil
}

func assignDefaultWithEnv(field reflect.Value, fieldName, value string, visiting map[reflect.Type]bool, pending *[]pendingDefault) error {
	origField := field
	elemType := field.Type()
	for elemType.Kind() == reflect.Pointer {
		elemType = elemType.Elem()
	}
	if elemType.Kind() == reflect.Struct && visiting[elemType] {
		return fmt.Errorf("cyclic default pointer for %s", elemType)
	}
	if isScalarDefaultKind(elemType.Kind()) {
		raw, err := expandEnvironment(value)
		if err != nil {
			*pending = append(*pending, pendingDefault{
				field: origField,
				err:   fmt.Errorf("default for %s: %w", fieldName, err),
			})
			return nil
		}
		target := reflect.New(elemType).Elem()
		if err := parseScalarDefault(target, raw); err != nil {
			if raw != value {
				err = fmt.Errorf("invalid expanded %s", elemType)
			}
			*pending = append(*pending, pendingDefault{
				field: origField,
				err:   fmt.Errorf("default for %s: %w", fieldName, err),
			})
			return nil
		}
		for field.Kind() == reflect.Pointer {
			if field.IsNil() {
				field.Set(reflect.New(field.Type().Elem()))
			}
			field = field.Elem()
		}
		field.Set(target)
		return nil
	}
	for field.Kind() == reflect.Pointer {
		if field.IsNil() {
			field.Set(reflect.New(field.Type().Elem()))
		}
		field = field.Elem()
	}
	switch field.Kind() {
	case reflect.Struct:
		visiting[elemType] = true
		defer delete(visiting, elemType)
		return applyStructDefaults(field, visiting, pending)
	case reflect.String:
		field.SetString(value)
	case reflect.Slice:
		if field.Type().Elem().Kind() == reflect.String && value != "" {
			items := splitDefaultSlice(value)
			slice := reflect.MakeSlice(field.Type(), len(items), len(items))
			for i, item := range items {
				slice.Index(i).SetString(item)
			}
			field.Set(slice)
		}
	}
	return nil
}

func isScalarDefaultKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Bool, reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func parseScalarDefault(field reflect.Value, value string) error {
	switch field.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if field.Type() == reflect.TypeOf(time.Duration(0)) {
			d, err := time.ParseDuration(value)
			if err != nil {
				return err
			}
			field.SetInt(int64(d))
			return nil
		}
		v, err := strconv.ParseInt(value, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetInt(v)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v, err := strconv.ParseUint(value, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetUint(v)
	case reflect.Float32, reflect.Float64:
		v, err := strconv.ParseFloat(value, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetFloat(v)
	case reflect.Bool:
		v, err := strconv.ParseBool(value)
		if err != nil {
			return err
		}
		field.SetBool(v)
	}
	return nil
}

func splitDefaultSlice(s string) []string {
	parts := make([]string, 0, strings.Count(s, ",")+1)
	for part := range strings.SplitSeq(s, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return parts
}

var (
	advTimeType          = reflect.TypeFor[time.Time]()
	advNetipAddrType     = reflect.TypeFor[netip.Addr]()
	advNetipAddrPortType = reflect.TypeFor[netip.AddrPort]()
	advNetipPrefixType   = reflect.TypeFor[netip.Prefix]()
)

func expandStringsInPlace(v reflect.Value) error {
	t := v.Type()
	if t == advTimeType || t == advNetipAddrType || t == advNetipAddrPortType || t == advNetipPrefixType {
		return nil
	}
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			return expandStringsInPlace(v.Elem())
		}
	case reflect.Interface:
		if !v.IsNil() {
			elem := v.Elem()
			if elem.Kind() == reflect.String {
				expanded, err := expandEnvironment(elem.String())
				if err != nil {
					return err
				}
				if v.CanSet() {
					out := reflect.New(elem.Type()).Elem()
					out.SetString(expanded)
					v.Set(out)
				}
				return nil
			}
			copyElem := reflect.New(elem.Type()).Elem()
			copyElem.Set(elem)
			if err := expandStringsInPlace(copyElem); err != nil {
				return err
			}
			if v.CanSet() {
				v.Set(copyElem)
			}
		}
	case reflect.String:
		if v.CanSet() {
			expanded, err := expandEnvironment(v.String())
			if err != nil {
				return err
			}
			v.SetString(expanded)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if err := expandStringsInPlace(v.Index(i)); err != nil {
				return err
			}
		}
	case reflect.Map:
		if v.IsNil() {
			return nil
		}
		iter := v.MapRange()
		for iter.Next() {
			val := reflect.New(t.Elem()).Elem()
			val.Set(iter.Value())
			if err := expandStringsInPlace(val); err != nil {
				return err
			}
			v.SetMapIndex(iter.Key(), val)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			field := t.Field(i)
			if !field.IsExported() {
				if field.Anonymous && field.Type.Kind() == reflect.Struct {
					if err := expandStringsInPlace(v.Field(i)); err != nil {
						return err
					}
				}
				continue
			}
			if err := expandStringsInPlace(v.Field(i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// tagKeyIndex maps lowercased dot-separated configuration paths to canonical
// struct tag paths so AddEnv overrides match camelCase tags deterministically.
type tagKeyIndex struct {
	exact map[string]string
	maps  map[string]string
}

func buildTagKeyIndex(t reflect.Type, tagName string) tagKeyIndex {
	idx := tagKeyIndex{
		exact: make(map[string]string),
		maps:  make(map[string]string),
	}
	idx.walk(t, "", "", tagName, make(map[reflect.Type]bool))
	return idx
}

func (idx *tagKeyIndex) walk(t reflect.Type, lowerPrefix, canonPrefix, tagName string, visiting map[reflect.Type]bool) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || visiting[t] {
		return
	}
	visiting[t] = true
	defer delete(visiting, t)

	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() && (!f.Anonymous || f.Type.Kind() != reflect.Struct) {
			continue
		}
		tagVal := f.Tag.Get(tagName)
		if tagVal == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tagVal, ",")
		squashed := (f.Anonymous && name == "") || hasTagOption(opts, "squash")
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if squashed && ft.Kind() == reflect.Struct {
			idx.walk(ft, lowerPrefix, canonPrefix, tagName, visiting)
			continue
		}
		if name == "" {
			name = f.Name
		}
		canonPath := name
		lowerPath := strings.ToLower(name)
		if canonPrefix != "" {
			canonPath = canonPrefix + "." + name
			lowerPath = lowerPrefix + "." + lowerPath
		}
		idx.exact[lowerPath] = canonPath
		switch ft.Kind() {
		case reflect.Struct:
			if ft != advTimeType && ft != advNetipAddrType && ft != advNetipAddrPortType && ft != advNetipPrefixType {
				idx.walk(ft, lowerPath, canonPath, tagName, visiting)
			}
		case reflect.Map:
			idx.maps[lowerPath] = canonPath
		}
	}
}

func (idx *tagKeyIndex) resolve(lowerPath string) string {
	if canon, ok := idx.exact[lowerPath]; ok {
		return canon
	}
	bestLen := 0
	bestKey := lowerPath
	for mapLower, mapCanon := range idx.maps {
		if len(mapLower) > bestLen && strings.HasPrefix(lowerPath, mapLower+".") {
			bestLen = len(mapLower)
			bestKey = mapCanon + lowerPath[len(mapLower):]
		}
	}
	return bestKey
}

func hasTagOption(opts, want string) bool {
	for opt := range strings.SplitSeq(opts, ",") {
		if opt == want {
			return true
		}
	}
	return false
}
