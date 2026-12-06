package jsondb

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

func (c *Collection) read(ctx context.Context, fn func(byteState) error) error {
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

func (c *Collection) Find(ctx context.Context, filter Map) ([]Map, error) {
	query, o, err := findQuery(filter)
	if err != nil {
		return nil, err
	}
	var result []Map
	err = c.read(ctx, func(s byteState) error {
		ids, e := c.database().filteredBytes(s, c.name, query, o, c.operatorSnapshot(), c.queryIndexes())
		if e != nil {
			return e
		}
		result, e = c.database().decodeDocuments(s[c.name], ids)
		if e != nil {
			return e
		}
		projection, ok := filter[OpSelect].(Select)
		include := false
		if ok {
			for _, visible := range projection {
				include = include || visible
			}
		}
		for _, doc := range result {
			for field := range doc {
				visible, specified := projection[field]
				if (specified && !visible) || (include && !specified) {
					delete(doc, field)
				}
			}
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

func (c *Collection) Delete(ctx context.Context, filter Map) (int, error) {
	if c.tx != nil {
		return c.txDelete(ctx, filter)
	}
	return c.deleteIncremental(ctx, filter)
}
