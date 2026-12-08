package docdb

import (
	"bytes"
	"context"
	"errors"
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
			if !bytes.Equal(out.Bytes(), compacted) {
				t.Fatal("backup and compact snapshots differ")
			}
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
