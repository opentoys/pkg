package slicex

import (
	"math/rand"
	"slices"
	"sort"
	"testing"
)

func TestSortFunc_EdgeCases(t *testing.T) {
	// 1. 空切片与 nil 切片
	var nilSlice []int
	SortFunc(nilSlice, func(i, j int) bool { return nilSlice[i] < nilSlice[j] })
	if len(nilSlice) != 0 {
		t.Fatalf("expected empty slice, got %v", nilSlice)
	}

	emptySlice := []int{}
	SortFunc(emptySlice, func(i, j int) bool { return emptySlice[i] < emptySlice[j] })
	if len(emptySlice) != 0 {
		t.Fatalf("expected empty slice, got %v", emptySlice)
	}

	// 2. 单元素切片
	single := []int{42}
	SortFunc(single, func(i, j int) bool { return single[i] < single[j] })
	if single[0] != 42 {
		t.Fatalf("expected, got %v", single)
	}

	// 3. 恰好等于插入排序阈值边界（长度 12 与 13）
	for _, n := range []int{12, 13, 50, 51} {
		data := make([]int, n)
		for i := range data {
			data[i] = n - i
		}
		SortFunc(data, func(i, j int) bool { return data[i] < data[j] })
		if !slices.IsSorted(data) {
			t.Fatalf("length %d failed to sort: %v", n, data)
		}
	}
}

func TestSortFunc_Patterns(t *testing.T) {
	const size = 2000

	tests := []struct {
		name string
		gen  func() []int
	}{
		{
			name: "已正序（触发 increasingHint 优化）",
			gen: func() []int {
				s := make([]int, size)
				for i := range s {
					s[i] = i
				}
				return s
			},
		},
		{
			name: "完全逆序（触发 decreasingHint 翻转）",
			gen: func() []int {
				s := make([]int, size)
				for i := range s {
					s[i] = size - i
				}
				return s
			},
		},
		{
			name: "全部元素相同（触发 partitionEqual）",
			gen: func() []int {
				s := make([]int, size)
				for i := range s {
					s[i] = 7
				}
				return s
			},
		},
		{
			name: "只有少量不同值（大量重复元素）",
			gen: func() []int {
				rng := rand.New(rand.NewSource(42))
				s := make([]int, size)
				for i := range s {
					s[i] = rng.Intn(5)
				}
				return s
			},
		},
		{
			name: "风琴管分布（先升后降，极端快排对抗数据）",
			gen: func() []int {
				s := make([]int, size)
				mid := size / 2
				for i := 0; i < mid; i++ {
					s[i] = i
				}
				for i := mid; i < size; i++ {
					s[i] = size - i
				}
				return s
			},
		},
		{
			name: "纯随机分布",
			gen: func() []int {
				rng := rand.New(rand.NewSource(99))
				s := make([]int, size)
				for i := range s {
					s[i] = rng.Intn(100000)
				}
				return s
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.gen()
			want := slices.Clone(got)

			SortFunc(got, func(i, j int) bool {
				return got[i] < got[j]
			})
			slices.Sort(want)

			if !slices.Equal(got, want) {
				t.Fatalf("case %s mismatch", tc.name)
			}
		})
	}
}

func TestSortFunc_Struct(t *testing.T) {
	type User struct {
		Name string
		Age  int
	}

	users := []User{
		{Name: "Charlie", Age: 30},
		{Name: "Alice", Age: 25},
		{Name: "Bob", Age: 25},
		{Name: "David", Age: 40},
	}

	// 按 Age 升序，Age 相同按 Name 字典序升序
	SortFunc(users, func(i, j int) bool {
		if users[i].Age != users[j].Age {
			return users[i].Age < users[j].Age
		}
		return users[i].Name < users[j].Name
	})

	want := []User{
		{Name: "Alice", Age: 25},
		{Name: "Bob", Age: 25},
		{Name: "Charlie", Age: 30},
		{Name: "David", Age: 40},
	}

	if !slices.Equal(users, want) {
		t.Fatalf("got %+v, want %+v", users, want)
	}
}

// TestSortFunc_ZeroAllocs 严格断言每次调用分配次数为 0
func TestSortFunc_ZeroAllocs(t *testing.T) {
	data := make([]int, 100)
	allocs := testing.AllocsPerRun(1000, func() {
		for i := range data {
			data[i] = 100 - i
		}
		SortFunc(data, func(i, j int) bool {
			return data[i] < data[j]
		})
	})

	if allocs != 0 {
		t.Fatalf("expected 0 heap allocations, got %.2f allocs/op", allocs)
	}
}

// Benchmark 对比：自定义零分配 SortFunc vs 标准库 sort.Slice
func BenchmarkSortFunc_vs_StdSlice(b *testing.B) {
	const n = 1000
	base := make([]int, n)
	rng := rand.New(rand.NewSource(123))
	for i := range base {
		base[i] = rng.Intn(10000)
	}
	work := make([]int, n)

	b.Run("Custom_SortFunc", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			copy(work, base)
			SortFunc(work, func(i, j int) bool {
				return work[i] < work[j]
			})
		}
	})

	b.Run("Std_sort.Slice", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			copy(work, base)
			sort.Slice(work, func(i, j int) bool {
				return work[i] < work[j]
			})
		}
	})
}
