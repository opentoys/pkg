package jsondb

import (
	"context"
	"encoding/json"
	"errors"
)

func (c *Collection) deleteIncremental(ctx context.Context, filter Map) (int, error) {
	if ctx == nil {
		return 0, errors.New("jsondb: nil context")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if c.name == "" {
		return 0, errors.New("jsondb: empty collection name")
	}
	db := c.db
	db.mu.Lock()
	defer db.mu.Unlock()
	if err := db.check(); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	idx := db.indexData[c.name]
	docs, err := filtered(db.data, c.name, filter, findOptions{}, c.operatorSnapshot(), idx)
	if err != nil {
		return 0, err
	}
	batch := aofBatch{}
	for _, doc := range docs {
		batch.Operations = append(batch.Operations, aofOperation{Collection: c.name, ID: doc[Id].(string), Delete: true})
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	n, err := db.appendBatch(ctx, batch)
	if err != nil {
		return 0, err
	}
	live := estimatedLiveAfter(db.live, db.data, state{c.name: map[string]Map{}}, batch, db.indexDefs, db.indexDefs)
	for _, doc := range docs {
		id := doc[Id].(string)
		number := idx.numbers[id]
		removeIndexDocument(idx, doc, number)
		idx.release(id)
		delete(db.data[c.name], id)
	}
	db.finishWrite(n, live)
	return len(docs), nil
}

func removeIndexDocument(idx *collectionIndexes, doc Map, number uint32) {
	for field, list := range idx.fields {
		value, exists := doc[field]
		if !exists {
			continue
		}
		for _, index := range list {
			if index.unique != nil {
				encoded, _ := json.Marshal(canonicalIndexValue(value))
				index.unique.remove(string(encoded), number)
			}
			if !scalar(value) {
				continue
			}
			if index.text != nil {
				switch value := value.(type) {
				case string:
					index.text.remove(value, number)
				case float64:
					index.numbers.remove(value, number)
				}
				continue
			}
			if index.hash != nil {
				delete(index.hash[value], number)
				if len(index.hash[value]) == 0 {
					delete(index.hash, value)
				}
				continue
			}
			if b := index.values[value]; b != nil {
				b.remove(number)
				if b.count == 0 {
					delete(index.values, value)
				}
			}
		}
	}
}
