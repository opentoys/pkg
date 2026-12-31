package slicex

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

// FilterIndex 过滤切片
func FilterIndex[T any](src []T, fn func(i int) bool) (dst []T) {
	dst = make([]T, 0, len(src))
	for i := range src {
		if fn(i) {
			dst = append(dst, src[i])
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
	for i := range lst {
		result = fn(result, lst[i], i)
	}
	return result
}

// ReduceRight 数组归约, 从数组尾部开始
func ReduceRight[T any, U any](lst []T, initial U, fn func(acc U, cur T, index int) U) U {
	result := initial
	if len(lst) == 0 {
		return result
	}
	for i := len(lst) - 1; i >= 0; i-- {
		result = fn(result, lst[i], i)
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

// MapIndex 转换切片元素
func MapIndex[T any, U any](lst []T, fn func(index int) U) []U {
	result := make([]U, 0, len(lst))
	for i := range lst {
		result = append(result, fn(i))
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

// Some 判断符合条件的对象在 slice 中, 有一个就是 true
func Some[T any](lst []T, fn func(i int) bool) (ok bool) {
	for i := range lst {
		if fn(i) {
			return true
		}
	}
	return
}

// Every 判断符合条件的对象在 slice 中, 全部符合才为 true
func Every[T any](lst []T, fn func(i int) bool) (ok bool) {
	for i := range lst {
		if !fn(i) {
			return
		}
	}
	return true
}

func Sub[T any](lst []T, start int, end ...int) []T {
	length := len(lst)

	if start < 0 { // 1. 修正 start 边界：[0, length]
		start = 0
	} else if start > length {
		start = length
	}

	e := length // 2. 处理可选的 end 参数，默认值为 length
	if len(end) > 0 {
		e = end[0]
		if e < 0 {
			e = 0
		} else if e > length {
			e = length
		}
	}

	if start > e { // 3. JS 特性：如果 start > end，自动交换两者
		start, e = e, start
	}
	return lst[start:e]
}
