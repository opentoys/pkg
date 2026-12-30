package slicex

import "math/bits"

// SortFunc 对切片 x 进行原地排序，使用 less(i, j) 比较下标 i 和 j 处的元素。
// 零反射、零堆内存分配（0 allocs/op）。
func SortFunc[E any](x []E, less func(i, j int) bool) {
	n := len(x)
	if n <= 1 {
		return
	}
	limit := bits.Len(uint(n))
	pdqsortLessFunc(x, 0, n, limit, less)
}

type sortedHint int

const (
	unknownHint sortedHint = iota
	increasingHint
	decreasingHint
)

type xorshift uint64

func (r *xorshift) Next() uint64 {
	*r ^= *r << 13
	*r ^= *r >> 7
	*r ^= *r << 17
	return uint64(*r)
}

func nextPowerOfTwo(length int) uint {
	return 1 << bits.Len(uint(length))
}

func pdqsortLessFunc[E any](data []E, a, b, limit int, less func(i, j int) bool) {
	const maxInsertion = 12

	var (
		wasBalanced    = true
		wasPartitioned = true
	)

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
			reverseRangeLessFunc(data, a, b)
			pivot = (b - 1) - (pivot - a)
			hint = increasingHint
		}

		if wasBalanced && wasPartitioned && hint == increasingHint {
			if partialInsertionSortLessFunc(data, a, b, less) {
				return
			}
		}

		if a > 0 && !less(a-1, pivot) {
			mid := partitionEqualLessFunc(data, a, b, pivot, less)
			a = mid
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
	first := a
	lo := 0
	hi := b - a

	for i := (hi - 1) / 2; i >= 0; i-- {
		siftDownLessFunc(data, i, hi, first, less)
	}

	for i := hi - 1; i >= 0; i-- {
		data[first], data[first+i] = data[first+i], data[first]
		siftDownLessFunc(data, lo, i, first, less)
	}
}

func partitionLessFunc[E any](data []E, a, b, pivot int, less func(i, j int) bool) (newpivot int, alreadyPartitioned bool) {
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

func partitionEqualLessFunc[E any](data []E, a, b, pivot int, less func(i, j int) bool) (newpivot int) {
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
	const (
		maxSteps         = 5
		shortestShifting = 50
	)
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
		if i-a >= 2 {
			for j := i - 1; j >= 1; j-- {
				if !less(j, j-1) {
					break
				}
				data[j], data[j-1] = data[j-1], data[j]
			}
		}
		if b-i >= 2 {
			for j := i + 1; j < b; j++ {
				if !less(j, j-1) {
					break
				}
				data[j], data[j-1] = data[j-1], data[j]
			}
		}
	}
	return false
}

func breakPatternsLessFunc[E any](data []E, a, b int) {
	length := b - a
	if length >= 8 {
		random := xorshift(length)
		modulus := nextPowerOfTwo(length)

		for idx := a + (length/4)*2 - 1; idx <= a+(length/4)*2+1; idx++ {
			other := int(uint(random.Next()) & (modulus - 1))
			if other >= length {
				other -= length
			}
			data[idx], data[a+other] = data[a+other], data[idx]
		}
	}
}

func choosePivotLessFunc(a, b int, less func(i, j int) bool) (pivot int, hint sortedHint) {
	const (
		shortestNinther = 50
		maxSwaps        = 4 * 3
	)

	l := b - a
	var (
		swaps int
		i     = a + l/4*1
		j     = a + l/4*2
		k     = a + l/4*3
	)

	if l >= 8 {
		if l >= shortestNinther {
			i = medianAdjacentLessFunc(i, &swaps, less)
			j = medianAdjacentLessFunc(j, &swaps, less)
			k = medianAdjacentLessFunc(k, &swaps, less)
		}
		j = medianLessFunc(i, j, k, &swaps, less)
	}

	switch swaps {
	case 0:
		return j, increasingHint
	case maxSwaps:
		return j, decreasingHint
	default:
		return j, unknownHint
	}
}

func order2LessFunc(a, b int, swaps *int, less func(i, j int) bool) (int, int) {
	if less(b, a) {
		*swaps++
		return b, a
	}
	return a, b
}

func medianLessFunc(a, b, c int, swaps *int, less func(i, j int) bool) int {
	a, b = order2LessFunc(a, b, swaps, less)
	b, _ = order2LessFunc(b, c, swaps, less)
	_, b = order2LessFunc(a, b, swaps, less)
	return b
}

func medianAdjacentLessFunc(a int, swaps *int, less func(i, j int) bool) int {
	return medianLessFunc(a-1, a, a+1, swaps, less)
}

func reverseRangeLessFunc[E any](data []E, a, b int) {
	i := a
	j := b - 1
	for i < j {
		data[i], data[j] = data[j], data[i]
		i++
		j--
	}
}
