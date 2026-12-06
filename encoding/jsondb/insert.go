package jsondb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
)

func (c *Collection) insertIncremental(ctx context.Context, docs []Map) error {
	if ctx == nil {
		return errors.New("jsondb: nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.name == "" {
		return errors.New("jsondb: empty collection name")
	}
	db := c.db
	db.mu.Lock()
	defer db.mu.Unlock()
	if err := db.check(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(docs) == 0 {
		return errors.New("jsondb: no documents")
	}
	idx := db.indexData[c.name]
	if idx == nil {
		indexes, err := buildIndexes(state{c.name: map[string]Map{}}, map[string][]Index{c.name: db.indexDefs[c.name]})
		if err != nil {
			return err
		}
		idx = indexes[c.name]
	}
	if uint64(len(idx.ids))+uint64(len(docs))-uint64(min(len(idx.free), len(docs))) > uint64(math.MaxUint32)+1 {
		return errors.New("jsondb: bitmap document IDs exhausted")
	}
	pending := make(map[string]Map, len(docs))
	batch := aofBatch{}
	for _, doc := range docs {
		d, key, err := normalizeDocument(doc)
		if err != nil {
			return err
		}
		if _, ok := db.data[c.name][key]; ok {
			return fmt.Errorf("jsondb: duplicate _id %q", key)
		}
		if _, ok := pending[key]; ok {
			return fmt.Errorf("jsondb: duplicate _id %q", key)
		}

		pending[key] = d
		batch.Operations = append(batch.Operations, aofOperation{Collection: c.name, ID: key, Insert: d})
	}
	if err := checkUnique(idx, c.name, pending, nil); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	n, err := db.appendBatch(ctx, batch)
	if err != nil {
		return err
	}
	live := estimatedLiveAfter(db.live, db.data, state{c.name: pending}, batch, db.indexDefs, db.indexDefs)
	if db.data[c.name] == nil {
		db.data[c.name] = map[string]Map{}
	}
	db.indexData[c.name] = idx
	for _, op := range batch.Operations {
		d := pending[op.ID]
		number := idx.allocate(op.ID)
		db.data[c.name][op.ID] = d
		addIndexDocument(idx, d, number)
	}
	db.finishWrite(n, live)
	return nil
}

func addIndexDocument(idx *collectionIndexes, d Map, number uint32) {
	for field, list := range idx.fields {
		value, exists := d[field]
		if !exists {
			continue
		}
		for _, index := range list {
			if index.unique != nil {
				encoded, _ := json.Marshal(canonicalIndexValue(value))
				index.unique.insert(string(encoded), number)
			}
			if !scalar(value) {
				continue
			}
			if index.text != nil {
				switch value := value.(type) {
				case string:
					index.text.insert(value, number)
				case float64:
					index.numbers.insert(value, number)
				}
				continue
			}
			if index.hash != nil {
				if index.hash[value] == nil {
					index.hash[value] = map[uint32]struct{}{}
				}
				index.hash[value][number] = struct{}{}
				continue
			}
			b := index.values[value]
			if b == nil {
				b = newBitmap()
				index.values[value] = b
			}
			b.add(number)
		}
	}
}

func normalizeDocument(doc Map) (Map, string, error) {
	v, err := normalize(doc)
	if err != nil {
		return nil, "", err
	}
	d, ok := v.(map[string]any)
	if !ok || d == nil {
		return nil, "", errors.New("jsondb: invalid document")
	}
	for field := range d {
		if field == "" || strings.HasPrefix(field, Op) {
			return nil, "", errors.New("jsondb: invalid document field")
		}
	}
	id, exists := d[Id]
	if !exists {
		id, err = newID()
		if err != nil {
			return nil, "", err
		}
		d[Id] = id
	}
	key, ok := id.(string)
	if !ok || key == "" {
		return nil, "", errors.New("jsondb: _id must be a nonempty string")
	}
	return d, key, nil
}
