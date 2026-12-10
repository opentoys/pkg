package cache

import (
	"testing"
	"time"
)

func TestNegativeExpiration(t *testing.T) {
	m := New(512)
	defer m.Close()
	m.SetEx("key", "value", -time.Second)
	if _, ok := m.Get("key"); ok {
		t.Fatal("expired value was returned")
	}
}

func TestRegressionDefaultCacheDoesNotExpire(t *testing.T) {
	c := New(1)
	defer c.Close()
	c.Set("key", "value")
	if value, ok := c.Get("key"); !ok || value != "value" {
		t.Fatalf("Get = %v, %v; want value, true", value, ok)
	}
}

func TestRegressionGetExExpiration(t *testing.T) {
	c := New(1)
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
