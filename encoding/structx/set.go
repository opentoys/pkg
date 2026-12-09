package structx

import "sync"

type Set[T comparable] struct {
	mu   sync.RWMutex
	data map[T]struct{}
}

func NewSet[T comparable]() *Set[T] {
	return &Set[T]{data: map[T]struct{}{}}
}

func (s *Set[T]) Size() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.data)
}

func (s *Set[T]) Add(v T) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[v] = struct{}{}
}

func (s *Set[T]) AddAll(ss ...T) {
	s.mu.Lock()
	defer s.mu.Unlock()
	newData := make(map[T]struct{}, len(s.data)+len(ss))
	for k := range s.data {
		newData[k] = struct{}{}
	}
	for _, v := range ss {
		newData[v] = struct{}{}
	}
	s.data = newData
}

func (s *Set[T]) Has(v T) (ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok = s.data[v]
	return
}

func (s *Set[T]) Delete(v T) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, v)
}

func (s *Set[T]) Keys() (keys []T) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys = make([]T, 0, len(s.data))
	for k := range s.data {
		keys = append(keys, k)
	}
	return
}

func (s *Set[T]) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = make(map[T]struct{})
}

// Union 返回当前集合与 other 的并集（两个集合的所有元素）。
func (s *Set[T]) Union(other *Set[T]) *Set[T] {
	s.mu.RLock()
	defer s.mu.RUnlock()
	other.mu.RLock()
	defer other.mu.RUnlock()

	result := NewSet[T]()
	for k := range s.data {
		result.data[k] = struct{}{}
	}
	for k := range other.data {
		result.data[k] = struct{}{}
	}
	return result
}

// Intersect 返回当前集合与 other 的交集（同时存在于两个集合的元素）。
func (s *Set[T]) Intersect(other *Set[T]) *Set[T] {
	s.mu.RLock()
	defer s.mu.RUnlock()
	other.mu.RLock()
	defer other.mu.RUnlock()

	result := NewSet[T]()
	// 遍历较小的集合，减少判断次数
	small, large := s.data, other.data
	if len(other.data) < len(s.data) {
		small, large = other.data, s.data
	}
	for k := range small {
		if _, ok := large[k]; ok {
			result.data[k] = struct{}{}
		}
	}
	return result
}

// Diff 返回差集：存在于当前集合、但不存在于 other 的元素。
func (s *Set[T]) Diff(other *Set[T]) *Set[T] {
	s.mu.RLock()
	defer s.mu.RUnlock()
	other.mu.RLock()
	defer other.mu.RUnlock()

	result := NewSet[T]()
	for k := range s.data {
		if _, ok := other.data[k]; !ok {
			result.data[k] = struct{}{}
		}
	}
	return result
}
