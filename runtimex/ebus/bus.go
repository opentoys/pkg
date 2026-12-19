package ebus

import "sync"

type EventBus[T any] struct {
	mu   sync.RWMutex
	data map[string]map[string]func(T)
}

func New[T any]() *EventBus[T] {
	return &EventBus[T]{data: make(map[string]map[string]func(T))}
}

func (s *EventBus[T]) Subscribe(key, tag string, handle func(T)) bool {
	if handle == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data[key] == nil {
		s.data[key] = make(map[string]func(T))
	}
	if _, ok := s.data[key][tag]; ok {
		return false
	}
	s.data[key][tag] = handle
	return true
}

func (s *EventBus[T]) Unsubscribe(key, tag string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data[key], tag)
	if len(s.data[key]) == 0 {
		delete(s.data, key)
	}
}

func (s *EventBus[T]) Publish(key string, msg T) {
	s.mu.RLock()
	handlers := make([]func(T), 0, len(s.data[key]))
	for _, fn := range s.data[key] {
		handlers = append(handlers, fn)
	}
	s.mu.RUnlock()
	for _, fn := range handlers {
		fn(msg)
	}
}

func (s *EventBus[T]) Count(key string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.data[key])
}
