package ego

import (
	"fmt"
	"math"
	"reflect"
)

type callPlan struct {
	name   string
	f      reflect.Value
	params []reflect.Type
	native NativeFunc
}

func bindCall(name string, fn any, argc int) (p callPlan, e error) {
	switch f := fn.(type) { // 1. 原生函数绑定
	case NativeFunc:
		if f == nil {
			return callPlan{}, fmt.Errorf("%s: nil native function", name)
		}
		return callPlan{name: name, native: f}, nil
	case func([]Value) (Value, error):
		if f == nil {
			return callPlan{}, fmt.Errorf("%s: nil native function", name)
		}
		return callPlan{name: name, native: NativeFunc(f)}, nil
	case nativeBinding:
		if f.fn == nil {
			return callPlan{}, fmt.Errorf("%s: nil native function", name)
		}
		if f.arity != argc {
			return callPlan{}, fmt.Errorf("%s: expected %d arguments, got %d", name, f.arity, argc)
		}
		return callPlan{name: name, native: f.fn}, nil
	}

	// 2. 常见普通 Go 函数签名自动原生绑定
	if b, ok := autoNative(fn); ok && b.arity == argc {
		return callPlan{name: name, native: b.fn}, nil
	}

	// 3. 普通 Go 函数反射绑定
	f := reflect.ValueOf(fn)
	p = callPlan{name: name, f: f}
	if !f.IsValid() || f.Kind() != reflect.Func || f.IsNil() {
		return p, fmt.Errorf("%s: not a function", name)
	}

	t := f.Type()

	// 4. 校验返回值：T 或 (T, error)
	numOut := t.NumOut()
	if numOut < 1 || numOut > 2 || (numOut == 2 && t.Out(1) != errorType) {
		return p, fmt.Errorf("%s: expected T or (T, error)", name)
	}

	// 5. 校验固定参数与可变参数
	variadic := t.IsVariadic()
	min := t.NumIn()

	if variadic {
		min--
	}

	if argc < min || (!variadic && argc != min) {
		return p, fmt.Errorf("%s: wrong argument count %d", name, argc)
	}

	// 6. 预编译参数类型，避免运行时重复解析函数签名
	p.params = make([]reflect.Type, argc)
	if variadic {
		elem := t.In(min).Elem()
		for i := range p.params {
			if i < min {
				p.params[i] = t.In(i)
			} else {
				p.params[i] = elem
			}
		}
	} else {
		for i := range p.params {
			p.params[i] = t.In(i)
		}
	}
	return p, nil
}

// ----- Go function bridge -----

var errorType = reflect.TypeOf((*error)(nil)).Elem()

func argument(a any, t reflect.Type) (reflect.Value, error) {
	r := reflect.ValueOf(a)
	if !r.IsValid() {
		switch t.Kind() {
		case reflect.Interface, reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
			return reflect.Zero(t), nil
		}
		return reflect.Value{}, fmt.Errorf("nil is not %v", t)
	}
	if r.Type().AssignableTo(t) {
		return r, nil
	}
	// Exact integer conversions avoid round-off when passing IDs to Go helpers.
	dst := reflect.New(t).Elem()
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		var n int64
		ok := true
		switch r.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n = r.Int()
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			if r.Uint() > uint64(1<<63-1) {
				ok = false
			} else {
				n = int64(r.Uint())
			}
		case reflect.Float32, reflect.Float64:
			f := r.Float()
			if math.Trunc(f) != f || f < -math.Ldexp(1, 63) || f >= math.Ldexp(1, 63) || math.IsNaN(f) {
				ok = false
			} else {
				n = int64(f)
			}
		default:
			ok = false
		}
		if ok && !dst.OverflowInt(n) {
			dst.SetInt(n)
			return dst, nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		var n uint64
		ok := true
		switch r.Kind() {
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			n = r.Uint()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			if r.Int() < 0 {
				ok = false
			} else {
				n = uint64(r.Int())
			}
		case reflect.Float32, reflect.Float64:
			f := r.Float()
			if math.Trunc(f) != f || f < 0 || f >= math.Ldexp(1, 64) || math.IsNaN(f) {
				ok = false
			} else {
				n = uint64(f)
			}
		default:
			ok = false
		}
		if ok && !dst.OverflowUint(n) {
			dst.SetUint(n)
			return dst, nil
		}
	case reflect.Float32, reflect.Float64:
		if f, ok := number(a); ok && !dst.OverflowFloat(f) {
			dst.SetFloat(f)
			return dst, nil
		}
	case reflect.String:
		if r.Kind() == reflect.String {
			dst.SetString(r.String())
			return dst, nil
		}
	case reflect.Bool:
		if r.Kind() == reflect.Bool {
			dst.SetBool(r.Bool())
			return dst, nil
		}
	}
	return reflect.Value{}, fmt.Errorf("cannot convert %T to %v", a, t)
}

// NativeFunc receives a borrowed operand slice valid only during the call.
// Do not retain it or mutate it. A callback may return an error or panic;
// both use the existing template error propagation.
type NativeFunc func([]Value) (Value, error)
type nativeBinding struct {
	arity int
	fn    NativeFunc
}

// Native registers an explicit VM-native callback with a fixed arity.
func Native(arity int, fn NativeFunc) any { return nativeBinding{arity: arity, fn: fn} }

func callNative(p *callPlan, args []Value) (result Value, err error) {
	defer func() {
		if x := recover(); x != nil {
			result = Value{}
			err = fmt.Errorf("%s: panic: %v", p.name, x)
		}
	}()
	result, err = p.native(args)
	if err != nil {
		return Value{}, fmt.Errorf("%s: %w", p.name, err)
	}
	return result, nil
}

// Fast typed conversions for common exact primitives. Uncommon types use the
// same conversion rules as ordinary FuncMap functions, without reflect.Call.
func nativeArg[T any](v Value) (T, error) {
	var out T
	switch p := any(&out).(type) {
	case *string:
		if x, ok := v.AsString(); ok {
			*p = x
			return out, nil
		}
	case *int:
		if x, ok := v.int64(); ok && int64(int(x)) == x {
			*p = int(x)
			return out, nil
		}
	case *int64:
		if x, ok := v.int64(); ok {
			*p = x
			return out, nil
		}
	case *uint64:
		if x, ok := v.uint64(); ok {
			*p = x
			return out, nil
		}
	case *float64:
		if x, ok := v.number(); ok {
			*p = x
			return out, nil
		}
	case *bool:
		if x, ok := v.Bool(); ok {
			*p = x
			return out, nil
		}
	case *any:
		*p = v.Interface()
		return out, nil
	}
	return nativeArgFallback[T](v)
}
func nativeArgFallback[T any](v Value) (T, error) {
	var zero T
	r, err := argument(v.Interface(), reflect.TypeOf((*T)(nil)).Elem())
	if err != nil {
		return zero, err
	}
	if r.Kind() == reflect.Interface && r.IsNil() {
		return zero, nil
	}
	return r.Interface().(T), nil
}
func nativeResult[T any](v T) Value {
	switch p := any(&v).(type) {
	case *string:
		return StringValue(*p)
	case *int:
		return IntValue(*p)
	case *int64:
		return Int64Value(*p)
	case *uint64:
		return Uint64Value(*p)
	case *float64:
		return FloatValue(*p)
	case *bool:
		return BoolValue(*p)
	default:
		return ValueOf(v)
	}
}
func Native0[R any](fn func() R) any {
	if fn == nil {
		return nativeBinding{arity: 0}
	}
	return nativeBinding{0, func(_ []Value) (Value, error) { return nativeResult(fn()), nil }}
}
func Native1[A, R any](fn func(A) R) any {
	if fn == nil {
		return nativeBinding{arity: 1}
	}
	return native1E(func(a A) (R, error) { return fn(a), nil })
}
func Native2[A, B, R any](fn func(A, B) R) any {
	if fn == nil {
		return nativeBinding{arity: 2}
	}
	return native2E(func(a A, b B) (R, error) { return fn(a, b), nil })
}
func Native3[A, B, C, R any](fn func(A, B, C) R) any {
	if fn == nil {
		return nativeBinding{arity: 3}
	}
	return native3E(func(a A, b B, c C) (R, error) { return fn(a, b, c), nil })
}
func Native0E[R any](fn func() (R, error)) any {
	if fn == nil {
		return nativeBinding{arity: 0}
	}
	return nativeBinding{0, func(_ []Value) (Value, error) { r, e := fn(); return nativeResult(r), e }}
}
func Native1E[A, R any](fn func(A) (R, error)) any             { return native1E(fn) }
func Native2E[A, B, R any](fn func(A, B) (R, error)) any       { return native2E(fn) }
func Native3E[A, B, C, R any](fn func(A, B, C) (R, error)) any { return native3E(fn) }
func native1E[A, R any](fn func(A) (R, error)) nativeBinding {
	if fn == nil {
		return nativeBinding{arity: 1}
	}
	return nativeBinding{1, func(args []Value) (Value, error) {
		a, e := nativeArg[A](args[0])
		if e != nil {
			return Value{}, fmt.Errorf("argument 1: %w", e)
		}
		r, e := fn(a)
		return nativeResult(r), e
	}}
}
func native2E[A, B, R any](fn func(A, B) (R, error)) nativeBinding {
	if fn == nil {
		return nativeBinding{arity: 2}
	}
	return nativeBinding{2, func(args []Value) (Value, error) {
		a, e := nativeArg[A](args[0])
		if e != nil {
			return Value{}, fmt.Errorf("argument 1: %w", e)
		}
		b, e := nativeArg[B](args[1])
		if e != nil {
			return Value{}, fmt.Errorf("argument 2: %w", e)
		}
		r, e := fn(a, b)
		return nativeResult(r), e
	}}
}
func native3E[A, B, C, R any](fn func(A, B, C) (R, error)) nativeBinding {
	if fn == nil {
		return nativeBinding{arity: 3}
	}
	return nativeBinding{3, func(args []Value) (Value, error) {
		a, e := nativeArg[A](args[0])
		if e != nil {
			return Value{}, fmt.Errorf("argument 1: %w", e)
		}
		b, e := nativeArg[B](args[1])
		if e != nil {
			return Value{}, fmt.Errorf("argument 2: %w", e)
		}
		c, e := nativeArg[C](args[2])
		if e != nil {
			return Value{}, fmt.Errorf("argument 3: %w", e)
		}
		r, e := fn(a, b, c)
		return nativeResult(r), e
	}}
}
func autoNative(fn any) (nativeBinding, bool) {
	var wrapped any
	switch f := fn.(type) {
	case func() string:
		wrapped = Native0(f)
	case func() int:
		wrapped = Native0(f)
	case func() bool:
		wrapped = Native0(f)
	case func(string) string:
		wrapped = Native1(f)
	case func(string) (string, error):
		wrapped = Native1E(f)
	case func(any) string:
		wrapped = Native1(f)
	case func(any) (int, error):
		wrapped = Native1E(f)
	case func(int) int:
		wrapped = Native1(f)
	case func(int, int) int:
		wrapped = Native2(f)
	case func(int, int, int) int:
		wrapped = Native3(f)
	case func(float64, int) string:
		wrapped = Native2(f)
	case func(string, string) string:
		wrapped = Native2(f)
	case func(string) bool:
		wrapped = Native1(f)
	case func(int64, int64) int64:
		wrapped = Native2(f)
	default:
		return nativeBinding{}, false
	}
	b := wrapped.(nativeBinding)
	return b, b.fn != nil
}
