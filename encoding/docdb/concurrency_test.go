package docdb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func BenchmarkConcurrentCollections(b *testing.B) {
	for _, shared := range []bool{true, false} {
		name := "different"
		if shared {
			name = "same"
		}
		b.Run(name, func(b *testing.B) {
			db, err := Open(filepath.Join(b.TempDir(), "db"))
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			ctx := context.Background()
			collections := make([]*Collection, 8)
			for i := range collections {
				collections[i] = db.Collection(fmt.Sprint(i))
				if err := collections[i].Create(ctx, Schema{}); err != nil {
					b.Fatal(err)
				}
			}
			var next atomic.Uint64
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				i := int(next.Add(1) % uint64(len(collections)))
				if shared {
					i = 0
				}
				for pb.Next() {
					if err := collections[i].read(ctx, func(*collectionState) error { return nil }); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
	}
}

type blockedSync struct {
	*os.File
	entered chan struct{}
	release chan struct{}
}

func (f *blockedSync) Sync() error {
	select {
	case <-f.entered:
	default:
		close(f.entered)
		<-f.release
	}
	return f.File.Sync()
}

func TestExclusiveOperationsWaitForCollection(t *testing.T) {
	for _, operation := range []string{"transaction", "compact", "close"} {
		t.Run(operation, func(t *testing.T) {
			db, err := Open(filepath.Join(t.TempDir(), "db"))
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			c := db.Collection("a")
			if err := c.Create(ctx, Schema{}); err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			readDone := make(chan error, 1)
			go func() {
				readDone <- c.read(ctx, func(*collectionState) error { close(entered); <-release; return nil })
			}()
			<-entered
			started, done := make(chan struct{}), make(chan error, 1)
			go func() {
				close(started)
				switch operation {
				case "transaction":
					tx, err := db.Begin(ctx)
					if err == nil {
						err = tx.Rollback()
					}
					done <- err
				case "compact":
					done <- db.Compact()
				case "close":
					done <- db.Close()
				}
			}()
			<-started
			select {
			case err := <-done:
				close(release)
				<-readDone
				t.Fatalf("exclusive operation completed while read held lock: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			close(release)
			if err := <-readDone; err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("exclusive operation did not finish")
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWriteBlocksOtherCollections(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, name := range []string{"a", "b"} {
		if err := db.Collection(name).Create(ctx, Schema{}); err != nil {
			t.Fatal(err)
		}
	}
	f := &blockedSync{File: db.file, entered: make(chan struct{}), release: make(chan struct{})}
	db.commitFile = f
	done := make(chan error, 2)
	go func() { done <- db.Collection("a").Insert(ctx, Map{Id: "a"}) }()
	<-f.entered
	go func() { _, err := db.Collection("b").Indexes(ctx); done <- err }()
	select {
	case err := <-done:
		close(f.release)
		t.Fatalf("operation completed during write: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(f.release)
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("operation blocked")
		}
	}
}

func TestCancelWhileWaitingForDatabase(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("a")
	if err := c.Create(context.Background(), Schema{}); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if tx.active {
			_ = tx.Rollback()
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	started := make(chan struct{})
	go func() { close(started); done <- c.Insert(ctx, Map{Id: "a"}) }()
	<-started
	select {
	case err := <-done:
		t.Fatalf("insert did not wait: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		t.Fatalf("cancellation interrupted lock wait: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if len(db.data["a"].rows) != 0 {
		t.Fatal("cancelled insert published")
	}
}
