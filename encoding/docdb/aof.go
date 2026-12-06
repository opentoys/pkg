package docdb

import (
	"context"
	"errors"
	"sort"
)

type aofOperation struct {
	Collection string
	ID         string
	Row        []byte `json:",omitempty"`
	Insert     bool   `json:",omitempty"`
	Delete     bool   `json:",omitempty"`
}
type aofBatch struct {
	Schema     *schemaChange  `json:",omitempty"`
	Operations []aofOperation `json:",omitempty"`
}

func (db *DB) commitPending(ctx context.Context, pending map[string]map[string][]byte) error {
	batch := aofBatch{}
	states := make(map[string]*collectionState, len(pending))
	var liveDelta int64
	names := make([]string, 0, len(pending))
	for name := range pending {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		db.registryMu.RLock()
		s := db.data[name]
		db.registryMu.RUnlock()
		states[name] = s
		if err := s.checkPending(pending[name]); err != nil {
			return err
		}
		ids := make([]string, 0, len(pending[name]))
		for id := range pending[name] {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			row := pending[name][id]
			old := s.rows[id]
			if row == nil && old == nil {
				continue
			}
			batch.Operations = append(batch.Operations, aofOperation{Collection: name, ID: id, Row: row, Insert: old == nil, Delete: row == nil})
			liveDelta += int64(len(row)-len(old)) * 4 / 3
			if old == nil {
				liveDelta += int64(len(id) + 8)
			}
			if row == nil {
				liveDelta -= int64(len(id) + 8)
			}
		}
	}
	if err := db.commitMu.LockContext(ctx); err != nil {
		return err
	}
	defer db.commitMu.Unlock()
	if err := db.check(); err != nil {
		return err
	}
	if len(batch.Operations) == 0 {
		return checkContext(ctx)
	}
	n, err := db.appendBatch(ctx, batch)
	if err != nil {
		return err
	}
	for name, rows := range pending {
		states[name].publish(rows)
	}
	db.finishWrite(n, max(db.live+liveDelta, 0))
	return nil
}
func (db *DB) replayBatch(batch aofBatch) error {
	if batch.Schema != nil {
		if len(batch.Operations) != 0 {
			return errors.New("docdb: mixed schema and data batch")
		}
		ch := *batch.Schema
		if ch.Create == nil && len(ch.Fields) == 0 && ch.Index == nil || ch.Create != nil && (len(ch.Fields) != 0 || ch.Index != nil) || len(ch.Fields) > 0 && ch.Index != nil {
			return errors.New("docdb: invalid schema log")
		}
		s, err := changeDefinition(db.data[ch.Name], ch)
		if err != nil {
			return err
		}
		db.data[ch.Name] = s
		return nil
	}
	pending := map[string]map[string][]byte{}
	for _, op := range batch.Operations {
		c := db.data[op.Collection]
		if c == nil || !validID(op.ID) {
			return errors.New("docdb: unknown log collection or ID")
		}
		if pending[op.Collection] == nil {
			pending[op.Collection] = map[string][]byte{}
		}
		if _, has := pending[op.Collection][op.ID]; has {
			return errors.New("docdb: duplicate log operation")
		}
		old := c.rows[op.ID]
		if op.Delete {
			if op.Insert || op.Row != nil || old == nil {
				return errors.New("docdb: invalid log delete")
			}
		} else {
			if op.Row == nil || op.Insert != (old == nil) {
				return errors.New("docdb: invalid log row operation")
			}
			if err := c.layout.validate(op.Row); err != nil {
				return err
			}
			v, _, err := c.layout.value(op.Row, c.layout.positions[Id]-1)
			if err != nil || v != op.ID {
				return errors.New("docdb: log row ID mismatch")
			}
		}
		pending[op.Collection][op.ID] = op.Row
	}
	for name, rows := range pending {
		if err := db.data[name].checkPending(rows); err != nil {
			return err
		}
	}
	for name, rows := range pending {
		db.data[name].publish(rows)
	}
	return nil
}
