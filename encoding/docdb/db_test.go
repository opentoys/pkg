package docdb

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

var ctx = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func reject(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error")
	}
}
func openTest(t *testing.T, opts ...Option) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "data"), opts...)
	must(t, err)
	t.Cleanup(func() { must(t, db.Close()) })
	return db
}
func createTest(t *testing.T, db *DB, fields ...Field) *Collection {
	t.Helper()
	c := db.Collection("items")
	must(t, c.Create(ctx, Schema{Fields: fields}))
	return c
}
func find(t *testing.T, c *Collection, q Map) []Map {
	t.Helper()
	var rows []Map
	must(t, c.Filter(q).Find(ctx, &rows))
	if rows == nil {
		t.Fatal("nil result")
	}
	return rows
}
func queryForTest(c *Collection, ctx context.Context, filter Map) ([]Map, error) {
	var rows []Map
	err := c.Filter(filter).Find(ctx, &rows)
	return rows, err
}

func TestExplicitCollection(t *testing.T) {
	db := openTest(t)
	c := db.Collection("items")
	reject(t, c.Insert(ctx, Map{}))
	var out []Map
	reject(t, c.Filter(nil).Find(ctx, &out))
	_, err := c.Update(ctx, nil, Map{"x": 1})
	reject(t, err)
	_, err = c.Delete(ctx, nil)
	reject(t, err)
	_, err = queryForTest(c, ctx, nil)
	reject(t, err)
	must(t, c.Create(ctx, Schema{}))
	reject(t, c.Create(ctx, Schema{}))
	must(t, c.Insert(ctx, Map{}))
	if len(find(t, c, nil)) != 1 {
		t.Fatal("auto ID")
	}
	for _, s := range []Schema{{Fields: []Field{{Name: "x", Type: TypeInt}, {Name: "x", Type: TypeInt}}}, {Fields: []Field{{Op: Mod, Name: "x", Type: TypeInt}}}, {Fields: []Field{{Name: "x", Type: "bad"}}}, {Fields: []Field{{Name: Id, Type: TypeInt}}}, {Fields: []Field{{Name: Id, Type: TypeString, Required: true, Nullable: true}}}} {
		reject(t, db.Collection("bad").Create(ctx, s))
	}
	reject(t, db.Collection("").Create(ctx, Schema{}))
	//lint:ignore SA1012 Exercise the public nil-context rejection.
	reject(t, c.Insert(nil, Map{}))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	reject(t, c.Insert(cancelled, Map{}))
}
func TestTypedRows(t *testing.T) {
	db := openTest(t)
	values := []struct {
		typ   FieldType
		value any
	}{
		{TypeInt, int(math.MinInt)}, {TypeInt8, int8(math.MinInt8)}, {TypeInt16, int16(math.MinInt16)}, {TypeInt32, int32(math.MinInt32)}, {TypeInt64, int64(math.MinInt64)},
		{TypeUint, uint(math.MaxUint)}, {TypeUint8, uint8(math.MaxUint8)}, {TypeUint16, uint16(math.MaxUint16)}, {TypeUint32, uint32(math.MaxUint32)}, {TypeUint64, uint64(math.MaxUint64)},
		{TypeFloat32, float32(1.25)}, {TypeFloat64, 1.25}, {TypeString, "你好\x00"}, {TypeBytes, []byte{0, 255}}, {TypeBool, true},
	}
	fields := make([]Field, len(values))
	d := Map{Id: "a"}
	for i, v := range values {
		name := fmt.Sprint("f", i)
		fields[i] = Field{Name: name, Type: v.typ}
		d[name] = v.value
	}
	c := createTest(t, db, fields...)
	must(t, c.Insert(ctx, d))
	got := find(t, c, nil)[0]
	if !reflect.DeepEqual(d, got) {
		t.Fatalf("got %#v want %#v", got, d)
	}
	for _, value := range []any{int64(math.MaxInt64), uint64(math.MaxUint64), int64(1<<53 + 1)} {
		f := TypeInt64
		if _, ok := value.(uint64); ok {
			f = TypeUint64
		}
		col := db.Collection(fmt.Sprintf("exact%T%v", value, value))
		must(t, col.Create(ctx, Schema{Fields: []Field{{Name: "n", Type: f}}}))
		must(t, col.Insert(ctx, Map{"n": value}))
		if len(find(t, col, Map{"n": value})) != 1 {
			t.Fatal("precision lost")
		}
	}
	must(t, db.Compact())
	must(t, db.Close())
	db2, err := Open(db.path)
	must(t, err)
	defer db2.Close()
	if !reflect.DeepEqual(find(t, db2.Collection("items"), nil)[0], d) {
		t.Fatal("reopen types")
	}
}
func TestConversionAndOverflow(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "i", Type: TypeInt8}, Field{Name: "u", Type: TypeUint64}, Field{Name: "f", Type: TypeFloat32})
	must(t, c.Insert(ctx, Map{Id: "a", "i": 127.0, "u": uint64(math.MaxUint64), "f": 1.5}))
	for _, d := range []Map{{"i": 128}, {"i": 1.1}, {"u": -1}, {"u": float64(math.MaxUint64)}, {"f": 0.1}, {"f": math.NaN()}, {"f": math.Inf(1)}, {"i": "1"}, {"i": uintptr(1)}, {"x": 1}, {"i": []int{1}}} {
		reject(t, c.Insert(ctx, d))
	}
	_, err := c.Update(ctx, nil, Map{"i": Map{OpInc: 1}})
	reject(t, err)
	_, err = c.Update(ctx, nil, Map{"u": Map{OpInc: 1}})
	reject(t, err)
	_, err = c.Update(ctx, nil, Map{"u": Map{OpDcr: uint64(math.MaxUint64)}})
	must(t, err)
	_, err = c.Update(ctx, nil, Map{"u": Map{OpDcr: 1}})
	reject(t, err)
	if got := find(t, c, nil)[0]; got["i"] != int8(127) || got["u"] != uint64(0) {
		t.Fatal(got)
	}
	l, _ := newLayout([]Field{{Name: "f", Type: TypeFloat64}})
	_, err = l.encode(Map{"f": int64(1<<53 + 1)})
	reject(t, err)
	for _, pair := range [][2]any{{uint64(math.MaxUint64), int64(math.MaxInt64)}, {int64(1<<53 + 1), float64(1 << 53)}, {uint64(0), int64(-1)}} {
		n, ok := compare(pair[0], pair[1])
		if !ok || n <= 0 {
			t.Fatal(pair)
		}
	}
}
func TestNullMissingAndVariableRows(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "b", Type: TypeBytes, Nullable: true}, Field{Name: "s", Type: TypeString, Nullable: true}, Field{Name: "n", Type: TypeInt, Required: true, Nullable: true})
	must(t, c.Insert(ctx, []any{Map{Id: "missing", "n": nil}, Map{Id: "null", "b": []byte(nil), "s": nil, "n": nil}, Map{Id: "empty", "b": []byte{}, "s": "", "n": 0}}))
	rows := find(t, c, Map{OpSort: []SortField{{Field: Id, Direction: OpAsc}}})
	if _, ok := rows[1]["b"]; ok {
		t.Fatal("missing became present")
	}
	if rows[2]["b"] != nil {
		t.Fatal("null bytes")
	}
	if !reflect.DeepEqual(rows[0]["b"], []byte{}) {
		t.Fatal("empty bytes")
	}
	reject(t, c.Insert(ctx, Map{}))
	for _, text := range []string{"longer value here", "x", "", string(make([]byte, 1000))} {
		_, err := c.Update(ctx, Map{Id: "empty"}, Map{"s": text, "b": []byte(text)})
		must(t, err)
		row := find(t, c, Map{Id: "empty"})[0]
		if row["s"] != text || string(row["b"].([]byte)) != text {
			t.Fatal(row)
		}
	}
	_, err := c.Update(ctx, Map{Id: "empty"}, Map{"n": Map{OpUnset: true}})
	reject(t, err)
}
func TestStructIO(t *testing.T) {
	type User struct {
		ID      string   `docdb:"_id"`
		Age     int16    `docdb:"age"`
		Name    *string  `docdb:"name"`
		Bytes   []byte   `docdb:"bytes"`
		Ignored chan int `docdb:"-"`
		hidden  int
	}
	c := createTest(t, openTest(t), Field{Name: "age", Type: TypeInt16}, Field{Name: "name", Type: TypeString, Nullable: true}, Field{Name: "bytes", Type: TypeBytes, Nullable: true})
	name := "Ada"
	u := User{ID: "a", Age: 18, Name: &name, Bytes: []byte{1, 2}, hidden: 7}
	must(t, c.Insert(ctx, []any{u, &User{ID: "b"}, Map{Id: "c", "age": 20}}))
	u.Bytes[0] = 9
	name = "Changed"
	var users []*User
	must(t, c.Filter(Map{OpSort: []SortField{{Field: Id, Direction: OpAsc}}}).Find(ctx, &users))
	if users[0].hidden != 0 || *users[0].Name != "Ada" || users[0].Bytes[0] != 1 || users[1].Name != nil {
		t.Fatal(users)
	}
	users[0].Bytes[0] = 8
	rows := find(t, c, Map{Id: "a"})
	rows[0]["bytes"].([]byte)[0] = 7
	if find(t, c, Map{Id: "a"})[0]["bytes"].([]byte)[0] != 1 {
		t.Fatal("storage leaked")
	}
	type Partial struct {
		Age *int16 `docdb:"age"`
	}
	var partial []Partial
	must(t, c.Filter(Map{Id: "a", OpSelect: []SelectField{{Field: "age"}}}).Find(ctx, &partial))
	if *partial[0].Age != 18 {
		t.Fatal(partial)
	}
	must(t, c.Filter(Map{Id: "a", OpSelect: []SelectField{{Field: "name"}}}).Find(ctx, &partial))
	if partial[0].Age != nil {
		t.Fatal(partial)
	}
	for _, input := range []any{nil, (*User)(nil), []User{u}, struct {
		Age int `docdb:"age,omitempty"`
	}{}, struct {
		A int `docdb:"age"`
		B int `docdb:"age"`
	}{}, struct{ Unknown int }{}, struct{ User }{}} {
		reject(t, c.Insert(ctx, input))
	}
	for _, dest := range []any{nil, users, (*[]User)(nil), &User{}, new([]int), new([]struct{ Unknown int })} {
		reject(t, c.Filter(nil).Find(ctx, dest))
	}
	type Small struct {
		Age int8 `docdb:"age"`
	}
	var small = []Small{{Age: 9}}
	_, err := c.Update(ctx, Map{Id: "c"}, Map{"age": 200})
	must(t, err)
	reject(t, c.Filter(nil).Find(ctx, &small))
	if !reflect.DeepEqual(small, []Small{{9}}) {
		t.Fatal("destination changed")
	}
	var none []User
	must(t, c.Filter(Map{Id: "absent"}).Find(ctx, &none))
	if none == nil || len(none) != 0 {
		t.Fatal("empty result")
	}
}
func TestQueryAndOperators(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "age", Type: TypeInt64}, Field{Name: "name", Type: TypeString}, Field{Name: "bytes", Type: TypeBytes})
	must(t, c.Insert(ctx, []any{Map{Id: "a", "age": int64(1 << 53), "name": "Ada", "bytes": []byte{1}}, Map{Id: "b", "age": int64(1<<53 + 1), "name": "Bob"}, Map{Id: "c"}}))
	cases := []struct {
		q Map
		n int
	}{{Map{"age": Map{OpGt: int64(1 << 53)}}, 1}, {Map{"age": Map{OpEq: int64(1<<53 + 1)}}, 1}, {Map{"age": Map{OpNe: int64(1 << 53)}}, 2}, {Map{"age": Map{OpExists: false}}, 1}, {Map{"age": Map{OpIn: []int64{1<<53 + 1}}}, 1}, {Map{OpOr: []Map{{Id: "a"}, {Id: "c"}}}, 2}, {Map{OpAnd: []Map{{"age": Map{OpGte: int64(1 << 53)}}, {"name": Map{OpRegex: "^A"}}}}, 1}, {Map{"age": Map{OpNot: Map{OpGt: int64(1 << 53)}}}, 2}, {Map{OpNor: []Map{{Id: "a"}, {Id: "b"}}}, 1}, {Map{"age": Map{OpType: "int64"}}, 2}, {Map{"bytes": Map{OpType: "bytes"}}, 1}, {Map{OpSort: []SortField{{Field: "age", Direction: OpDesc}}, OpSkip: 1, OpLimit: 1}, 1}}
	for _, tc := range cases {
		if got := len(find(t, c, tc.q)); got != tc.n {
			t.Fatalf("%v got %d want %d", tc.q, got, tc.n)
		}
	}
	q := Map{"age": Map{OpGt: int64(1 << 53)}}
	query := c.Filter(q)
	q["age"].(Map)[OpGt] = int64(0)
	var out []Map
	must(t, query.Find(ctx, &out))
	if len(out) != 1 {
		t.Fatal("filter aliases caller")
	}
	for _, q := range []Map{{"age": Map{"$unknown": 1}}, {"name": Map{OpRegex: "["}}, {OpOr: []Map{}}, {OpLimit: -1}, {OpSelect: Map{"age": 1}}, {"bytes": Map{"$size": 1}}, {"bytes": Map{"$include": 1}}} {
		reject(t, c.Filter(q).Find(ctx, &out))
	}
	must(t, db.RegisterOperator("$byte", func(v any, exists bool, arg any) (bool, error) {
		if b, ok := v.([]byte); ok {
			b[0] = 9
		}
		return exists, nil
	}))
	find(t, c, Map{"bytes": Map{"$byte": true}})
	if find(t, c, Map{Id: "a"})[0]["bytes"].([]byte)[0] != 1 {
		t.Fatal("operator alias")
	}
	reject(t, db.RegisterOperator(OpEq, func(any, bool, any) (bool, error) { return true, nil }))
}
func TestSchemaAndIndexes(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "age", Type: TypeInt}, Field{Name: "name", Type: TypeString, Nullable: true})
	must(t, c.Insert(ctx, []any{Map{Id: "a", "age": 1, "name": nil}, Map{Id: "b", "age": 1}}))
	for _, fields := range [][]Field{{{Name: "required", Type: TypeBool, Required: true}}, {{Op: Mod, Name: "age", Type: TypeInt64}}, {{Op: Mod, Name: "age", Type: TypeInt}, {Op: Del, Name: "age"}}, {{Op: Del, Name: Id}}, {{Op: Mod, Name: "name", Type: TypeString, Nullable: false}}, {{Op: Mod, Name: "name", Type: TypeString, Required: true, Nullable: true}}} {
		reject(t, c.Alter(ctx, fields))
	}
	must(t, c.Alter(ctx, []Field{{Name: "extra", Type: TypeBytes}}))
	for _, row := range find(t, c, nil) {
		if _, ok := row["extra"]; ok {
			t.Fatal(row)
		}
	}
	reject(t, c.Index(ctx, Index{Field: "age", Type: IndexUnique}))
	must(t, c.Index(ctx, Index{Field: "age", Type: IndexHashTable}))
	reject(t, c.Index(ctx, Index{Field: "age", Type: IndexSkipTable}))
	reject(t, c.Index(ctx, Index{Op: Mod, Field: "age", Type: IndexUnique}))
	indexes, err := c.Indexes(ctx)
	must(t, err)
	if indexes[0].Type != IndexHashTable {
		t.Fatal(indexes)
	}
	reject(t, c.Alter(ctx, []Field{{Op: Del, Name: "age"}}))
	_, err = c.Update(ctx, Map{Id: "b"}, Map{"age": 2})
	must(t, err)
	must(t, c.Index(ctx, Index{Op: Mod, Field: "age", Type: IndexUnique}))
	reject(t, c.Insert(ctx, Map{"age": 1}))
	reject(t, c.Insert(ctx, []any{Map{"age": 3}, Map{"age": 3}}))
	if len(find(t, c, nil)) != 2 {
		t.Fatal("partial batch")
	}
	_, err = c.Update(ctx, nil, Map{"age": 4})
	reject(t, err)
	if len(find(t, c, Map{"age": 1})) != 1 {
		t.Fatal("partial update")
	}
	must(t, c.Index(ctx, Index{Op: Del, Field: "age"}))
	must(t, c.Alter(ctx, []Field{{Op: Del, Name: "age"}, {Op: Mod, Name: "extra", Type: TypeBytes, Nullable: true}}))
	reject(t, c.Index(ctx, Index{Field: Id, Type: IndexHashTable}))
	reject(t, c.Index(ctx, Index{Field: "unknown", Type: IndexHashTable}))
	// A schema replacement also invalidates target mappings populated above.
	var ages []struct {
		Age int `docdb:"age"`
	}
	reject(t, c.Filter(nil).Find(ctx, &ages))
	must(t, db.Compact())
	must(t, db.Close())
	next, err := Open(db.path)
	must(t, err)
	defer next.Close()
	if len(find(t, next.Collection("items"), nil)) != 2 {
		t.Fatal("reopen schema")
	}
}
func TestAllIndexKinds(t *testing.T) {
	for _, typ := range []string{IndexHashTable, IndexSkipTable, IndexUnique, IndexInvertedRoaring} {
		t.Run(typ, func(t *testing.T) {
			c := createTest(t, openTest(t), Field{Name: "n", Type: TypeUint64}, Field{Name: "b", Type: TypeBytes, Nullable: true})
			must(t, c.Insert(ctx, []any{Map{Id: "a", "n": uint64(math.MaxUint64), "b": []byte{}}, Map{Id: "b", "n": uint64(math.MaxUint64 - 1), "b": nil}}))
			queries := []Map{{"n": uint64(math.MaxUint64)}, {"n": Map{OpGt: uint64(math.MaxUint64 - 1)}}, {"n": Map{OpLt: uint64(math.MaxUint64)}}, {"n": Map{OpIn: []uint64{math.MaxUint64}}}, {"n": float64(math.MaxUint64)}}
			expected := make([][]Map, len(queries))
			for i, q := range queries {
				expected[i] = find(t, c, q)
			}
			must(t, c.Index(ctx, Index{Field: "n", Type: typ}))
			must(t, c.Index(ctx, Index{Field: "b", Type: typ}))
			for i, q := range queries {
				if !reflect.DeepEqual(find(t, c, q), expected[i]) {
					t.Fatal(q)
				}
			}
			if len(find(t, c, Map{"b": []byte{}})) != 1 || len(find(t, c, Map{"b": nil})) != 1 {
				t.Fatal("byte index")
			}
			_, err := c.Delete(ctx, Map{Id: "a"})
			must(t, err)
			must(t, c.Insert(ctx, Map{Id: "c", "n": uint64(math.MaxUint64)}))
			if len(find(t, c, Map{"n": uint64(math.MaxUint64)})) != 1 {
				t.Fatal("reused index ID")
			}
		})
	}
}
func TestTransactions(t *testing.T) {
	db := openTest(t)
	a := createTest(t, db, Field{Name: "n", Type: TypeInt})
	b := db.Collection("other")
	must(t, b.Create(ctx, Schema{Fields: []Field{{Name: "n", Type: TypeInt}}, Indexes: []Index{{Field: "n", Type: IndexUnique}}}))
	must(t, a.Insert(ctx, Map{Id: "a", "n": 1}))
	must(t, b.Insert(ctx, Map{Id: "b", "n": 1}))
	err := db.Transaction(ctx, func(tx *Tx) error {
		ta := tx.Collection("items")
		reject(t, ta.Alter(ctx, []Field{{Op: Del, Name: "n"}}))
		reject(t, ta.Create(ctx, Schema{}))
		reject(t, ta.Index(ctx, Index{Field: "n", Type: IndexUnique}))
		_, err := ta.Update(ctx, nil, Map{"n": 2})
		must(t, err)
		must(t, tx.Collection("other").Insert(ctx, Map{Id: "x", "n": 2}))
		if find(t, ta, nil)[0]["n"] != 2 {
			t.Fatal("transaction view")
		}
		return errors.New("rollback")
	})
	reject(t, err)
	if find(t, a, nil)[0]["n"] != 1 || len(find(t, b, nil)) != 1 {
		t.Fatal("rollback")
	}
	must(t, db.Transaction(ctx, func(tx *Tx) error {
		_, err := tx.Collection("items").Update(ctx, nil, Map{"n": 2})
		if err != nil {
			return err
		}
		return tx.Collection("other").Insert(ctx, Map{"n": 2})
	}))
	if find(t, a, nil)[0]["n"] != 2 || len(find(t, b, nil)) != 2 {
		t.Fatal("commit")
	}
	reject(t, db.Transaction(ctx, func(tx *Tx) error {
		_, err := tx.Collection("items").Delete(ctx, nil)
		must(t, err)
		return tx.Collection("other").Insert(ctx, Map{"n": 2})
	}))
	if len(find(t, a, nil)) != 1 {
		t.Fatal("failed unique commit changed data")
	}
	tx, err := db.Begin(ctx)
	must(t, err)
	tc := tx.Collection("items")
	must(t, tc.Insert(ctx, Map{Id: "temp", "n": 3}))
	must(t, tx.Rollback())
	reject(t, tc.Insert(ctx, Map{}))
	reject(t, tx.Commit())
}
func TestAggregation(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "n", Type: TypeInt64}, Field{Name: "u", Type: TypeUint64}, Field{Name: "f", Type: TypeFloat32}, Field{Name: "g", Type: TypeString})
	must(t, c.Insert(ctx, []any{Map{"n": int64(1 << 53), "u": uint64(2), "f": float32(1.5), "g": "a"}, Map{"n": int64(1), "u": uint64(3), "f": float32(2.5), "g": "a"}}))
	rows, err := queryForTest(c, ctx, Map{"g": "a", OpGroup: []string{"g"}, OpSelect: []SelectField{{Field: "n", Alias: "sum", Op: OpSum}, {Field: "u", Alias: "usum", Op: OpSum}, {Field: "f", Alias: "avg", Op: OpAvg}, {Field: "n", Alias: "min", Op: OpMin}, {Field: "f", Alias: "max", Op: OpMax}, {Field: "*", Alias: "count", Op: OpCount}}})
	must(t, err)
	got := rows[0]
	if got["sum"] != int64(1<<53+1) || got["usum"] != uint64(5) || got["avg"] != float64(2) || got["min"] != int64(1) || got["max"] != float32(2.5) || got["count"] != int64(2) {
		t.Fatal(got)
	}
	_, err = c.Update(ctx, nil, Map{"u": uint64(math.MaxUint64)})
	must(t, err)
	_, err = queryForTest(c, ctx, Map{OpSelect: []SelectField{{Field: "u", Alias: "sum", Op: OpSum}}})
	reject(t, err)
	_, err = c.Update(ctx, nil, Map{"n": int64(math.MaxInt64)})
	must(t, err)
	_, err = queryForTest(c, ctx, Map{OpSelect: []SelectField{{Field: "n", Alias: "sum", Op: OpSum}}})
	reject(t, err)
	rows, err = queryForTest(c, ctx, Map{OpSelect: []SelectField{{Field: "*", Alias: "count", Op: OpCount}}, OpSort: []SortField{{Field: "count", Direction: OpAsc}}, OpLimit: 1, OpSkip: 0})
	must(t, err)
	if rows[0]["count"] != int64(2) {
		t.Fatal(rows)
	}
}
func TestConcurrentCache(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, Map{"n": 1}))
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 30 {
				var out []struct {
					N int `docdb:"n"`
				}
				if err := c.Filter(nil).Find(ctx, &out); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	must(t, c.Alter(ctx, []Field{{Name: "added", Type: TypeBool}}))
	var out []struct {
		N     int  `docdb:"n"`
		Added bool `docdb:"added"`
	}
	must(t, c.Filter(nil).Find(ctx, &out))
}
func TestClosed(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db)
	must(t, db.Close())
	reject(t, c.Insert(ctx, Map{}))
	var rows []Map
	reject(t, c.Filter(nil).Find(ctx, &rows))
	_, err := db.Begin(ctx)
	reject(t, err)
	reject(t, db.Compact())
}

func TestSchemaOrderingAndAtomicBatch(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "a", Type: TypeInt}, Field{Name: "b", Type: TypeString, Nullable: true})
	must(t, c.Insert(ctx, Map{Id: "x", "a": 1, "b": nil}))
	reject(t, c.Alter(ctx, []Field{{Name: "added", Type: TypeBool}, {Op: Mod, Name: "b", Type: TypeString}}))
	if db.data[c.name].layout.positions["added"] != 0 {
		t.Fatal("partial schema change")
	}
	must(t, c.Alter(ctx, []Field{{Op: Mod, Name: "a", Type: TypeInt, Required: true}, {Name: "z", Type: TypeBool}, {Op: Del, Name: "b"}}))
	fields := fieldsOf(db.data[c.name].definition)
	if fields[0].Name != Id || fields[1].Name != "a" || fields[2].Name != "z" {
		t.Fatal(fields)
	}
	reject(t, c.Insert(ctx, Map{}))
	if row := find(t, c, nil)[0]; row["a"] != 1 || len(row) != 2 {
		t.Fatal(row)
	}
	empty := db.Collection("empty")
	must(t, empty.Create(ctx, Schema{Fields: []Field{{Name: "a", Type: TypeInt}}}))
	must(t, empty.Alter(ctx, []Field{{Op: Mod, Name: "a", Type: TypeString, Required: true}}))
	must(t, empty.Insert(ctx, Map{"a": "typed"}))
}
func TestTransactionBatchIsolationAndUniqueSwap(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	must(t, c.Index(ctx, Index{Field: "n", Type: IndexUnique}))
	must(t, c.Insert(ctx, []any{Map{Id: "a", "n": 1}, Map{Id: "b", "n": 2}}))
	must(t, db.Transaction(ctx, func(tx *Tx) error {
		tc := tx.Collection("items")
		reject(t, tc.Insert(ctx, []any{Map{Id: "new", "n": 3}, Map{Id: "bad", "unknown": true}}))
		if len(find(t, tc, nil)) != 2 {
			t.Fatal("failed insert staged first document")
		}
		_, err := tc.Update(ctx, Map{Id: "a"}, Map{"n": 2})
		must(t, err)
		_, err = tc.Update(ctx, Map{Id: "b"}, Map{"n": 1})
		must(t, err)
		stats, err := queryForTest(tc, ctx, Map{OpSelect: []SelectField{{Field: "n", Alias: "sum", Op: OpSum}}})
		must(t, err)
		if stats[0]["sum"] != int64(3) {
			t.Fatal(stats)
		}
		return nil
	}))
	if find(t, c, Map{Id: "a"})[0]["n"] != 2 {
		t.Fatal("unique swap failed")
	}
}
func TestQueryCycleAndDeferredErrors(t *testing.T) {
	c := createTest(t, openTest(t))
	cycle := Map{}
	cycle["cycle"] = cycle
	q := c.Filter(cycle)
	var rows []Map
	reject(t, q.Find(ctx, &rows))
	q = c.Filter(Map{Id: math.NaN()})
	reject(t, q.Find(ctx, &rows))
}
func TestPointerInput(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "n", Type: TypeInt, Nullable: true})
	n := 5
	must(t, c.Insert(ctx, []any{Map{Id: "a", "n": &n}, Map{Id: "b", "n": (*int)(nil)}}))
	n = 9
	if find(t, c, Map{Id: "a"})[0]["n"] != 5 || find(t, c, Map{Id: "b"})[0]["n"] != nil {
		t.Fatal("pointer input")
	}
	reject(t, c.Insert(ctx, Map{"n": (*struct{})(nil)}))
}
func TestProjectionModes(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "a", Type: TypeInt}, Field{Name: "b", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "x", "a": 1, "b": 2}))
	got := find(t, c, Map{OpSelect: []SelectField{{Field: "a"}}})
	if !reflect.DeepEqual(got, []Map{{"a": 1}}) {
		t.Fatal(got)
	}
	var invalid []Map
	reject(t, c.Filter(Map{OpSelect: Map{Id: false, "a": false}}).Find(ctx, &invalid))
}
func TestManagedTransactionLifecycle(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db)
	must(t, db.Transaction(ctx, func(tx *Tx) error {
		reject(t, tx.Commit())
		reject(t, tx.Rollback())
		return tx.Collection("items").Insert(ctx, Map{})
	}))
	if len(find(t, c, nil)) != 1 {
		t.Fatal("managed lifecycle")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("missing panic")
			}
		}()
		_ = db.Transaction(ctx, func(tx *Tx) error { must(t, tx.Collection("items").Insert(ctx, Map{})); panic("rollback") })
	}()
	if len(find(t, c, nil)) != 1 {
		t.Fatal("panic committed data")
	}
	must(t, c.Insert(ctx, Map{}))
}

func TestRandomIndexEquivalence(t *testing.T) {
	for _, typ := range []FieldType{TypeInt64, TypeUint64, TypeFloat32, TypeFloat64, TypeString, TypeBytes, TypeBool} {
		t.Run(string(typ), func(t *testing.T) {
			db := openTest(t)
			c := createTest(t, db, Field{Name: "v", Type: typ, Nullable: true})
			values := []any{nil}
			for i := -8; i <= 8; i++ {
				var v any
				switch typ {
				case TypeInt64:
					v = int64(i)
				case TypeUint64:
					v = uint64(i + 8)
				case TypeFloat32:
					v = float32(i) / 2
				case TypeFloat64:
					v = float64(i) / 2
				case TypeString:
					v = fmt.Sprint(i)
				case TypeBytes:
					v = []byte(fmt.Sprint(i))
				case TypeBool:
					v = i%2 == 0
				}
				values = append(values, v)
			}
			docs := []any{Map{Id: "missing"}}
			for i, v := range values {
				docs = append(docs, Map{Id: fmt.Sprint(i), "v": v})
			}
			must(t, c.Insert(ctx, docs))
			queries := []Map{}
			for _, v := range values {
				for _, op := range []string{OpEq, OpNe, OpGt, OpGte, OpLt, OpLte} {
					queries = append(queries, Map{"v": Map{op: v}})
				}
			}
			expected := make([][]Map, len(queries))
			for i, q := range queries {
				expected[i] = find(t, c, q)
			}
			for _, kind := range []string{IndexHashTable, IndexSkipTable, IndexInvertedRoaring} {
				must(t, c.Index(ctx, Index{Field: "v", Type: kind}))
				for i, q := range queries {
					if got := find(t, c, q); !reflect.DeepEqual(got, expected[i]) {
						t.Fatalf("index %s query %v differs", kind, q)
					}
				}
				must(t, c.Index(ctx, Index{Op: Del, Field: "v"}))
			}
		})
	}
}
func TestEmptyUpdateValidation(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "required", Type: TypeInt, Required: true}, Field{Name: "s", Type: TypeString})
	for _, u := range []Map{{"required": nil}, {"required": Map{OpUnset: true}}, {"required": Map{OpSet: "bad"}}, {"s": Map{OpInc: 1}}} {
		_, err := c.Update(ctx, nil, u)
		reject(t, err)
	}
}
func TestOperatorErrorDespiteEarlierNonmatch(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, Map{"n": 1}))
	must(t, db.RegisterOperator("$fail", func(any, bool, any) (bool, error) { return false, errors.New("operator failed") }))
	var out []Map
	reject(t, c.Filter(Map{"n": 2, "missing": Map{"$fail": true}}).Find(ctx, &out))
}

func TestTypeFiltersUseStoredTypes(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "n", Type: TypeInt64, Nullable: true}, Field{Name: "s", Type: TypeString}, Field{Name: "b", Type: TypeBool})
	must(t, c.Insert(ctx, []any{Map{Id: "value", "n": 1, "s": "text", "b": true}, Map{Id: "null", "n": nil}, Map{Id: "missing"}}))
	for _, tc := range []struct {
		field, typ string
		count      int
	}{{"n", "int64", 1}, {"n", "int", 0}, {"n", "float64", 0}, {"n", "null", 1}, {"s", "string", 1}, {"b", "bool", 1}} {
		if got := len(find(t, c, Map{tc.field: Map{OpType: tc.typ}})); got != tc.count {
			t.Fatalf("%s %s: got %d want %d", tc.field, tc.typ, got, tc.count)
		}
	}
	for _, typ := range []string{"number", "double", "boolean"} {
		var out []Map
		reject(t, c.Filter(Map{"n": Map{OpType: typ}}).Find(ctx, &out))
	}
}
