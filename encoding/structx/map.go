package structx

import "sync"

var _ Tree[int, int] = (*Map[int, int])(nil)

type Map[K comparable, V any] struct {
	mu   sync.RWMutex
	data map[K]V
}

func (s *Map[K, V]) Size() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.data)
}

func (s *Map[K, V]) IsEmpty() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.data) == 0
}

func (s *Map[K, V]) Keys() (ss []K) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ss = make([]K, 0, len(s.data))
	for k := range s.data {
		ss = append(ss, k)
	}
	return
}

func (s *Map[K, V]) Max() (k K, v V, ok bool) { return }
func (s *Map[K, V]) Min() (k K, v V, ok bool) { return }

func (s *Map[K, V]) Insert(k K, v V) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		s.data = make(map[K]V)
	}
	s.data[k] = v
	return true
}

func (s *Map[K, V]) Delete(k K) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, k)
	return true
}

func (s *Map[K, V]) Search(k K) (v V, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok = s.data[k]
	return
}

func (s *Map[K, V]) Range(f func(K, V)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for k, v := range s.data {
		f(k, v)
	}
}
