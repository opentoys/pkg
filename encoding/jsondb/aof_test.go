package jsondb

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestAOFIncrementalRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("x")
	if err = c.Insert(ctx, Map{Id: "a", "name": "before", "other": "preserve"}, Map{Id: "b", "name": "unrelated"}); err != nil {
		t.Fatal(err)
	}
	start := db.total
	if _, err = c.Update(ctx, Map{Id: "a"}, Map{"name": "after", "other": Map{OpUnset: true}}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, db.total-start)
	if _, err = db.file.ReadAt(buf, start); err != nil {
		t.Fatal(err)
	}
	if string(buf[:4]) != string(magicV3[:]) {
		t.Fatal("expected incremental record")
	}
	var batch aofBatch
	if err = json.Unmarshal(buf[headerSize:], &batch); err != nil {
		t.Fatal(err)
	}
	if len(batch.Operations) != 1 {
		t.Fatalf("operations: %+v", batch.Operations)
	}
	op := batch.Operations[0]
	if op.ID != "a" || !reflect.DeepEqual(op.Set, Map{"name": "after"}) || !reflect.DeepEqual(op.Unset, []string{"other"}) || op.Insert != nil {
		t.Fatalf("unexpected update: %+v", op)
	}
	start = db.total
	if _, err = c.Delete(ctx, Map{Id: "b"}); err != nil {
		t.Fatal(err)
	}
	buf = make([]byte, db.total-start)
	if _, err = db.file.ReadAt(buf, start); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(buf[headerSize:], &batch); err != nil {
		t.Fatal(err)
	}
	if len(batch.Operations) != 1 || !batch.Operations[0].Delete || batch.Operations[0].ID != "b" || batch.Operations[0].Insert != nil {
		t.Fatalf("unexpected delete: %+v", batch.Operations)
	}
	if err = c.CreateIndex(ctx, "name", IndexUnique); err != nil {
		t.Fatal(err)
	}
	if err = c.DropIndex(ctx, "name", IndexUnique); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.Collection("x").Find(ctx, nil, nil)
	if err != nil || !reflect.DeepEqual(got, []Map{{Id: "a", "name": "after"}}) {
		t.Fatalf("recovery %v %v", got, err)
	}
	indexes, err := db.Collection("x").Indexes(ctx)
	if err != nil || len(indexes) != 0 {
		t.Fatalf("dropped index returned: %v %v", indexes, err)
	}
}

func TestAOFTornTransaction(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Collection("a").Insert(ctx, Map{Id: "base"}); err != nil {
		t.Fatal(err)
	}
	start := db.total
	if err = db.Transaction(ctx, func(tx *Tx) error {
		if err := tx.Collection("a").Insert(ctx, Map{Id: "new"}); err != nil {
			return err
		}
		return tx.Collection("b").Insert(ctx, Map{Id: "new"})
	}); err != nil {
		t.Fatal(err)
	}
	end := db.total
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	var h [headerSize]byte
	if _, err = f.ReadAt(h[:], start); err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint64(h[4:12]) == 0 {
		t.Fatal("empty batch")
	}
	if err = f.Truncate(end - 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"a", "b"} {
		got, err := db.Collection(name).Find(ctx, Map{Id: "new"}, nil)
		if err != nil || len(got) != 0 {
			t.Fatalf("partial transaction %s: %v %v", name, got, err)
		}
	}
}
