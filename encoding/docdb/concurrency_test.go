package docdb

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCollectionLocks(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	a, b := db.Collection("a"), db.Collection("b")
	for _, c := range []*Collection{a, b} {
		if err := c.Create(ctx, Schema{}); err != nil {
			t.Fatal(err)
		}
	}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	go func() { done <- a.read(ctx, func(*collectionState) error { close(entered); <-release; return nil }) }()
	<-entered
	other := make(chan error, 1)
	go func() { other <- b.Insert(ctx, Map{Id: "b"}) }()
	select {
	case err := <-other:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("different collection blocked")
	}
	same := make(chan error, 1)
	go func() { same <- a.Insert(ctx, Map{Id: "a"}) }()
	select {
	case err := <-same:
		t.Fatalf("same collection did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(release) })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-same; err != nil {
		t.Fatal(err)
	}
}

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

func TestPreparationDuringOtherCollectionSync(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	a, b := db.Collection("a"), db.Collection("b")
	for _, c := range []*Collection{a, b} {
		if err := c.Create(ctx, Schema{}); err != nil {
			t.Fatal(err)
		}
	}
	f := &blockedSync{File: db.file, entered: make(chan struct{}), release: make(chan struct{})}
	db.commitFile = f
	first := make(chan error, 1)
	go func() { first <- a.Insert(ctx, Map{Id: "a"}) }()
	<-f.entered
	prepared, second := make(chan struct{}), make(chan error, 1)
	go func() {
		second <- b.write(ctx, func(*collectionState, rowSet) (map[string][]byte, error) {
			close(prepared)
			return nil, nil
		})
	}()
	select {
	case <-prepared:
	case <-time.After(5 * time.Second):
		close(f.release)
		<-first
		<-second
		t.Fatal("preparation blocked by another collection's sync")
	}
	close(f.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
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

func TestConcurrentCommitCreateAndTransaction(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, name := range []string{"a", "b"} {
		if err := db.Collection(name).Create(ctx, Schema{}); err != nil {
			t.Fatal(err)
		}
	}
	f := &blockedSync{File: db.file, entered: make(chan struct{}), release: make(chan struct{})}
	db.commitFile = f
	done := make(chan error, 4)
	go func() { done <- db.Collection("a").Insert(ctx, Map{Id: "a"}) }()
	<-f.entered
	prepared := make(chan struct{})
	go func() {
		done <- db.Collection("b").write(ctx, func(*collectionState, rowSet) (map[string][]byte, error) { close(prepared); return nil, nil })
	}()
	<-prepared
	go func() { done <- db.Collection("c").Create(ctx, Schema{}) }()
	go func() {
		tx, err := db.Begin(ctx)
		if err == nil {
			err = tx.Rollback()
		}
		done <- err
	}()
	close(f.release)
	for i := 0; i < 4; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent operations did not finish")
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}
