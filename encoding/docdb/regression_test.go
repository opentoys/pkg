package docdb

import (
	"math"
	"math/big"
	"path/filepath"
	"reflect"
	"testing"
)

func TestUTF8MetadataValidation(t *testing.T) {
	bad := string([]byte{255})
	db := openTest(t)
	reject(t, db.Collection(bad).Create(ctx, Schema{}))
	reject(t, db.Collection("bad-field").Create(ctx, Schema{Fields: []Field{{Name: bad, Type: TypeInt}}}))
	c := createTest(t, db, Field{Name: "text", Type: TypeString})
	reject(t, c.Alter(ctx, []Field{{Name: bad, Type: TypeInt}}))
	reject(t, c.Index(ctx, Index{Field: bad, Type: IndexHashTable}))
	for _, id := range []any{bad, &bad} {
		reject(t, c.Insert(ctx, []any{Map{Id: "valid"}, Map{Id: id}}))
	}
	if len(find(t, c, nil)) != 0 {
		t.Fatal("invalid batch published data")
	}
	tx, err := db.Begin(ctx)
	must(t, err)
	reject(t, tx.Collection("items").Insert(ctx, Map{Id: bad}))
	must(t, tx.Commit())
	// Ordinary string fields remain arbitrary Go strings and are stored as bytes.
	must(t, c.Insert(ctx, Map{Id: "中文", "text": bad}))
	must(t, db.Close())
	reopened, err := Open(db.path)
	must(t, err)
	defer reopened.Close()
	rows := find(t, reopened.Collection("items"), nil)
	if len(rows) != 1 || rows[0][Id] != "中文" || rows[0]["text"] != bad {
		t.Fatal(rows)
	}
}

func TestAggregateNullSortMatchesFind(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "n", Type: TypeInt, Nullable: true})
	must(t, c.Insert(ctx, []any{Map{Id: "a", "n": 2}, Map{Id: "b", "n": nil}, Map{Id: "c", "n": 1}, Map{Id: "d"}, Map{Id: "e", "n": 1}}))
	for _, direction := range []int{1, -1} {
		sort := []SortField{{Field: "n", Direction: direction > 0}}
		want := find(t, c, Map{OpSort: []SortField{{Field: "n", Direction: direction > 0}}})
		got, err := queryForTest(c, ctx, Map{OpSort: sort})
		must(t, err)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("direction %d: got %v want %v", direction, got, want)
		}
		got, err = queryForTest(c, ctx, Map{OpSort: sort, OpLimit: 2})
		must(t, err)
		if !reflect.DeepEqual(got, want[:2]) {
			t.Fatal("wrong page", got)
		}
	}
	// Also exercise sorting after the source group optimization.
	pipeline := Map{OpGroup: []string{"n"}, OpSelect: []SelectField{{Field: "n", Op: OpMin}}, OpSort: []SortField{{Field: "n", Direction: OpAsc}}}
	groups, err := queryForTest(c, ctx, pipeline)
	must(t, err)
	if len(groups) != 3 || groups[0]["n"] != nil || groups[1]["n"] != 1 || groups[2]["n"] != 2 {
		t.Fatal(groups)
	}
}

func TestAverageAccumulatesExactly(t *testing.T) {
	cases := []struct {
		name   string
		typ    FieldType
		values []any
	}{
		{"int64", TypeInt64, []any{int64(9007199254740993), int64(9007199254740994)}},
		{"uint64", TypeUint64, []any{uint64(math.MaxUint64), uint64(math.MaxUint64 - 1)}},
		{"int overflow", TypeInt64, []any{int64(math.MaxInt64), int64(math.MaxInt64)}},
		{"signed cancellation", TypeInt64, []any{int64(math.MaxInt64), int64(math.MinInt64)}},
		{"float overflow", TypeFloat64, []any{math.MaxFloat64, math.MaxFloat64}},
		{"float cancellation", TypeFloat64, []any{float64(1 << 54), float64(1), -float64(1 << 54)}},
		{"float32", TypeFloat32, []any{float32(0.5), float32(1.5)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, err := Open(filepath.Join(t.TempDir(), "db"))
			must(t, err)
			defer db.Close()
			c := createTest(t, db, Field{Name: "n", Type: tc.typ, Nullable: true})
			docs := make([]any, 0, len(tc.values)+2)
			sum := new(big.Rat)
			for _, v := range tc.values {
				docs = append(docs, Map{"n": v})
				r, ok := number(v)
				if !ok {
					t.Fatal(v)
				}
				sum.Add(sum, r)
			}
			docs = append(docs, Map{"n": nil}, Map{})
			must(t, c.Insert(ctx, docs))
			want, _ := sum.Quo(sum, big.NewRat(int64(len(tc.values)), 1)).Float64()
			group := Map{OpSelect: []SelectField{{Field: "n", Alias: "avg", Op: OpAvg}}}
			for _, pipeline := range []Map{group, {OpSkip: 0, OpSelect: group[OpSelect]}} {
				rows, err := queryForTest(c, ctx, pipeline)
				must(t, err)
				if len(rows) != 1 || rows[0]["avg"] != want {
					t.Fatalf("got %v want %.17g", rows, want)
				}
			}
			tx, err := db.Begin(ctx)
			must(t, err)
			rows, err := queryForTest(tx.Collection("items"), ctx, group)
			must(t, err)
			must(t, tx.Rollback())
			if rows[0]["avg"] != want {
				t.Fatal(rows)
			}
		})
	}
	c := createTest(t, openTest(t), Field{Name: "n", Type: TypeInt64, Nullable: true})
	must(t, c.Insert(ctx, []any{Map{}, Map{"n": nil}}))
	rows, err := queryForTest(c, ctx, Map{OpSelect: []SelectField{{Field: "n", Alias: "avg", Op: OpAvg}}})
	must(t, err)
	if rows[0]["avg"] != nil {
		t.Fatal(rows)
	}
}
