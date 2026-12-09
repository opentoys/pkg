package structx

import "cmp"

var _ Tree[int, int] = (*RBTree[int, int])(nil)

type rbColor bool

const (
	rbRed   rbColor = true
	rbBlack rbColor = false
)

type rbNode[K cmp.Ordered, V any] struct {
	key    K
	val    V
	left   *rbNode[K, V]
	right  *rbNode[K, V]
	parent *rbNode[K, V]
	color  rbColor
}

type RBTree[K cmp.Ordered, V any] struct {
	root *rbNode[K, V]
	size int
}

func NewRB[K cmp.Ordered, V any]() *RBTree[K, V] {
	return &RBTree[K, V]{}
}

func (t *RBTree[K, V]) Size() int     { return t.size }
func (t *RBTree[K, V]) IsEmpty() bool { return t.size == 0 }

func (t *RBTree[K, V]) Insert(key K, val V) bool {
	var inserted bool
	t.root, inserted = rbInsert(t.root, key, val)
	if inserted {
		t.size++
	}
	t.root.color = rbBlack
	return inserted
}

func rbInsert[K cmp.Ordered, V any](root *rbNode[K, V], key K, val V) (*rbNode[K, V], bool) {
	n := root
	var parent *rbNode[K, V]
	for n != nil {
		if key < n.key {
			parent = n
			n = n.left
		} else if key > n.key {
			parent = n
			n = n.right
		} else {
			n.val = val
			return root, false
		}
	}
	node := &rbNode[K, V]{key: key, val: val, color: rbRed, parent: parent}
	if parent == nil {
		return node, true
	}
	if key < parent.key {
		parent.left = node
	} else {
		parent.right = node
	}
	return rbFixAfterInsert(root, node), true
}

func rbIsRed[K cmp.Ordered, V any](n *rbNode[K, V]) bool {
	return n != nil && n.color == rbRed
}

func rbRotateLeft[K cmp.Ordered, V any](root, x *rbNode[K, V]) *rbNode[K, V] {
	y := x.right
	x.right = y.left
	if y.left != nil {
		y.left.parent = x
	}
	y.parent = x.parent
	if x.parent == nil {
		root = y
	} else if x == x.parent.left {
		x.parent.left = y
	} else {
		x.parent.right = y
	}
	y.left = x
	x.parent = y
	return root
}

func rbRotateRight[K cmp.Ordered, V any](root, y *rbNode[K, V]) *rbNode[K, V] {
	x := y.left
	y.left = x.right
	if x.right != nil {
		x.right.parent = y
	}
	x.parent = y.parent
	if y.parent == nil {
		root = x
	} else if y == y.parent.left {
		y.parent.left = x
	} else {
		y.parent.right = x
	}
	x.right = y
	y.parent = x
	return root
}

func rbFixAfterInsert[K cmp.Ordered, V any](root *rbNode[K, V], z *rbNode[K, V]) *rbNode[K, V] {
	for z != root && rbIsRed(z.parent) {
		p := z.parent
		g := p.parent
		if p == g.left {
			u := g.right
			if rbIsRed(u) {
				g.color = rbRed
				p.color = rbBlack
				u.color = rbBlack
				z = g
			} else {
				if z == p.right {
					root = rbRotateLeft(root, p)
					z = p
					p = z.parent
				}
				p.color = rbBlack
				g.color = rbRed
				root = rbRotateRight(root, g)
				break
			}
		} else {
			u := g.left
			if rbIsRed(u) {
				g.color = rbRed
				p.color = rbBlack
				u.color = rbBlack
				z = g
			} else {
				if z == p.left {
					root = rbRotateRight(root, p)
					z = p
					p = z.parent
				}
				p.color = rbBlack
				g.color = rbRed
				root = rbRotateLeft(root, g)
				break
			}
		}
	}
	root.color = rbBlack
	return root
}

func (t *RBTree[K, V]) Search(key K) (V, bool) {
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

func (t *RBTree[K, V]) Delete(key K) (ok bool) {
	n := t.root
	for n != nil {
		if key < n.key {
			n = n.left
		} else if key > n.key {
			n = n.right
		} else {
			break
		}
	}
	if n == nil {
		return
	}
	t.root = rbDelete(t.root, n)
	t.size--
	return true
}

func rbDelete[K cmp.Ordered, V any](root *rbNode[K, V], v *rbNode[K, V]) *rbNode[K, V] {
	if v.left != nil && v.right != nil {
		s := v.right
		for s.left != nil {
			s = s.left
		}
		v.key = s.key
		v.val = s.val
		v = s
	}

	var child *rbNode[K, V]
	if v.left != nil {
		child = v.left
	} else {
		child = v.right
	}

	if v.color == rbBlack {
		if child == nil {
			root = rbFixDoubleBlack(root, v)
		} else {
			child.color = rbBlack
		}
	}

	root = rbTransplant(root, v, child)
	if child == nil && v.parent == nil {
		root = nil
	}
	return root
}

func rbTransplant[K cmp.Ordered, V any](root, u, v *rbNode[K, V]) *rbNode[K, V] {
	if u.parent == nil {
		root = v
	} else if u == u.parent.left {
		u.parent.left = v
	} else {
		u.parent.right = v
	}
	if v != nil {
		v.parent = u.parent
	}
	return root
}

func rbFixDoubleBlack[K cmp.Ordered, V any](root, x *rbNode[K, V]) *rbNode[K, V] {
	for x != root && !rbIsRed(x) {
		p := x.parent
		if x == p.left {
			sib := p.right
			if rbIsRed(sib) {
				sib.color = rbBlack
				p.color = rbRed
				root = rbRotateLeft(root, p)
				sib = p.right
			}
			if !rbIsRed(sib.left) && !rbIsRed(sib.right) {
				sib.color = rbRed
				x = p
			} else {
				if !rbIsRed(sib.right) {
					if sib.left != nil {
						sib.left.color = rbBlack
					}
					sib.color = rbRed
					root = rbRotateRight(root, sib)
					sib = p.right
				}
				sib.color = p.color
				p.color = rbBlack
				if sib.right != nil {
					sib.right.color = rbBlack
				}
				root = rbRotateLeft(root, p)
				break
			}
		} else {
			sib := p.left
			if rbIsRed(sib) {
				sib.color = rbBlack
				p.color = rbRed
				root = rbRotateRight(root, p)
				sib = p.left
			}
			if !rbIsRed(sib.right) && !rbIsRed(sib.left) {
				sib.color = rbRed
				x = p
			} else {
				if !rbIsRed(sib.left) {
					if sib.right != nil {
						sib.right.color = rbBlack
					}
					sib.color = rbRed
					root = rbRotateLeft(root, sib)
					sib = p.left
				}
				sib.color = p.color
				p.color = rbBlack
				if sib.left != nil {
					sib.left.color = rbBlack
				}
				root = rbRotateRight(root, p)
				break
			}
		}
	}
	if x != nil {
		x.color = rbBlack
	}
	root.color = rbBlack
	return root
}

func (t *RBTree[K, V]) Min() (K, V, bool) {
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

func (t *RBTree[K, V]) Max() (K, V, bool) {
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

func (t *RBTree[K, V]) Keys() []K {
	keys := make([]K, 0, t.size)
	rbInOrder(t.root, func(k K, _ V) { keys = append(keys, k) })
	return keys
}

func (t *RBTree[K, V]) Range(f func(K, V)) {
	rbInOrder(t.root, f)
}

func rbInOrder[K cmp.Ordered, V any](n *rbNode[K, V], f func(K, V)) {
	if n == nil {
		return
	}
	rbInOrder(n.left, f)
	f(n.key, n.val)
	rbInOrder(n.right, f)
}
