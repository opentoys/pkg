package ego

import (
	"fmt"
	"go/token"
	"math"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
)

// ----- Values and operations -----

func value(v any) reflect.Value {
	return indirect(reflect.ValueOf(v))
}
func indirect(r reflect.Value) reflect.Value {
	for r.IsValid() && (r.Kind() == reflect.Pointer || r.Kind() == reflect.Interface) {
		if r.IsNil() {
			return reflect.Value{}
		}
		r = r.Elem()
	}
	return r
}

type fieldKey struct {
	typ  reflect.Type
	name string
}
type fieldPath struct {
	index []int
	found bool
}

var fieldCache sync.Map

func member(v any, name string) (any, bool) {
	switch x := v.(type) {
	case map[string]any:
		if val, ok := x[name]; ok {
			return val, true
		}
		if name == "length" {
			return len(x), true
		}
		return nil, false
	case loopInfo:
		switch name {
		case "index":
			return x.index, true
		case "first":
			return x.index == 0, true
		case "last":
			return x.index == x.length-1, true
		case "length":
			return x.length, true
		}
		return nil, false
	}
	r := value(v)
	if !r.IsValid() {
		return nil, false
	}
	if r.Kind() == reflect.Map && r.Type().Key().Kind() == reflect.String {
		m := r.MapIndex(reflect.ValueOf(name).Convert(r.Type().Key()))
		if m.IsValid() {
			return m.Interface(), true
		}
	}
	if r.Kind() == reflect.Struct {
		if f, ok := structField(r, name); ok {
			return f.Interface(), true
		}
	}
	if name == "length" {
		switch r.Kind() {
		case reflect.Array, reflect.Slice, reflect.String, reflect.Map:
			return r.Len(), true
		}
	}
	return nil, false
}

// structField returns the actual field, not an interface-boxed copy.
func structField(r reflect.Value, name string) (reflect.Value, bool) {
	key := fieldKey{r.Type(), name}
	cached, ok := fieldCache.Load(key)
	if !ok {
		f, found := key.typ.FieldByName(name)
		cached = fieldPath{index: f.Index, found: found}
		fieldCache.Store(key, cached)
	}
	path := cached.(fieldPath)
	if path.found {
		f, err := r.FieldByIndexErr(path.index)
		if err == nil && f.IsValid() && f.CanInterface() {
			return f, true
		}
	}
	return reflect.Value{}, false
}

func index(v, key any) (any, error) {
	r := value(v)
	if !r.IsValid() {
		return nil, fmt.Errorf("cannot index nil")
	}
	switch r.Kind() {
	case reflect.Map:
		k, err := argument(key, r.Type().Key())
		if err != nil {
			return nil, err
		}
		if !k.Comparable() {
			return nil, fmt.Errorf("uncomparable map key")
		}
		m := r.MapIndex(k)
		if m.IsValid() {
			return m.Interface(), nil
		}
		return nil, fmt.Errorf("missing map key %v", key)
	case reflect.Array, reflect.Slice, reflect.String:
		k, err := argument(key, reflect.TypeOf(int(0)))
		if err != nil {
			return nil, err
		}
		i := int(k.Int())
		if i < 0 || i >= r.Len() {
			return nil, fmt.Errorf("index %d out of bounds", i)
		}
		if r.Kind() == reflect.String {
			return string(r.String()[i : i+1]), nil
		}
		return r.Index(i).Interface(), nil
	}
	return nil, fmt.Errorf("cannot index %T", v)
}

func stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	if !value(v).IsValid() {
		return ""
	}
	return fmt.Sprint(v)
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float64:
		return x, true
	case float32:
		return float64(x), true
	}
	r := value(v)
	switch r.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(r.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(r.Uint()), true
	case reflect.Float32, reflect.Float64:
		return r.Float(), true
	}
	return 0, false
}

func truth(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0 && !math.IsNaN(x)
	}
	r := value(v)
	switch r.Kind() {
	case reflect.Invalid:
		return false
	case reflect.Bool:
		return r.Bool()
	case reflect.String:
		return r.Len() != 0
	case reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return !r.IsNil()
	}
	if f, ok := number(v); ok {
		return f != 0 && !math.IsNaN(f)
	}
	return true
}

func binary(op token.Token, a, b any) (any, error) {
	if op == token.LAND {
		return truth(a) && truth(b), nil
	}
	if op == token.LOR {
		return truth(a) || truth(b), nil
	}
	x, xok := number(a)
	y, yok := number(b)
	if op == token.EQL || op == token.NEQ {
		eq := reflect.DeepEqual(a, b)
		if xok && yok {
			eq = x == y
		}
		if op == token.NEQ {
			eq = !eq
		}
		return eq, nil
	}
	if op == token.ADD {
		if _, ok := a.(string); ok {
			return stringify(a) + stringify(b), nil
		}
		if _, ok := b.(string); ok {
			return stringify(a) + stringify(b), nil
		}
	}
	if xok && yok {
		switch op {
		case token.ADD:
			return x + y, nil
		case token.SUB:
			return x - y, nil
		case token.MUL:
			return x * y, nil
		case token.QUO:
			if y == 0 {
				return nil, fmt.Errorf("division by zero")
			}
			return x / y, nil
		case token.REM:
			if y == 0 {
				return nil, fmt.Errorf("remainder by zero")
			}
			return math.Mod(x, y), nil
		case token.LSS:
			return x < y, nil
		case token.LEQ:
			return x <= y, nil
		case token.GTR:
			return x > y, nil
		case token.GEQ:
			return x >= y, nil
		}
	}
	if a, ok := a.(string); ok {
		if b, ok := b.(string); ok {
			switch op {
			case token.LSS:
				return a < b, nil
			case token.LEQ:
				return a <= b, nil
			case token.GTR:
				return a > b, nil
			case token.GEQ:
				return a >= b, nil
			}
		}
	}
	return nil, fmt.Errorf("operator %s not supported for %T and %T", op, a, b)
}

// ----- Typed operand values and native Go adapters -----

type valueKind uint8

const (
	valueNull valueKind = iota
	valueObject
	valueString
	valueInt
	valueInt64
	valueUint64
	valueFloat64
	valueBool
)

// Value stores exact built-in primitive types inline. Named types, pointers,
// collections and other Go values retain their original dynamic type in obj.
type Value struct {
	kind valueKind
	bits uint64
	str  string
	obj  any
}

func IntValue(v int) Value       { return Value{kind: valueInt, bits: uint64(int64(v))} }
func Int64Value(v int64) Value   { return Value{kind: valueInt64, bits: uint64(v)} }
func Uint64Value(v uint64) Value { return Value{kind: valueUint64, bits: v} }
func FloatValue(v float64) Value { return Value{kind: valueFloat64, bits: math.Float64bits(v)} }
func BoolValue(v bool) Value {
	if v {
		return Value{kind: valueBool, bits: 1}
	}
	return Value{kind: valueBool}
}
func StringValue(v string) Value { return Value{kind: valueString, str: v} }

func ValueOf(v any) Value {
	switch x := v.(type) {
	case nil:
		return Value{}
	case string:
		return StringValue(x)
	case int:
		return IntValue(x)
	case int64:
		return Int64Value(x)
	case uint64:
		return Uint64Value(x)
	case float64:
		return FloatValue(x)
	case bool:
		return BoolValue(x)
	default:
		return Value{kind: valueObject, obj: v}
	}
}
func (v Value) Interface() any {
	switch v.kind {
	case valueString:
		return v.str
	case valueInt:
		return int(int64(v.bits))
	case valueInt64:
		return int64(v.bits)
	case valueUint64:
		return v.bits
	case valueFloat64:
		return math.Float64frombits(v.bits)
	case valueBool:
		return v.bits != 0
	case valueObject:
		return v.obj
	default:
		return nil
	}
}
func (v Value) number() (float64, bool) {
	switch v.kind {
	case valueInt, valueInt64:
		return float64(int64(v.bits)), true
	case valueUint64:
		return float64(v.bits), true
	case valueFloat64:
		return math.Float64frombits(v.bits), true
	case valueObject:
		return number(v.obj)
	}
	return 0, false
}
func (v Value) truth() bool {
	switch v.kind {
	case valueNull:
		return false
	case valueString:
		return v.str != ""
	case valueInt, valueInt64, valueUint64, valueBool:
		return v.bits != 0
	case valueFloat64:
		f := math.Float64frombits(v.bits)
		return f != 0 && !math.IsNaN(f)
	default:
		return truth(v.obj)
	}
}
func (v Value) int64() (int64, bool) {
	switch v.kind {
	case valueInt, valueInt64:
		return int64(v.bits), true
	case valueUint64:
		return int64(v.bits), v.bits <= uint64(1<<63-1)
	case valueFloat64:
		f := math.Float64frombits(v.bits)
		if math.Trunc(f) == f && f >= -math.Ldexp(1, 63) && f < math.Ldexp(1, 63) {
			return int64(f), true
		}
	}
	return 0, false
}
func (v Value) uint64() (uint64, bool) {
	switch v.kind {
	case valueUint64:
		return v.bits, true
	case valueInt, valueInt64:
		return v.bits, int64(v.bits) >= 0
	case valueFloat64:
		f := math.Float64frombits(v.bits)
		if math.Trunc(f) == f && f >= 0 && f < math.Ldexp(1, 64) {
			return uint64(f), true
		}
	}
	return 0, false
}

// Typed accessors suitable for direct Native callbacks.
func (v Value) Int64() (int64, bool)     { return v.int64() }
func (v Value) Uint64() (uint64, bool)   { return v.uint64() }
func (v Value) Float64() (float64, bool) { return v.number() }
func (v Value) AsString() (string, bool) { return v.str, v.kind == valueString }
func (v Value) Bool() (bool, bool)       { return v.bits != 0, v.kind == valueBool }

func primitiveKind(t reflect.Type) valueKind {
	switch t {
	case stringType:
		return valueString
	case intType:
		return valueInt
	case int64Type:
		return valueInt64
	case uint64Type:
		return valueUint64
	case float64Type:
		return valueFloat64
	case boolType:
		return valueBool
	}
	return valueObject
}
func valueFromRef(r reflect.Value) Value { return valueFromRefKind(r, primitiveKind(r.Type())) }
func valueFromRefKind(r reflect.Value, kind valueKind) Value {
	switch kind {
	case valueString:
		return StringValue(r.String())
	case valueInt:
		return IntValue(int(r.Int()))
	case valueInt64:
		return Int64Value(r.Int())
	case valueUint64:
		return Uint64Value(r.Uint())
	case valueFloat64:
		return FloatValue(r.Float())
	case valueBool:
		return BoolValue(r.Bool())
	}
	return ValueOf(r.Interface())
}

// ----- Per-instruction field specialization -----
// Each access site caches its first struct type, immutable index path and
// primitive output kind. Other input types use the normal field lookup;
// never replace a hot site's cache or assume all renders use the same type.
type fieldSpecialization struct {
	typ   reflect.Type
	index []int
	found bool
	kind  valueKind
}
type fieldPlan struct {
	name string
	mono atomic.Pointer[fieldSpecialization]
}

func (p *fieldPlan) lookup(r reflect.Value) (reflect.Value, valueKind, bool) {
	t := r.Type()
	spec := p.mono.Load()
	if spec == nil {
		f, ok := t.FieldByName(p.name)
		fresh := &fieldSpecialization{typ: t, index: f.Index, found: ok}
		if ok {
			fresh.kind = primitiveKind(f.Type)
		}
		if p.mono.CompareAndSwap(nil, fresh) {
			spec = fresh
		} else {
			spec = p.mono.Load()
		}
	}
	if spec.typ != t {
		f, ok := structField(r, p.name)
		if !ok {
			return reflect.Value{}, valueNull, false
		}
		return f, primitiveKind(f.Type()), true
	}
	if !spec.found {
		return reflect.Value{}, valueNull, false
	}
	var f reflect.Value
	if len(spec.index) == 1 {
		f = r.Field(spec.index[0])
	} else {
		var err error
		f, err = r.FieldByIndexErr(spec.index)
		if err != nil {
			return reflect.Value{}, valueNull, false
		}
	}
	if !f.IsValid() || !f.CanInterface() {
		return reflect.Value{}, valueNull, false
	}
	return f, spec.kind, true
}
func resolveField(r reflect.Value, name string, p *fieldPlan) (reflect.Value, valueKind, bool) {
	if p != nil {
		return p.lookup(r)
	}
	f, ok := structField(r, name)
	if !ok {
		return reflect.Value{}, valueNull, false
	}
	return f, primitiveKind(f.Type()), true
}
