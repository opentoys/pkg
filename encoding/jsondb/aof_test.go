package jsondb

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAOFIncrementalRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := openTestDB(path)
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
	if string(buf[:4]) != string(magicV5[:]) {
		t.Fatal("expected incremental record")
	}
	record, err := db.decodeRecord(buf[headerSize:])
	if err != nil {
		t.Fatal(err)
	}
	batch := *record.Batch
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
	if record, err = db.decodeRecord(buf[headerSize:]); err != nil {
		t.Fatal(err)
	}
	batch = *record.Batch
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
	db, err = openTestDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.Collection("x").Find(ctx, nil)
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
	db, err := openTestDB(path)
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
	db, err = openTestDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"a", "b"} {
		got, err := db.Collection(name).Find(ctx, Map{Id: "new"})
		if err != nil || len(got) != 0 {
			t.Fatalf("partial transaction %s: %v %v", name, got, err)
		}
	}
}

func TestRejectLegacyRecordsWithoutChangingFile(t *testing.T) {
	for version := byte(1); version <= 3; version++ {
		t.Run(string(rune('0'+version)), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db")
			original := []byte{'J', 'D', 'B', version, 0}
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			if db, err := openTestDB(path); err == nil {
				db.Close()
				t.Fatal("legacy record accepted")
			} else if !strings.Contains(err.Error(), "unsupported record version") {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatalf("file changed: %x %v", got, err)
			}
		})
	}
}

func aofRecord(batch aofBatch) ([]byte, error) {
	return testRecordDB().customRecord(codecRecord{Batch: &batch})
}

func (db *DB) commit(s state) error {
	b, err := db.encodeState(s)
	if err != nil {
		return err
	}
	tx, err := db.Begin(context.Background())
	if err != nil {
		return err
	}
	defer func() {
		if tx.active {
			tx.Rollback()
		}
	}()
	for name, docs := range db.data {
		for id := range docs {
			tx.stage(name, id, nil)
		}
	}
	for name, docs := range b {
		if tx.staged[name] == nil {
			tx.staged[name] = map[string][]byte{}
		}
		for id, data := range docs {
			tx.stage(name, id, data)
		}
	}
	return tx.Commit()
}

func checkUniqueMaps(idx *collectionIndexes, name string, after, changed map[string]Map) error {
	db := &DB{memCodec: JSONMemCodec{}}
	b, err := db.encodeState(state{name: after})
	if err != nil {
		return err
	}
	values, err := db.indexDocuments(b[name], idx)
	if err != nil {
		return err
	}
	ids := idSet{}
	for id := range changed {
		ids[id] = struct{}{}
	}
	return checkUnique(idx, name, values, ids)
}
