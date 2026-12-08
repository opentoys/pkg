package docdb

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
)

const (
	IndexHashTable       = "hash"
	IndexSkipTable       = "skip"
	IndexUnique          = "unique"
	IndexInvertedRoaring = "roaring"
)

type fieldIndex struct {
	kind   string
	hash   map[string]map[uint32]struct{}
	tree   *skipList[string]
	values map[string]*bitmap
}
type collectionIndexes struct {
	fields  map[string]*fieldIndex
	ids     []string
	numbers map[string]uint32
	free    []uint32
}

func indexKey(v any) string {
	if v == nil {
		return "\x00"
	}
	x := reflect.ValueOf(v)
	var b [9]byte
	b[0] = 1
	switch x.Kind() {
	case reflect.String:
		return "\x01" + x.String()
	case reflect.Slice:
		return "\x01" + string(v.([]byte))
	case reflect.Bool:
		if x.Bool() {
			b[1] = 1
		}
		return string(b[:2])
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		binary.BigEndian.PutUint64(b[1:], uint64(x.Int())^(1<<63))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		binary.BigEndian.PutUint64(b[1:], x.Uint())
	case reflect.Float32, reflect.Float64:
		f := x.Float()
		if f == 0 {
			f = 0
		}
		n := math.Float64bits(f)
		if n>>63 != 0 {
			n = ^n
		} else {
			n ^= 1 << 63
		}
		binary.BigEndian.PutUint64(b[1:], n)
	}
	return string(b[:])
}
func buildIndexes(c *collectionState) error {
	idx := &collectionIndexes{fields: map[string]*fieldIndex{}, numbers: map[string]uint32{}}
	defs := append([]indexDef{{Id, IndexSkipTable}}, c.Indexes...)
	for _, d := range defs {
		if c.layout.positions[d.Field] == 0 || idx.fields[d.Field] != nil {
			return ErrDuplicateOrUnknownIndexField
		}
		f := &fieldIndex{kind: d.Type}
		switch d.Type {
		case IndexHashTable:
			f.hash = map[string]map[uint32]struct{}{}
		case IndexUnique, IndexSkipTable:
			f.tree = &skipList[string]{}
		case IndexInvertedRoaring:
			f.values = map[string]*bitmap{}
		default:
			return ErrInvalidIndexType
		}
		idx.fields[d.Field] = f
	}
	if uint64(len(c.rows)) > uint64(math.MaxUint32)+1 {
		return ErrIndexIDOverflow
	}
	c.indexData = idx
	for id, row := range c.rows {
		for field, i := range idx.fields {
			if i.kind != IndexUnique {
				continue
			}
			v, has, err := c.layout.value(row, c.layout.positions[field]-1)
			if err != nil {
				return err
			}
			if has && i.tree.lookup(OpEq, indexKey(v)).count != 0 {
				return withError(ErrDuplicateUniqueField, fmt.Errorf("docdb: duplicate unique field %q", field))
			}
		}
		n := idx.allocate(id)
		c.indexRow(row, n, true)
	}
	return nil
}
func (idx *collectionIndexes) allocate(id string) uint32 {
	var n uint32
	if len(idx.free) > 0 {
		n = idx.free[len(idx.free)-1]
		idx.free = idx.free[:len(idx.free)-1]
		idx.ids[n] = id
	} else {
		n = uint32(len(idx.ids))
		idx.ids = append(idx.ids, id)
	}
	idx.numbers[id] = n
	return n
}
func (idx *collectionIndexes) release(id string) {
	n := idx.numbers[id]
	delete(idx.numbers, id)
	idx.ids[n] = ""
	idx.free = append(idx.free, n)
}
func (c *collectionState) indexRow(row []byte, n uint32, add bool) {
	for field, idx := range c.indexData.fields {
		v, has, _ := c.layout.value(row, c.layout.positions[field]-1)
		if !has {
			continue
		}
		key := indexKey(v)
		if idx.tree != nil {
			if add {
				idx.tree.insert(key, n)
			} else {
				idx.tree.remove(key, n)
			}
			continue
		}
		if idx.hash != nil {
			if add {
				if idx.hash[key] == nil {
					idx.hash[key] = map[uint32]struct{}{}
				}
				idx.hash[key][n] = struct{}{}
			} else {
				delete(idx.hash[key], n)
				if len(idx.hash[key]) == 0 {
					delete(idx.hash, key)
				}
			}
			continue
		}
		if add {
			if idx.values[key] == nil {
				idx.values[key] = newBitmap()
			}
			idx.values[key].add(n)
		} else {
			b := idx.values[key]
			b.remove(n)
			if b.count == 0 {
				delete(idx.values, key)
			}
		}
	}
}
func (c *collectionState) checkPending(pending map[string][]byte) error {
	added, removed := 0, 0
	for id, row := range pending {
		_, has := c.rows[id]
		if row != nil && !has {
			added++
		}
		if row == nil && has {
			removed++
		}
	}
	idx := c.indexData
	free := len(idx.free) + removed
	if uint64(len(idx.ids))+uint64(added)-uint64(min(free, added)) > uint64(math.MaxUint32)+1 {
		return ErrIndexIDOverflow
	}
	for field, i := range idx.fields {
		if i.kind != IndexUnique {
			continue
		}
		seen := map[string]bool{}
		for _, row := range pending {
			if row == nil {
				continue
			}
			v, has, err := c.layout.value(row, c.layout.positions[field]-1)
			if err != nil {
				return err
			}
			if !has {
				continue
			}
			key := indexKey(v)
			if seen[key] {
				return withError(ErrDuplicateUniqueField, fmt.Errorf("docdb: duplicate unique field %q", field))
			}
			seen[key] = true
			conflict := false
			i.tree.lookup(OpEq, key).each(func(n uint32) {
				if _, changed := pending[idx.ids[n]]; !changed {
					conflict = true
				}
			})
			if conflict {
				return withError(ErrDuplicateUniqueField, fmt.Errorf("docdb: duplicate unique field %q", field))
			}
		}
	}
	return nil
}
func (c *collectionState) publish(pending map[string][]byte) {
	idx := c.indexData
	for id := range pending {
		if row := c.rows[id]; row != nil {
			c.indexRow(row, idx.numbers[id], false)
		}
	}
	for id, row := range pending {
		if row == nil {
			if _, has := c.rows[id]; has {
				idx.release(id)
				delete(c.rows, id)
			}
		}
	}
	for id, row := range pending {
		if row != nil {
			n, has := idx.numbers[id]
			if !has {
				n = idx.allocate(id)
			}
			c.rows[id] = row
			c.indexRow(row, n, true)
		}
	}
}
func (c *collectionState) candidates(ctx context.Context, q Map) (map[string]struct{}, error) {
	var out map[string]struct{}
	for field, want := range q {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		idx := c.indexData.fields[field]
		if idx == nil {
			continue
		}
		ops, ok := want.(Map)
		if !ok {
			ops = Map{OpEq: want}
		}
		for op, arg := range ops {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if op != OpEq && op != OpGt && op != OpGte && op != OpLt && op != OpLte {
				continue
			}
			if idx.tree == nil && op != OpEq {
				continue
			}
			v, err := exact(arg, scalarTypes[c.layout.fields[c.layout.positions[field]-1].Type])
			if err != nil {
				continue
			}
			if v == nil && op != OpEq {
				continue
			}
			key := indexKey(v)
			hits := newBitmap()
			if idx.tree != nil {
				hits, err = idx.tree.lookupContext(ctx, op, key)
				if err != nil {
					return nil, err
				}
			} else if idx.hash != nil {
				for n := range idx.hash[key] {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					hits.add(n)
				}
			} else if b := idx.values[key]; b != nil {
				hits = b
			}
			ids := map[string]struct{}{}
			var cancel error
			hits.each(func(n uint32) {
				if cancel != nil {
					return
				}
				if cancel = ctx.Err(); cancel == nil {
					ids[c.indexData.ids[n]] = struct{}{}
				}
			})
			if cancel != nil {
				return nil, cancel
			}
			if out == nil {
				out = ids
			} else {
				for id := range out {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					if _, has := ids[id]; !has {
						delete(out, id)
					}
				}
			}
		}
	}
	return out, ctx.Err()
}
