package jsondb

import (
	"context"
	"errors"
)

func (c *Collection) updateIncremental(ctx context.Context, filter, update Map) (int, error) {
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
	u, err := normalizeUpdate(update)
	if err != nil {
		return 0, err
	}
	idx := db.indexData[c.name]
	docs, err := filtered(db.data, c.name, filter, findOptions{}, c.operatorSnapshot(), idx)
	if err != nil {
		return 0, err
	}
	before := map[string]Map{}
	after := map[string]Map{}
	for _, doc := range docs {
		id := doc[Id].(string)
		copy := make(Map, len(doc))
		for k, v := range doc {
			copy[k] = v
		}
		if err = applyUpdate(copy, u); err != nil {
			return 0, err
		}
		before[id] = doc
		after[id] = copy
	}
	if err := checkUnique(idx, c.name, after, after); err != nil {
		return 0, err
	}
	batch := changes(state{c.name: before}, state{c.name: after}, nil, nil)
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	n, err := db.appendBatch(ctx, batch)
	if err != nil {
		return 0, err
	}
	live := estimatedLiveAfter(db.live, state{c.name: before}, state{c.name: after}, batch, db.indexDefs, db.indexDefs)
	for _, op := range batch.Operations {
		old := before[op.ID]
		number := idx.numbers[op.ID]
		removeIndexDocument(idx, old, number)
	}
	for _, op := range batch.Operations {
		d := after[op.ID]
		number := idx.numbers[op.ID]
		db.data[c.name][op.ID] = d
		addIndexDocument(idx, d, number)
	}
	db.finishWrite(n, live)
	return len(docs), nil
}
