package enviper

import (
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	"github.com/spf13/viper"
)

// Enviper is a wrapper struct for viper,
// that makes it possible to unmarshal config to struct
// considering environment variables
type Enviper struct {
	*viper.Viper
	tagName string
}

// New returns an initialized Enviper instance
func New(v *viper.Viper) *Enviper {
	return &Enviper{
		Viper: v,
	}
}

const defaultTagName = "mapstructure"

// WithTagName sets custom tag name to be used instead of default `mapstructure`
func (e *Enviper) WithTagName(customTagName string) *Enviper {
	e.tagName = customTagName
	return e
}

// TagName returns currently used tag name (`mapstructure` by default)
func (e *Enviper) TagName() string {
	if e.tagName == "" {
		return defaultTagName
	}
	return e.tagName
}

// Unmarshal unmarshals the config into a Struct just like viper does.
// The difference between enviper and viper is in automatic overriding data from file by data from env variables
func (e *Enviper) Unmarshal(rawVal interface{}, opts ...viper.DecoderConfigOption) error {
	if e.TagName() != defaultTagName {
		opts = append(opts, func(c *mapstructure.DecoderConfig) {
			c.TagName = e.TagName()
		})
	}

	if err := e.Viper.ReadInConfig(); err != nil {
		switch err.(type) {
		case viper.ConfigFileNotFoundError:
			// 	do nothing
		default:
			return err
		}
	}
	// We need to unmarshal before the env binding to make sure that keys of maps are bound just like the struct fields
	// We silence errors here because we'll unmarshal a second time
	_ = e.Viper.Unmarshal(rawVal, opts...)
	e.readEnvs(rawVal)
	return e.Viper.Unmarshal(rawVal, opts...)
}

func (e *Enviper) readEnvs(rawVal interface{}) {
	e.Viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	e.bindEnvs(rawVal)
}

func (e *Enviper) bindEnvs(in interface{}, prev ...string) {
	ifv := reflect.ValueOf(in)
	if ifv.Kind() == reflect.Ptr {
		ifv = ifv.Elem()
	}

	switch ifv.Kind() {
	case reflect.Struct:
		for i := 0; i < ifv.NumField(); i++ {
			fv := ifv.Field(i)
			if fv.Kind() == reflect.Ptr {
				if fv.IsZero() {
					fv = reflect.New(fv.Type().Elem()).Elem()
				} else {
					fv = fv.Elem()
				}
			}

			seg, squash, ok := structFieldSeg(ifv.Type(), i, e.TagName())
			if !ok {
				continue
			}

			// If "squash" is specified in the tag, we squash the field down.
			if squash {
				e.bindEnvs(fv.Interface(), prev...)
				continue
			}

			e.bindEnvs(fv.Interface(), append(prev, seg)...)
		}
	case reflect.Map:
		iter := ifv.MapRange()
		for iter.Next() {
			if key, ok := iter.Key().Interface().(string); ok {
				e.bindEnvs(iter.Value().Interface(), append(prev, key)...)
			}
		}
	case reflect.Slice, reflect.Array:
		if !sliceNeedsIndexedBinding(ifv.Type()) {
			// Slices of primitives are bound as a whole key, preserving viper's
			// comma-separated env handling (e.g. PREF_X=a,b).
			env := strings.Join(prev, ".")
			// Viper.BindEnv will never return error
			// because env is always non empty string
			_ = e.Viper.BindEnv(env)
			return
		}
		e.bindEnvSlice(ifv, prev)
	default:
		env := strings.Join(prev, ".")
		// Viper.BindEnv will never return error
		// because env is always non empty string
		_ = e.Viper.BindEnv(env)
	}
}

// structFieldSeg resolves the path segment for the i-th field of a struct type,
// following the same tag semantics as bindEnvs: a "-" value skips the field, the
// "squash" option flattens it, and an empty tag falls back to the field name.
// It returns ok=false when the field must be skipped entirely.
func structFieldSeg(st reflect.Type, i int, tagName string) (seg string, squash bool, ok bool) {
	tv, hasTag := st.Field(i).Tag.Lookup(tagName)
	if !hasTag {
		tv = st.Field(i).Name
	} else if index := strings.Index(tv, ","); index != -1 {
		if tv[:index] == "-" {
			return "", false, false
		}

		// If "squash" is specified in the tag, we squash the field down.
		if strings.Contains(tv[index+1:], "squash") {
			return "", true, true
		}

		tv = tv[:index]
	}

	if tv == "" {
		tv = st.Field(i).Name
	}

	return tv, false, true
}

// sliceNeedsIndexedBinding reports whether the elements of a slice or array are
// composite values (structs or maps) whose fields can be overridden by env vars
// addressed by element index. Slices of primitives keep viper's default behavior
// and are bound as a whole key.
func sliceNeedsIndexedBinding(t reflect.Type) bool {
	t = t.Elem()
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct || t.Kind() == reflect.Map
}

// bindEnvSlice binds environment variables for the elements of a slice field.
// Slice elements are referenced by their index: the address of the first element
// of `storage.s3` maps to `PREF_STORAGE_S3_0_ADDRESS`. Unlike maps and scalars —
// which are registered through viper's BindEnv — slice elements are merged into a
// single override value set for the whole slice key via Viper.Set. Viper's
// settings builder (getSettings/deepSearch) cannot combine a config-file array
// (kept as a whole value at `storage.s3`) with flat env keys such as
// `storage.s3.0.address`, so registering the latter with BindEnv must be avoided.
func (e *Enviper) bindEnvSlice(sv reflect.Value, prev []string) {
	if sv.Len() == 0 {
		// Same limitation as maps: the slice skeleton has to come from the config
		// file (populated by the first unmarshal), env vars can only override
		// existing elements.
		return
	}

	merged, found := e.envMergedValue(sv, prev)
	if !found {
		// No indexed env var is set: leave the config-file value untouched.
		// Viper.Set writes into the override layer, so calling it unconditionally
		// would make the value sticky and take precedence over flags.
		return
	}

	e.Viper.Set(strings.Join(prev, "."), merged)
}

// envMergedValue returns the value for the subtree rooted at v, where env vars
// (addressed by the path prev) override the config-file values already present in
// v from the first unmarshal. It mirrors the traversal rules of bindEnvs. The
// second result reports whether at least one env var was found in the subtree, so
// callers can avoid writing an unnecessary override.
func (e *Enviper) envMergedValue(v reflect.Value, prev []string) (any, bool) {
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return nil, false
		}
		return e.envMergedValue(v.Elem(), prev)
	case reflect.Ptr:
		if v.IsNil() {
			// Allocate a pointer only when an env var actually sets a value
			// under it; otherwise unmarshaling would materialize an empty struct
			// that was absent in the config file.
			val, found := e.envMergedValue(reflect.New(v.Type().Elem()).Elem(), prev)
			if !found {
				return nil, false
			}
			return val, true
		}
		return e.envMergedValue(v.Elem(), prev)
	case reflect.Struct:
		m := make(map[string]any)
		found := false
		for i := 0; i < v.NumField(); i++ {
			fv := v.Field(i)

			seg, squash, ok := structFieldSeg(v.Type(), i, e.TagName())
			if !ok {
				continue
			}

			if squash {
				// Squash flattens the sub-struct into the current level.
				sub, subFound := e.envMergedValue(fv, prev)
				if subm, ok := sub.(map[string]any); ok {
					for k, subv := range subm {
						m[k] = subv
					}
				}
				found = found || subFound
				continue
			}

			val, fieldFound := e.envMergedValue(fv, append(prev, seg))
			m[seg] = val
			found = found || fieldFound
		}
		return m, found
	case reflect.Map:
		m := make(map[string]any)
		found := false
		iter := v.MapRange()
		for iter.Next() {
			if key, ok := iter.Key().Interface().(string); ok {
				val, itemFound := e.envMergedValue(iter.Value(), append(prev, key))
				m[key] = val
				found = found || itemFound
			}
		}
		return m, found
	case reflect.Slice, reflect.Array:
		if v.Len() == 0 {
			return v.Interface(), false
		}
		out := make([]any, v.Len())
		found := false
		for i := 0; i < v.Len(); i++ {
			val, itemFound := e.envMergedValue(v.Index(i), append(prev, strconv.Itoa(i)))
			out[i] = val
			found = found || itemFound
		}
		return out, found
	default:
		key := strings.Join(prev, ".")
		if val, ok := e.envValue(key); ok {
			return val, true
		}
		return v.Interface(), false
	}
}

// envValue returns the value of the environment variable that viper would use for
// the given key: the configured env prefix plus the key, upper-cased, with dots
// replaced by underscores (the env key replacer set up by readEnvs).
func (e *Enviper) envValue(key string) (string, bool) {
	var name string
	if prefix := e.Viper.GetEnvPrefix(); prefix != "" {
		name = prefix + "_" + key
	} else {
		name = key
	}
	name = strings.ToUpper(name)
	name = strings.NewReplacer(".", "_").Replace(name)

	val, ok := os.LookupEnv(name)
	return val, ok && val != ""
}
