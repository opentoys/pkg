package jsondb

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

func (c *Collection) read(ctx context.Context, fn func(state) error) error {
	if ctx == nil {
		return errors.New("jsondb: nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.name == "" {
		return errors.New("jsondb: empty collection name")
	}
	if c.tx != nil {
		if !c.tx.active {
			return errors.New("jsondb: transaction closed")
		}
		if err := c.tx.ctx.Err(); err != nil {
			return err
		}
		return fn(c.tx.view(c.name))
	}
	c.db.mu.RLock()
	defer c.db.mu.RUnlock()
	if c.db.closed {
		return errors.New("jsondb: closed")
	}
	return fn(c.db.data)
}

func (c *Collection) Insert(ctx context.Context, docs ...Map) error {
	if c.tx != nil {
		return c.txInsert(ctx, docs)
	}
	return c.insertIncremental(ctx, docs)
}

func (c *Collection) Find(ctx context.Context, filter Map, projection Select) ([]Map, error) {
	query, o, err := findQuery(filter)
	if err != nil {
		return nil, err
	}
	var result []Map
	err = c.read(ctx, func(s state) error {
		indexes, e := c.indexesForState(s)
		if e != nil {
			return e
		}
		docs, e := filtered(s, c.name, query, o, c.operatorSnapshot(), indexes)
		if e != nil {
			return e
		}
		v, e := normalize(docs)
		if e != nil {
			return e
		}
		include := false
		for _, visible := range projection {
			if visible {
				include = true
				break
			}
		}
		for _, d := range v.([]any) {
			doc := d.(map[string]any)
			for field := range doc {
				visible, specified := projection[field]
				if (specified && !visible) || (include && !specified) {
					delete(doc, field)
				}
			}
			result = append(result, doc)
		}
		if result == nil {
			result = []Map{}
		}
		return nil
	})
	return result, err
}

func (c *Collection) Update(ctx context.Context, filter, update Map) (int, error) {
	if c.tx != nil {
		return c.txUpdate(ctx, filter, update)
	}
	return c.updateIncremental(ctx, filter, update)
}

func normalizeUpdate(update Map) (Map, error) {
	v, err := normalize(update)
	if err != nil {
		return nil, err
	}
	u, ok := v.(map[string]any)
	if !ok || len(u) == 0 {
		return nil, errors.New("jsondb: invalid update")
	}
	for field, value := range u {
		if field == Id || field == "" || strings.HasPrefix(field, Op) {
			return nil, errors.New("jsondb: invalid update field")
		}
		if ops, ok := value.(map[string]any); ok {
			for op, arg := range ops {
				if !strings.HasPrefix(op, Op) {
					continue
				}
				if len(ops) != 1 {
					return nil, errors.New("jsondb: update field requires one operator")
				}
				switch op {
				case OpSet, OpUnset:
				case OpInc, OpDcr:
					if _, ok := arg.(float64); !ok {
						return nil, errors.New("jsondb: $inc requires numbers")
					}
				default:
					return nil, fmt.Errorf("jsondb: unsupported update %s", op)
				}
			}
		}
	}
	return u, nil
}

func applyUpdate(d, u Map) error {
	for k, x := range u {
		if ops, ok := x.(map[string]any); ok {
			if _, ok := ops[OpUnset]; ok {
				delete(d, k)
				continue
			}
			if v, ok := ops[OpSet]; ok {
				d[k] = v
				continue
			}
			v, inc := ops[OpInc]
			if !inc {
				v, inc = ops[OpDcr]
				if inc {
					v = -v.(float64)
				}
			}
			if inc {
				old := float64(0)
				if current, ok := d[k]; ok {
					var valid bool
					old, valid = current.(float64)
					if !valid {
						return errors.New("jsondb: $inc target is not numeric")
					}
				}
				d[k] = old + v.(float64)
				continue
			}
		}
		d[k] = x
	}
	return nil
}

func (c *Collection) Delete(ctx context.Context, filter Map) (int, error) {
	if c.tx != nil {
		return c.txDelete(ctx, filter)
	}
	return c.deleteIncremental(ctx, filter)
}
