package jsondb

import (
	"context"
	"errors"
	"fmt"
	"math"
)

func (tx *Tx) view(name string) byteState {
	base := tx.db.data[name]
	staged, changed := tx.staged[name]
	if !changed {
		return byteState{name: base}
	}
	docs := make(map[string][]byte, len(base)+len(staged))
	for id, d := range base {
		docs[id] = d
	}
	for id, d := range staged {
		if d == nil {
			delete(docs, id)
		} else {
			docs[id] = d
		}
	}
	return byteState{name: docs}
}
func (c *Collection) txCheck(ctx context.Context) error {
	if ctx == nil {
		return errors.New("jsondb: nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.name == "" {
		return errors.New("jsondb: empty collection name")
	}
	if !c.tx.active {
		return errors.New("jsondb: transaction closed")
	}
	return c.tx.ctx.Err()
}
func (tx *Tx) stage(name, id string, d []byte) {
	if tx.staged[name] == nil {
		tx.staged[name] = map[string][]byte{}
	}
	tx.staged[name][id] = d
}
func (c *Collection) txInsert(ctx context.Context, docs []Map) error {
	if err := c.txCheck(ctx); err != nil {
		return err
	}
	if len(docs) == 0 {
		return errors.New("jsondb: no documents")
	}
	pending := map[string][]byte{}
	for _, doc := range docs {
		d, key, err := normalizeDocument(doc)
		if err != nil {
			return err
		}
		if _, ok := pending[key]; ok {
			return fmt.Errorf("jsondb: duplicate _id %q", key)
		}
		staged, has := c.tx.staged[c.name][key]
		if (has && staged != nil) || (!has && c.tx.db.data[c.name][key] != nil) {
			return fmt.Errorf("jsondb: duplicate _id %q", key)
		}
		b, err := c.tx.db.encodeDocument(d)
		if err != nil {
			return err
		}
		pending[key] = b
	}
	if err := c.txCheck(ctx); err != nil {
		return err
	}
	for id, d := range pending {
		c.tx.stage(c.name, id, d)
	}
	return nil
}
func (c *Collection) txUpdate(ctx context.Context, filter, update Map) (int, error) {
	if err := c.txCheck(ctx); err != nil {
		return 0, err
	}
	u, err := normalizeUpdate(update)
	if err != nil {
		return 0, err
	}
	ids, err := c.tx.db.filteredBytes(c.tx.view(c.name), c.name, filter, findOptions{}, c.operatorSnapshot(), nil)
	if err != nil {
		return 0, err
	}
	pending := map[string][]byte{}
	view := c.tx.view(c.name)
	for _, id := range ids {
		d, err := c.tx.db.updateBytes(view[c.name][id], u)
		if err != nil {
			return 0, err
		}
		pending[id] = d
	}
	if err := c.txCheck(ctx); err != nil {
		return 0, err
	}
	for id, d := range pending {
		c.tx.stage(c.name, id, d)
	}
	return len(ids), nil
}
func (c *Collection) txDelete(ctx context.Context, filter Map) (int, error) {
	if err := c.txCheck(ctx); err != nil {
		return 0, err
	}
	ids, err := c.tx.db.filteredBytes(c.tx.view(c.name), c.name, filter, findOptions{}, c.operatorSnapshot(), nil)
	if err != nil {
		return 0, err
	}
	if err := c.txCheck(ctx); err != nil {
		return 0, err
	}
	for _, id := range ids {
		c.tx.stage(c.name, id, nil)
	}
	return len(ids), nil
}

func (tx *Tx) commit() error {
	db := tx.db
	before := byteState{}
	after := byteState{}
	indexes := map[string]*collectionIndexes{}
	for name, docs := range tx.staged {
		old, exists := db.data[name]
		if exists {
			before[name] = map[string][]byte{}
		}
		after[name] = map[string][]byte{}
		for id, d := range docs {
			if previous, ok := old[id]; ok {
				before[name][id] = previous
			}
			if d != nil {
				after[name][id] = d
			}
		}
		idx := db.indexData[name]
		if idx == nil {
			built, err := db.buildByteIndexes(byteState{name: map[string][]byte{}}, map[string][]Index{name: db.indexDefs[name]})
			if err != nil {
				return err
			}
			idx = built[name]
		}
		indexes[name] = idx
		added, removed := 0, 0
		for id, d := range docs {
			_, existed := old[id]
			if !existed && d != nil {
				added++
			}
			if existed && d == nil {
				removed++
			}
		}
		free := len(idx.free) + removed
		if uint64(len(idx.ids))+uint64(added)-uint64(min(free, added)) > uint64(math.MaxUint32)+1 {
			return errors.New("jsondb: bitmap document IDs exhausted")
		}
	}
	oldLogical, err := db.decodeState(before)
	if err != nil {
		return err
	}
	newLogical, err := db.decodeState(after)
	if err != nil {
		return err
	}
	oldIndex, newIndex := map[string]map[string]indexValues{}, map[string]map[string]indexValues{}
	for name := range tx.staged {
		oldIndex[name], err = db.indexDocuments(before[name], indexes[name])
		if err != nil {
			return err
		}
		newIndex[name], err = db.indexDocuments(after[name], indexes[name])
		if err != nil {
			return err
		}
		if err := checkUnique(indexes[name], name, newIndex[name], byteIDs(tx.staged[name])); err != nil {
			return err
		}
	}
	batch := changes(oldLogical, newLogical, nil, nil)

	if err := tx.ctx.Err(); err != nil {
		return err
	}
	n, err := db.appendBatch(tx.ctx, batch)
	if err != nil {
		return err
	}
	live := estimatedLiveAfter(db.live, oldLogical, newLogical, batch, db.indexDefs, db.indexDefs)
	for _, op := range batch.Operations {
		if op.ID == "" {
			continue
		}
		if d := before[op.Collection][op.ID]; d != nil {
			idx := indexes[op.Collection]
			removeIndexDocument(oldIndex[op.Collection][op.ID], idx.numbers[op.ID])
		}
	}
	for _, op := range batch.Operations {
		idx := indexes[op.Collection]
		if db.data[op.Collection] == nil {
			db.data[op.Collection] = map[string][]byte{}
		}
		db.indexData[op.Collection] = idx
		if op.ID == "" {
			continue
		}
		if op.Delete {
			idx.release(op.ID)
			delete(db.data[op.Collection], op.ID)
		}
	}
	for _, op := range batch.Operations {
		if op.ID == "" || op.Delete {
			continue
		}
		idx := indexes[op.Collection]
		number, exists := idx.numbers[op.ID]
		if !exists {
			number = idx.allocate(op.ID)
		}
		d := after[op.Collection][op.ID]
		db.data[op.Collection][op.ID] = d
		addIndexDocument(newIndex[op.Collection][op.ID], number)
	}
	db.finishWrite(n, live)
	return nil
}
