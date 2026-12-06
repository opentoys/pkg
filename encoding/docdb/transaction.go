package docdb

import (
	"context"
	"errors"
)

func (tx *Tx) view(name string) map[string][]byte {
	base := tx.db.data[name].rows
	staged := tx.staged[name]
	if len(staged) == 0 {
		return base
	}
	rows := make(map[string][]byte, len(base)+len(staged))
	for id, row := range base {
		rows[id] = row
	}
	for id, row := range staged {
		if row == nil {
			delete(rows, id)
		} else {
			rows[id] = row
		}
	}
	return rows
}
func (c *Collection) txCheck(ctx context.Context) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if !c.tx.active {
		return errors.New("docdb: transaction closed")
	}
	if err := c.tx.ctx.Err(); err != nil {
		return err
	}
	if c.tx.db.data[c.name] == nil {
		return errors.New("docdb: collection not created")
	}
	return nil
}
func (tx *Tx) commit() error { return tx.db.commitPending(tx.ctx, tx.staged) }
