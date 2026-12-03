package jsondb

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestIncrementalTransactionCommitAndRollback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("x")
	if err = c.CreateIndex(ctx, "u", IndexUnique); err != nil {
		t.Fatal(err)
	}
	if err = c.CreateIndex(ctx, "n", IndexInvertedRoaring); err != nil {
		t.Fatal(err)
	}
	if err = c.Insert(ctx, Map{Id: "a", "u": "one", "n": 1}, Map{Id: "b", "u": "two", "n": 2}); err != nil {
		t.Fatal(err)
	}
	oldIndex := db.indexData["x"]
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tc := tx.Collection("x")
	if _, err = tc.Update(ctx, Map{Id: "a"}, Map{"u": "two", "n": 3}); err != nil {
		t.Fatal(err)
	}
	if _, err = tc.Update(ctx, Map{Id: "b"}, Map{"u": "one"}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Collection("y").Insert(ctx, Map{Id: "c", "v": true}); err != nil {
		t.Fatal(err)
	}
	got, err := tc.Find(ctx, Map{"n": 3}, nil)
	if err != nil || len(got) != 1 {
		t.Fatalf("transaction view: %v %v", got, err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if db.indexData["x"] != oldIndex {
		t.Fatal("transaction rebuilt index")
	}
	got, err = c.Find(ctx, Map{"u": "two"}, nil)
	if err != nil || len(got) != 1 || got[0][Id] != "a" {
		t.Fatalf("unique swap: %v %v", got, err)
	}
	rollback := errors.New("rollback")
	err = db.Transaction(ctx, func(tx *Tx) error {
		if _, err := tx.Collection("x").Delete(ctx, Map{Id: "a"}); err != nil {
			return err
		}
		if err := tx.Collection("y").Insert(ctx, Map{Id: "d"}); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	got, err = c.Find(ctx, Map{Id: "a"}, nil)
	if err != nil || len(got) != 1 {
		t.Fatalf("rollback: %v %v", got, err)
	}
	err = db.Transaction(ctx, func(tx *Tx) error {
		_, err := tx.Collection("x").Update(ctx, Map{Id: "a"}, Map{"u": "one"})
		return err
	})
	if err == nil {
		t.Fatal("duplicate unique value committed")
	}
	got, err = c.Find(ctx, Map{"u": "two"}, nil)
	if err != nil || len(got) != 1 {
		t.Fatalf("failed commit changed state: %v %v", got, err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err = db.Collection("x").Find(ctx, Map{"n": 3}, nil)
	if err != nil || len(got) != 1 || got[0][Id] != "a" {
		t.Fatalf("reopen: %v %v", got, err)
	}
	got, err = db.Collection("y").Find(ctx, nil, nil)
	if err != nil || len(got) != 1 || got[0][Id] != "c" {
		t.Fatalf("cross collection: %v %v", got, err)
	}
}

func TestIncrementalTransactionFailureAndEmptyCollection(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Transaction(ctx, func(tx *Tx) error {
		c := tx.Collection("empty")
		if err := c.Insert(ctx, Map{Id: "a"}); err != nil {
			return err
		}
		_, err := c.Delete(ctx, Map{Id: "a"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := db.data["empty"]; !ok {
		t.Fatal("empty collection missing")
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := tx.Collection("x")
	if err = c.Insert(ctx, Map{Id: "a", "v": 1}); err != nil {
		t.Fatal(err)
	}
	if err = c.Insert(ctx, Map{Id: "b"}, Map{Id: "a"}); err == nil {
		t.Fatal("duplicate batch accepted")
	}
	got, err := c.Find(ctx, nil, nil)
	if err != nil || len(got) != 1 || got[0][Id] != "a" {
		t.Fatalf("failed operation mutated transaction: %v %v", got, err)
	}
	if err = db.file.Close(); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err == nil {
		t.Fatal("commit succeeded on closed file")
	}
	if _, ok := db.data["x"]; ok {
		t.Fatal("failed commit published collection")
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, ok := db.data["empty"]; !ok {
		t.Fatal("empty collection lost on reopen")
	}
	got, err = db.Collection("x").Find(ctx, nil, nil)
	if err != nil || !reflect.DeepEqual(got, []Map{}) {
		t.Fatalf("failed commit recovered partial state: %v %v", got, err)
	}
}
