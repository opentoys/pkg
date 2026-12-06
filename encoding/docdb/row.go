package docdb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
)

type FieldType string

const (
	TypeInt     FieldType = "int"
	TypeInt8    FieldType = "int8"
	TypeInt16   FieldType = "int16"
	TypeInt32   FieldType = "int32"
	TypeInt64   FieldType = "int64"
	TypeUint    FieldType = "uint"
	TypeUint8   FieldType = "uint8"
	TypeUint16  FieldType = "uint16"
	TypeUint32  FieldType = "uint32"
	TypeUint64  FieldType = "uint64"
	TypeFloat32 FieldType = "float32"
	TypeFloat64 FieldType = "float64"
	TypeString  FieldType = "string"
	TypeBytes   FieldType = "bytes"
	TypeBool    FieldType = "bool"
)

var scalarTypes = map[FieldType]reflect.Type{
	TypeInt: reflect.TypeOf(int(0)), TypeInt8: reflect.TypeOf(int8(0)), TypeInt16: reflect.TypeOf(int16(0)), TypeInt32: reflect.TypeOf(int32(0)), TypeInt64: reflect.TypeOf(int64(0)),
	TypeUint: reflect.TypeOf(uint(0)), TypeUint8: reflect.TypeOf(uint8(0)), TypeUint16: reflect.TypeOf(uint16(0)), TypeUint32: reflect.TypeOf(uint32(0)), TypeUint64: reflect.TypeOf(uint64(0)),
	TypeFloat32: reflect.TypeOf(float32(0)), TypeFloat64: reflect.TypeOf(float64(0)), TypeString: reflect.TypeOf(""), TypeBytes: reflect.TypeOf([]byte{}), TypeBool: reflect.TypeOf(false),
}

func number(v any) (*big.Rat, bool) {
	if v == nil {
		return nil, false
	}
	x := reflect.ValueOf(v)
	r := new(big.Rat)
	switch x.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return r.SetInt64(x.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return r.SetInt(new(big.Int).SetUint64(x.Uint())), true
	case reflect.Float32, reflect.Float64:
		f := x.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, false
		}
		return r.SetFloat64(f), true
	}
	return nil, false
}
func exact(v any, t reflect.Type) (any, error) {
	if v == nil {
		return nil, nil
	}
	x := reflect.ValueOf(v)
	if x.Type() == t {
		if x.Kind() == reflect.Float32 || x.Kind() == reflect.Float64 {
			if _, ok := number(v); !ok {
				return nil, errors.New("docdb: non-finite number")
			}
		}
		return v, nil
	}
	r, ok := number(v)
	if !ok {
		return nil, fmt.Errorf("docdb: cannot convert %T to %v", v, t)
	}
	out := reflect.New(t).Elem()
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if !r.IsInt() || !r.Num().IsInt64() || out.OverflowInt(r.Num().Int64()) {
			return nil, errors.New("docdb: integer overflow or inexact conversion")
		}
		out.SetInt(r.Num().Int64())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if !r.IsInt() || !r.Num().IsUint64() || out.OverflowUint(r.Num().Uint64()) {
			return nil, errors.New("docdb: unsigned overflow or inexact conversion")
		}
		out.SetUint(r.Num().Uint64())
	case reflect.Float32, reflect.Float64:
		f, _ := r.Float64()
		out.SetFloat(f)
		check, ok := number(out.Interface())
		if !ok || check.Cmp(r) != 0 {
			return nil, errors.New("docdb: inexact floating point conversion")
		}
	default:
		return nil, fmt.Errorf("docdb: cannot convert %T to %v", v, t)
	}
	return out.Interface(), nil
}
func numericAdd(a, b any, subtract bool) (any, error) {
	if a != nil {
		kind := reflect.TypeOf(a).Kind()
		if kind == reflect.Float32 || kind == reflect.Float64 {
			converted, err := exact(b, reflect.TypeOf(a))
			if err != nil {
				return nil, err
			}
			b = converted
		}
	}
	x, ok := number(a)
	if !ok {
		return nil, errors.New("docdb: non-numeric target")
	}
	y, ok := number(b)
	if !ok {
		return nil, errors.New("docdb: non-numeric operand")
	}
	if subtract {
		x.Sub(x, y)
	} else {
		x.Add(x, y)
	}
	t := reflect.TypeOf(a)
	out := reflect.New(t).Elem()
	switch t.Kind() {
	case reflect.Float32, reflect.Float64:
		f, _ := x.Float64()
		out.SetFloat(f)
		if _, ok := number(out.Interface()); !ok {
			return nil, errors.New("docdb: floating point overflow")
		}
		return out.Interface(), nil
	default:
		if !x.IsInt() {
			return nil, errors.New("docdb: inexact integer arithmetic")
		}
		if x.Sign() < 0 || t.Kind() >= reflect.Int && t.Kind() <= reflect.Int64 {
			if !x.Num().IsInt64() {
				return nil, errors.New("docdb: integer overflow")
			}
			return exact(x.Num().Int64(), t)
		}
		if !x.Num().IsUint64() {
			return nil, errors.New("docdb: unsigned overflow")
		}
		return exact(x.Num().Uint64(), t)
	}
}

type layout struct {
	fields       []Field
	positions    map[string]int
	slots        []int
	header, size int
}

func newLayout(fields []Field) (*layout, error) {
	l := &layout{fields: append([]Field(nil), fields...), positions: map[string]int{}, header: (len(fields) + 3) / 4}
	l.size = l.header
	for i, f := range fields {
		t, ok := scalarTypes[f.Type]
		if !ok {
			return nil, fmt.Errorf("docdb: invalid field type %q", f.Type)
		}
		if !validName(f.Name) || l.positions[f.Name] != 0 {
			return nil, fmt.Errorf("docdb: invalid or duplicate field %q", f.Name)
		}
		l.positions[f.Name] = i + 1
		l.slots = append(l.slots, l.size)
		n := int(t.Size())
		if f.Type == TypeString || f.Type == TypeBytes || f.Type == TypeInt || f.Type == TypeUint {
			n = 8
		}
		if uint64(l.size)+uint64(n) > math.MaxUint32 {
			return nil, errors.New("docdb: layout too large")
		}
		l.size += n
	}
	return l, nil
}
func (l *layout) encode(d Map) ([]byte, error) {
	for k := range d {
		if l.positions[k] == 0 {
			return nil, fmt.Errorf("docdb: unknown field %q", k)
		}
	}
	return l.encodeWith(func(i int) (any, bool, error) { v, has := d[l.fields[i].Name]; return v, has, nil })
}
func (l *layout) encodeWith(get func(int) (any, bool, error)) ([]byte, error) {
	row := make([]byte, l.size)
	for i := range l.fields {
		v, has, err := get(i)
		if err != nil {
			return nil, err
		}
		row, err = l.encodeValue(row, i, v, has)
		if err != nil {
			return nil, err
		}
	}
	return row, nil
}
func (l *layout) encodeValue(row []byte, i int, v any, has bool) ([]byte, error) {
	f := l.fields[i]
	state := byte(2)
	if !has {
		if f.Required {
			return nil, fmt.Errorf("docdb: required field %q", f.Name)
		}
		state = 0
	} else {
		if v != nil {
			x := reflect.ValueOf(v)
			if x.Kind() == reflect.Pointer {
				if !supported(x.Type().Elem()) {
					return nil, errors.New("docdb: unsupported pointer type")
				}
				if x.IsNil() {
					v = nil
				} else {
					v = x.Elem().Interface()
				}
			}
			if b, ok := v.([]byte); ok && b == nil {
				v = nil
			}
		}
		if v == nil {
			if !f.Nullable {
				return nil, fmt.Errorf("docdb: field %q is not nullable", f.Name)
			}
			state = 1
		}
	}
	off := l.slots[i]
	end := l.size
	if i+1 < len(l.slots) {
		end = l.slots[i+1]
	}
	clear(row[off:end])
	row[i/4] = row[i/4]&^(3<<uint(i%4*2)) | state<<uint(i%4*2)
	if state != 2 {
		return row, nil
	}
	value, err := exact(v, scalarTypes[f.Type])
	if err != nil {
		return nil, fmt.Errorf("docdb: field %q: %w", f.Name, err)
	}
	x := reflect.ValueOf(value)
	slot := row[off:]
	switch f.Type {
	case TypeString, TypeBytes:
		var data []byte
		if f.Type == TypeString {
			data = []byte(value.(string))
		} else {
			data = value.([]byte)
		}
		if uint64(len(row))+uint64(len(data)) > math.MaxUint32 {
			return nil, errors.New("docdb: row too large")
		}
		binary.LittleEndian.PutUint32(slot, uint32(len(row)))
		binary.LittleEndian.PutUint32(slot[4:], uint32(len(data)))
		row = append(row, data...)
	case TypeBool:
		if value.(bool) {
			slot[0] = 1
		}
	case TypeFloat32:
		binary.LittleEndian.PutUint32(slot, math.Float32bits(value.(float32)))
	case TypeFloat64:
		binary.LittleEndian.PutUint64(slot, math.Float64bits(value.(float64)))
	default:
		var n uint64
		if x.Kind() >= reflect.Int && x.Kind() <= reflect.Int64 {
			n = uint64(x.Int())
		} else {
			n = x.Uint()
		}
		switch f.Type {
		case TypeInt8, TypeUint8:
			slot[0] = byte(n)
		case TypeInt16, TypeUint16:
			binary.LittleEndian.PutUint16(slot, uint16(n))
		case TypeInt32, TypeUint32:
			binary.LittleEndian.PutUint32(slot, uint32(n))
		default:
			binary.LittleEndian.PutUint64(slot, n)
		}
	}
	return row, nil
}
func (l *layout) update(row []byte, u Map) ([]byte, error) {
	if err := l.validate(row); err != nil {
		return nil, err
	}
	get := func(i int) (any, bool, error) {
		f := l.fields[i]
		v, changed := u[f.Name]
		if !changed {
			return l.value(row, i)
		}
		if ops, ok := v.(Map); ok {
			if _, unset := ops[OpUnset]; unset {
				return nil, false, nil
			}
			if value, set := ops[OpSet]; set {
				return value, true, nil
			}
			arg, inc := ops[OpInc]
			if !inc {
				arg = ops[OpDcr]
			}
			old, has, err := l.value(row, i)
			if err != nil {
				return nil, false, err
			}
			if !has {
				old = reflect.Zero(scalarTypes[f.Type]).Interface()
			}
			value, err := numericAdd(old, arg, !inc)
			return value, true, err
		}
		return v, true, nil
	}
	variable := false
	for name := range u {
		f := l.fields[l.positions[name]-1]
		variable = variable || f.Type == TypeString || f.Type == TypeBytes
	}
	if variable {
		return l.encodeWith(get)
	}
	copy := append([]byte{}, row...)
	for name := range u {
		i := l.positions[name] - 1
		v, has, err := get(i)
		if err != nil {
			return nil, err
		}
		copy, err = l.encodeValue(copy, i, v, has)
		if err != nil {
			return nil, err
		}
	}
	return copy, nil
}
func (l *layout) value(row []byte, i int) (any, bool, error) {
	if len(row) < l.size || i < 0 || i >= len(l.fields) {
		return nil, false, errors.New("docdb: short row")
	}
	f := l.fields[i]
	state := (row[i/4] >> uint(i%4*2)) & 3
	switch state {
	case 0:
		if f.Required {
			return nil, false, errors.New("docdb: missing required value")
		}
		return nil, false, nil
	case 1:
		if !f.Nullable {
			return nil, false, errors.New("docdb: invalid null")
		}
		return nil, true, nil
	case 3:
		return nil, false, errors.New("docdb: invalid field state")
	}
	slot := row[l.slots[i]:]
	var v any
	switch f.Type {
	case TypeString, TypeBytes:
		off, n := uint64(binary.LittleEndian.Uint32(slot)), uint64(binary.LittleEndian.Uint32(slot[4:]))
		if off < uint64(l.size) || off+n > uint64(len(row)) {
			return nil, false, errors.New("docdb: invalid variable offset")
		}
		b := row[off : off+n]
		if f.Type == TypeString {
			v = string(b)
		} else {
			v = append([]byte{}, b...)
		}
	case TypeBool:
		if slot[0] > 1 {
			return nil, false, errors.New("docdb: invalid bool")
		}
		v = slot[0] == 1
	case TypeFloat32:
		v = math.Float32frombits(binary.LittleEndian.Uint32(slot))
	case TypeFloat64:
		v = math.Float64frombits(binary.LittleEndian.Uint64(slot))
	case TypeInt8:
		v = int8(slot[0])
	case TypeUint8:
		v = uint8(slot[0])
	case TypeInt16:
		v = int16(binary.LittleEndian.Uint16(slot))
	case TypeUint16:
		v = binary.LittleEndian.Uint16(slot)
	case TypeInt32:
		v = int32(binary.LittleEndian.Uint32(slot))
	case TypeUint32:
		v = binary.LittleEndian.Uint32(slot)
	case TypeInt64:
		v = int64(binary.LittleEndian.Uint64(slot))
	case TypeUint64:
		v = binary.LittleEndian.Uint64(slot)
	case TypeInt:
		n := int64(binary.LittleEndian.Uint64(slot))
		if int64(int(n)) != n {
			return nil, false, errors.New("docdb: int overflow")
		}
		v = int(n)
	case TypeUint:
		n := binary.LittleEndian.Uint64(slot)
		if uint64(uint(n)) != n {
			return nil, false, errors.New("docdb: uint overflow")
		}
		v = uint(n)
	default:
		return nil, false, errors.New("docdb: invalid type")
	}
	if reflect.TypeOf(v).Kind() == reflect.Float32 || reflect.TypeOf(v).Kind() == reflect.Float64 {
		if _, ok := number(v); !ok {
			return nil, false, errors.New("docdb: non-finite row")
		}
	}
	return v, true, nil
}
func (l *layout) decode(row []byte) (Map, error) {
	d := Map{}
	for i, f := range l.fields {
		v, has, err := l.value(row, i)
		if err != nil {
			return nil, err
		}
		if has {
			d[f.Name] = v
		}
	}
	return d, nil
}
func (l *layout) validate(row []byte) error {
	if len(row) < l.size {
		return errors.New("docdb: short row")
	}
	if n := len(l.fields) % 4; n != 0 && row[l.header-1]>>uint(n*2) != 0 {
		return errors.New("docdb: invalid padding state")
	}
	end := l.size
	for i, f := range l.fields {
		_, has, err := l.value(row, i)
		if err != nil {
			return err
		}
		state := (row[i/4] >> uint(i%4*2)) & 3
		if has && state == 2 && (f.Type == TypeString || f.Type == TypeBytes) {
			slot := row[l.slots[i]:]
			off, n := uint64(binary.LittleEndian.Uint32(slot)), uint64(binary.LittleEndian.Uint32(slot[4:]))
			if off != uint64(end) {
				return errors.New("docdb: noncompact variable row")
			}
			end += int(n)
		}
	}
	if end != len(row) {
		return errors.New("docdb: trailing row bytes")
	}
	return nil
}
