package ebus

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNew(t *testing.T) {
	bus := New[string]()

	if bus == nil {
		t.Fatal("New returned nil")
	}

	if bus.data == nil {
		t.Fatal("data map is nil")
	}

	if len(bus.data) != 0 {
		t.Fatalf("expected empty data, got %d", len(bus.data))
	}
}

func TestSubscribeAndPublish(t *testing.T) {
	bus := New[string]()

	var received string

	ok := bus.Subscribe("user", "client1", func(msg string) {
		received = msg
	})

	if !ok {
		t.Fatal("subscribe failed")
	}

	bus.Publish("user", "hello")

	if received != "hello" {
		t.Fatalf("expected hello, got %s", received)
	}

	if bus.Count("user") != 1 {
		t.Fatal("unexpected subscriber count")
	}
}

func TestMultipleSubscribers(t *testing.T) {
	bus := New[string]()

	var (
		mu       sync.Mutex
		received []string
	)

	for i := 0; i < 5; i++ {
		tag := fmt.Sprintf("client-%d", i)

		ok := bus.Subscribe("user", tag, func(msg string) {
			mu.Lock()
			received = append(received, msg)
			mu.Unlock()
		})

		if !ok {
			t.Fatalf("subscribe failed: %s", tag)
		}
	}

	bus.Publish("user", "hello")

	mu.Lock()
	defer mu.Unlock()

	if len(received) != 5 {
		t.Fatalf("expected 5 messages, got %d", len(received))
	}

	for _, msg := range received {
		if msg != "hello" {
			t.Fatalf("unexpected message: %s", msg)
		}
	}
}

func TestMultipleTopics(t *testing.T) {
	bus := New[string]()

	var userMsg, orderMsg string

	bus.Subscribe("user", "client1", func(msg string) {
		userMsg = msg
	})

	bus.Subscribe("order", "client1", func(msg string) {
		orderMsg = msg
	})

	bus.Publish("user", "user event")

	if userMsg != "user event" {
		t.Fatalf("unexpected user message: %s", userMsg)
	}

	if orderMsg != "" {
		t.Fatal("order subscriber received unexpected message")
	}

	bus.Publish("order", "order event")

	if orderMsg != "order event" {
		t.Fatalf("unexpected order message: %s", orderMsg)
	}
}

func TestDuplicateSubscribe(t *testing.T) {
	bus := New[string]()

	var count atomic.Int64

	first := bus.Subscribe("user", "client1", func(msg string) {
		count.Add(1)
	})

	second := bus.Subscribe("user", "client1", func(msg string) {
		count.Add(100)
	})

	if !first {
		t.Fatal("first subscribe failed")
	}

	if second {
		t.Fatal("duplicate subscribe should fail")
	}

	bus.Publish("user", "hello")

	if count.Load() != 1 {
		t.Fatalf("expected 1, got %d", count.Load())
	}

	if bus.Count("user") != 1 {
		t.Fatal("unexpected subscriber count")
	}
}

func TestUnsubscribe(t *testing.T) {
	bus := New[string]()

	var count atomic.Int64

	bus.Subscribe("user", "client1", func(msg string) {
		count.Add(1)
	})

	bus.Subscribe("user", "client2", func(msg string) {
		count.Add(1)
	})

	bus.Unsubscribe("user", "client1")

	if bus.Count("user") != 1 {
		t.Fatal("expected 1 subscriber")
	}

	bus.Publish("user", "hello")

	if count.Load() != 1 {
		t.Fatalf("expected 1 callback, got %d", count.Load())
	}
}

func TestUnsubscribeNonexistent(t *testing.T) {
	bus := New[string]()

	// 不存在的 Topic。
	bus.Unsubscribe("unknown", "client1")

	// 不存在的 Tag。
	bus.Subscribe("user", "client1", func(msg string) {})
	bus.Unsubscribe("user", "unknown")

	if bus.Count("user") != 1 {
		t.Fatal("unexpected subscriber count")
	}
}

func TestEmptyTopicCleanup(t *testing.T) {
	bus := New[string]()

	bus.Subscribe("user", "client1", func(msg string) {})

	bus.Unsubscribe("user", "client1")

	if bus.Count("user") != 0 {
		t.Fatal("topic should be empty")
	}

	if _, ok := bus.data["user"]; ok {
		t.Fatal("empty topic should be removed")
	}
}

func TestNilHandler(t *testing.T) {
	bus := New[string]()

	ok := bus.Subscribe("user", "client1", nil)

	if ok {
		t.Fatal("nil handler should not be accepted")
	}

	if bus.Count("user") != 0 {
		t.Fatal("nil handler should not be registered")
	}
}

func TestPublishUnknownTopic(t *testing.T) {
	bus := New[string]()

	// 发布到不存在的 Topic 不应该 panic。
	bus.Publish("unknown", "hello")

	if bus.Count("unknown") != 0 {
		t.Fatal("unexpected subscriber count")
	}
}

func TestHandlerCanUnsubscribeItself(t *testing.T) {
	bus := New[string]()

	var count atomic.Int64

	bus.Subscribe("user", "client1", func(msg string) {
		count.Add(1)
		bus.Unsubscribe("user", "client1")
	})

	done := make(chan struct{})

	go func() {
		defer close(done)
		bus.Publish("user", "hello")
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publish deadlocked when handler unsubscribed itself")
	}

	if count.Load() != 1 {
		t.Fatal("unexpected callback count")
	}

	if bus.Count("user") != 0 {
		t.Fatal("handler was not removed")
	}

	bus.Publish("user", "again")

	if count.Load() != 1 {
		t.Fatal("unsubscribed handler was called again")
	}
}

func TestHandlerCanSubscribe(t *testing.T) {
	bus := New[string]()

	var count atomic.Int64

	bus.Subscribe("user", "client1", func(msg string) {
		count.Add(1)

		bus.Subscribe("user", "client2", func(msg string) {
			count.Add(10)
		})
	})

	bus.Publish("user", "first")

	if count.Load() != 1 {
		t.Fatalf("expected 1, got %d", count.Load())
	}

	if bus.Count("user") != 2 {
		t.Fatal("new subscriber was not registered")
	}

	bus.Publish("user", "second")

	if count.Load() != 12 {
		t.Fatalf("expected 12, got %d", count.Load())
	}
}

func TestPublishSnapshot(t *testing.T) {
	bus := New[string]()

	entered := make(chan struct{})
	release := make(chan struct{})
	called := make(chan struct{})

	bus.Subscribe("user", "client1", func(msg string) {
		close(entered)
		<-release
	})

	done := make(chan struct{})

	go func() {
		defer close(done)
		bus.Publish("user", "hello")
	}()

	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("handler was not called")
	}

	// Publish 已经取得 handler 快照。
	// 此时取消订阅不应该影响正在执行的回调。
	bus.Unsubscribe("user", "client1")

	// 再注册一个新的订阅者。
	bus.Subscribe("user", "client2", func(msg string) {
		close(called)
	})

	close(release)

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publish did not finish")
	}

	// 新订阅者不应该收到已经开始的这次 Publish。
	select {
	case <-called:
		t.Fatal("new subscriber received old publish")
	default:
	}

	// 下一次 Publish 应该收到。
	bus.Publish("user", "next")

	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("new subscriber did not receive message")
	}
}

func TestUnsubscribeAndPublishConcurrent(t *testing.T) {
	bus := New[int]()

	var count atomic.Int64

	bus.Subscribe("user", "client1", func(msg int) {
		count.Add(1)
	})

	var wg sync.WaitGroup

	for i := 0; i < 10; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for j := 0; j < 100; j++ {
				bus.Publish("user", j)
			}
		}()
	}

	wg.Add(1)

	go func() {
		defer wg.Done()

		for i := 0; i < 100; i++ {
			bus.Unsubscribe("user", "client1")
			bus.Subscribe("user", "client1", func(msg int) {
				count.Add(1)
			})
		}
	}()

	wg.Wait()

	// 并发操作结束后，数据结构必须保持有效。
	if bus.Count("user") != 1 {
		t.Fatal("unexpected subscriber count")
	}
}

func TestConcurrentSubscribePublishUnsubscribe(t *testing.T) {
	bus := New[int]()

	var wg sync.WaitGroup

	const (
		goroutines = 20
		iterations = 100
	)

	for i := 0; i < goroutines; i++ {
		wg.Add(1)

		go func(id int) {
			defer wg.Done()

			tag := fmt.Sprintf("client-%d", id)

			for j := 0; j < iterations; j++ {
				bus.Subscribe("user", tag, func(msg int) {})

				bus.Publish("user", j)

				bus.Unsubscribe("user", tag)
			}
		}(i)
	}

	wg.Wait()

	if bus.Count("user") != 0 {
		t.Fatal("subscribers were not cleaned up")
	}

	if len(bus.data) != 0 {
		t.Fatal("empty topics were not cleaned up")
	}
}

func TestDifferentGenericTypes(t *testing.T) {
	t.Run("string", func(t *testing.T) {
		bus := New[string]()

		var received string

		bus.Subscribe("test", "client", func(msg string) {
			received = msg
		})

		bus.Publish("test", "hello")

		if received != "hello" {
			t.Fatalf("unexpected message: %s", received)
		}
	})

	t.Run("struct", func(t *testing.T) {
		type User struct {
			ID   int
			Name string
		}

		bus := New[User]()

		var received User

		bus.Subscribe("user", "client", func(msg User) {
			received = msg
		})

		bus.Publish("user", User{
			ID:   1,
			Name: "admin",
		})

		if received.ID != 1 || received.Name != "admin" {
			t.Fatalf("unexpected user: %+v", received)
		}
	})

	t.Run("pointer", func(t *testing.T) {
		type Message struct {
			Value string
		}

		bus := New[*Message]()

		var received *Message

		bus.Subscribe("test", "client", func(msg *Message) {
			received = msg
		})

		expected := &Message{Value: "hello"}

		bus.Publish("test", expected)

		if received != expected {
			t.Fatal("unexpected pointer")
		}
	})
}

func TestCount(t *testing.T) {
	bus := New[string]()

	if bus.Count("user") != 0 {
		t.Fatal("expected zero subscribers")
	}

	bus.Subscribe("user", "client1", func(msg string) {})
	bus.Subscribe("user", "client2", func(msg string) {})

	if bus.Count("user") != 2 {
		t.Fatal("expected two subscribers")
	}

	bus.Unsubscribe("user", "client1")

	if bus.Count("user") != 1 {
		t.Fatal("expected one subscriber")
	}

	bus.Unsubscribe("user", "client2")

	if bus.Count("user") != 0 {
		t.Fatal("expected zero subscribers")
	}
}
