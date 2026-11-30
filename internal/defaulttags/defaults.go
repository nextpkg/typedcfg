package defaulttags

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Pending records a deferred scalar default resolution error so an explicit
// decoded value can override an unresolved environment placeholder.
type Pending struct {
	Field reflect.Value
	Err   error
}

// Apply fills zero fields and optionally expands scalar defaults before parsing.
func Apply(ptr any, transform func(string) (string, error)) error {
	pending, err := ApplyWithPending(ptr, transform)
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		return pending[0].Err
	}
	return nil
}

// ApplyWithPending behaves like Apply but defers scalar default resolution errors
// when transform is provided, allowing callers to check whether decoding populated
// those fields before reporting an error.
func ApplyWithPending(ptr any, transform func(string) (string, error)) ([]Pending, error) {
	if ptr == nil {
		return nil, nil
	}

	v := reflect.ValueOf(ptr)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil, nil
	}

	var pending []Pending
	visiting := map[reflect.Type]bool{v.Elem().Type(): true}
	if err := applyStruct(v.Elem(), transform, visiting, &pending); err != nil {
		return nil, err
	}
	return pending, nil
}

func applyStruct(v reflect.Value, transform func(string) (string, error), visiting map[reflect.Type]bool, pending *[]Pending) error {
	t := v.Type()

	for i := range v.NumField() {
		field := v.Field(i)
		fieldType := t.Field(i)

		// Traverse embedded structs (including unexported anonymous types) so their
		// exported promoted fields still receive defaults.
		if field.Kind() == reflect.Struct {
			if !field.CanSet() && !fieldType.Anonymous {
				continue
			}
			if err := applyStruct(field, transform, visiting, pending); err != nil {
				return err
			}
			continue
		}

		// Skip unexported fields
		if !field.CanSet() {
			continue
		}

		// Get default tag value
		defaultValue, ok := fieldType.Tag.Lookup("default")
		if !ok {
			continue
		}

		// Only set default if field is zero value
		if !field.IsZero() {
			continue
		}

		if err := assign(field, fieldType.Name, defaultValue, transform, visiting, pending); err != nil {
			return fmt.Errorf("default for %s: %w", fieldType.Name, err)
		}
	}
	return nil
}

func assign(field reflect.Value, fieldName, value string, transform func(string) (string, error), visiting map[reflect.Type]bool, pending *[]Pending) error {
	origField := field
	elemType := field.Type()
	for elemType.Kind() == reflect.Pointer {
		elemType = elemType.Elem()
	}

	if elemType.Kind() == reflect.Struct && visiting[elemType] {
		return fmt.Errorf("cyclic default pointer for %s", elemType)
	}

	if isScalarKind(elemType.Kind()) {
		raw := value
		if transform != nil {
			var err error
			raw, err = transform(value)
			if err != nil {
				*pending = append(*pending, Pending{
					Field: origField,
					Err:   fmt.Errorf("default for %s: %w", fieldName, err),
				})
				return nil
			}
		}
		target := reflect.New(elemType).Elem()
		if err := parseScalar(target, raw); err != nil {
			if raw != value {
				err = fmt.Errorf("invalid expanded %s", elemType)
			}
			if transform != nil {
				*pending = append(*pending, Pending{
					Field: origField,
					Err:   fmt.Errorf("default for %s: %w", fieldName, err),
				})
				return nil
			}
			return err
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
		return applyStruct(field, transform, visiting, pending)
	case reflect.String:
		field.SetString(value)
	case reflect.Slice:
		if field.Type().Elem().Kind() == reflect.String && value != "" {
			items := splitAndTrim(value, ",")
			slice := reflect.MakeSlice(field.Type(), len(items), len(items))
			for i, item := range items {
				slice.Index(i).SetString(item)
			}
			field.Set(slice)
		}
	}
	return nil
}

func isScalarKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Bool, reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func parseScalar(field reflect.Value, value string) error {
	switch field.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if field.Type() == reflect.TypeOf(time.Duration(0)) {
			// Handle time.Duration
			duration, err := time.ParseDuration(value)
			if err != nil {
				return err
			}
			field.SetInt(int64(duration))
		} else {
			intVal, err := strconv.ParseInt(value, 10, field.Type().Bits())
			if err != nil {
				return err
			}
			field.SetInt(intVal)
		}

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		uintVal, err := strconv.ParseUint(value, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetUint(uintVal)

	case reflect.Float32, reflect.Float64:
		floatVal, err := strconv.ParseFloat(value, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetFloat(floatVal)

	case reflect.Bool:
		boolVal, err := strconv.ParseBool(value)
		if err != nil {
			return err
		}
		field.SetBool(boolVal)

	}
	return nil
}

// splitAndTrim splits a tag and discards whitespace-only elements.
func splitAndTrim(s, delimiter string) []string {
	if s == "" {
		return nil
	}
	parts := make([]string, 0, strings.Count(s, delimiter)+1)
	for part := range strings.SplitSeq(s, delimiter) {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return parts
}
