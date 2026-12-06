package jsondb

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestIndexQueriesAndRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := openTestDB(path)
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("items")
	docs := []Map{}
	for i := 0; i < 100; i++ {
		d := Map{"_id": fmt.Sprint(i), "n": i % 11, "group": fmt.Sprint(i % 5), "flag": i%2 == 0}
		if i%7 == 0 {
			d["nullable"] = nil
		}
		docs = append(docs, d)
	}
	if err = c.Insert(ctx, docs...); err != nil {
		t.Fatal(err)
	}
	filters := []Map{{"n": 5}, {"n": Map{OpIn: []any{1, 3, 7}}}, {"n": Map{OpGte: 3, OpLt: 8}}, {"group": "2", "n": Map{OpGt: 3}}, {OpAnd: []any{Map{"n": Map{OpLt: 6}}, Map{"group": "1"}}}, {OpOr: []any{Map{"n": 2}, Map{"group": "4"}}}, {OpOr: []any{Map{"n": 2}, Map{"flag": true}}}, {"nullable": nil}, {"nullable": Map{OpEq: nil}}, {"n": "1"}, {"group": Map{OpGt: "1"}, OpSort: Map{"n": -1}, OpSkip: 3, OpLimit: 8}, {"_id": "42"}}
	expected := make([][]Map, len(filters))
	for i, f := range filters {
		expected[i], err = c.Find(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, i := range []Index{{"n", IndexHashTable}, {"n", IndexSkipTable}, {"group", IndexSkipTable}, {"group", IndexInvertedRoaring}, {"nullable", IndexInvertedRoaring}} {
		if err = c.CreateIndex(ctx, i.Field, i.Type); err != nil {
			t.Fatal(err)
		}
		if err = c.CreateIndex(ctx, i.Field, i.Type); err == nil {
			t.Fatal("duplicate index accepted")
		}
	}
	check := func() {
		t.Helper()
		for i, f := range filters {
			got, e := c.Find(ctx, f)
			if e != nil || !reflect.DeepEqual(got, expected[i]) {
				t.Fatalf("filter %v: got %v, want %v, err %v", f, got, expected[i], e)
			}
		}
	}
	check()
	if err = db.Compact(); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openTestDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c = db.Collection("items")
	check()
	indexes, err := c.Indexes(ctx)
	if err != nil || len(indexes) != 5 {
		t.Fatalf("indexes %v %v", indexes, err)
	}
	indexes[0].Field = "changed"
	indexes, _ = c.Indexes(ctx)
	if indexes[0].Field == "changed" {
		t.Fatal("index definitions exposed")
	}
	if err = c.DropIndex(ctx, "n", IndexHashTable); err != nil {
		t.Fatal(err)
	}
	if err = c.DropIndex(ctx, "n", IndexHashTable); err == nil {
		t.Fatal("missing index accepted")
	}
	check()
}

func TestIndexTransactions(t *testing.T) {
	ctx := context.Background()
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("x")
	if err = c.CreateIndex(ctx, "n", IndexHashTable); err != nil {
		t.Fatal(err)
	}
	if err = c.Insert(ctx, Map{"_id": "a", "n": 1}); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback")
	err = db.Transaction(ctx, func(tx *Tx) error {
		tc := tx.Collection("x")
		if err := tc.CreateIndex(ctx, "a", IndexHashTable); err == nil {
			t.Fatal("transaction index change accepted")
		}
		if _, err := tc.Update(ctx, Map{"n": 1}, Map{"n": 2}); err != nil {
			return err
		}
		got, err := tc.Find(ctx, Map{"n": 2})
		if err != nil || len(got) != 1 {
			t.Fatalf("transaction lookup %v %v", got, err)
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	got, err := c.Find(ctx, Map{"n": 1})
	if err != nil || len(got) != 1 {
		t.Fatalf("rollback %v %v", got, err)
	}
	if _, err = c.Update(ctx, Map{"n": 1}, Map{"n": 2}); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Delete(ctx, Map{"n": 2}); err != nil || n != 1 {
		t.Fatalf("delete %d %v", n, err)
	}
	got, err = c.Find(ctx, Map{"n": 2})
	if err != nil || len(got) != 0 {
		t.Fatalf("stale index %v %v", got, err)
	}
}

func TestBitmapAndSkipRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	a, b := newBitmap(), newBitmap()
	refA, refB := map[uint32]bool{}, map[uint32]bool{}
	for i := 0; i < 15000; i++ {
		n := uint32(rng.Intn(1 << 18))
		a.add(n)
		refA[n] = true
		n = uint32(rng.Intn(1 << 18))
		b.add(n)
		refB[n] = true
	}
	for n := uint32(0); n < 5000; n++ {
		a.add(n)
		refA[n] = true
		b.add(n)
		refB[n] = true
	}
	for _, n := range []uint32{0, 4095, 65535, ^uint32(0)} {
		a.add(n)
		a.remove(n)
		delete(refA, n)
		if a.contains(n) {
			t.Fatalf("bitmap failed to remove %d", n)
		}
	}
	union := newBitmap()
	union.union(a)
	union.union(b)
	for n := uint32(0); n < 1<<18; n++ {
		if union.contains(n) != (refA[n] || refB[n]) {
			t.Fatalf("bitmap mismatch %d", n)
		}
	}
	var list skipList[float64]
	vals := make([]float64, 1000)
	for i := range vals {
		vals[i] = float64(rng.Intn(100))
		list.insert(vals[i], uint32(i))
	}
	for bound := 0; bound < 100; bound++ {
		hits := list.lookup(OpGte, float64(bound))
		for i, v := range vals {
			if hits.contains(uint32(i)) != (v >= float64(bound)) {
				t.Fatalf("skip mismatch %d %v", bound, v)
			}
		}
	}
	for i, v := range vals {
		list.remove(v, uint32(i))
	}
	if list.head.next[0] != nil {
		t.Fatal("skip list still contains removed nodes")
	}
}

func TestGenericSkipList(t *testing.T) {
	var numbers skipList[int]
	if !numbers.insert(2, 1) || numbers.insert(2, 2) || !numbers.insert(5, 3) {
		t.Fatal("insert result")
	}
	if got := numbers.lookup(OpGte, 2); !got.contains(1) || !got.contains(2) || !got.contains(3) {
		t.Fatal("integer range lookup")
	}
	numbers.remove(2, 1)
	if got := numbers.lookup(OpEq, 2); got.contains(1) || !got.contains(2) {
		t.Fatal("remove one value")
	}
	numbers.remove(2, 2)
	if numbers.lookup(OpEq, 2).contains(2) {
		t.Fatal("remove last value")
	}
	var words skipList[string]
	words.insert("a", 1)
	words.insert("b", 2)
	if got := words.lookup(OpLt, "b"); !got.contains(1) || got.contains(2) {
		t.Fatal("string range lookup")
	}
}

func TestIndexIsolationAndFailedCommit(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openTestDB(filepath.Join(dir, "a"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := openTestDB(filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, db := range []*DB{a, b} {
		if err := db.Collection("x").Insert(ctx, Map{"_id": "a", "n": 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Collection("x").CreateIndex(ctx, "n", IndexHashTable); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*Collection{a.Collection("y"), b.Collection("x")} {
		indexes, err := c.Indexes(ctx)
		if err != nil || len(indexes) != 0 {
			t.Fatalf("index leaked %v %v", indexes, err)
		}
	}
	if err := a.file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Collection("x").Update(ctx, Map{"n": 1}, Map{"n": 2}); err == nil {
		t.Fatal("write succeeded on closed file")
	}
	got, err := a.Collection("x").Find(ctx, Map{"n": 1})
	if err != nil || len(got) != 1 {
		t.Fatalf("failed commit published data or index: %v %v", got, err)
	}
}

func TestIndexAggregateAndOperators(t *testing.T) {
	ctx := context.Background()
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("x")
	if err = c.Insert(ctx, Map{"_id": "a", "n": 1, "v": "ok"}, Map{"_id": "b", "n": 2, "v": "bad"}); err != nil {
		t.Fatal(err)
	}
	if err = c.CreateIndex(ctx, "n", IndexSkipTable); err != nil {
		t.Fatal(err)
	}
	got, err := c.Aggregate(ctx, []Map{{OpMatch: Map{"n": Map{OpGte: 2}}}})
	if err != nil || len(got) != 1 || got[0]["_id"] != "b" {
		t.Fatalf("aggregate %v %v", got, err)
	}
	want := errors.New("custom failure")
	if err = db.RegisterOperator("$fail", func(v any, _ bool, _ any) (bool, error) {
		if v == "bad" {
			return false, want
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	_, err = c.Find(ctx, Map{"n": 1, "v": Map{"$fail": true}})
	if !errors.Is(err, want) {
		t.Fatalf("custom error: %v", err)
	}
}

func BenchmarkIndexFind(b *testing.B) {
	for _, size := range []int{1000, 10000} {
		for _, typ := range []string{"scan", IndexHashTable, IndexSkipTable, IndexInvertedRoaring} {
			for _, mod := range []int{10, 1000} {
				b.Run(fmt.Sprintf("n=%d/%s/one-in-%d", size, typ, mod), func(b *testing.B) {
					ctx := context.Background()
					db, err := openTestDB(filepath.Join(b.TempDir(), "db"))
					if err != nil {
						b.Fatal(err)
					}
					defer db.Close()
					docs := make([]Map, size)
					for i := range docs {
						docs[i] = Map{"_id": fmt.Sprint(i), "n": i % mod}
					}
					if err = db.Collection("x").Insert(ctx, docs...); err != nil {
						b.Fatal(err)
					}
					if typ != "scan" {
						if err = db.Collection("x").CreateIndex(ctx, "n", typ); err != nil {
							b.Fatal(err)
						}
					}
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if _, err := db.Collection("x").Find(ctx, Map{"n": 0}); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		}
	}
}

func BenchmarkIndexBuildAndWrite(b *testing.B) {
	for _, typ := range []string{"scan", IndexHashTable, IndexSkipTable, IndexInvertedRoaring} {
		b.Run(typ, func(b *testing.B) {
			ctx := context.Background()
			db, err := openTestDB(filepath.Join(b.TempDir(), "db"))
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			docs := make([]Map, 1000)
			for i := range docs {
				docs[i] = Map{"_id": fmt.Sprint(i), "n": i % 100}
			}
			if err = db.Collection("x").Insert(ctx, docs...); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if typ != "scan" {
					if err = db.Collection("x").CreateIndex(ctx, "n", typ); err != nil {
						b.Fatal(err)
					}
				}
				if _, err = db.Collection("x").Update(ctx, Map{"_id": "1"}, Map{"n": i % 100}); err != nil {
					b.Fatal(err)
				}
				if typ != "scan" {
					if err = db.Collection("x").DropIndex(ctx, "n", typ); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func TestIndexedCrossCollectionTransaction(t *testing.T) {
	ctx := context.Background()
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"a", "b"} {
		c := db.Collection(name)
		if err := c.CreateIndex(ctx, "value", IndexInvertedRoaring); err != nil {
			t.Fatal(err)
		}
		if err := c.Insert(ctx, Map{"_id": "old", "value": 1}); err != nil {
			t.Fatal(err)
		}
	}
	err = db.Transaction(ctx, func(tx *Tx) error {
		for _, name := range []string{"a", "b"} {
			c := tx.Collection(name)
			if _, err := c.Update(ctx, Map{"value": 1}, Map{"value": 2}); err != nil {
				return err
			}
			if err := c.Insert(ctx, Map{"_id": "new", "value": 2}); err != nil {
				return err
			}
			got, err := c.Find(ctx, Map{"value": 2})
			if err != nil || len(got) != 2 {
				return fmt.Errorf("transaction lookup: %v %v", got, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		got, err := db.Collection(name).Find(ctx, Map{"value": 2})
		if err != nil || len(got) != 2 {
			t.Fatalf("%s: %v %v", name, got, err)
		}
	}
}

func BenchmarkIndexedWrite(b *testing.B) {
	for _, typ := range []string{"scan", IndexHashTable, IndexSkipTable, IndexInvertedRoaring} {
		b.Run(typ, func(b *testing.B) {
			ctx := context.Background()
			db, err := openTestDB(filepath.Join(b.TempDir(), "db"))
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			docs := make([]Map, 1000)
			for i := range docs {
				docs[i] = Map{"_id": fmt.Sprint(i), "n": i % 100}
			}
			c := db.Collection("x")
			if err = c.Insert(ctx, docs...); err != nil {
				b.Fatal(err)
			}
			if typ != "scan" {
				if err = c.CreateIndex(ctx, "n", typ); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err = c.Update(ctx, Map{"_id": "1"}, Map{"n": i % 100}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkIndexBuild(b *testing.B) {
	for _, size := range []int{1000, 10000} {
		for _, typ := range []string{IndexHashTable, IndexSkipTable, IndexInvertedRoaring} {
			b.Run(fmt.Sprintf("n=%d/%s", size, typ), func(b *testing.B) {
				docs := map[string]Map{}
				for i := 0; i < size; i++ {
					id := fmt.Sprint(i)
					docs[id] = Map{"_id": id, "n": float64(i % 100)}
				}
				s := state{"x": docs}
				db := &DB{memCodec: JSONMemCodec{}}
				stored, err := db.encodeState(s)
				if err != nil {
					b.Fatal(err)
				}
				defs := map[string][]Index{"x": {{Field: "n", Type: typ}}}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := db.buildByteIndexes(stored, defs); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func TestRandomIndexedQueriesMatchScan(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	values := []any{nil, true, false, float64(0), float64(1), float64(2), "0", "1", []any{1}, Map{"x": 1}}
	docs := map[string]Map{}
	for i := 0; i < 300; i++ {
		id := fmt.Sprint(i)
		d := Map{"_id": id}
		if rng.Intn(5) != 0 {
			d["a"] = values[rng.Intn(len(values))]
		}
		if rng.Intn(5) != 0 {
			d["b"] = values[rng.Intn(len(values))]
		}
		docs[id] = d
	}
	s := state{"x": docs}
	defs := map[string][]Index{"x": {{"a", IndexHashTable}, {"a", IndexSkipTable}, {"b", IndexInvertedRoaring}, {"b", IndexSkipTable}}}
	db := &DB{memCodec: JSONMemCodec{}}
	stored, err := db.encodeState(s)
	if err != nil {
		t.Fatal(err)
	}
	indexes, err := db.buildByteIndexes(stored, defs)
	if err != nil {
		t.Fatal(err)
	}
	ops := []string{OpEq, OpIn, OpGt, OpGte, OpLt, OpLte}
	for i := 0; i < 500; i++ {
		field := "a"
		if rng.Intn(2) == 0 {
			field = "b"
		}
		op := ops[rng.Intn(len(ops))]
		value := values[rng.Intn(len(values))]
		if op == OpIn {
			value = []any{value, values[rng.Intn(len(values))]}
		}
		q := Map{field: Map{op: value}}
		want, err := referenceQuery(s, "x", q, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := db.filteredBytes(stored, "x", q, findOptions{}, nil, indexes["x"])
		if err != nil || !reflect.DeepEqual(want, got) {
			t.Fatalf("query %v: got %v want %v err %v", q, got, want, err)
		}
	}
}

func TestDefaultIDSkipIndex(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := openTestDB(path)
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("items")
	if err = c.Insert(ctx, Map{"_id": "a"}, Map{"_id": "b"}, Map{"_id": "c"}); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		idx := db.indexData["items"]
		if idx == nil || len(idx.fields["_id"]) == 0 || idx.fields["_id"][0].text == nil {
			t.Fatal("missing default _id skip list")
		}
		for _, tc := range []struct {
			filter Map
			want   []string
		}{{Map{"_id": "b"}, []string{"b"}}, {Map{"_id": Map{OpIn: []any{"a", "c"}}}, []string{"a", "c"}}, {Map{"_id": Map{OpGte: "b"}}, []string{"b", "c"}}} {
			got, err := c.Find(ctx, tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, d := range got {
				ids = append(ids, d["_id"].(string))
			}
			if !reflect.DeepEqual(ids, tc.want) {
				t.Fatalf("%v: %v", tc.filter, ids)
			}
		}
	}
	check()
	err = db.Transaction(ctx, func(tx *Tx) error {
		tc := tx.Collection("items")
		if err := tc.Insert(ctx, Map{"_id": "d"}); err != nil {
			return err
		}
		got, err := tc.Find(ctx, Map{"_id": Map{OpGt: "c"}})
		if err != nil || len(got) != 1 || got[0]["_id"] != "d" {
			return fmt.Errorf("transaction: %v %v", got, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Delete(ctx, Map{"_id": "d"}); err != nil {
		t.Fatal(err)
	}
	check()
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openTestDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c = db.Collection("items")
	check()
}

func TestUniqueIndex(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := openTestDB(path)
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("x")
	if err = c.Insert(ctx, Map{"_id": "a", "key": "same"}, Map{"_id": "b", "key": "same"}); err != nil {
		t.Fatal(err)
	}
	if err = c.CreateIndex(ctx, "key", IndexUnique); err == nil {
		t.Fatal("created index with duplicates")
	}
	indexes, err := c.Indexes(ctx)
	if err != nil || len(indexes) != 0 {
		t.Fatalf("failed index published: %v %v", indexes, err)
	}
	if _, err = c.Update(ctx, Map{"_id": "b"}, Map{"key": "other"}); err != nil {
		t.Fatal(err)
	}
	if err = c.CreateIndex(ctx, "key", IndexUnique); err != nil {
		t.Fatal(err)
	}
	if err = c.Insert(ctx, Map{"_id": "c", "key": "same"}, Map{"_id": "d", "key": "new"}); err == nil {
		t.Fatal("duplicate batch accepted")
	}
	got, err := c.Find(ctx, Map{"_id": "d"})
	if err != nil || len(got) != 0 {
		t.Fatalf("batch partly published: %v %v", got, err)
	}
	if _, err = c.Update(ctx, Map{"_id": "b"}, Map{"key": "same"}); err == nil {
		t.Fatal("duplicate update accepted")
	}
	if err = c.Insert(ctx, Map{"_id": "missing1"}, Map{"_id": "missing2"}, Map{"_id": "null", "key": nil}, Map{"_id": "object", "key": Map{"x": 1}}, Map{"_id": "bool", "key": true}); err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{nil, Map{"x": 1}, true} {
		if err = c.Insert(ctx, Map{"_id": "duplicate", "key": v}); err == nil {
			t.Fatalf("duplicate accepted: %v", v)
		}
	}
	err = db.Transaction(ctx, func(tx *Tx) error {
		tc := tx.Collection("x")
		if _, err := tc.Update(ctx, Map{"_id": "b"}, Map{"key": "same"}); err != nil {
			return err
		}
		if _, err := tc.Update(ctx, Map{"_id": "a"}, Map{"key": "other"}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("valid final transaction rejected: %v", err)
	}
	err = db.Transaction(ctx, func(tx *Tx) error {
		_, err := tx.Collection("x").Update(ctx, Map{"_id": "a"}, Map{"key": "same"})
		return err
	})
	if err == nil {
		t.Fatal("duplicate transaction committed")
	}
	got, err = c.Find(ctx, Map{"key": "other"})
	if err != nil || len(got) != 1 || got[0]["_id"] != "a" {
		t.Fatalf("failed transaction changed data: %v %v", got, err)
	}
	if err = db.Compact(); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openTestDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c = db.Collection("x")
	if err = c.Insert(ctx, Map{"_id": "duplicate", "key": "same"}); err == nil {
		t.Fatal("reopened index lost uniqueness")
	}
	if err = c.DropIndex(ctx, "key", IndexUnique); err != nil {
		t.Fatal(err)
	}
	if err = c.Insert(ctx, Map{"_id": "duplicate", "key": "same"}); err != nil {
		t.Fatal(err)
	}
}

func TestUniqueIndexNumericEquality(t *testing.T) {
	ctx := context.Background()
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("x")
	if err := c.CreateIndex(ctx, "v", IndexUnique); err != nil {
		t.Fatal(err)
	}
	if err := c.Insert(ctx, Map{"_id": "a", "v": Map{"n": math.Copysign(0, -1)}}, Map{"_id": "b", "v": 2}, Map{"_id": "c", "v": 3}); err != nil {
		t.Fatal(err)
	}
	if err := c.Insert(ctx, Map{"_id": "d", "v": Map{"n": 0}}); err == nil {
		t.Fatal("signed zero bypassed uniqueness")
	}
	got, err := c.Find(ctx, Map{"v": Map{OpGte: 2}})
	if err != nil || len(got) != 2 {
		t.Fatalf("unique index range: %v %v", got, err)
	}
}

func TestIndexCommitCanceledBeforeWrite(t *testing.T) {
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = db.commitIndexes(ctx, map[string][]Index{"c": {{Field: "v", Type: IndexUnique}}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context canceled", err)
	}
	if len(db.indexDefs) != 0 || db.total != 0 || db.failed {
		t.Fatal("canceled commit changed database")
	}
}

func (b *bitmap) contains(n uint32) bool {
	c := b.chunks[uint16(n>>16)]
	if c == nil {
		return false
	}
	lo := uint16(n)
	if c.words != nil {
		return c.words[lo>>6]&(uint64(1)<<(lo&63)) != 0
	}
	p := sort.Search(len(c.array), func(i int) bool { return c.array[i] >= lo })
	return p < len(c.array) && c.array[p] == lo
}
