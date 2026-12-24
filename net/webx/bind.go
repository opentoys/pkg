package webx

import (
	"encoding"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ============================================================================
// 请求参数自动绑定实现（path / query / header + 反射元数据缓存）
// ============================================================================

var (
	bindMetaCache       sync.Map // map[reflect.Type]*bindStructMeta
	durationType        = reflect.TypeFor[time.Duration]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

type bindFieldMeta struct {
	index     int
	name      string
	pathKey   string
	queryKey  string
	headerKey string
	cookieKey string
	isNested  bool
	isSlice   bool
}

type bindStructMeta struct {
	fields   []bindFieldMeta
	hasQuery bool
}

func getBindMeta(rt reflect.Type) *bindStructMeta {
	if cached, ok := bindMetaCache.Load(rt); ok {
		return cached.(*bindStructMeta)
	}

	meta := &bindStructMeta{
		fields: make([]bindFieldMeta, 0, rt.NumField()),
	}

	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if !sf.IsExported() {
			continue
		}

		pathKey := sf.Tag.Get("path")
		queryKey := sf.Tag.Get("query")
		headerKey := sf.Tag.Get("header")
		cookieKey := sf.Tag.Get("cookie")

		ft := sf.Type
		for ft.Kind() == reflect.Ptr {
			ft = ft.Elem()
		}

		isNested := ft.Kind() == reflect.Struct &&
			!ft.Implements(textUnmarshalerType) &&
			!reflect.PointerTo(ft).Implements(textUnmarshalerType)

		if pathKey == "" && queryKey == "" && headerKey == "" && cookieKey == "" && !isNested {
			continue
		}

		if queryKey != "" || isNested {
			meta.hasQuery = true
		}

		meta.fields = append(meta.fields, bindFieldMeta{
			index:     i,
			name:      sf.Name,
			pathKey:   pathKey,
			queryKey:  queryKey,
			headerKey: headerKey,
			cookieKey: cookieKey,
			isNested:  isNested,
			isSlice:   ft.Kind() == reflect.Slice,
		})
	}

	actual, _ := bindMetaCache.LoadOrStore(rt, meta)
	return actual.(*bindStructMeta)
}

// 自动解析非 body 的参数
//
// value = cookie || header || query || path
func ParseRequestParams(r *http.Request, target any) error {
	rv := reflect.ValueOf(target)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return nil
	}
	ele := rv.Elem()
	if ele.Kind() != reflect.Struct {
		return nil
	}

	meta := getBindMeta(ele.Type())
	if len(meta.fields) == 0 {
		return nil
	}

	var queryValues url.Values
	if meta.hasQuery && r.URL != nil {
		queryValues = r.URL.Query()
	}

	return bindStructValue(r, ele, meta, queryValues)
}

func bindStructValue(r *http.Request, ele reflect.Value, meta *bindStructMeta, queryValues url.Values) error {
	for i := range meta.fields {
		fm := &meta.fields[i]
		fv := ele.Field(fm.index)

		// 递归绑定嵌套结构体
		if fm.isNested {
			sub := fv
			if sub.Kind() == reflect.Ptr {
				if sub.IsNil() {
					// 仅当内部存在实际匹配的请求参数时才实例化指针，避免无谓分配
					subMeta := getBindMeta(sub.Type().Elem())
					if !hasAnyParamMatch(r, subMeta, queryValues) {
						continue
					}
					sub.Set(reflect.New(sub.Type().Elem()))
				}
				sub = sub.Elem()
			}
			subMeta := getBindMeta(sub.Type())
			if err := bindStructValue(r, sub, subMeta, queryValues); err != nil {
				return err
			}
			continue
		}

		// 1. 绑定 path 参数 (Go 1.22+ PathValue)
		if fm.pathKey != "" {
			if val := r.PathValue(fm.pathKey); val != "" {
				if err := assignFieldValues(fv, []string{val}, fm.isSlice); err != nil {
					return fmt.Errorf("invalid path param %q: %w", fm.pathKey, err)
				}
			}
		}

		// 2. 绑定 query 参数
		if fm.queryKey != "" && queryValues != nil {
			if vals, exists := queryValues[fm.queryKey]; exists && len(vals) > 0 {
				if err := assignFieldValues(fv, vals, fm.isSlice); err != nil {
					return fmt.Errorf("invalid query param %q: %w", fm.queryKey, err)
				}
			}
		}

		// 3. 绑定 header 参数
		if fm.headerKey != "" && r.Header != nil {
			if vals := r.Header.Values(fm.headerKey); len(vals) > 0 {
				if err := assignFieldValues(fv, vals, fm.isSlice); err != nil {
					return fmt.Errorf("invalid header %q: %w", fm.headerKey, err)
				}
			}
		}

		// 4. 绑定 Cookie 参数
		if fm.cookieKey != "" {
			c, e := r.Cookie(fm.cookieKey)
			if e != nil {
				return fmt.Errorf("invalid cookie %q: %w", fm.cookieKey, e)
			}
			if err := assignFieldValues(fv, []string{c.Value}, fm.isSlice); err != nil {
				return fmt.Errorf("invalid cookie %q: %w", fm.cookieKey, err)
			}
		}
	}
	return nil
}

func hasAnyParamMatch(r *http.Request, meta *bindStructMeta, queryValues url.Values) bool {
	for i := range meta.fields {
		fm := &meta.fields[i]
		if fm.isNested {
			ft := fm.name
			_ = ft
			return true
		}
		if fm.pathKey != "" && r.PathValue(fm.pathKey) != "" {
			return true
		}
		if fm.queryKey != "" && queryValues != nil && len(queryValues[fm.queryKey]) > 0 {
			return true
		}
		if fm.headerKey != "" && r.Header != nil && len(r.Header.Values(fm.headerKey)) > 0 {
			return true
		}
		if fm.cookieKey != "" {
			c, e := r.Cookie(fm.cookieKey)
			return e == nil && c != nil && c.Value != ""
		}
	}
	return false
}

func assignFieldValues(fv reflect.Value, vals []string, isSlice bool) error {
	for fv.Kind() == reflect.Ptr {
		if fv.IsNil() {
			fv.Set(reflect.New(fv.Type().Elem()))
		}
		fv = fv.Elem()
	}
	if isSlice {
		// 支持 ?tag=a&tag=b 以及 ?tag=a,b 两种常见传参风格
		var expanded []string
		for _, v := range vals {
			if v == "" {
				continue
			}
			expanded = append(expanded, strings.Split(v, ",")...)
		}
		slice := reflect.MakeSlice(fv.Type(), len(expanded), len(expanded))
		for i, item := range expanded {
			if err := setScalarValue(slice.Index(i), item); err != nil {
				return err
			}
		}
		fv.Set(slice)
		return nil
	}
	return setScalarValue(fv, vals[0])
}

func setScalarValue(fv reflect.Value, raw string) error {
	for fv.Kind() == reflect.Ptr {
		if fv.IsNil() {
			fv.Set(reflect.New(fv.Type().Elem()))
		}
		fv = fv.Elem()
	}
	if fv.CanAddr() {
		if u, ok := fv.Addr().Interface().(encoding.TextUnmarshaler); ok {
			return u.UnmarshalText([]byte(raw))
		}
	}
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if fv.Type() == durationType {
			d, err := time.ParseDuration(raw)
			if err != nil {
				return err
			}
			fv.SetInt(int64(d))
			return nil
		}
		n, err := strconv.ParseInt(raw, 10, fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(raw, fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetFloat(f)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		fv.SetBool(b)
	default:
		return fmt.Errorf("unsupported bind type %s", fv.Type())
	}
	return nil
}
