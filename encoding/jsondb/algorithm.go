package jsondb

import (
	"cmp"
	"math/bits"
	"sort"
)

// bitmap uses sparse array containers and switches dense containers to bitmaps.
type bitmap struct{ chunks map[uint16]*bitmapContainer }

type bitmapContainer struct {
	array []uint16
	words []uint64
}

func newBitmap() *bitmap { return &bitmap{chunks: map[uint16]*bitmapContainer{}} }

func (b *bitmap) add(n uint32) {
	hi, lo := uint16(n>>16), uint16(n)
	c := b.chunks[hi]
	if c == nil {
		c = &bitmapContainer{}
		b.chunks[hi] = c
	}
	if c.words != nil {
		c.words[lo>>6] |= uint64(1) << (lo & 63)
		return
	}
	p := sort.Search(len(c.array), func(i int) bool { return c.array[i] >= lo })
	if p < len(c.array) && c.array[p] == lo {
		return
	}
	c.array = append(c.array, 0)
	copy(c.array[p+1:], c.array[p:])
	c.array[p] = lo
	if len(c.array) > 4096 {
		c.words = make([]uint64, 1024)
		for _, x := range c.array {
			c.words[x>>6] |= uint64(1) << (x & 63)
		}
		c.array = nil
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

func (b *bitmap) remove(n uint32) {
	hi, lo := uint16(n>>16), uint16(n)
	c := b.chunks[hi]
	if c == nil {
		return
	}
	if c.words != nil {
		c.words[lo>>6] &^= uint64(1) << (lo & 63)
		return
	}
	p := sort.Search(len(c.array), func(i int) bool { return c.array[i] >= lo })
	if p < len(c.array) && c.array[p] == lo {
		c.array = append(c.array[:p], c.array[p+1:]...)
		if len(c.array) == 0 {
			delete(b.chunks, hi)
		}
	}
}

func (b *bitmap) each(fn func(uint32)) {
	for hi, c := range b.chunks {
		if c.words == nil {
			for _, lo := range c.array {
				fn(uint32(hi)<<16 | uint32(lo))
			}
			continue
		}
		for i, w := range c.words {
			for w != 0 {
				bit := bits.TrailingZeros64(w)
				fn(uint32(hi)<<16 | uint32(i*64+bit))
				w &= w - 1
			}
		}
	}
}

func (b *bitmap) union(other *bitmap) { other.each(b.add) }

func (b *bitmap) intersect(other *bitmap) *bitmap {
	out := newBitmap()
	b.each(func(n uint32) {
		if other.contains(n) {
			out.add(n)
		}
	})
	return out
}

const skipLevels = 16

type skipNode[T cmp.Ordered] struct {
	key    T
	values *bitmap
	next   [skipLevels]*skipNode[T]
}

type skipList[T cmp.Ordered] struct {
	head skipNode[T]
	seed uint32
}

func (s *skipList[T]) insert(key T, id uint32) bool {
	var prev [skipLevels]*skipNode[T]
	cur := &s.head
	for level := skipLevels - 1; level >= 0; level-- {
		for cur.next[level] != nil && cmp.Compare(cur.next[level].key, key) < 0 {
			cur = cur.next[level]
		}
		prev[level] = cur
	}
	cur = cur.next[0]
	if cur != nil && cmp.Compare(cur.key, key) == 0 {
		cur.values.add(id)
		return false
	}
	if s.seed == 0 {
		s.seed = 0x9e3779b9
	}
	s.seed ^= s.seed << 13
	s.seed ^= s.seed >> 17
	s.seed ^= s.seed << 5
	x := s.seed
	height := 1
	for height < skipLevels && x&1 == 0 {
		height++
		x >>= 1
	}
	n := &skipNode[T]{key: key, values: newBitmap()}
	n.values.add(id)
	for i := 0; i < height; i++ {
		n.next[i] = prev[i].next[i]
		prev[i].next[i] = n
	}
	return true
}

func (s *skipList[T]) remove(key T, id uint32) {
	var prev [skipLevels]*skipNode[T]
	cur := &s.head
	for level := skipLevels - 1; level >= 0; level-- {
		for cur.next[level] != nil && cmp.Compare(cur.next[level].key, key) < 0 {
			cur = cur.next[level]
		}
		prev[level] = cur
	}
	n := cur.next[0]
	if n == nil || cmp.Compare(n.key, key) != 0 {
		return
	}
	n.values.remove(id)
	empty := true
	n.values.each(func(uint32) { empty = false })
	if empty {
		for i := 0; i < skipLevels; i++ {
			if prev[i].next[i] == n {
				prev[i].next[i] = n.next[i]
			}
		}
	}
}

func (s *skipList[T]) lookup(op string, value T) *bitmap {
	out := newBitmap()
	cur := &s.head
	if op == OpEq || op == OpGt || op == OpGte {
		for level := skipLevels - 1; level >= 0; level-- {
			for cur.next[level] != nil && cmp.Compare(cur.next[level].key, value) < 0 {
				cur = cur.next[level]
			}
		}
	}
	for n := cur.next[0]; n != nil; n = n.next[0] {
		order := cmp.Compare(n.key, value)
		if (op == OpEq && order == 0) || (op == OpGt && order > 0) || (op == OpGte && order >= 0) || (op == OpLt && order < 0) || (op == OpLte && order <= 0) {
			out.union(n.values)
		}
		if (op == OpEq && order >= 0) || (op == OpLt && order >= 0) || (op == OpLte && order > 0) {
			break
		}
	}
	return out
}
