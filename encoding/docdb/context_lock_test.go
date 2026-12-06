package docdb

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestContextRWMutexCancellation(t *testing.T) {
	var m contextRWMutex
	m.Lock()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			var err error
			if i%2 == 0 {
				err = m.LockContext(ctx)
				if err == nil {
					m.Unlock()
				}
			} else {
				err = m.RLockContext(ctx)
				if err == nil {
					m.RUnlock()
				}
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("got %v", err)
			}
		}(i)
	}
	wg.Wait()
	m.Unlock()
	if err := m.LockContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.Unlock()
	if err := m.RLockContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.RUnlock()
}

func TestContextRWMutexWriterPriority(t *testing.T) {
	var m contextRWMutex
	m.RLock()
	writer := make(chan struct{})
	go func() { m.Lock(); close(writer); m.Unlock() }()
	deadline := time.After(time.Second)
	for {
		m.mu.Lock()
		waiting := m.writers > 0
		m.mu.Unlock()
		if waiting {
			break
		}
		select {
		case <-deadline:
			t.Fatal("writer did not wait")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := m.RLockContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		if err == nil {
			m.RUnlock()
		}
		t.Fatalf("reader: %v", err)
	}
	m.RUnlock()
	select {
	case <-writer:
	case <-time.After(time.Second):
		t.Fatal("writer blocked")
	}
}

func TestOperationLockCancellation(t *testing.T) {
	db, err := Open(t.TempDir() + "/db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("items")
	if err := c.Create(context.Background(), Schema{}); err != nil {
		t.Fatal(err)
	}
	s := db.data["items"]
	tests := []struct {
		name         string
		lock, unlock func()
		run          func(context.Context) error
	}{
		{"database", db.mu.Lock, db.mu.Unlock, func(ctx context.Context) error { _, err := db.Begin(ctx); return err }},
		{"collection read", s.mu.Lock, s.mu.Unlock, func(ctx context.Context) error { _, err := c.Indexes(ctx); return err }},
		{"collection write", s.mu.RLock, s.mu.RUnlock, func(ctx context.Context) error { return c.Insert(ctx, Map{Id: "a"}) }},
		{"create", db.createMu.Lock, db.createMu.Unlock, func(ctx context.Context) error { return db.Collection("new").Create(ctx, Schema{}) }},
		{"commit", db.commitMu.Lock, db.commitMu.Unlock, func(ctx context.Context) error { return c.Insert(ctx, Map{Id: "a"}) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.lock()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			err := tt.run(ctx)
			cancel()
			tt.unlock()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("got %v", err)
			}
		})
	}
	if err := c.Insert(context.Background(), Map{Id: "a"}); err != nil {
		t.Fatal(err)
	}
}
