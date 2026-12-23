package slicex_test

import (
	"slices"
	"strconv"
	"testing"

	"github.com/opentoys/pkg/slicex"
)

func TestAt(t *testing.T) {
	t.Run("int slice", func(t *testing.T) {
		tests := []struct {
			name string
			lst  []int
			idx  int
			want int
		}{
			{name: "nil slice returns zero value", lst: nil, idx: 0, want: 0},
			{name: "empty slice returns zero value", lst: []int{}, idx: -1, want: 0},
			{name: "positive index first element", lst: []int{10, 20, 30}, idx: 0, want: 10},
			{name: "positive index last element", lst: []int{10, 20, 30}, idx: 2, want: 30},
			{name: "negative index last element (-1)", lst: []int{10, 20, 30}, idx: -1, want: 30},
			{name: "negative index first element (-len)", lst: []int{10, 20, 30}, idx: -3, want: 10},
			{name: "positive index out of bounds", lst: []int{10, 20, 30}, idx: 3, want: 0},
			{name: "negative index out of bounds", lst: []int{10, 20, 30}, idx: -4, want: 0},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if got := slicex.At(tt.lst, tt.idx); got != tt.want {
					t.Errorf("At(%v, %d) = %v, want %v", tt.lst, tt.idx, got, tt.want)
				}
			})
		}
	})

	t.Run("string slice zero value on out of bounds", func(t *testing.T) {
		if got := slicex.At([]string{"a", "b"}, 5); got != "" {
			t.Errorf("At out of bounds = %q, want %q", got, "")
		}
	})
}

func TestFill(t *testing.T) {
	t.Run("nil slice returns nil", func(t *testing.T) {
		got := slicex.Fill(nil, 5)
		if got != nil {
			t.Errorf("Fill(nil, 5) = %v, want nil", got)
		}
	})

	t.Run("empty slice returns empty", func(t *testing.T) {
		got := slicex.Fill([]int{}, 5)
		if !slices.Equal(got, []int{}) {
			t.Errorf("Fill([], 5) = %v, want []", got)
		}
	})

	t.Run("modifies slice in-place and returns it", func(t *testing.T) {
		src := []int{1, 2, 3}
		got := slicex.Fill(src, 9)
		want := []int{9, 9, 9}

		if !slices.Equal(got, want) {
			t.Errorf("Fill() = %v, want %v", got, want)
		}
		// 验证原地修改行为
		if !slices.Equal(src, want) {
			t.Errorf("source slice was not mutated in-place: got %v, want %v", src, want)
		}
	})
}

func TestFilter(t *testing.T) {
	tests := []struct {
		name string
		src  []int
		fn   func(v int, i int) bool
		want []int
	}{
		{name: "nil slice returns non-nil empty slice", src: nil, fn: func(v, i int) bool { return true }, want: []int{}},
		{name: "filter even numbers", src: []int{1, 2, 3, 4, 5, 6}, fn: func(v, i int) bool { return v%2 == 0 }, want: []int{2, 4, 6}},
		{name: "filter by index", src: []int{10, 20, 30, 40}, fn: func(v, i int) bool { return i%2 == 1 }, want: []int{20, 40}},
		{name: "none matched", src: []int{1, 3, 5}, fn: func(v, i int) bool { return v > 10 }, want: []int{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := slicex.Filter(tt.src, tt.fn)
			if got == nil {
				t.Errorf("Filter() returned nil, expected non-nil empty slice")
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Filter(%v) = %v, want %v", tt.src, got, tt.want)
			}
		})
	}
}

func TestUnique(t *testing.T) {
	tests := []struct {
		name string
		lst  []int
		want []int
	}{
		{name: "nil slice returns non-nil empty slice", lst: nil, want: []int{}},
		{name: "empty slice", lst: []int{}, want: []int{}},
		{name: "already unique", lst: []int{3, 1, 2}, want: []int{3, 1, 2}},
		{name: "duplicates removed preserving first appearance order", lst: []int{3, 1, 2, 1, 3, 4, 2}, want: []int{3, 1, 2, 4}},
		{name: "all elements identical", lst: []int{7, 7, 7}, want: []int{7}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := slicex.Unique(tt.lst)
			if got == nil {
				t.Errorf("Unique() returned nil, expected non-nil slice")
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Unique(%v) = %v, want %v", tt.lst, got, tt.want)
			}
		})
	}
}

func TestUniqueBy(t *testing.T) {
	type user struct {
		id   int
		name string
	}

	t.Run("deduplicate structs by id keeping first occurrence", func(t *testing.T) {
		users := []user{
			{id: 1, name: "Alice_first"},
			{id: 2, name: "Bob"},
			{id: 1, name: "Alice_second"},
			{id: 3, name: "Charlie"},
		}
		want := []user{
			{id: 1, name: "Alice_first"},
			{id: 2, name: "Bob"},
			{id: 3, name: "Charlie"},
		}

		got := slicex.UniqueBy(users, func(cur user, index int) int {
			return cur.id
		})
		if !slices.Equal(got, want) {
			t.Errorf("UniqueBy() = %+v, want %+v", got, want)
		}
	})

	t.Run("deduplicate using index parity", func(t *testing.T) {
		lst := []string{"a", "b", "c", "d"}
		got := slicex.UniqueBy(lst, func(cur string, index int) int {
			return index % 2
		})
		want := []string{"a", "b"}
		if !slices.Equal(got, want) {
			t.Errorf("UniqueBy() = %v, want %v", got, want)
		}
	})

	t.Run("nil input returns non-nil empty slice", func(t *testing.T) {
		got := slicex.UniqueBy(nil, func(cur int, index int) int { return cur })
		if got == nil || len(got) != 0 {
			t.Errorf("UniqueBy(nil) = %v, want non-nil empty slice", got)
		}
	})
}

func TestReduce(t *testing.T) {
	t.Run("nil slice returns initial value", func(t *testing.T) {
		got := slicex.Reduce(nil, 100, func(acc, cur, idx int) int {
			return acc + cur
		})
		if got != 100 {
			t.Errorf("Reduce(nil, 100) = %d, want 100", got)
		}
	})

	t.Run("sum integers with index", func(t *testing.T) {
		// (10 + 0) + (20 + 1) + (30 + 2) = 63
		got := slicex.Reduce([]int{10, 20, 30}, 0, func(acc, cur, idx int) int {
			return acc + cur + idx
		})
		if got != 63 {
			t.Errorf("Reduce() = %d, want 63", got)
		}
	})

	t.Run("cross-type reduce int slice to string", func(t *testing.T) {
		got := slicex.Reduce([]int{1, 2, 3}, "nums:", func(acc string, cur, idx int) string {
			return acc + strconv.Itoa(cur)
		})
		if got != "nums:123" {
			t.Errorf("Reduce() = %q, want %q", got, "nums:123")
		}
	})
}

func TestMap(t *testing.T) {
	t.Run("nil slice returns non-nil empty slice", func(t *testing.T) {
		got := slicex.Map(nil, func(cur, idx int) string {
			return strconv.Itoa(cur)
		})
		if got == nil || len(got) != 0 {
			t.Errorf("Map(nil) = %v, want non-nil empty slice", got)
		}
	})

	t.Run("transform int to formatted string with index", func(t *testing.T) {
		src := []int{10, 20, 30}
		got := slicex.Map(src, func(cur, idx int) string {
			return strconv.Itoa(idx) + ":" + strconv.Itoa(cur)
		})
		want := []string{"0:10", "1:20", "2:30"}
		if !slices.Equal(got, want) {
			t.Errorf("Map() = %v, want %v", got, want)
		}
	})
}

func TestForEach(t *testing.T) {
	t.Run("nil or empty slice does not invoke callback", func(t *testing.T) {
		called := false
		slicex.ForEach(nil, func(cur, idx int) bool {
			called = true
			return false
		})
		if called {
			t.Errorf("ForEach(nil) should not invoke callback")
		}
	})

	t.Run("iterate all elements when callback returns false", func(t *testing.T) {
		var visited []int
		slicex.ForEach([]int{1, 2, 3}, func(cur, idx int) bool {
			visited = append(visited, cur*10+idx)
			return false
		})
		want := []int{10, 21, 32}
		if !slices.Equal(visited, want) {
			t.Errorf("ForEach visited = %v, want %v", visited, want)
		}
	})

	t.Run("early break when callback returns true", func(t *testing.T) {
		var visited []int
		slicex.ForEach([]int{10, 20, 30, 40}, func(cur, idx int) bool {
			visited = append(visited, cur)
			return cur == 20 // 遇到 20 时中断循环（包含 20 本身）
		})
		want := []int{10, 20}
		if !slices.Equal(visited, want) {
			t.Errorf("ForEach early break visited = %v, want %v", visited, want)
		}
	})
}
