// easy eventbus
package eventbus

import (
	"errors"
	"sync"
)

var (
	ErrClosed    = errors.New("eventbus: chan closed.")
	ErrHanldeNil = errors.New("eventbus: nil handler")
)

func New[T any](cap int) *EventBus[T] {
	if cap < 0 {
		cap = 0
	}
	s := &EventBus[T]{
		queue: make(chan Data[T], cap),
		sub:   make(map[string]func(T)),
	}
	go s.init()
	return s
}

type Data[T any] struct {
	Key string
	Msg T
}

type EventBus[T any] struct {
	mu     sync.RWMutex
	queue  chan Data[T]
	sub    map[string]func(T)
	closed bool
}

func (s *EventBus[T]) init() {
	for v := range s.queue {
		if f := s.get(v.Key); f != nil {
			go invoke(f, v.Msg)
		}
	}
}

func invoke[T any](f func(T), msg T) {
	defer func() { recover() }()
	f(msg)
}

func (s *EventBus[T]) Subscribe(key string, handle func(msg T)) error {
	if handle == nil {
		return ErrHanldeNil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	s.sub[key] = handle
	return nil
}

func (s *EventBus[T]) Unsubscribe(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sub, key)
}

func (s *EventBus[T]) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.queue)
}

func (s *EventBus[T]) Publish(key string, msg T) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	s.queue <- Data[T]{Key: key, Msg: msg}
	return nil
}

func (s *EventBus[T]) get(key string) func(T) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sub[key]
}
