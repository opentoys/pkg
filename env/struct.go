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
		name := cmp.Or(rt.Field(i).Tag.Get("env"), stringx.UnderscoreName(rt.Field(i).Name)) // 使用字段名的大写形式作为环境变量名
		tags := strings.Split(name, ",")
		ename := strings.ToUpper(tags[0])
		var val string
		if len(envs) == 0 && len(tags) > 1 {
			val = tags[0]
		} else {
			var ok bool
			val, ok = envs[ename] // 读取环境变量（也可以用 os.Getenv(envName)）
			if !ok || val == "" {
				val, ok = os.LookupEnv(ename)
				if (!ok || val == "") && len(tags) > 1 {
					val = tags[1]
				}
			}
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
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			return err
		}
		field.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(val, 10, 64)
		if err != nil {
			return err
		}
		field.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(val, 64)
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
