package structx

import (
	"cmp"
	"math/rand"
	"time"
)

// 编译期断言：SkipList 满足 Tree 接口
var _ Tree[int, int] = (*SkipList[int, int])(nil)

const (
	defaultMaxLevel = 16
	defaultP        = 0.25
)

type Item[K cmp.Ordered, V any] struct {
	Key   K
	Value V
}

type node[K cmp.Ordered, V any] struct {
	key     K
	value   V
	forward []*node[K, V]
}

type SkipList[K cmp.Ordered, V any] struct {
	head     *node[K, V]
	level    int
	length   int
	maxLevel int
	p        float64
	rng      *rand.Rand
}

func NewSkiplist[K cmp.Ordered, V any](maxLevel int, p float64) *SkipList[K, V] {
	if maxLevel <= 0 {
		maxLevel = defaultMaxLevel
	}
	if p <= 0 || p >= 1 {
		p = defaultP
	}
	return &SkipList[K, V]{
		head:     &node[K, V]{forward: make([]*node[K, V], maxLevel)},
		level:    1,
		maxLevel: maxLevel,
		p:        p,
		rng:      rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func NewDefaultSkiplist[K cmp.Ordered, V any]() *SkipList[K, V] {
	return NewSkiplist[K, V](defaultMaxLevel, defaultP)
}

func (s *SkipList[K, V]) Size() int     { return s.length }
func (s *SkipList[K, V]) IsEmpty() bool { return s.length == 0 }

func (s *SkipList[K, V]) randomLevel() int {
	level := 1
	for level < s.maxLevel && s.rng.Float64() < s.p {
		level++
	}
	return level
}

func (s *SkipList[K, V]) findPredecessors(key K) []*node[K, V] {
	update := make([]*node[K, V], s.maxLevel)
	current := s.head
	for i := s.level - 1; i >= 0; i-- {
		for current.forward[i] != nil && current.forward[i].key < key {
			current = current.forward[i]
		}
		update[i] = current
	}
	return update
}

// Search 查询
func (s *SkipList[K, V]) Search(key K) (V, bool) {
	var zero V
	current := s.head
	for i := s.level - 1; i >= 0; i-- {
		for current.forward[i] != nil && current.forward[i].key < key {
			current = current.forward[i]
		}
	}
	current = current.forward[0]
	if current != nil && current.key == key {
		return current.value, true
	}
	return zero, false
}

// Add 插入，存在则更新。返回 true 表示新增，false 表示更新。（保留 bool 语义）
func (s *SkipList[K, V]) Add(key K, value V) bool {
	update := s.findPredecessors(key)
	current := update[0].forward[0]

	if current != nil && current.key == key {
		current.value = value
		return false
	}

	newLevel := s.randomLevel()
	if newLevel > s.level {
		for i := s.level; i < newLevel; i++ {
			update[i] = s.head
		}
		s.level = newLevel
	}

	newNode := &node[K, V]{
		key:     key,
		value:   value,
		forward: make([]*node[K, V], newLevel),
	}
	for i := 0; i < newLevel; i++ {
		newNode.forward[i] = update[i].forward[i]
		update[i].forward[i] = newNode
	}

	s.length++
	return true
}

// Insert 满足 Tree 接口（无返回值），内部委托给 Add。
func (s *SkipList[K, V]) Insert(key K, value V) { s.Add(key, value) }

// Remove 删除。返回 true 表示确实删到了。（保留 bool 语义）
func (s *SkipList[K, V]) Remove(key K) bool {
	update := s.findPredecessors(key)
	current := update[0].forward[0]

	if current == nil || current.key != key {
		return false
	}

	for i := 0; i < s.level; i++ {
		if update[i].forward[i] != current {
			break
		}
		update[i].forward[i] = current.forward[i]
	}

	for s.level > 1 && s.head.forward[s.level-1] == nil {
		s.level--
	}

	s.length--
	return true
}

// Delete 满足 Tree 接口（无返回值），内部委托给 Remove。
func (s *SkipList[K, V]) Delete(key K) { s.Remove(key) }

// Between 范围查询，包含 start 和 end。（原 Range(start, end) 改名让位）
func (s *SkipList[K, V]) Between(start, end K) []Item[K, V] {
	result := make([]Item[K, V], 0)
	if start > end {
		return result
	}

	current := s.head
	for i := s.level - 1; i >= 0; i-- {
		for current.forward[i] != nil && current.forward[i].key < start {
			current = current.forward[i]
		}
	}
	current = current.forward[0]

	for current != nil && current.key <= end {
		result = append(result, Item[K, V]{Key: current.key, Value: current.value})
		current = current.forward[0]
	}
	return result
}

// Range 满足 Tree 接口：按 key 升序遍历全部元素。
func (s *SkipList[K, V]) Range(f func(K, V)) {
	for current := s.head.forward[0]; current != nil; current = current.forward[0] {
		f(current.key, current.value)
	}
}

// Keys 满足 Tree 接口：返回升序 key 列表。
func (s *SkipList[K, V]) Keys() []K {
	keys := make([]K, 0, s.length)
	for current := s.head.forward[0]; current != nil; current = current.forward[0] {
		keys = append(keys, current.key)
	}
	return keys
}

// Min 获取最小元素
func (s *SkipList[K, V]) Min() (k K, v V, ok bool) {
	current := s.head.forward[0]
	if current == nil {
		return
	}
	return current.key, current.value, true
}

// Max 获取最大元素
func (s *SkipList[K, V]) Max() (k K, v V, ok bool) {
	current := s.head
	for i := s.level - 1; i >= 0; i-- {
		for current.forward[i] != nil {
			current = current.forward[i]
		}
	}
	if current == s.head {
		return
	}
	return current.key, current.value, true
}

// Clear 清空
func (s *SkipList[K, V]) Clear() {
	s.head = &node[K, V]{forward: make([]*node[K, V], s.maxLevel)}
	s.level = 1
	s.length = 0
}
