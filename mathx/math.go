package mathx

import (
	"cmp"
	"fmt"
	"math"
	"strconv"
)

type Number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64
}

type Int interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 | ~float32 | ~float64
}

func Abs[T Int](n T) T {
	if n < 0 {
		return -1 * n
	}
	return n
}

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

// Average 平均值
func Average[T Number](nums ...T) T {
	var sum T
	for _, v := range nums {
		sum += v
	}
	return sum / T(len(nums))
}

// Sum 求和
func Sum[T Number](nums ...T) T {
	var sum T
	for _, v := range nums {
		sum += v
	}
	return sum
}

// Between n 属于 [min, max]
func Between[T Number](value, min, max T) bool {
	if min > max {
		min, max = max, min
	}
	return value >= min && value <= max
}

// Clamp 限制数值在指定范围内
func Clamp[T Number](value, min, max T) T {
	if min > max {
		min, max = max, min
	}

	if value < min {
		return min
	}

	if value > max {
		return max
	}

	return value
}

// SplitFloat 将 float64 拆分为：去掉小数点后的整数值 (int64)、小数位数 (int8) 和 error
// 例如:
//
//	3.12   -> (312, 2, nil)
//	12.123 -> (12123, 3, nil)
//	-0.05  -> (-5, 2, nil)
//	10.0   -> (10, 0, nil)
func SplitFloat(f float64) (val int64, scale int8, err error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, 0, fmt.Errorf("invalid float value: %v", f)
	}

	// 栈上分配缓冲区，零堆内存分配
	var buf [64]byte
	b := strconv.AppendFloat(buf[:0], f, 'f', -1, 64)

	neg := false
	idx := 0
	if len(b) > 0 && b[0] == '-' {
		neg = true
		idx = 1
	}

	dotSeen := false
	for i := idx; i < len(b); i++ {
		c := b[i]
		if c == '.' {
			dotSeen = true
			continue
		}

		if dotSeen {
			scale++
		}

		d := int64(c - '0')
		if neg {
			if val < (math.MinInt64+d)/10 {
				return 0, 0, fmt.Errorf("value %v overflows int64", f)
			}
			val = val*10 - d
		} else {
			if val > (math.MaxInt64-d)/10 {
				return 0, 0, fmt.Errorf("value %v overflows int64", f)
			}
			val = val*10 + d
		}
	}

	return val, scale, nil
}
