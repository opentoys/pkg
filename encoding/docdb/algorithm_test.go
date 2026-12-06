package docdb

import (
	"math/rand"
	"sort"
	"testing"
)

func TestBitmapAndSkipRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	a, b := newBitmap(), newBitmap()
	refA, refB := map[uint32]bool{}, map[uint32]bool{}
	for i := 0; i < 15000; i++ {
		n := uint32(rng.Intn(1 << 18))
		a.add(n)
		refA[n] = true
		n = uint32(rng.Intn(1 << 18))
		b.add(n)
		refB[n] = true
	}
	for n := uint32(0); n < 5000; n++ {
		a.add(n)
		refA[n] = true
		b.add(n)
		refB[n] = true
	}
	for _, n := range []uint32{0, 4095, 65535, ^uint32(0)} {
		a.add(n)
		a.remove(n)
		delete(refA, n)
		if a.contains(n) {
			t.Fatalf("bitmap failed to remove %d", n)
		}
	}
	union := newBitmap()
	union.union(a)
	union.union(b)
	for n := uint32(0); n < 1<<18; n++ {
		if union.contains(n) != (refA[n] || refB[n]) {
			t.Fatalf("bitmap mismatch %d", n)
		}
	}
	var list skipList[float64]
	vals := make([]float64, 1000)
	for i := range vals {
		vals[i] = float64(rng.Intn(100))
		list.insert(vals[i], uint32(i))
	}
	for bound := 0; bound < 100; bound++ {
		hits := list.lookup(OpGte, float64(bound))
		for i, v := range vals {
			if hits.contains(uint32(i)) != (v >= float64(bound)) {
				t.Fatalf("skip mismatch %d %v", bound, v)
			}
		}
	}
	for i, v := range vals {
		list.remove(v, uint32(i))
	}
	if list.head.next[0] != nil {
		t.Fatal("skip list still contains removed nodes")
	}
}

func TestGenericSkipList(t *testing.T) {
	var numbers skipList[int]
	if !numbers.insert(2, 1) || numbers.insert(2, 2) || !numbers.insert(5, 3) {
		t.Fatal("insert result")
	}
	if got := numbers.lookup(OpGte, 2); !got.contains(1) || !got.contains(2) || !got.contains(3) {
		t.Fatal("integer range lookup")
	}
	numbers.remove(2, 1)
	if got := numbers.lookup(OpEq, 2); got.contains(1) || !got.contains(2) {
		t.Fatal("remove one value")
	}
	numbers.remove(2, 2)
	if numbers.lookup(OpEq, 2).contains(2) {
		t.Fatal("remove last value")
	}
	var words skipList[string]
	words.insert("a", 1)
	words.insert("b", 2)
	if got := words.lookup(OpLt, "b"); !got.contains(1) || got.contains(2) {
		t.Fatal("string range lookup")
	}
}

func (b *bitmap) contains(n uint32) bool {
	c := b.chunks[uint16(n>>16)]
	if c == nil {
		return false
	}
	lo := uint16(n)
	if c.words != nil {
		return c.words[lo>>6]&(uint64(1)<<(lo&63)) != 0
	}
	p := sort.Search(len(c.array), func(i int) bool { return c.array[i] >= lo })
	return p < len(c.array) && c.array[p] == lo
}
