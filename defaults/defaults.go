package defaults

import (
	"encoding"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"sync"
	"time"

	"github.com/opentoys/pkg/stringx"
)

var (
	durationType        = reflect.TypeFor[time.Duration]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	setterType          = reflect.TypeFor[Setter]()

	// typeCache 缓存每个结构体类型的预解析元数据，键为 reflect.Type，值为 *structMeta
	typeCache sync.Map
)

// Setter 允许业务类型自定义默认值填充逻辑
type Setter interface {
	SetDefault() error
}

type fieldKind uint8

const (
	kindSetter fieldKind = iota + 1
	kindTextUnmarshaler
	kindNestedPtrStruct
	kindNestedStruct
	kindStructSlice
	kindStructMap
	kindPrimitive
)

// fieldMeta 预计算单个字段的元数据，避免每次 Load 重复解析 Tag 和反射类型
type fieldMeta struct {
	index        int
	name         string
	rawTag       string
	hasTag       bool
	kind         fieldKind
	isStringOrSl bool // 底层类型是否为 string 或 slice（用于放行 default:""）
}

// structMeta 缓存整个结构体的字段元数据及顶层 Setter 标记
type structMeta struct {
	fields    []fieldMeta
	hasSetter bool
}

// getStructMeta 获取或构建结构体类型的反射缓存
func getStructMeta(rt reflect.Type) *structMeta {
	if cached, ok := typeCache.Load(rt); ok {
		return cached.(*structMeta)
	}

	meta := &structMeta{
		fields:    make([]fieldMeta, 0, rt.NumField()),
		hasSetter: implementsType(rt, setterType),
	}

	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if !sf.IsExported() {
			continue
		}

		rawTag, hasTag := sf.Tag.Lookup("default")
		if rawTag == "-" {
			continue
		}

		ft := sf.Type
		fm := fieldMeta{
			index:  i,
			name:   sf.Name,
			rawTag: rawTag,
			hasTag: hasTag,
		}

		switch {
		case implementsType(ft, setterType):
			fm.kind = kindSetter

		case implementsType(ft, textUnmarshalerType):
			if !hasTag || rawTag == "" {
				continue // 未配置 tag 的 TextUnmarshaler 无需处理，直接剔除出缓存列表
			}
			fm.kind = kindTextUnmarshaler

		case ft.Kind() == reflect.Ptr && ft.Elem().Kind() == reflect.Struct:
			fm.kind = kindNestedPtrStruct

		case ft.Kind() == reflect.Struct:
			fm.kind = kindNestedStruct

		case isStructSlice(ft):
			fm.kind = kindStructSlice

		case isStructMap(ft):
			fm.kind = kindStructMap

		default:
			if !hasTag {
				continue // 无 default tag 的普通字段直接跳过，不加入缓存
			}
			baseKind := derefType(ft).Kind()
			isStrOrSl := baseKind == reflect.String || baseKind == reflect.Slice
			if rawTag == "" && !isStrOrSl {
				continue
			}
			fm.kind = kindPrimitive
			fm.isStringOrSl = isStrOrSl
		}

		meta.fields = append(meta.fields, fm)
	}

	actual, _ := typeCache.LoadOrStore(rt, meta)
	return actual.(*structMeta)
}

// Load 将结构体 tag 中的 default 默认值填充到零值字段中（内置类型元数据缓存）
func Load(v any) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return errors.New("defaults: Load requires a non-nil struct pointer")
	}
	ele := rv.Elem()
	if ele.Kind() != reflect.Struct {
		return errors.New("defaults: Load requires a struct pointer")
	}

	meta := getStructMeta(ele.Type())

	for i := range meta.fields {
		fm := &meta.fields[i]
		field := ele.Field(fm.index)

		switch fm.kind {
		case kindSetter:
			if err := callSetter(field); err != nil {
				return fmt.Errorf("field %s SetDefault: %w", fm.name, err)
			}

		case kindTextUnmarshaler:
			if field.IsZero() {
				if err := setFieldValue(field, fm.rawTag); err != nil {
					return fmt.Errorf("field %s (%s): %w", fm.name, fm.rawTag, err)
				}
			}

		case kindNestedPtrStruct:
			if field.IsNil() {
				field.Set(reflect.New(field.Type().Elem()))
			}
			if err := Load(field.Interface()); err != nil {
				return err
			}

		case kindNestedStruct:
			if err := Load(field.Addr().Interface()); err != nil {
				return err
			}

		case kindStructSlice:
			if err := loadStructSlice(field); err != nil {
				return fmt.Errorf("field %s: %w", fm.name, err)
			}

		case kindStructMap:
			if err := loadStructMap(field); err != nil {
				return fmt.Errorf("field %s: %w", fm.name, err)
			}

		case kindPrimitive:
			if !field.IsZero() {
				continue
			}
			if err := setFieldValue(field, fm.rawTag); err != nil {
				return fmt.Errorf("field %s (%s): %w", fm.name, fm.rawTag, err)
			}
		}
	}

	if meta.hasSetter {
		if s, ok := v.(Setter); ok {
			if err := s.SetDefault(); err != nil {
				return err
			}
		}
	}

	return nil
}

func callSetter(field reflect.Value) error {
	for field.Kind() == reflect.Ptr {
		if field.IsNil() {
			field.Set(reflect.New(field.Type().Elem()))
		}
		field = field.Elem()
	}

	if field.CanAddr() {
		if s, ok := field.Addr().Interface().(Setter); ok {
			return s.SetDefault()
		}
	}
	return nil
}

func isStructSlice(t reflect.Type) bool {
	if t.Kind() != reflect.Slice {
		return false
	}
	elem := derefType(t.Elem())
	return elem.Kind() == reflect.Struct && !implementsType(elem, textUnmarshalerType)
}

func loadStructSlice(slice reflect.Value) error {
	for i := 0; i < slice.Len(); i++ {
		elem := slice.Index(i)
		if elem.Kind() == reflect.Ptr {
			if elem.IsNil() {
				continue
			}
			if err := Load(elem.Interface()); err != nil {
				return fmt.Errorf("index %d: %w", i, err)
			}
			continue
		}
		if err := Load(elem.Addr().Interface()); err != nil {
			return fmt.Errorf("index %d: %w", i, err)
		}
	}
	return nil
}

func isStructMap(t reflect.Type) bool {
	if t.Kind() != reflect.Map {
		return false
	}
	elem := derefType(t.Elem())
	return elem.Kind() == reflect.Struct && !implementsType(elem, textUnmarshalerType)
}

func loadStructMap(m reflect.Value) error {
	if m.IsNil() || m.Len() == 0 {
		return nil
	}
	elemType := m.Type().Elem()
	iter := m.MapRange()
	for iter.Next() {
		k := iter.Key()
		v := iter.Value()

		if elemType.Kind() == reflect.Ptr {
			if v.IsNil() {
				continue
			}
			if err := Load(v.Interface()); err != nil {
				return fmt.Errorf("key %v: %w", k.Interface(), err)
			}
			continue
		}

		copyVal := reflect.New(elemType)
		copyVal.Elem().Set(v)
		if err := Load(copyVal.Interface()); err != nil {
			return fmt.Errorf("key %v: %w", k.Interface(), err)
		}
		m.SetMapIndex(k, copyVal.Elem())
	}
	return nil
}

func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t
}

func implementsType(t, target reflect.Type) bool {
	if t.Implements(target) {
		return true
	}
	if t.Kind() != reflect.Ptr && reflect.PointerTo(t).Implements(target) {
		return true
	}
	return false
}

func setFieldValue(field reflect.Value, val string) error {
	for field.Kind() == reflect.Ptr {
		if field.IsNil() {
			field.Set(reflect.New(field.Type().Elem()))
		}
		field = field.Elem()
	}

	if field.CanAddr() {
		if u, ok := field.Addr().Interface().(encoding.TextUnmarshaler); ok {
			return u.UnmarshalText([]byte(val))
		}
	}

	switch field.Kind() {
	case reflect.Slice:
		return setSliceValue(field, val)

	case reflect.String:
		field.SetString(val)

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if field.Type() == durationType {
			ts, err := time.ParseDuration(val)
			if err != nil {
				return err
			}
			field.SetInt(int64(ts))
			return nil
		}
		n, err := strconv.ParseInt(val, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetInt(n)

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(val, 10, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetUint(n)

	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(val, field.Type().Bits())
		if err != nil {
			return err
		}
		field.SetFloat(f)

	case reflect.Bool:
		b, err := strconv.ParseBool(val)
		if err != nil {
			return err
		}
		field.SetBool(b)

	default:
		return fmt.Errorf("unsupported field type: %s", field.Type())
	}

	return nil
}

func setSliceValue(field reflect.Value, val string) error {
	if val == "" {
		field.Set(reflect.MakeSlice(field.Type(), 0, 0))
		return nil
	}
	parts := stringx.Split(val, "|")
	slice := reflect.MakeSlice(field.Type(), len(parts), len(parts))

	for i, part := range parts {
		if err := setFieldValue(slice.Index(i), part); err != nil {
			return fmt.Errorf("index %d: %w", i, err)
		}
	}

	field.Set(slice)
	return nil
}
