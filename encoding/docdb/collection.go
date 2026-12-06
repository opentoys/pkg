package docdb

import (
	"context"
	"errors"
	"fmt"
	"reflect"
)

func (c *Collection) read(ctx context.Context, fn func(*collectionState) error) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if c.tx != nil {
		if err := c.txCheck(ctx); err != nil {
			return err
		}
		return fn(c.tx.db.data[c.name])
	}
	if err := c.db.mu.RLockContext(ctx); err != nil {
		return err
	}
	defer c.db.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.db.closed {
		return errors.New("docdb: closed")
	}
	c.db.registryMu.RLock()
	s := c.db.data[c.name]
	c.db.registryMu.RUnlock()
	if s == nil {
		return errors.New("docdb: collection not created")
	}
	if err := s.mu.RLockContext(ctx); err != nil {
		return err
	}
	defer s.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn(s)
}
func (c *Collection) rows(s *collectionState) rowSet {
	if c.tx != nil {
		return c.tx.view(c.name)
	}
	return rowSet{base: s.rows}
}
func (c *Collection) write(ctx context.Context, fn func(*collectionState, rowSet) (map[string][]byte, error)) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if c.tx != nil {
		if err := c.txCheck(ctx); err != nil {
			return err
		}
		s := c.tx.db.data[c.name]
		pending, err := fn(s, c.tx.view(c.name))
		if err != nil {
			return err
		}
		if err := checkContext(ctx); err != nil {
			return err
		}
		if c.tx.staged[c.name] == nil {
			c.tx.staged[c.name] = map[string][]byte{}
		}
		for id, row := range pending {
			c.tx.staged[c.name][id] = row
		}
		return nil
	}
	db := c.db
	committed := false
	defer func() {
		if committed {
			db.autoCompact()
		}
	}()
	if err := db.mu.RLockContext(ctx); err != nil {
		return err
	}
	defer db.mu.RUnlock()
	if db.closed {
		return errors.New("docdb: closed")
	}
	db.registryMu.RLock()
	s := db.data[c.name]
	db.registryMu.RUnlock()
	if s == nil {
		return errors.New("docdb: collection not created")
	}
	if err := s.mu.LockContext(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	pending, err := fn(s, rowSet{base: s.rows})
	if err != nil {
		return err
	}
	err = db.commitPending(ctx, map[string]map[string][]byte{c.name: pending})
	committed = err == nil
	return err
}
func (c *Collection) Insert(ctx context.Context, values ...any) error {
	return c.write(ctx, func(s *collectionState, rows rowSet) (map[string][]byte, error) {
		if len(values) == 0 {
			return nil, errors.New("docdb: no documents")
		}
		pending := make(map[string][]byte, len(values))
		for _, value := range values {
			d, err := s.input(value)
			if err != nil {
				return nil, err
			}
			copy := make(Map, len(d)+1)
			for k, v := range d {
				copy[k] = v
			}
			id, has := copy[Id]
			if !has {
				generated, err := newID()
				if err != nil {
					return nil, err
				}
				id = generated
				copy[Id] = id
			}
			if pointer, ok := id.(*string); ok && pointer != nil {
				id = *pointer
				copy[Id] = id
			}
			key, ok := id.(string)
			if !ok || !validID(key) {
				return nil, errors.New("docdb: _id must be a nonempty UTF-8 string")
			}
			if rows.get(key) != nil || pending[key] != nil {
				return nil, fmt.Errorf("docdb: duplicate _id %q", key)
			}
			row, err := s.layout.encode(copy)
			if err != nil {
				return nil, err
			}
			pending[key] = row
		}
		return pending, nil
	})
}
func (c *Collection) Update(ctx context.Context, filter, update Map) (int, error) {
	n := 0
	err := c.write(ctx, func(s *collectionState, rows rowSet) (map[string][]byte, error) {
		u, err := normalize(update)
		if err != nil {
			return nil, err
		}
		if u == nil || len(u.(Map)) == 0 {
			return nil, errors.New("docdb: empty update")
		}
		for k, v := range u.(Map) {
			pos := s.layout.positions[k]
			if k == Id || !validName(k) || pos == 0 {
				return nil, errors.New("docdb: invalid update field")
			}
			field := s.layout.fields[pos-1]
			set := true
			if ops, ok := v.(Map); ok {
				if len(ops) != 1 {
					return nil, errors.New("docdb: update requires one operator")
				}
				for op, arg := range ops {
					switch op {
					case OpSet:
						v = arg
					case OpUnset:
						if field.Required {
							return nil, errors.New("docdb: cannot unset required field")
						}
						set = false
					case OpInc, OpDcr:
						if _, ok := number(arg); !ok {
							return nil, errors.New("docdb: invalid increment")
						}
						if _, ok := number(reflect.Zero(scalarTypes[field.Type]).Interface()); !ok {
							return nil, errors.New("docdb: increment requires numeric field")
						}
						set = false
					default:
						return nil, errors.New("docdb: unsupported update operator")
					}
				}
			}
			if set {
				if _, err := s.layout.encodeValue(make([]byte, s.layout.size), pos-1, v, true); err != nil {
					return nil, err
				}
			}
		}

		ids, err := filtered(ctx, s, rows, filter, findOptions{}, c.operatorSnapshot(), c.tx == nil)
		if err != nil {
			return nil, err
		}
		pending := map[string][]byte{}
		for _, id := range ids {
			row, err := s.layout.update(rows.get(id), u.(Map))
			if err != nil {
				return nil, err
			}
			pending[id] = row
		}
		n = len(ids)
		return pending, nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
func (c *Collection) Delete(ctx context.Context, filter Map) (int, error) {
	n := 0
	err := c.write(ctx, func(s *collectionState, rows rowSet) (map[string][]byte, error) {
		ids, err := filtered(ctx, s, rows, filter, findOptions{}, c.operatorSnapshot(), c.tx == nil)
		if err != nil {
			return nil, err
		}
		pending := map[string][]byte{}
		for _, id := range ids {
			pending[id] = nil
		}
		n = len(ids)
		return pending, nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
