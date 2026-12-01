package cache

import (
	"fmt"
	"testing"
	"time"
)

func TestXxx(t *testing.T) {
	m := New(512)
	m.Set("hello", "world")
	m.SetEx("1111", "sakjhdajksdhaksd", time.Second)

	fmt.Println(m.Get("1111"))

	<-time.After(time.Second * 5)

	fmt.Println(m.Get("1111"))

	<-time.After(time.Minute)

	fmt.Println(m.Get("1111"))
}

func TestRegressionDefaultCacheDoesNotExpire(t *testing.T) {
	c := New(1)
	c.Set("key", "value")
	if value, ok := c.Get("key"); !ok || value != "value" {
		t.Fatalf("Get = %v, %v; want value, true", value, ok)
	}
}

func TestRegressionGetExExpiration(t *testing.T) {
	c := New(1)
	c.SetEx("live", "value", time.Minute)
	if _, remaining, ok := c.GetEx("live"); !ok || remaining <= 0 || remaining > time.Minute {
		t.Errorf("live: remaining = %v, ok = %v", remaining, ok)
	}
	c.SetEx("expired", "value", -time.Second)
	if value, _, ok := c.GetEx("expired"); ok {
		t.Errorf("expired: got %v, true", value)
	}
}
