package jsondb

import (
	"context"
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
	ids, err := db.filteredBytes(db.data, c.name, filter, findOptions{}, c.operatorSnapshot(), idx)
	if err != nil {
		return 0, err
	}
	beforeBytes := map[string][]byte{}
	for _, id := range ids {
		beforeBytes[id] = db.data[c.name][id]
	}
	indexed, err := db.indexDocuments(beforeBytes, idx)
	if err != nil {
		return 0, err
	}
	logical, err := db.decodeState(byteState{c.name: beforeBytes})
	if err != nil {
		return 0, err
	}
	batch := aofBatch{}
	for _, id := range ids {
		batch.Operations = append(batch.Operations, aofOperation{Collection: c.name, ID: id, Delete: true})
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	n, err := db.appendBatch(ctx, batch)
	if err != nil {
		return 0, err
	}
	live := estimatedLiveAfter(db.live, logical, state{c.name: map[string]Map{}}, batch, db.indexDefs, db.indexDefs)
	for _, id := range ids {
		number := idx.numbers[id]
		removeIndexDocument(indexed[id], number)
		idx.release(id)
		delete(db.data[c.name], id)
	}
	db.finishWrite(n, live)
	return len(ids), nil
}

func removeIndexDocument(values indexValues, number uint32) {
	for _, field := range values {
		value := field.value
		for _, index := range field.indexes {
			if index.unique != nil {
				index.unique.remove(field.uniqueKey, number)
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
