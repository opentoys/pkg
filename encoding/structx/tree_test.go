package structx

import (
	"math/rand"
	"reflect"
	"sort"
	"testing"
)

func TestOrderedTreesAgainstMap(t *testing.T) {
	for _, tc := range []struct {
		name string
		tree Tree[int, int]
	}{{"AVL", NewAVL[int, int]()}, {"RB", NewRB[int, int]()}, {"skip", NewDefaultSkiplist[int, int]()}} {
		t.Run(tc.name, func(t *testing.T) {
			tr := tc.tree
			model := map[int]int{}
			rng := rand.New(rand.NewSource(31))
			if !tr.IsEmpty() || tr.Size() != 0 {
				t.Fatal("not empty")
			}
			if _, _, ok := tr.Min(); ok {
				t.Fatal("empty min")
			}
			if _, _, ok := tr.Max(); ok {
				t.Fatal("empty max")
			}
			for step := 0; step < 1500; step++ {
				key := rng.Intn(80) - 40
				switch rng.Intn(3) {
				case 0:
					value := rng.Intn(10000)
					_, exists := model[key]
					if got := tr.Insert(key, value); got == exists {
						t.Fatalf("step %d insert %d got %v exists %v", step, key, got, exists)
					}
					model[key] = value
				case 1:
					_, exists := model[key]
					if got := tr.Delete(key); got != exists {
						t.Fatalf("step %d delete %d got %v", step, key, got)
					}
					delete(model, key)
				case 2:
					value, ok := tr.Search(key)
					want, exists := model[key]
					if ok != exists || ok && value != want {
						t.Fatalf("step %d search %d got %d %v want %d %v", step, key, value, ok, want, exists)
					}
				}
				switch tree := tr.(type) {
				case *AVLTree[int, int]:
					assertAVL(t, tree.root)
				case *RBTree[int, int]:
					if tree.root != nil && tree.root.color != rbBlack {
						t.Fatal("red root")
					}
					assertRB(t, tree.root, nil)
				}
				keys := make([]int, 0, len(model))
				for k := range model {
					keys = append(keys, k)
				}
				sort.Ints(keys)
				if tr.Size() != len(model) || tr.IsEmpty() != (len(model) == 0) || !reflect.DeepEqual(tr.Keys(), keys) {
					t.Fatalf("step %d keys=%v want=%v", step, tr.Keys(), keys)
				}
				for _, k := range keys {
					v, ok := tr.Search(k)
					if !ok || v != model[k] {
						t.Fatalf("step %d key %d got %d want %d", step, k, v, model[k])
					}
				}
				var ranged []int
				tr.Range(func(k, v int) {
					if model[k] != v {
						t.Errorf("range %d=%d", k, v)
					}
					ranged = append(ranged, k)
				})
				if len(keys) > 0 {
					min, _, ok := tr.Min()
					max, _, ok2 := tr.Max()
					if !ok || !ok2 || min != keys[0] || max != keys[len(keys)-1] || !reflect.DeepEqual(ranged, keys) {
						t.Fatalf("range %v min %d max %d", ranged, min, max)
					}
				}
			}
		})
	}
}

func TestSkipListBoundaries(t *testing.T) {
	s := NewSkiplist[int, string](0, 2)
	if s.maxLevel != defaultMaxLevel || s.p != defaultP {
		t.Fatal(s.maxLevel, s.p)
	}
	for _, k := range []int{1, 3, 5} {
		s.Insert(k, "x")
	}
	var got []int
	s.Between(3, 5, func(k int, _ string) { got = append(got, k) })
	if !reflect.DeepEqual(got, []int{3, 5}) {
		t.Fatal(got)
	}
	got = nil
	s.Between(5, 1, func(k int, _ string) { got = append(got, k) })
	if len(got) != 0 {
		t.Fatal(got)
	}
	s.Clear()
	if !s.IsEmpty() || len(s.Keys()) != 0 {
		t.Fatal(s.Keys())
	}
	if !s.Insert(2, "new") {
		t.Fatal("insert after clear")
	}
}

func assertAVL(t *testing.T, n *avlNode[int, int]) int {
	t.Helper()
	if n == nil {
		return 0
	}
	l, r := assertAVL(t, n.left), assertAVL(t, n.right)
	if l-r > 1 || r-l > 1 || n.height != max(l, r)+1 {
		t.Fatalf("invalid AVL balance key=%d", n.key)
	}
	return max(l, r) + 1
}
func assertRB(t *testing.T, n, parent *rbNode[int, int]) int {
	t.Helper()
	if n == nil {
		return 1
	}
	if n.parent != parent {
		t.Fatalf("bad parent at %d", n.key)
	}
	if n.color == rbRed && (rbIsRed(n.left) || rbIsRed(n.right)) {
		t.Fatalf("adjacent red at %d", n.key)
	}
	l, r := assertRB(t, n.left, n), assertRB(t, n.right, n)
	if l != r {
		t.Fatalf("black height at %d: %d %d", n.key, l, r)
	}
	if n.color == rbBlack {
		return l + 1
	}
	return l
}
