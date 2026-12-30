package slicex

import "sort"

func At[T any](lst []T, idx int) (v T) {
	var length = len(lst)
	if length == 0 {
		return
	}
	if idx < 0 {
		idx += length
	}
	if idx < 0 || idx >= length {
		return
	}
	return lst[idx]
}

func Fill[T any](lst []T, base T) []T {
	for k := range lst {
		lst[k] = base
	}
	return lst
}

// Filter 过滤切片
func Filter[T any](src []T, fn func(v T, i int) bool) (dst []T) {
	dst = make([]T, 0, len(src))
	for i, v := range src {
		if fn(v, i) {
			dst = append(dst, v)
		}
	}
	return
}

// Unique 切片去重，保留原始顺序
func Unique[T comparable](lst []T) []T {
	result := make([]T, 0, len(lst))
	seen := make(map[T]struct{}, len(lst))
	for _, item := range lst {
		if _, exists := seen[item]; exists {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	return result
}

// UniqueBy 根据指定 Key 去重
func UniqueBy[T any, K comparable](lst []T, fn func(cur T, index int) K) []T {
	result := make([]T, 0, len(lst))
	seen := make(map[K]struct{}, len(lst))
	for i, item := range lst {
		key := fn(item, i)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, item)
	}
	return result
}

// Reduce 数组归约
func Reduce[T any, U any](lst []T, initial U, fn func(acc U, cur T, index int) U) U {
	result := initial
	for i, item := range lst {
		result = fn(result, item, i)
	}
	return result
}

// Map 转换切片元素
func Map[T any, U any](lst []T, fn func(cur T, index int) U) []U {
	result := make([]U, 0, len(lst))
	for i, item := range lst {
		result = append(result, fn(item, i))
	}
	return result
}

// ForEach 循环
func ForEach[T any](lst []T, fn func(cur T, index int) bool) {
	for i, item := range lst {
		if fn(item, i) {
			break
		}
	}
}

func Sort[T any](lst []T, less func(i, j int) bool) {
	sort.Sort(&array[T]{data: lst, less: less})
}

type array[T any] struct {
	data []T
	less func(i, j int) bool
}

func (s *array[T]) Len() int                { return len(s.data) }
func (s *array[T]) Swap(i, j int)           { s.data[i], s.data[j] = s.data[j], s.data[i] }
func (s *array[T]) Less(i, j int) (ok bool) { return s.less(i, j) }
