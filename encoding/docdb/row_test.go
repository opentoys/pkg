package docdb

import (
	"encoding/binary"
	"math"
	"reflect"
	"testing"
)

func TestRowMalformed(t *testing.T) {
	l, err := newLayout([]Field{{Name: "s", Type: TypeString}, {Name: "b", Type: TypeBytes}, {Name: "n", Type: TypeFloat64}, {Name: "yes", Type: TypeBool}})
	must(t, err)
	row, err := l.encode(Map{"s": "abc", "b": []byte{}, "n": 1.5, "yes": true})
	must(t, err)
	must(t, l.validate(row))
	for n := 0; n < len(row); n++ {
		reject(t, l.validate(row[:n]))
	}
	edits := []func([]byte){func(b []byte) { b[0] |= 3 }, func(b []byte) { binary.LittleEndian.PutUint32(b[l.slots[0]:], math.MaxUint32) }, func(b []byte) { binary.LittleEndian.PutUint32(b[l.slots[0]+4:], math.MaxUint32) }, func(b []byte) { binary.LittleEndian.PutUint32(b[l.slots[1]:], uint32(l.size)) }, func(b []byte) { binary.LittleEndian.PutUint64(b[l.slots[2]:], math.Float64bits(math.NaN())) }, func(b []byte) { b[l.slots[3]] = 2 }}
	for i, edit := range edits {
		b := append([]byte{}, row...)
		edit(b)
		if err := l.validate(b); err == nil {
			t.Fatalf("mutation %d accepted", i)
		}
	}
	reject(t, l.validate(append(row, 0)))
	required, _ := newLayout([]Field{{Name: "n", Type: TypeInt, Required: true}})
	reject(t, required.validate(make([]byte, required.size)))
	l2, _ := newLayout([]Field{{Name: "n", Type: TypeInt}})
	b := make([]byte, l2.size)
	b[0] = 0x80
	reject(t, l2.validate(b))
	b[0] = 1
	reject(t, l2.validate(b))
}
func TestNumericBoundaries(t *testing.T) {
	cases := []struct {
		typ    FieldType
		lo, hi any
		bad    []any
	}{
		{TypeInt8, int8(math.MinInt8), int8(math.MaxInt8), []any{-129, 128}},
		{TypeInt16, int16(math.MinInt16), int16(math.MaxInt16), []any{-32769, 32768}},
		{TypeInt32, int32(math.MinInt32), int32(math.MaxInt32), []any{int64(math.MinInt32) - 1, int64(math.MaxInt32) + 1}},
		{TypeInt64, int64(math.MinInt64), int64(math.MaxInt64), []any{uint64(math.MaxInt64) + 1}},
		{TypeUint8, uint8(0), uint8(math.MaxUint8), []any{-1, 256}},
		{TypeUint16, uint16(0), uint16(math.MaxUint16), []any{-1, 65536}},
		{TypeUint32, uint32(0), uint32(math.MaxUint32), []any{-1, uint64(math.MaxUint32) + 1}},
		{TypeUint64, uint64(0), uint64(math.MaxUint64), []any{-1, float64(math.MaxUint64)}},
		{TypeFloat32, -float32(math.MaxFloat32), float32(math.MaxFloat32), []any{math.MaxFloat64, 0.1, math.Inf(-1)}},
		{TypeFloat64, -math.MaxFloat64, math.MaxFloat64, []any{math.NaN(), math.Inf(1), uint64(math.MaxUint64)}},
	}
	for _, tc := range cases {
		t.Run(string(tc.typ), func(t *testing.T) {
			l, err := newLayout([]Field{{Name: "n", Type: tc.typ}})
			must(t, err)
			for _, v := range []any{tc.lo, tc.hi} {
				row, err := l.encode(Map{"n": v})
				must(t, err)
				must(t, l.validate(row))
				d, err := l.decode(row)
				must(t, err)
				if !reflect.DeepEqual(d["n"], v) {
					t.Fatalf("%T %v -> %T %v", v, v, d["n"], d["n"])
				}
			}
			for _, v := range tc.bad {
				_, err := l.encode(Map{"n": v})
				reject(t, err)
			}
		})
	}
}
func FuzzRowValidation(f *testing.F) {
	l, _ := newLayout([]Field{{Name: "s", Type: TypeString, Nullable: true}, {Name: "b", Type: TypeBytes, Nullable: true}, {Name: "n", Type: TypeUint64}, {Name: "f", Type: TypeFloat32}, {Name: "ok", Type: TypeBool}})
	seed, _ := l.encode(Map{"s": "seed", "b": []byte{0, 1}, "n": uint64(math.MaxUint64), "f": float32(1.5), "ok": true})
	f.Add(seed)
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		if err := l.validate(b); err == nil {
			d, err := l.decode(b)
			must(t, err)
			encoded, err := l.encode(d)
			must(t, err)
			must(t, l.validate(encoded))
		}
	})
}

func TestFixedUpdateCopiesAndClearsSlot(t *testing.T) {
	l, _ := newLayout([]Field{{Name: "n", Type: TypeInt64, Nullable: true}, {Name: "s", Type: TypeString}})
	row, err := l.encode(Map{"n": int64(math.MaxInt64), "s": "untouched"})
	must(t, err)
	original := append([]byte{}, row...)
	updated, err := l.update(row, Map{"n": Map{OpSet: nil}})
	must(t, err)
	if !reflect.DeepEqual(row, original) {
		t.Fatal("modified source row")
	}
	for _, b := range updated[l.slots[0]:l.slots[1]] {
		if b != 0 {
			t.Fatal("null slot retained old bytes")
		}
	}
	must(t, l.validate(updated))
	d, err := l.decode(updated)
	must(t, err)
	if d["n"] != nil || d["s"] != "untouched" {
		t.Fatal(d)
	}
}

func TestFloatingArithmeticOperands(t *testing.T) {
	_, err := numericAdd(float32(1), float64(0.1), false)
	reject(t, err)
	_, err = numericAdd(float64(1), uint64(math.MaxUint64), false)
	reject(t, err)
	value, err := numericAdd(float32(1), float32(0.5), false)
	must(t, err)
	if value != float32(1.5) {
		t.Fatal(value)
	}
	_, err = numericAdd(math.MaxFloat64, math.MaxFloat64, false)
	reject(t, err)
}
