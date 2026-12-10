package env

import (
	"cmp"
	"errors"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/opentoys/pkg/stringx"
)

func Decode(content []byte, v any) (e error) {
	var envs = make(map[string]string)
	Parse(content, func(k, v string) { envs[k] = v })
	return loadenv(envs, v)
}

// Decodefile loads files in order and decodes their values into v.
func Decodefile(v any, files ...string) (e error) {
	var envs = make(map[string]string)
	if e = Load(func(k, v string) { envs[k] = v }, files...); e != nil {
		return
	}
	return loadenv(envs, v)
}

func loadenv(envs map[string]string, v any) (e error) {
	rv := reflect.ValueOf(v) // 解析结构体
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return errors.New("env load only support struct ptr")
	}
	ele := rv.Elem()
	if ele.Kind() != reflect.Struct {
		return errors.New("env load only support struct ptr")
	}
	rt := ele.Type()
	for i := 0; i < ele.NumField(); i++ {
		field := ele.Field(i)
		if !field.CanSet() { // 跳过不可设置的字段（如私有字段）
			continue
		}
		name := cmp.Or(rt.Field(i).Tag.Get("env"), stringx.UnderscoreName(rt.Field(i).Name)) // 下划线命名并转大写
		tags := strings.Split(name, ",")
		ename := strings.ToUpper(tags[0])
		if ename == "-" {
			continue
		}
		var val string
		if len(envs) > 0 {
			val = envs[ename]
		}
		if val == "" {
			val, _ = os.LookupEnv(ename)
		}
		if val == "" && len(tags) > 1 {
			val = tags[1]
		}
		if val == "" {
			continue
		}
		if e = setFieldValue(field, val); e != nil { // 将字符串值解析并设置到字段
			return
		}
	}
	return
}

// setFieldValue 根据字段类型将字符串值转换为对应类型并赋值
func setFieldValue(field reflect.Value, val string) error {
	switch field.Kind() {
	case reflect.String:
		field.SetString(val)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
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
	}
	return nil
}
