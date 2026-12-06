package docdb

import (
	"context"
	"errors"
)

// rowSet reads staged rows before the base; a nil staged row hides a deletion.
type rowSet struct{ base, staged map[string][]byte }

func (rows rowSet) get(id string) []byte {
	if row, changed := rows.staged[id]; changed {
		return row
	}
	return rows.base[id]
}
func (rows rowSet) each(visit func(string, []byte) error) error {
	for id, row := range rows.base {
		if _, changed := rows.staged[id]; changed {
			continue
		}
		if err := visit(id, row); err != nil {
			return err
		}
	}
	for id, row := range rows.staged {
		if row != nil {
			if err := visit(id, row); err != nil {
				return err
			}
		}
	}
	return nil
}
func (rows rowSet) len() int {
	n := len(rows.base)
	for id, row := range rows.staged {
		_, exists := rows.base[id]
		if exists && row == nil {
			n--
		} else if !exists && row != nil {
			n++
		}
	}
	return n
}
func (tx *Tx) view(name string) rowSet {
	return rowSet{base: tx.db.data[name].rows, staged: tx.staged[name]}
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
