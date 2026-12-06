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
	ids, err := db.filteredBytes(db.data, c.name, filter, findOptions{}, c.operatorSnapshot(), idx)
	if err != nil {
		return 0, err
	}
	beforeBytes := map[string][]byte{}
	afterBytes := map[string][]byte{}
	for _, id := range ids {
		b, err := db.updateBytes(db.data[c.name][id], u)
		if err != nil {
			return 0, err
		}
		beforeBytes[id] = db.data[c.name][id]
		afterBytes[id] = b
	}
	before, err := db.indexDocuments(beforeBytes, idx)
	if err != nil {
		return 0, err
	}
	after, err := db.indexDocuments(afterBytes, idx)
	if err != nil {
		return 0, err
	}
	if err = checkUnique(idx, c.name, after, byteIDs(afterBytes)); err != nil {
		return 0, err
	}
	oldLogical, err := db.decodeState(byteState{c.name: beforeBytes})
	if err != nil {
		return 0, err
	}
	newLogical, err := db.decodeState(byteState{c.name: afterBytes})
	if err != nil {
		return 0, err
	}
	batch := changes(oldLogical, newLogical, nil, nil)
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	n, err := db.appendBatch(ctx, batch)
	if err != nil {
		return 0, err
	}
	live := estimatedLiveAfter(db.live, oldLogical, newLogical, batch, db.indexDefs, db.indexDefs)
	for _, op := range batch.Operations {
		old := before[op.ID]
		number := idx.numbers[op.ID]
		removeIndexDocument(old, number)
	}
	for _, op := range batch.Operations {
		d := after[op.ID]
		number := idx.numbers[op.ID]
		db.data[c.name][op.ID] = afterBytes[op.ID]
		addIndexDocument(d, number)
	}
	db.finishWrite(n, live)
	return len(ids), nil
}
