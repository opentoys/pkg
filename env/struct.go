package env

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"
)

func Decode(content []byte, v any) (e error) {
	var envs = make(map[string]string)
	Parse(content, func(k, v string) { envs[k] = v })
	return Load(envs, v)
}

// Decodefile loads files in order and decodes their values into v.
func Decodefile(v any, files ...string) (e error) {
	var envs = make(map[string]string)
	Parsefile(func(k, v string) { envs[k] = v }, files...)
	return Load(envs, v)
}

var (
	durationType = reflect.TypeFor[time.Duration]()
	enverType    = reflect.TypeFor[Enver]()
)

// Enver 自定义环境变量解码接口（建议由指针接收者实现，如 func (e *Enum) Decode(s string) error）
type Enver interface {
	Decode(s string) error
}

// Load 从 envs 映射、系统环境变量及结构体 tag 默认值中加载配置到结构体指针 v
func Load(envs map[string]string, v any) (e error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return errors.New("env load only support non-nil struct ptr")
	}
	ele := rv.Elem()
	if ele.Kind() != reflect.Struct {
		return errors.New("env load only support struct ptr")
	}
	rt := ele.Type()

	for i := 0; i < ele.NumField(); i++ {
		field := ele.Field(i)
		if !field.CanSet() { // 跳过不可设置的私有字段
			continue
		}

		// 1. 优先解析 tag，保证 env:"-" 对嵌套结构体同样生效
		rawTag := rt.Field(i).Tag.Get("env")
		tags := strings.SplitN(rawTag, ",", 2) // SplitN 防止默认值里包含逗号被截断
		tagName := strings.TrimSpace(tags[0])
		if tagName == "-" {
			continue
		}

		ename := strings.ToUpper(cmp.Or(tagName, underscoreName(rt.Field(i).Name)))

		// 2. 处理未实现 Enver 的嵌套结构体（指针或值类型）
		if !implementsEnver(field) {
			if field.Kind() == reflect.Ptr && field.Type().Elem().Kind() == reflect.Struct {
				if field.IsNil() {
					field.Set(reflect.New(field.Type().Elem()))
				}
				if e = Load(envs, field.Interface()); e != nil {
					return e
				}
				continue
			}
			if field.Kind() == reflect.Struct {
				// 直接取地址传给 Load，保留结构体中已有的默认值
				if e = Load(envs, field.Addr().Interface()); e != nil {
					return e
				}
				continue
			}
		}

		// 3. 按优先级查找配置值：envs map > os.LookupEnv > tag 默认值
		var (
			val string
			ok  bool
		)
		if len(envs) > 0 {
			val, ok = envs[ename]
		}
		if !ok {
			val, ok = os.LookupEnv(ename)
		}
		if !ok && len(tags) > 1 {
			val, ok = tags[1], true
		}
		if !ok || val == "" {
			continue
		}

		// 4. 解析并赋值给字段
		if e = setFieldValue(field, val); e != nil {
			return fmt.Errorf("field %s (%s): %w", rt.Field(i).Name, ename, e)
		}
	}
	return nil
}

// implementsEnver 判断字段（或其指针/解引用目标）是否实现了 Enver 接口
func implementsEnver(field reflect.Value) bool {
	t := field.Type()
	if t.Implements(enverType) {
		return true
	}
	if field.CanAddr() && reflect.PointerTo(t).Implements(enverType) {
		return true
	}
	if t.Kind() == reflect.Ptr && t.Elem().Implements(enverType) {
		return true
	}
	return false
}

// setFieldValue 根据字段类型将字符串值转换为对应类型并赋值
func setFieldValue(field reflect.Value, val string) error {
	// 1. 统一剥离普通指针（如 *int、*string、*time.Duration、*Enum）
	for field.Kind() == reflect.Ptr {
		// 如果指针本身直接实现了 Enver，优先调用
		if field.Type().Implements(enverType) {
			if field.IsNil() {
				field.Set(reflect.New(field.Type().Elem()))
			}
			return field.Interface().(Enver).Decode(val)
		}
		if field.IsNil() {
			field.Set(reflect.New(field.Type().Elem()))
		}
		field = field.Elem()
	}

	// 2. 优先检查值字段或其指针是否实现了 Enver 接口（如 Enum / 自定义结构体）
	if field.Type().Implements(enverType) {
		return field.Interface().(Enver).Decode(val)
	}
	if field.CanAddr() {
		ptrVal := field.Addr()
		if decoder, ok := ptrVal.Interface().(Enver); ok {
			return decoder.Decode(val)
		}
	}

	// 3. 基础类型及切片解析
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

// setSliceValue 动态创建目标切片类型并逐个填充元素，兼容 []int、[]int32、[]time.Duration 及自定义切片类型
func setSliceValue(field reflect.Value, val string) error {
	parts := splitAndTrim(val, "|")
	sliceType := field.Type()
	elemType := sliceType.Elem()
	slice := reflect.MakeSlice(sliceType, len(parts), len(parts))

	for i, part := range parts {
		elem := slice.Index(i)

		// 支持切片元素本身实现了 Enver
		if elem.CanAddr() {
			if decoder, ok := elem.Addr().Interface().(Enver); ok {
				if err := decoder.Decode(part); err != nil {
					return err
				}
				continue
			}
		}

		switch elemType.Kind() {
		case reflect.String:
			elem.SetString(part)

		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			if elemType == durationType {
				ts, err := time.ParseDuration(part)
				if err != nil {
					return err
				}
				elem.SetInt(int64(ts))
				continue
			}
			n, err := strconv.ParseInt(part, 10, elemType.Bits())
			if err != nil {
				return err
			}
			elem.SetInt(n)

		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			n, err := strconv.ParseUint(part, 10, elemType.Bits())
			if err != nil {
				return err
			}
			elem.SetUint(n)

		case reflect.Float32, reflect.Float64:
			f, err := strconv.ParseFloat(part, elemType.Bits())
			if err != nil {
				return err
			}
			elem.SetFloat(f)

		case reflect.Bool:
			b, err := strconv.ParseBool(part)
			if err != nil {
				return err
			}
			elem.SetBool(b)

		default:
			return fmt.Errorf("unsupported slice element type: %s", elemType)
		}
	}

	field.Set(slice)
	return nil
}

// splitAndTrim 按分隔符拆分并过滤空项（可替换为你原有的 stringx.Split）
func splitAndTrim(s, sep string) []string {
	if s == "" {
		return nil
	}
	raw := strings.Split(s, sep)
	res := make([]string, 0, len(raw))
	for _, item := range raw {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			res = append(res, trimmed)
		}
	}
	return res
}

// underscoreName 驼峰转下划线（可替换为你原有的 stringx.UnderscoreName）
func underscoreName(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r + ('a' - 'A'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
