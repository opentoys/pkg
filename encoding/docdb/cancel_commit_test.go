package docdb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type cancelCodec struct{ cancel context.CancelFunc }

func (c *cancelCodec) Marshal(v any) ([]byte, error) {
	b, err := (JsonZip{}).Marshal(v)
	if c.cancel != nil {
		c.cancel()
	}
	return b, err
}
func (*cancelCodec) Unmarshal(b []byte, v any) error { return (JsonZip{}).Unmarshal(b, v) }

type blockedWrite struct {
	*os.File
	entered, release chan struct{}
}

func (f *blockedWrite) Write(b []byte) (int, error) {
	close(f.entered)
	<-f.release
	return f.File.Write(b)
}

func TestCancelBeforeLogWrite(t *testing.T) {
	codec := &cancelCodec{}
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path, WithCodec("test", codec))
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("items")
	if err := c.Create(context.Background(), Schema{}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	codec.cancel = cancel
	if err := c.Insert(ctx, Map{Id: "a"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("insert: %v", err)
	}
	codec.cancel = nil
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) || len(db.data["items"].rows) != 0 {
		t.Fatal("cancelled insert changed state or log")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path, WithCodec("test", codec))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if len(db.data["items"].rows) != 0 {
		t.Fatal("cancelled insert replayed")
	}
}

func TestCancelDuringLogWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("items")
	if err := c.Create(context.Background(), Schema{}); err != nil {
		t.Fatal(err)
	}
	f := &blockedWrite{File: db.file, entered: make(chan struct{}), release: make(chan struct{})}
	db.commitFile = f
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Insert(ctx, Map{Id: "a"}) }()
	<-f.entered
	cancel()
	select {
	case err := <-done:
		t.Fatalf("returned during write: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(f.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if db.data["items"].rows["a"] == nil {
		t.Fatal("insert not published")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.data["items"].rows["a"] == nil {
		t.Fatal("insert not replayed")
	}
}
