package structx

import "cmp"

// 编译期接口断言
var _ Tree[int, int] = (*AVLTree[int, int])(nil)

type avlNode[K cmp.Ordered, V any] struct {
	key    K
	val    V
	left   *avlNode[K, V]
	right  *avlNode[K, V]
	height int
}

func (n *avlNode[K, V]) h() int {
	if n == nil {
		return 0
	}
	return n.height
}

func (n *avlNode[K, V]) updateHeight() {
	if n == nil {
		return
	}
	l, r := n.left.h(), n.right.h()
	if l > r {
		n.height = l + 1
	} else {
		n.height = r + 1
	}
}

func (n *avlNode[K, V]) balance() int {
	if n == nil {
		return 0
	}
	return n.left.h() - n.right.h()
}

func avlRightRotate[K cmp.Ordered, V any](y *avlNode[K, V]) *avlNode[K, V] {
	x := y.left
	y.left = x.right
	x.right = y
	y.updateHeight()
	x.updateHeight()
	return x
}

func avlLeftRotate[K cmp.Ordered, V any](x *avlNode[K, V]) *avlNode[K, V] {
	y := x.right
	x.right = y.left
	y.left = x
	x.updateHeight()
	y.updateHeight()
	return y
}

func avlRebalance[K cmp.Ordered, V any](n *avlNode[K, V]) *avlNode[K, V] {
	n.updateHeight()
	b := n.balance()
	if b > 1 {
		if n.left.balance() < 0 {
			n.left = avlLeftRotate(n.left)
		}
		return avlRightRotate(n)
	}
	if b < -1 {
		if n.right.balance() > 0 {
			n.right = avlRightRotate(n.right)
		}
		return avlLeftRotate(n)
	}
	return n
}

type AVLTree[K cmp.Ordered, V any] struct {
	root *avlNode[K, V]
	size int
}

func NewAVL[K cmp.Ordered, V any]() *AVLTree[K, V] {
	return &AVLTree[K, V]{}
}

func (t *AVLTree[K, V]) Size() int     { return t.size }
func (t *AVLTree[K, V]) IsEmpty() bool { return t.size == 0 }

// Insert 插入或更新键值（键存在则更新值）。
func (t *AVLTree[K, V]) Insert(key K, val V) bool {
	newRoot, inserted := avlPut(t.root, key, val)
	t.root = newRoot
	if inserted {
		t.size++
	}
	return inserted
}

func avlPut[K cmp.Ordered, V any](n *avlNode[K, V], key K, val V) (*avlNode[K, V], bool) {
	if n == nil {
		return &avlNode[K, V]{key: key, val: val, height: 1}, true
	}
	if key < n.key {
		var ins bool
		n.left, ins = avlPut(n.left, key, val)
		if !ins {
			n.val = val
			return n, false
		}
	} else if key > n.key {
		var ins bool
		n.right, ins = avlPut(n.right, key, val)
		if !ins {
			n.val = val
			return n, false
		}
	} else {
		n.val = val
		return n, false
	}
	return avlRebalance(n), true
}

func (t *AVLTree[K, V]) Search(key K) (V, bool) {
	n := t.root
	for n != nil {
		if key < n.key {
			n = n.left
		} else if key > n.key {
			n = n.right
		} else {
			return n.val, true
		}
	}
	var zero V
	return zero, false
}

func (t *AVLTree[K, V]) Delete(key K) bool {
	newRoot, removed := avlDelete(t.root, key)
	t.root = newRoot
	if removed {
		t.size--
	}
	return removed
}

func avlDelete[K cmp.Ordered, V any](n *avlNode[K, V], key K) (*avlNode[K, V], bool) {
	if n == nil {
		return nil, false
	}
	if key < n.key {
		var rem bool
		n.left, rem = avlDelete(n.left, key)
		if !rem {
			return n, false
		}
		return avlRebalance(n), true
	}
	if key > n.key {
		var rem bool
		n.right, rem = avlDelete(n.right, key)
		if !rem {
			return n, false
		}
		return avlRebalance(n), true
	}

	if n.left == nil {
		return n.right, true
	}
	if n.right == nil {
		return n.left, true
	}
	succ := n.right
	for succ.left != nil {
		succ = succ.left
	}
	n.key = succ.key
	n.val = succ.val
	var rem bool
	n.right, rem = avlDelete(n.right, succ.key)
	_ = rem
	return avlRebalance(n), true
}

func (t *AVLTree[K, V]) Min() (K, V, bool) {
	var zk K
	var zv V
	if t.root == nil {
		return zk, zv, false
	}
	n := t.root
	for n.left != nil {
		n = n.left
	}
	return n.key, n.val, true
}

func (t *AVLTree[K, V]) Max() (K, V, bool) {
	var zk K
	var zv V
	if t.root == nil {
		return zk, zv, false
	}
	n := t.root
	for n.right != nil {
		n = n.right
	}
	return n.key, n.val, true
}

func (t *AVLTree[K, V]) Keys() []K {
	keys := make([]K, 0, t.size)
	avlInOrder(t.root, func(k K, _ V) { keys = append(keys, k) })
	return keys
}

func (t *AVLTree[K, V]) Range(f func(K, V)) {
	avlInOrder(t.root, f)
}

func avlInOrder[K cmp.Ordered, V any](n *avlNode[K, V], f func(K, V)) {
	if n == nil {
		return
	}
	avlInOrder(n.left, f)
	f(n.key, n.val)
	avlInOrder(n.right, f)
}
