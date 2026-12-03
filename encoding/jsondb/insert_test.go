package jsondb

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
)

func TestIncrementalInsertIndexesAndRollback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("x")
	for _, idx := range []Index{{"n", IndexHashTable}, {"n", IndexSkipTable}, {"n", IndexInvertedRoaring}, {"unique", IndexUnique}} {
		if err = c.CreateIndex(ctx, idx.Field, idx.Type); err != nil {
			t.Fatal(err)
		}
	}
	if err = c.Insert(ctx, Map{Id: "z", "n": 1, "unique": Map{"a": 1}}); err != nil {
		t.Fatal(err)
	}
	index := db.indexData["x"]
	if err = c.Insert(ctx, Map{Id: "a", "n": 2, "unique": nil}); err != nil {
		t.Fatal(err)
	}
	if db.indexData["x"] != index || !reflect.DeepEqual(index.ids, []string{"z", "a"}) {
		t.Fatal("existing index rebuilt or IDs changed")
	}
	size := db.total
	if err = c.Insert(ctx, Map{Id: "b", "unique": true}, Map{Id: "c", "unique": Map{"a": 1}}); err == nil {
		t.Fatal("accepted duplicate unique value")
	}
	if db.total != size {
		t.Fatal("failed insert wrote to log")
	}
	got, err := c.Find(ctx, Map{Id: "b"}, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("partial insert: %v %v", got, err)
	}
	got, err = c.Find(ctx, Map{"n": Map{OpGte: 1}}, nil)
	if err != nil || len(got) != 2 {
		t.Fatalf("index lookup: %v %v", got, err)
	}
	if n, err := c.Delete(ctx, Map{Id: "z"}); err != nil || n != 1 {
		t.Fatalf("delete: %d %v", n, err)
	}
	if err := c.Insert(ctx, Map{Id: "new", "n": 3, "unique": Map{"a": 1}}); err != nil {
		t.Fatal(err)
	}
	if db.indexData["x"] != index || index.numbers["new"] != 0 || len(index.ids) != 2 {
		t.Fatal("deleted ID was not reused")
	}
	got, err = c.Find(ctx, Map{"n": 1}, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("stale index after deletion: %v %v", got, err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err = db.Collection("x").Find(ctx, Map{"n": 2}, nil)
	if err != nil || len(got) != 1 || got[0][Id] != "a" {
		t.Fatalf("reopen: %v %v", got, err)
	}
}

func TestIncrementalUpdateAndDelete(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("items")
	for _, i := range []Index{{"n", IndexHashTable}, {"n", IndexSkipTable}, {"n", IndexInvertedRoaring}, {"u", IndexUnique}} {
		if err := c.CreateIndex(ctx, i.Field, i.Type); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Insert(ctx, Map{Id: "a", "n": 1, "u": "one"}, Map{Id: "b", "n": 2, "u": "two"}); err != nil {
		t.Fatal(err)
	}
	index := db.indexData["items"]
	if _, err := c.Update(ctx, Map{Id: "a"}, Map{"u": "two"}); err == nil {
		t.Fatal("duplicate unique update accepted")
	}
	if _, err := c.Update(ctx, Map{Id: "a"}, Map{"n": 3, "u": "three"}); err != nil {
		t.Fatal(err)
	}
	if db.indexData["items"] != index {
		t.Fatal("update rebuilt indexes")
	}
	got, err := c.Find(ctx, Map{"n": 1}, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("stale old value: %v %v", got, err)
	}
	got, err = c.Find(ctx, Map{"n": Map{OpGte: 3}}, nil)
	if err != nil || len(got) != 1 || got[0][Id] != "a" {
		t.Fatalf("new value: %v %v", got, err)
	}
	if n, err := c.Delete(ctx, Map{Id: "a"}); err != nil || n != 1 {
		t.Fatalf("delete: %d %v", n, err)
	}
	if db.indexData["items"] != index {
		t.Fatal("delete rebuilt indexes")
	}
	if err := c.Insert(ctx, Map{Id: "c", "n": 4, "u": "three"}); err != nil {
		t.Fatal(err)
	}
	got, err = c.Find(ctx, Map{"n": 3}, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("stale deleted value: %v %v", got, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err = db.Collection("items").Find(ctx, Map{"n": 4}, nil)
	if err != nil || len(got) != 1 || got[0][Id] != "c" {
		t.Fatalf("recovery: %v %v", got, err)
	}
}

func TestBitmapCardinality(t *testing.T) {
	b := newBitmap()
	for i := uint32(0); i < 5000; i++ {
		b.add(i)
		b.add(i)
	}
	if b.count != 5000 {
		t.Fatalf("count after insert: %d", b.count)
	}
	for i := uint32(0); i < 5000; i++ {
		b.remove(i)
		b.remove(i)
	}
	if b.count != 0 {
		t.Fatalf("count after remove: %d", b.count)
	}
}

func TestIncrementalMutationWriteFailure(t *testing.T) {
	for _, op := range []string{"update", "delete"} {
		t.Run(op, func(t *testing.T) {
			ctx := context.Background()
			db, err := Open(filepath.Join(t.TempDir(), "db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			c := db.Collection("x")
			if err = c.CreateIndex(ctx, "n", IndexUnique); err != nil {
				t.Fatal(err)
			}
			if err = c.Insert(ctx, Map{Id: "a", "n": 1}); err != nil {
				t.Fatal(err)
			}
			if err = db.file.Close(); err != nil {
				t.Fatal(err)
			}
			if op == "update" {
				_, err = c.Update(ctx, Map{Id: "a"}, Map{"n": 2})
			} else {
				_, err = c.Delete(ctx, Map{Id: "a"})
			}
			if err == nil {
				t.Fatal("write succeeded")
			}
			got, err := c.Find(ctx, Map{"n": 1}, nil)
			if err != nil || len(got) != 1 || got[0][Id] != "a" {
				t.Fatalf("failed write changed state: %v %v", got, err)
			}
		})
	}
}
