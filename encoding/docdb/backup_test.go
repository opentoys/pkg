package docdb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type backupWriterFunc func([]byte) (int, error)

func (f backupWriterFunc) Write(p []byte) (int, error) { return f(p) }

func TestBuckupRestore(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []Option
	}{{"plain", nil}, {"codec", []Option{WithCodec("xor", xorCodec{})}}} {
		t.Run(tc.name, func(t *testing.T) {
			db := openTest(t, tc.opts...)
			c := createTest(t, db, Field{Name: "n", Type: TypeInt})
			must(t, c.Index(ctx, Index{Field: "n", Type: IndexUnique}))
			must(t, c.Insert(ctx, Map{Id: "a", "n": 1}))
			_, err := c.Update(ctx, Map{Id: "a"}, Map{"n": 2})
			must(t, err)
			extra := db.Collection("extra")
			must(t, extra.Create(ctx, Schema{Fields: []Field{{Name: "text", Type: TypeString}}}))
			must(t, extra.Insert(ctx, Map{Id: "b", "text": "hello"}))
			var out bytes.Buffer
			must(t, db.Buckup(ctx, &out))
			if out.Len() >= int(db.total) {
				t.Fatal("expected snapshot without history")
			}
			must(t, db.Compact())
			compacted, err := os.ReadFile(db.path)
			must(t, err)
			compactPath := filepath.Join(t.TempDir(), "compact.db")
			must(t, os.WriteFile(compactPath, compacted, 0600))
			compactDB, err := Open(compactPath, tc.opts...)
			must(t, err)
			if got := find(t, compactDB.Collection("items"), nil); !reflect.DeepEqual(got, []Map{{Id: "a", "n": 2}}) {
				t.Fatal(got)
			}
			must(t, compactDB.Close())
			_, err = c.Update(ctx, Map{Id: "a"}, Map{"n": 3})
			must(t, err)
			path := filepath.Join(t.TempDir(), "backup.db")
			must(t, os.WriteFile(path, out.Bytes(), 0600))
			restored, err := Open(path, tc.opts...)
			must(t, err)
			defer restored.Close()
			if got := find(t, restored.Collection("items"), nil); !reflect.DeepEqual(got, []Map{{Id: "a", "n": 2}}) {
				t.Fatal(got)
			}
			if got := find(t, restored.Collection("extra"), nil); !reflect.DeepEqual(got, []Map{{Id: "b", "text": "hello"}}) {
				t.Fatal(got)
			}
			reject(t, restored.Collection("items").Insert(ctx, Map{Id: "duplicate", "n": 2}))
		})
	}
}

func TestBuckupErrors(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, Map{"n": 1}))
	reject(t, db.Buckup(nil, io.Discard))
	reject(t, db.Buckup(ctx, nil))
	reject(t, db.Buckup(ctx, (*os.File)(nil)))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := db.Buckup(cancelled, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	failure := errors.New("writer failed")
	if err := db.Buckup(ctx, backupWriterFunc(func([]byte) (int, error) { return 0, failure })); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if err := db.Buckup(ctx, backupWriterFunc(func([]byte) (int, error) { return 0, nil })); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
	cancelCtx, cancelWrite := context.WithCancel(ctx)
	if err := db.Buckup(cancelCtx, backupWriterFunc(func(p []byte) (int, error) { cancelWrite(); return len(p), nil })); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := db.Buckup(ctx, db.file); err == nil {
		t.Fatal("accepted source file")
	}
	must(t, db.Close())
	reject(t, db.Buckup(ctx, io.Discard))
}

func TestBuckupLocksWhileWriting(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	var out bytes.Buffer
	must(t, db.Buckup(ctx, backupWriterFunc(func(p []byte) (int, error) {
		if db.mu.TryLock() {
			db.mu.Unlock()
			return 0, errors.New("database unlocked during backup write")
		}
		return out.Write(p)
	})))
	must(t, c.Insert(ctx, Map{Id: "new", "n": 1}))
	path := filepath.Join(t.TempDir(), "backup.db")
	must(t, os.WriteFile(path, out.Bytes(), 0600))
	restored, err := Open(path)
	must(t, err)
	defer restored.Close()
	if rows := find(t, restored.Collection("items"), nil); len(rows) != 0 {
		t.Fatal(rows)
	}
	if rows := find(t, c, nil); len(rows) != 1 {
		t.Fatal(rows)
	}
}

func TestBuckupCodecFailure(t *testing.T) {
	codec := &failCodec{}
	db := openTest(t, WithCodec("fail", codec))
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "a", "n": 1}))
	codec.fail = true
	var out bytes.Buffer
	reject(t, db.Buckup(ctx, &out))
	if out.Len() != 0 {
		t.Fatal("writer received incomplete snapshot")
	}
	codec.fail = false
	must(t, db.Buckup(ctx, &out))
}

func TestBuckupCancelDuringChunkedWrite(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "data", Type: TypeBytes})
	must(t, c.Insert(ctx, Map{Id: "a", "data": bytes.Repeat([]byte("x"), 100*1024)}))
	cancelCtx, cancel := context.WithCancel(ctx)
	calls := 0
	err := db.Buckup(cancelCtx, backupWriterFunc(func(p []byte) (int, error) {
		calls++
		cancel()
		return len(p), nil
	}))
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestBuckupBatches(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []Option
	}{
		{"plain", nil}, {"gzip", []Option{WithCodec("gzip", GzipCodec{})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openTest(t, tc.opts...)
			c := createTest(t, db, Field{Name: "data", Type: TypeBytes})
			docs := make([]any, backupBatchRows+1)
			for i := range docs {
				docs[i] = Map{Id: fmt.Sprintf("id-%05d", i), "data": []byte("value")}
			}
			must(t, c.Insert(ctx, docs))
			must(t, c.Insert(ctx, Map{Id: "large", "data": bytes.Repeat([]byte("x"), backupBatchBytes+1)}))
			var out bytes.Buffer
			must(t, db.Buckup(ctx, &out))
			reader := bytes.NewReader(out.Bytes())
			records, rows := 0, 0
			for reader.Len() > 0 {
				var header [headerSize]byte
				_, err := io.ReadFull(reader, header[:])
				must(t, err)
				n := binary.BigEndian.Uint64(header[4:12])
				if n > uint64(reader.Len()) {
					t.Fatal("invalid record length", n)
				}
				payload := make([]byte, int(n))
				_, err = io.ReadFull(reader, payload)
				must(t, err)
				record, err := db.decodeRecord(payload)
				must(t, err)
				if records == 0 {
					if record.Snapshot == nil || len(record.Snapshot.Collections) != 1 || len(record.Snapshot.Collections[0].Rows) != 0 {
						t.Fatal("invalid definitions record")
					}
				} else {
					if record.Batch == nil || len(record.Batch.Operations) == 0 || len(record.Batch.Operations) > backupBatchRows {
						t.Fatal("invalid batch")
					}
					var size int64
					for _, op := range record.Batch.Operations {
						size += int64(len(op.Collection) + len(op.ID) + len(op.Row) + 32)
						if !op.Insert || op.Delete {
							t.Fatal("invalid insert")
						}
					}
					if size > backupBatchBytes && len(record.Batch.Operations) != 1 {
						t.Fatal("oversized batch", size)
					}
					rows += len(record.Batch.Operations)
				}
				records++
			}
			if records < 3 || rows != len(docs)+1 {
				t.Fatal(records, rows)
			}
			path := filepath.Join(t.TempDir(), "backup.db")
			must(t, os.WriteFile(path, out.Bytes(), 0600))
			restored, err := Open(path, tc.opts...)
			must(t, err)
			defer restored.Close()
			var count int
			must(t, restored.Collection("items").Filter(Map{OpSelect: []SelectField{{Field: "*", Op: OpCount}}}).Find(ctx, &count))
			if count != len(docs)+1 {
				t.Fatal(count)
			}
			var large Map
			must(t, restored.Collection("items").Filter(Map{Id: "large"}).One(ctx, &large))
			if !bytes.Equal(large["data"].([]byte), bytes.Repeat([]byte("x"), backupBatchBytes+1)) {
				t.Fatal("large row mismatch")
			}
		})
	}
}

type failBackupCodec struct{ remaining int }

func (c *failBackupCodec) Encode(data []byte) ([]byte, error) {
	if c.remaining == 0 {
		return nil, errors.New("codec failure")
	}
	if c.remaining > 0 {
		c.remaining--
	}
	return data, nil
}
func (*failBackupCodec) Decode(data []byte) ([]byte, error) { return data, nil }

func TestBuckupLaterCodecFailurePreservesDatabase(t *testing.T) {
	codec := &failBackupCodec{remaining: -1}
	db := openTest(t, WithCodec("test", codec))
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "a", "n": 1}))
	before, err := os.ReadFile(db.path)
	must(t, err)
	codec.remaining = 1
	var out bytes.Buffer
	reject(t, db.Buckup(ctx, &out))
	if out.Len() == 0 {
		t.Fatal("expected definitions record before failure")
	}
	codec.remaining = 1
	reject(t, db.Compact())
	after, err := os.ReadFile(db.path)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("failed compact changed database file")
	}
	codec.remaining = -1
	if got := find(t, c, nil); !reflect.DeepEqual(got, []Map{{Id: "a", "n": 1}}) {
		t.Fatal(got)
	}
	must(t, db.Close())
	reopened, err := Open(db.path, WithCodec("test", codec))
	must(t, err)
	defer reopened.Close()
	if got := find(t, reopened.Collection("items"), nil); !reflect.DeepEqual(got, []Map{{Id: "a", "n": 1}}) {
		t.Fatal(got)
	}
}
