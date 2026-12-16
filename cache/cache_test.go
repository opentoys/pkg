package cache

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestNegativeExpiration(t *testing.T) {
	m := New[string](512)
	defer m.Close()
	m.SetEx("key", "value", -time.Second)
	if _, ok := m.Get("key"); ok {
		t.Fatal("expired value was returned")
	}
}

func TestRegressionDefaultCacheDoesNotExpire(t *testing.T) {
	c := New[string](1)
	defer c.Close()
	c.Set("key", "value")
	if value, ok := c.Get("key"); !ok || value != "value" {
		t.Fatalf("Get = %v, %v; want value, true", value, ok)
	}
}

func TestRegressionGetExExpiration(t *testing.T) {
	c := New[string](1)
	defer c.Close()
	c.SetEx("live", "value", time.Minute)
	if _, remaining, ok := c.GetEx("live"); !ok || remaining <= 0 || remaining > time.Minute {
		t.Errorf("live: remaining = %v, ok = %v", remaining, ok)
	}
	c.SetEx("expired", "value", -time.Second)
	if value, _, ok := c.GetEx("expired"); ok {
		t.Errorf("expired: got %v, true", value)
	}
}

func TestGetAndGetExBoundaries(t *testing.T) {
	c := New[any](0)
	defer c.Close()
	if v, ok := c.Get("missing"); ok || v != nil {
		t.Fatal(v, ok)
	}
	if v, remaining, ok := c.GetEx("missing"); ok || v != nil || remaining != 0 {
		t.Fatal(v, remaining, ok)
	}
	c.Set("nil", nil)
	if v, ok := c.Get("nil"); !ok || v != nil {
		t.Fatal(v, ok)
	}
	if v, remaining, ok := c.GetEx("nil"); !ok || v != nil || remaining != 0 {
		t.Fatal(v, remaining, ok)
	}
	c.SetEx("expired", "old", -time.Nanosecond)
	if v, ok := c.Get("expired"); ok || v != nil {
		t.Fatal(v, ok)
	}
	if v, remaining, ok := c.GetEx("expired"); ok || v != nil || remaining != 0 {
		t.Fatal(v, remaining, ok)
	}
	c.SetEx("expired", "new", 0)
	if v, remaining, ok := c.GetEx("expired"); !ok || v != "new" || remaining != 0 {
		t.Fatal(v, remaining, ok)
	}
	c.SetEx("expired", "later", time.Minute)
	if v, remaining, ok := c.GetEx("expired"); !ok || v != "later" || remaining <= 0 || remaining > time.Minute {
		t.Fatal(v, remaining, ok)
	}
}

func TestDefaultAndExplicitExpiry(t *testing.T) {
	c := New[int](1, WithDefaultExpire(time.Hour))
	defer c.Close()
	c.Set("default", 1)
	c.SetEx("permanent", 2, 0)
	c.SetEx("expired", 3, -time.Second)
	c.mu.Lock()
	item := c.data["default"]
	item.time = time.Now().Add(-2 * time.Hour)
	c.data["default"] = item
	c.mu.Unlock()
	if _, ok := c.Get("default"); ok {
		t.Fatal("default expiration ignored")
	}
	if v, remaining, ok := c.GetEx("permanent"); !ok || v != 2 || remaining != 0 {
		t.Fatal(v, remaining, ok)
	}
	if _, ok := c.Get("expired"); ok {
		t.Fatal("negative expiration ignored")
	}
	c.Set("default", 4)
	if v, remaining, ok := c.GetEx("default"); !ok || v != 4 || remaining <= 0 || remaining > time.Hour {
		t.Fatal(v, remaining, ok)
	}
}

func TestTickerRemovesExpiredEntries(t *testing.T) {
	c := New[int](1, WithTicker(5*time.Millisecond))
	defer c.Close()
	c.SetEx("expired", 1, -time.Second)
	c.SetEx("permanent", 2, 0)
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(time.Millisecond)
	defer poll.Stop()
	for {
		c.mu.RLock()
		_, expiredExists := c.data["expired"]
		_, permanentExists := c.data["permanent"]
		c.mu.RUnlock()
		if !permanentExists {
			t.Fatal("cleaner removed permanent entry")
		}
		if !expiredExists {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("expired entry not cleaned")
		case <-poll.C:
		}
	}
}

func TestConcurrentAccessAndClose(t *testing.T) {
	c := New[any](0, WithTicker(time.Millisecond), WithDefaultExpire(time.Minute))
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				key := fmt.Sprintf("%d-%d", worker, i)
				c.Set(key, i)
				if value, ok := c.Get(key); !ok || value != i {
					t.Errorf("%s: %v %v", key, value, ok)
					return
				}
				if _, _, ok := c.GetEx(key); !ok {
					t.Errorf("missing %s", key)
					return
				}
			}
		}(worker)
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); c.Close() }()
	}
	wg.Wait()
	c.Close()
	if v, ok := c.Get("0-0"); !ok || v != 0 {
		t.Fatal(v, ok)
	}
}

func TestExpiredEntryRemainsUntilCleanup(t *testing.T) {
	c := New[int](1, WithTicker(time.Hour))
	defer c.Close()
	c.SetEx("expired", 1, -time.Second)
	if _, ok := c.Get("expired"); ok {
		t.Fatal("expired value was returned")
	}
	c.mu.RLock()
	_, exists := c.data["expired"]
	c.mu.RUnlock()
	if !exists {
		t.Fatal("entry unexpectedly removed before cleanup")
	}
}

func TestNegativeDefaultExpiry(t *testing.T) {
	c := New[int](1, WithDefaultExpire(-time.Second))
	defer c.Close()
	c.Set("key", 1)
	if _, ok := c.Get("key"); ok {
		t.Fatal("negative default should expire immediately")
	}
	c.SetEx("key", 2, 0)
	if v, ok := c.Get("key"); !ok || v != 2 {
		t.Fatal(v, ok)
	}
}
