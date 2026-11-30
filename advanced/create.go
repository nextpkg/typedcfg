package advanced

import (
	"context"
	"encoding"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/nextpkg/typedcfg/defaults"
	"github.com/nextpkg/typedcfg/internal/fileutil"
)

func (b *Builder[T]) createMissingFiles(ctx context.Context) error {
	for _, src := range b.sources {
		if src.path == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Lstat treats existing symlinks (including dangling ones) as existing files.
		if _, err := os.Lstat(src.path); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect configuration %s: %w", src.path, err)
		}
		var cfg T
		if err := defaults.SetDefaults(&cfg); err != nil {
			return NewParseError("defaults", "cannot generate configuration", err)
		}
		values, err := encodeStructToMap(reflect.ValueOf(&cfg).Elem(), b.tag)
		if err != nil {
			return fmt.Errorf("encode default configuration: %w", err)
		}
		data, err := src.parser.Marshal(values)
		if err != nil {
			return fmt.Errorf("encode %s: %w", src.path, err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fileutil.CreateExclusive(src.path, data); err != nil {
			return fmt.Errorf("create configuration %s: %w", src.path, err)
		}
	}
	return nil
}

func encodeStructToMap(v reflect.Value, tagName string) (map[string]any, error) {
	out := make(map[string]any)
	if err := fillStructMap(out, v, tagName); err != nil {
		return nil, err
	}
	return out, nil
}

func fillStructMap(out map[string]any, v reflect.Value, tagName string) error {
	t := v.Type()
	for i := range v.NumField() {
		f := t.Field(i)
		fv := v.Field(i)
		if !f.IsExported() {
			if f.Anonymous && f.Type.Kind() == reflect.Struct {
				if err := fillStructMap(out, fv, tagName); err != nil {
					return err
				}
			}
			continue
		}
		tagVal := f.Tag.Get(tagName)
		if tagVal == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tagVal, ",")
		if hasTagOption(opts, "omitempty") && fv.IsZero() {
			continue
		}
		squashed := (f.Anonymous && name == "") || hasTagOption(opts, "squash")
		if squashed {
			elem := fv
			for elem.Kind() == reflect.Pointer {
				if elem.IsNil() {
					break
				}
				elem = elem.Elem()
			}
			if elem.Kind() == reflect.Struct {
				if err := fillStructMap(out, elem, tagName); err != nil {
					return err
				}
				continue
			}
		}
		if name == "" {
			name = f.Name
		}
		val, err := encodeFieldValue(fv, tagName)
		if err != nil {
			return err
		}
		out[name] = val
	}
	return nil
}

func encodeFieldValue(v reflect.Value, tagName string) (any, error) {
	if !v.IsValid() {
		return nil, nil
	}
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, nil
		}
		v = v.Elem()
	}
	if v.Kind() == reflect.Struct {
		if tm, ok := v.Interface().(encoding.TextMarshaler); ok {
			text, err := tm.MarshalText()
			if err != nil {
				return nil, err
			}
			return string(text), nil
		}
		return encodeStructToMap(v, tagName)
	}
	return v.Interface(), nil
}
