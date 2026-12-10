package structx

import (
	"fmt"
	"sort"
	"sync"
	"testing"
)

func TestMapZeroValue(t *testing.T) {
	var m Map[string, int]
	if !m.IsEmpty() || m.Size() != 0 {
		t.Fatal("new map not empty")
	}
	if _, ok := m.Search("missing"); ok {
		t.Fatal("missing key")
	}
	m.Insert("a", 1)
	m.Insert("a", 2)
	if v, ok := m.Search("a"); !ok || v != 2 || m.Size() != 1 {
		t.Fatal(v, ok, m.Size())
	}
	seen := map[string]int{}
	m.Range(func(k string, v int) { seen[k] = v })
	if len(seen) != 1 || seen["a"] != 2 {
		t.Fatal(seen)
	}
	m.Delete("missing")
	m.Delete("a")
	if !m.IsEmpty() {
		t.Fatal(m.Keys())
	}
}

func TestSetOperations(t *testing.T) {
	a, b := NewSet[int](), NewSet[int]()
	a.AddAll(1, 2, 2)
	b.AddAll(2, 3)
	assert := func(s *Set[int], want ...int) {
		t.Helper()
		got := s.Keys()
		sort.Ints(got)
		if fmt.Sprint(got) != fmt.Sprint(want) || s.Size() != len(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	assert(a, 1, 2)
	assert(a.Union(b), 1, 2, 3)
	assert(a.Intersect(b), 2)
	assert(a.Diff(b), 1)
	a.Delete(1)
	a.Delete(7)
	if a.Has(1) || !a.Has(2) {
		t.Fatal(a.Keys())
	}
	a.Clear()
	assert(a)
	a.Add(5)
	assert(a, 5)
}

func TestConcurrentMapAndSet(t *testing.T) {
	var m Map[int, int]
	s := NewSet[int]()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				k := g*100 + i
				m.Insert(k, k)
				s.Add(k)
				m.Search(k)
				s.Has(k)
			}
		}(g)
	}
	wg.Wait()
	if m.Size() != 800 || s.Size() != 800 {
		t.Fatal(m.Size(), s.Size())
	}
}

func TestBloomFilter(t *testing.T) {
	conv := func(s string) []byte { return []byte(s) }
	b := NewBloomFilter[string](100, 0.01, conv)
	if b.M() == 0 || b.K() == 0 || b.Count() != 0 || b.FalsePositiveRate() != 0 {
		t.Fatal(b)
	}
	b.Add("one")
	b.Add("one")
	if !b.Has("one") || b.Count() != 2 || b.FalsePositiveRate() <= 0 {
		t.Fatal("insert")
	}
	other := NewBloomFilter[string](100, 0.01, conv)
	other.Add("two")
	if !b.Merge(other) || !b.Has("one") || !b.Has("two") || b.Count() != 3 {
		t.Fatal("merge")
	}
	different := NewBloomFilter[string](1, 0.5, conv)
	if b.Merge(different) {
		t.Fatal("incompatible merge")
	}
	b.Clear()
	if b.Count() != 0 || b.Has("one") || b.Has("two") {
		t.Fatal("clear")
	}
	defaulted := NewBloomFilter[string](0, 0, conv)
	if defaulted.M() == 0 || defaulted.K() == 0 {
		t.Fatal("invalid defaults")
	}
}
