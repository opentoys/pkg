package eventbus

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSubscribeAndPublish(t *testing.T) {
	bus := New[int](10)
	defer bus.Close()

	done := make(chan int, 1)

	err := bus.Subscribe("test", func(v int) {
		done <- v
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := bus.Publish("test", 100); err != nil {
		t.Fatal(err)
	}

	select {
	case v := <-done:
		if v != 100 {
			t.Fatalf("want 100, got %d", v)
		}
	case <-time.After(time.Second):
		t.Fatal("publish timeout")
	}
}

func TestSubscribeOverwrite(t *testing.T) {
	bus := New[int](10)
	defer bus.Close()

	var count1 atomic.Int32
	var count2 atomic.Int32

	bus.Subscribe("test", func(int) {
		count1.Add(1)
	})

	bus.Subscribe("test", func(int) {
		count2.Add(1)
	})

	bus.Publish("test", 1)

	waitUntil(t, func() bool {
		return count2.Load() == 1
	})

	if count1.Load() != 0 {
		t.Fatal("old handler should not be called")
	}
}

func TestUnsubscribe(t *testing.T) {
	bus := New[int](10)
	defer bus.Close()

	var count atomic.Int32

	bus.Subscribe("test", func(int) {
		count.Add(1)
	})

	bus.Unsubscribe("test")

	bus.Publish("test", 1)

	time.Sleep(30 * time.Millisecond)

	if count.Load() != 0 {
		t.Fatalf("handler should not be called, got %d", count.Load())
	}
}

func TestPublishUnknownKey(t *testing.T) {
	bus := New[int](10)
	defer bus.Close()

	if err := bus.Publish("unknown", 1); err != nil {
		t.Fatal(err)
	}
}

func TestPublishAfterClose(t *testing.T) {
	bus := New[int](10)

	bus.Close()

	err := bus.Publish("test", 1)
	if !errors.Is(err, ErrClosed) {
		t.Fatalf("want ErrClosed, got %v", err)
	}
}

func TestSubscribeAfterClose(t *testing.T) {
	bus := New[int](10)

	bus.Close()

	err := bus.Subscribe("test", func(int) {})
	if !errors.Is(err, ErrClosed) {
		t.Fatalf("want ErrClosed, got %v", err)
	}
}

func TestCloseTwice(t *testing.T) {
	bus := New[int](10)

	bus.Close()
	bus.Close()
}

func TestCloseDrainQueue(t *testing.T) {
	bus := New[int](10)

	var count atomic.Int32

	bus.Subscribe("test", func(int) {
		count.Add(1)
	})

	for i := 0; i < 5; i++ {
		if err := bus.Publish("test", i); err != nil {
			t.Fatal(err)
		}
	}

	bus.Close()

	waitUntil(t, func() bool {
		return count.Load() == 5
	})
}

func TestPanicIsolation(t *testing.T) {
	bus := New[int](10)
	defer bus.Close()

	var count atomic.Int32

	bus.Subscribe("test", func(v int) {
		if v == 1 {
			panic("test panic")
		}
		count.Add(1)
	})

	bus.Publish("test", 1)
	bus.Publish("test", 2)

	waitUntil(t, func() bool {
		return count.Load() == 1
	})
}

func TestNilHandler(t *testing.T) {
	bus := New[int](10)
	defer bus.Close()

	err := bus.Subscribe("test", nil)

	if !errors.Is(err, ErrHanldeNil) {
		t.Fatalf("want ErrNilHandler, got %v", err)
	}
}

func TestConcurrentPublish(t *testing.T) {
	bus := New[int](128)
	defer bus.Close()

	var count atomic.Int64

	bus.Subscribe("test", func(int) {
		count.Add(1)
	})

	const (
		goroutines = 10
		perWorker  = 10
	)

	var wg sync.WaitGroup

	for i := 0; i < goroutines; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for j := 0; j < perWorker; j++ {
				if err := bus.Publish("test", j); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}

	wg.Wait()

	waitUntil(t, func() bool {
		return count.Load() == goroutines*perWorker
	})
}

func TestConcurrentSubscribeAndUnsubscribe(t *testing.T) {
	bus := New[int](128)
	defer bus.Close()

	var wg sync.WaitGroup

	for i := 0; i < 10; i++ {
		wg.Add(1)

		go func(id int) {
			defer wg.Done()

			key := "test"

			for j := 0; j < 100; j++ {
				bus.Subscribe(key, func(int) {})
				bus.Publish(key, id)
				bus.Unsubscribe(key)
			}
		}(i)
	}

	wg.Wait()
}

func TestConcurrentPublishAndClose(t *testing.T) {
	bus := New[int](10)

	var wg sync.WaitGroup

	for i := 0; i < 10; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for j := 0; j < 100; j++ {
				err := bus.Publish("test", j)
				if errors.Is(err, ErrClosed) {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}

	time.Sleep(10 * time.Millisecond)

	bus.Close()

	wg.Wait()
}

func TestNegativeCapacity(t *testing.T) {
	bus := New[int](-1)
	defer bus.Close()

	done := make(chan struct{})

	bus.Subscribe("test", func(int) {
		close(done)
	})

	if err := bus.Publish("test", 1); err != nil {
		t.Fatal(err)
	}

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publish timeout")
	}
}

func waitUntil(t *testing.T, condition func() bool) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)

	for time.Now().Before(deadline) {
		if condition() {
			return
		}

		time.Sleep(time.Millisecond)
	}

	t.Fatal("condition timeout")
}
