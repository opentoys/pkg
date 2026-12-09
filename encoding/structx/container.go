package structx

import "cmp"

type Tree[K cmp.Ordered, V any] interface {
	Size() int
	Keys() []K
	Insert(K, V) bool
	Delete(K) bool
	Search(K) (V, bool)
	Min() (K, V, bool)
	Max() (K, V, bool)
	IsEmpty() bool
	Range(func(K, V))
}
