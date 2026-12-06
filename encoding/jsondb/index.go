package jsondb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	IndexHashTable       = "hash"
	IndexSkipTable       = "skip"
	IndexUnique          = "unique"
	IndexInvertedRoaring = "roaring"
)

type Index struct {
	Field string `json:"field"`
	Type  string `json:"type"`
}

type fieldIndex struct {
	hash    map[any]map[uint32]struct{}
	values  map[any]*bitmap
	numbers *skipList[float64]
	text    *skipList[string]
	unique  *skipList[string]
}

type collectionIndexes struct {
	ids     []string
	numbers map[string]uint32
	free    []uint32
	fields  map[string][]*fieldIndex
}

func (c *Collection) queryIndexes() *collectionIndexes {
	if c.tx == nil {
		return c.db.indexData[c.name]
	}
	return nil
}

func validIndex(i Index) bool {
	return i.Field != "" && !strings.HasPrefix(i.Field, Op) && (i.Type == IndexHashTable || i.Type == IndexSkipTable || i.Type == IndexInvertedRoaring || i.Type == IndexUnique)
}

func validateIndexes(defs map[string][]Index) error {
	for name, list := range defs {
		if name == "" {
			return errors.New("jsondb: invalid index collection")
		}
		seen := map[Index]bool{}
		for _, i := range list {
			if !validIndex(i) || seen[i] {
				return errors.New("jsondb: invalid index definition")
			}
			seen[i] = true
		}
	}
	return nil
}

func scalar(v any) bool {
	switch v.(type) {
	case nil, bool, float64, string:
		return true
	}
	return false
}

func ordered(v any) bool {
	switch v.(type) {
	case float64, string:
		return true
	}
	return false
}

func canonicalIndexValue(v any) any {
	switch x := v.(type) {
	case float64:
		if x == 0 {
			return float64(0)
		}
	case []any:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = canonicalIndexValue(v)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, v := range x {
			out[k] = canonicalIndexValue(v)
		}
		return out
	}
	return v
}

func (db *DB) buildByteIndexes(s byteState, defs map[string][]Index) (map[string]*collectionIndexes, error) {
	result := map[string]*collectionIndexes{}
	names := make(map[string]struct{}, len(s)+len(defs))
	for name := range s {
		names[name] = struct{}{}
	}
	for name := range defs {
		names[name] = struct{}{}
	}
	for name := range names {
		list := defs[name]
		docs := s[name]
		if uint64(len(docs)) > uint64(math.MaxUint32)+1 {
			return nil, errors.New("jsondb: bitmap document IDs exhausted")
		}
		c := &collectionIndexes{fields: map[string][]*fieldIndex{}, numbers: map[string]uint32{}}
		c.fields[Id] = []*fieldIndex{{numbers: &skipList[float64]{}, text: &skipList[string]{}}}
		for _, def := range list {
			if def.Field == Id && def.Type == IndexSkipTable {
				continue
			}
			idx := &fieldIndex{}
			switch def.Type {
			case IndexSkipTable, IndexUnique:
				idx.numbers = &skipList[float64]{}
				idx.text = &skipList[string]{}
				if def.Type == IndexUnique {
					idx.unique = &skipList[string]{}
				}
			case IndexInvertedRoaring:
				idx.values = map[any]*bitmap{}
			default:
				idx.hash = map[any]map[uint32]struct{}{}
			}
			c.fields[def.Field] = append(c.fields[def.Field], idx)
		}
		for id := range docs {
			c.ids = append(c.ids, id)
		}
		sort.Strings(c.ids)
		for n, id := range c.ids {
			c.numbers[id] = uint32(n)
			for field, list := range c.fields {
				value, exists, err := db.memCodec.Get(docs[id], field)
				if err != nil {
					return nil, err
				}
				if !exists {
					continue
				}
				for _, idx := range list {
					if idx.unique != nil {
						key, err := json.Marshal(canonicalIndexValue(value))
						if err != nil {
							return nil, err
						}
						if !idx.unique.insert(string(key), uint32(n)) {
							return nil, fmt.Errorf("jsondb: duplicate value for unique index %q in collection %q", field, name)
						}
					}
					if !scalar(value) {
						continue
					}
					if idx.text != nil {
						switch value := value.(type) {
						case string:
							idx.text.insert(value, uint32(n))
						case float64:
							idx.numbers.insert(value, uint32(n))
						}
						continue
					}
					if idx.hash != nil {
						if idx.hash[value] == nil {
							idx.hash[value] = map[uint32]struct{}{}
						}
						idx.hash[value][uint32(n)] = struct{}{}
						continue
					}
					b := idx.values[value]
					if b == nil {
						b = newBitmap()
						idx.values[value] = b
					}
					b.add(uint32(n))
				}
			}
		}
		result[name] = c
	}
	return result, nil
}

func (c *Collection) changeIndex(ctx context.Context, index Index, create bool) error {
	if ctx == nil {
		return errors.New("jsondb: nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.tx != nil {
		return errors.New("jsondb: index management in transaction")
	}
	if c.name == "" || !validIndex(index) {
		return errors.New("jsondb: invalid index")
	}
	c.db.mu.Lock()
	defer c.db.mu.Unlock()
	if err := c.db.check(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	defs := make(map[string][]Index, len(c.db.indexDefs)+1)
	for k, v := range c.db.indexDefs {
		defs[k] = append([]Index(nil), v...)
	}
	list := defs[c.name]
	pos := -1
	for n, i := range list {
		if i == index {
			pos = n
			break
		}
	}
	if create {
		if pos >= 0 {
			return fmt.Errorf("jsondb: index already exists: %s (%s)", index.Field, index.Type)
		}
		defs[c.name] = append(list, index)
	} else {
		if pos < 0 {
			return fmt.Errorf("jsondb: index not found: %s (%s)", index.Field, index.Type)
		}
		list = append(list[:pos], list[pos+1:]...)
		if len(list) == 0 {
			delete(defs, c.name)
		} else {
			defs[c.name] = list
		}
	}
	return c.db.commitIndexes(ctx, defs)
}

// CreateIndex creates a persistent single-field index.
func (c *Collection) CreateIndex(ctx context.Context, field, indexType string) error {
	return c.changeIndex(ctx, Index{field, indexType}, true)
}

// DropIndex removes a single-field index.
func (c *Collection) DropIndex(ctx context.Context, field, indexType string) error {
	return c.changeIndex(ctx, Index{field, indexType}, false)
}

// Indexes returns a copy of the collection's index definitions.
func (c *Collection) Indexes(ctx context.Context) ([]Index, error) {
	if c.tx != nil {
		return nil, errors.New("jsondb: index management in transaction")
	}
	var out []Index
	err := c.read(ctx, func(byteState) error { out = append([]Index{}, c.db.indexDefs[c.name]...); return nil })
	return out, err
}

type idSet map[string]struct{}

func intersectIDs(a, b idSet) idSet {
	if a == nil {
		return b
	}
	for id := range a {
		if _, ok := b[id]; !ok {
			delete(a, id)
		}
	}
	return a
}

func candidates(indexes *collectionIndexes, q Map) idSet {
	var result idSet
	for field, value := range q {
		if field == OpAnd || field == OpOr {
			branches, ok := value.([]any)
			if !ok {
				continue
			}
			var merged idSet
			complete := true
			for _, branch := range branches {
				sub, ok := branch.(map[string]any)
				if !ok {
					complete = false
					break
				}
				ids := candidates(indexes, sub)
				if ids == nil {
					if field == OpOr {
						complete = false
						break
					}
					continue
				}
				if field == OpAnd {
					merged = intersectIDs(merged, ids)
				} else {
					if merged == nil {
						merged = idSet{}
					}
					for id := range ids {
						merged[id] = struct{}{}
					}
				}
			}
			if complete && merged != nil {
				result = intersectIDs(result, merged)
			}
			continue
		}
		if strings.HasPrefix(field, Op) {
			continue
		}
		ops, ok := value.(map[string]any)
		if !ok {
			ops = Map{OpEq: value}
		} else {
			isOp := false
			for k := range ops {
				if strings.HasPrefix(k, Op) {
					isOp = true
				}
			}
			if !isOp {
				continue
			}
		}
		for op, operand := range ops {
			vals := []any{operand}
			if op == OpIn {
				var ok bool
				vals, ok = operand.([]any)
				if !ok {
					continue
				}
			} else if op != OpEq && op != OpGt && op != OpGte && op != OpLt && op != OpLte {
				continue
			}
			valid := true
			for _, v := range vals {
				if !scalar(v) {
					valid = false
				}
				if op != OpEq && op != OpIn && !ordered(v) {
					valid = false
				}
			}
			if !valid {
				continue
			}
			if indexes == nil {
				continue
			}
			for _, idx := range indexes.fields[field] {
				if idx.text == nil && op != OpEq && op != OpIn {
					continue
				}
				usable := true
				if idx.text != nil {
					for _, v := range vals {
						if !ordered(v) {
							usable = false
						}
					}
				}
				if !usable {
					continue
				}
				hits := newBitmap()
				for _, v := range vals {
					if idx.text != nil {
						lookupOp := op
						if op == OpIn {
							lookupOp = OpEq
						}
						switch v := v.(type) {
						case string:
							hits.union(idx.text.lookup(lookupOp, v))
						case float64:
							hits.union(idx.numbers.lookup(lookupOp, v))
						}
					} else if idx.hash != nil {
						for n := range idx.hash[v] {
							hits.add(n)
						}
					} else if b := idx.values[v]; b != nil {
						hits.union(b)
					}
				}
				ids := idSet{}
				hits.each(func(n uint32) { ids[indexes.ids[n]] = struct{}{} })
				result = intersectIDs(result, ids)
				break
			}
		}
	}
	return result
}

func (idx *collectionIndexes) allocate(id string) uint32 {
	var number uint32
	if len(idx.free) > 0 {
		number = idx.free[len(idx.free)-1]
		idx.free = idx.free[:len(idx.free)-1]
		idx.ids[number] = id
	} else {
		number = uint32(len(idx.ids))
		idx.ids = append(idx.ids, id)
	}
	idx.numbers[id] = number
	return number
}

func (idx *collectionIndexes) release(id string) {
	number := idx.numbers[id]
	delete(idx.numbers, id)
	idx.ids[number] = ""
	idx.free = append(idx.free, number)
}

// indexValues are prepared through Get before writing, so index publication cannot fail.
type indexValue struct {
	field     string
	indexes   []*fieldIndex
	value     any
	uniqueKey string
}
type indexValues []indexValue

func (db *DB) indexDocuments(docs map[string][]byte, idx *collectionIndexes) (map[string]indexValues, error) {
	out := make(map[string]indexValues, len(docs))
	if idx == nil {
		return out, nil
	}
	for id, b := range docs {
		if b == nil {
			continue
		}
		values := make(indexValues, 0, len(idx.fields))
		for field, list := range idx.fields {
			value, exists, err := db.memCodec.Get(b, field)
			if err != nil {
				return nil, err
			}
			if !exists {
				continue
			}
			prepared := indexValue{field: field, indexes: list, value: value}
			for _, index := range list {
				if index.unique != nil {
					encoded, err := json.Marshal(canonicalIndexValue(value))
					if err != nil {
						return nil, err
					}
					prepared.uniqueKey = string(encoded)
					break
				}
			}
			values = append(values, prepared)
		}
		out[id] = values
	}
	return out, nil
}

func checkUnique(idx *collectionIndexes, name string, after map[string]indexValues, changed idSet) error {
	if idx == nil {
		return nil
	}
	seen := map[*fieldIndex]map[string]bool{}
	for _, values := range after {
		for _, field := range values {
			for _, index := range field.indexes {
				if index.unique == nil {
					continue
				}
				key := field.uniqueKey
				if seen[index] == nil {
					seen[index] = map[string]bool{}
				}
				found := false
				index.unique.lookup(OpEq, key).each(func(n uint32) {
					if _, ok := changed[idx.ids[n]]; !ok {
						found = true
					}
				})
				if found || seen[index][key] {
					return fmt.Errorf("jsondb: duplicate value for unique index %q in collection %q", field.field, name)
				}
				seen[index][key] = true
			}
		}
	}
	return nil
}
