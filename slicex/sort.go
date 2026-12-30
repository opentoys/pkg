package slicex

import "math/bits"

const unknownHint, increasingHint, decreasingHint = 0, 1, 2

// SortFunc 对切片 x 进行原地排序，零反射、零堆内存分配（0 allocs/op）。
func SortFunc[E any](x []E, less func(i, j int) bool) {
	if n := len(x); n > 1 {
		pdqsortLessFunc(x, 0, n, bits.Len(uint(n)), less)
	}
}

func pdqsortLessFunc[E any](data []E, a, b, limit int, less func(i, j int) bool) {
	const maxInsertion = 12
	wasBalanced, wasPartitioned := true, true

	for {
		length := b - a
		if length <= maxInsertion {
			insertionSortLessFunc(data, a, b, less)
			return
		}
		if limit == 0 {
			heapSortLessFunc(data, a, b, less)
			return
		}
		if !wasBalanced {
			breakPatternsLessFunc(data, a, b)
			limit--
		}

		pivot, hint := choosePivotLessFunc(a, b, less)
		if hint == decreasingHint {
			for i, j := a, b-1; i < j; i, j = i+1, j-1 {
				data[i], data[j] = data[j], data[i]
			}
			pivot = (b - 1) - (pivot - a)
			hint = increasingHint
		}

		if wasBalanced && wasPartitioned && hint == increasingHint {
			if partialInsertionSortLessFunc(data, a, b, less) {
				return
			}
		}

		if a > 0 && !less(a-1, pivot) {
			a = partitionEqualLessFunc(data, a, b, pivot, less)
			continue
		}

		mid, alreadyPartitioned := partitionLessFunc(data, a, b, pivot, less)
		wasPartitioned = alreadyPartitioned

		leftLen, rightLen := mid-a, b-mid
		balanceThreshold := length / 8
		if leftLen < rightLen {
			wasBalanced = leftLen >= balanceThreshold
			pdqsortLessFunc(data, a, mid, limit, less)
			a = mid + 1
		} else {
			wasBalanced = rightLen >= balanceThreshold
			pdqsortLessFunc(data, mid+1, b, limit, less)
			b = mid
		}
	}
}

func insertionSortLessFunc[E any](data []E, a, b int, less func(i, j int) bool) {
	for i := a + 1; i < b; i++ {
		for j := i; j > a && less(j, j-1); j-- {
			data[j], data[j-1] = data[j-1], data[j]
		}
	}
}

func siftDownLessFunc[E any](data []E, lo, hi, first int, less func(i, j int) bool) {
	root := lo
	for {
		child := 2*root + 1
		if child >= hi {
			break
		}
		if child+1 < hi && less(first+child, first+child+1) {
			child++
		}
		if !less(first+root, first+child) {
			return
		}
		data[first+root], data[first+child] = data[first+child], data[first+root]
		root = child
	}
}

func heapSortLessFunc[E any](data []E, a, b int, less func(i, j int) bool) {
	hi := b - a
	for i := (hi - 1) / 2; i >= 0; i-- {
		siftDownLessFunc(data, i, hi, a, less)
	}
	for i := hi - 1; i >= 0; i-- {
		data[a], data[a+i] = data[a+i], data[a]
		siftDownLessFunc(data, 0, i, a, less)
	}
}

func partitionLessFunc[E any](data []E, a, b, pivot int, less func(i, j int) bool) (int, bool) {
	data[a], data[pivot] = data[pivot], data[a]
	i, j := a+1, b-1

	for i <= j && less(i, a) {
		i++
	}
	for i <= j && !less(j, a) {
		j--
	}
	if i > j {
		data[j], data[a] = data[a], data[j]
		return j, true
	}

	data[i], data[j] = data[j], data[i]
	i++
	j--

	for {
		for i <= j && less(i, a) {
			i++
		}
		for i <= j && !less(j, a) {
			j--
		}
		if i > j {
			break
		}
		data[i], data[j] = data[j], data[i]
		i++
		j--
	}
	data[j], data[a] = data[a], data[j]
	return j, false
}

func partitionEqualLessFunc[E any](data []E, a, b, pivot int, less func(i, j int) bool) int {
	data[a], data[pivot] = data[pivot], data[a]
	i, j := a+1, b-1
	for {
		for i <= j && !less(a, i) {
			i++
		}
		for i <= j && less(a, j) {
			j--
		}
		if i > j {
			break
		}
		data[i], data[j] = data[j], data[i]
		i++
		j--
	}
	return i
}

func partialInsertionSortLessFunc[E any](data []E, a, b int, less func(i, j int) bool) bool {
	const maxSteps, shortestShifting = 5, 50
	i := a + 1
	for j := 0; j < maxSteps; j++ {
		for i < b && !less(i, i-1) {
			i++
		}
		if i == b {
			return true
		}
		if b-a < shortestShifting {
			return false
		}
		data[i], data[i-1] = data[i-1], data[i]
		for k := i - 1; i-a >= 2 && k >= 1 && less(k, k-1); k-- {
			data[k], data[k-1] = data[k-1], data[k]
		}
		for k := i + 1; b-i >= 2 && k < b && less(k, k-1); k++ {
			data[k], data[k-1] = data[k-1], data[k]
		}
	}
	return false
}

func breakPatternsLessFunc[E any](data []E, a, b int) {
	length := b - a
	if length >= 8 {
		r := uint64(length)
		modulus := uint(1) << bits.Len(uint(length))
		for idx := a + (length/4)*2 - 1; idx <= a+(length/4)*2+1; idx++ {
			r ^= r << 13
			r ^= r >> 7
			r ^= r << 17
			other := int(uint(r) & (modulus - 1))
			if other >= length {
				other -= length
			}
			data[idx], data[a+other] = data[a+other], data[idx]
		}
	}
}

func choosePivotLessFunc(a, b int, less func(i, j int) bool) (int, int) {
	l := b - a
	swaps := 0
	i, j, k := a+l/4, a+l/4*2, a+l/4*3

	if l >= 8 {
		if l >= 50 {
			i = median3(i-1, i, i+1, &swaps, less)
			j = median3(j-1, j, j+1, &swaps, less)
			k = median3(k-1, k, k+1, &swaps, less)
		}
		j = median3(i, j, k, &swaps, less)
	}

	switch swaps {
	case 0:
		return j, increasingHint
	case 12:
		return j, decreasingHint
	default:
		return j, unknownHint
	}
}

// median3 编译器会自动内联此短函数
func median3(a, b, c int, swaps *int, less func(i, j int) bool) int {
	if less(b, a) {
		*swaps++
		a, b = b, a
	}
	if less(c, b) {
		*swaps++
		b = c
	}
	if less(b, a) {
		*swaps++
		b = a
	}
	return b
}
