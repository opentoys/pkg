package docdb

import (
	"context"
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
	c.db.mu.RLock()
	defer c.db.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.db.closed {
		return ErrClosed
	}
	s := c.db.data[c.name]
	if s == nil {
		return ErrCollectionNotCreated
	}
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
	db.mu.Lock()
	defer db.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if db.closed {
		return ErrClosed
	}
	s := db.data[c.name]
	if s == nil {
		return ErrCollectionNotCreated
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	pending, err := fn(s, rowSet{base: s.rows})
	if err != nil {
		return err
	}
	err = db.commitPending(ctx, map[string]map[string][]byte{c.name: pending})
	if err == nil {
		db.autoCompact(ctx)
	}
	return err
}

// Insert adds one document or a slice of documents atomically.
func (c *Collection) Insert(ctx context.Context, value any) error {
	return c.write(ctx, func(s *collectionState, rows rowSet) (map[string][]byte, error) {
		values := reflect.ValueOf(value)
		count := 1
		batch := values.IsValid() && values.Kind() == reflect.Slice
		if batch {
			count = values.Len()
		}
		if count == 0 {
			return nil, ErrNoDocuments
		}
		pending := make(map[string][]byte, count)
		for i := 0; i < count; i++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			item := value
			if batch {
				item = values.Index(i).Interface()
			}
			d, err := s.input(item)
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
				return nil, ErrIDMustBeANonemptyUTF8String
			}
			if rows.get(key) != nil || pending[key] != nil {
				return nil, withError(ErrDuplicateID, fmt.Errorf("docdb: duplicate _id %q", key))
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
			return nil, ErrEmptyUpdate
		}
		for k, v := range u.(Map) {
			pos := s.layout.positions[k]
			if k == Id || !validName(k) || pos == 0 {
				return nil, ErrInvalidUpdateField
			}
			field := s.layout.fields[pos-1]
			set := true
			if ops, ok := v.(Map); ok {
				if len(ops) != 1 {
					return nil, ErrUpdateRequiresOneOperator
				}
				for op, arg := range ops {
					switch op {
					case OpSet:
						v = arg
					case OpUnset:
						if field.Required {
							return nil, ErrCannotUnsetRequiredField
						}
						set = false
					case OpInc, OpDcr:
						if _, ok := number(arg); !ok {
							return nil, ErrInvalidIncrement
						}
						if _, ok := number(reflect.Zero(scalarTypes[field.Type]).Interface()); !ok {
							return nil, ErrIncrementRequiresNumericField
						}
						set = false
					default:
						return nil, ErrUnsupportedUpdateOperator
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
