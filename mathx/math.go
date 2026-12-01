package mathx

import "cmp"

func Max[T cmp.Ordered](nums ...T) (zero T) {
	switch len(nums) {
	case 0:
		return
	case 1:
		return nums[0]
	default:
		zero = nums[0]
		for _, n := range nums {
			if n > zero {
				zero = n
			}
		}
		return zero
	}
}

func Min[T cmp.Ordered](nums ...T) (zero T) {
	switch len(nums) {
	case 0:
		return
	case 1:
		return nums[0]
	default:
		zero = nums[0]
		for _, n := range nums {
			if n < zero {
				zero = n
			}
		}
		return zero
	}
}
