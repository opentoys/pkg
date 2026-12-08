package docdb

import (
	"context"
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

type groupState struct {
	doc      Map
	counts   map[string]int64
	averages map[string]*big.Rat
}

func outputName(f SelectField) string {
	if f.Alias != "" {
		return f.Alias
	}
	return f.Field
}

func validateOptions(c *collectionState, opts findOptions) (bool, error) {
	grouped := opts.HasGroup
	groups := map[string]bool{}
	for _, field := range opts.Group {
		if c.layout.positions[field] == 0 {
			return false, withError(ErrUnknownField, fmt.Errorf("docdb: unknown field %q", field))
		}
		if groups[field] {
			return false, withError(ErrDuplicateGroupField, fmt.Errorf("docdb: duplicate group field %q", field))
		}
		groups[field] = true
	}
	names := map[string]bool{}
	for _, f := range opts.Projection {
		if f.Op != "" {
			grouped = true
		}
		if f.Field != "*" || f.Op != OpCount {
			if c.layout.positions[f.Field] == 0 {
				return false, withError(ErrUnknownField, fmt.Errorf("docdb: unknown field %q", f.Field))
			}
		}
		switch f.Op {
		case "", OpCount, OpSum, OpAvg, OpMin, OpMax:
		default:
			return false, withError(ErrUnsupportedAggregate, fmt.Errorf("docdb: unsupported aggregate %q", f.Op))
		}
		name := outputName(f)
		if !validName(name) || names[name] {
			return false, withError(ErrInvalidOrDuplicateOutputField, fmt.Errorf("docdb: invalid or duplicate output field %q", name))
		}
		names[name] = true
	}
	if grouped {
		if !opts.HasSelect {
			return false, ErrGroupedQueryRequiresSelection
		}
		for _, f := range opts.Projection {
			if f.Op == "" && !groups[f.Field] {
				return false, withError(ErrFieldMustBeGrouped, fmt.Errorf("docdb: field %q must be grouped", f.Field))
			}
		}
	}
	for _, f := range opts.Sort {
		if opts.HasSelect {
			if !names[f.Field] {
				return false, withError(ErrUnknownOutputField, fmt.Errorf("docdb: unknown output field %q", f.Field))
			}
		} else if c.layout.positions[f.Field] == 0 {
			return false, withError(ErrUnknownField, fmt.Errorf("docdb: unknown field %q", f.Field))
		}
	}
	return grouped, nil
}

func groupedDocuments(ctx context.Context, c *collectionState, rows rowSet, ids []string, opts findOptions) ([]Map, error) {
	groups := map[string]*groupState{}
	keys := []string{}
	newGroup := func(key string) *groupState {
		g := &groupState{doc: Map{}, counts: map[string]int64{}, averages: map[string]*big.Rat{}}
		groups[key] = g
		keys = append(keys, key)
		return g
	}
	if !opts.HasGroup {
		newGroup("")
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := rowView{c.layout, rows.get(id)}
		var key strings.Builder
		for _, field := range opts.Group {
			v, _, err := lookup(row, field)
			if err != nil {
				return nil, err
			}
			part := indexKey(v)
			key.WriteString(strconv.Itoa(len(part)))
			key.WriteByte(':')
			key.WriteString(part)
		}
		k := key.String()
		g := groups[k]
		if g == nil {
			g = newGroup(k)
		}
		for _, f := range opts.Projection {
			name := outputName(f)
			var v any
			var has bool
			if f.Field == "*" {
				has = true
			} else {
				var err error
				v, has, err = lookup(row, f.Field)
				if err != nil {
					return nil, err
				}
			}
			if f.Op == "" {
				if has {
					g.doc[name] = v
				} else {
					g.doc[name] = nil
				}
				continue
			}
			if f.Op == OpCount {
				if f.Field == "*" || has && v != nil {
					n, err := numericAdd(g.counts[name], int64(1), false)
					if err != nil {
						return nil, err
					}
					g.counts[name] = n.(int64)
				}
				continue
			}
			if !has || v == nil {
				continue
			}
			r, ok := number(v)
			if !ok {
				return nil, withError(ErrOperatorRequiresNumericValues, fmt.Errorf("docdb: %s requires numeric values", f.Op))
			}
			old, exists := g.doc[name]
			switch f.Op {
			case OpMin, OpMax:
				cmp, _ := compare(v, old)
				if !exists || f.Op == OpMin && cmp < 0 || f.Op == OpMax && cmp > 0 {
					g.doc[name] = v
				}
			case OpAvg:
				if g.averages[name] == nil {
					g.averages[name] = new(big.Rat)
				}
				g.averages[name].Add(g.averages[name], r)
				n, err := numericAdd(g.counts[name], int64(1), false)
				if err != nil {
					return nil, err
				}
				g.counts[name] = n.(int64)
			case OpSum:
				var n any
				k := reflect.TypeOf(v).Kind()
				if k == reflect.Float32 || k == reflect.Float64 {
					n, _ = r.Float64()
				} else if k >= reflect.Int && k <= reflect.Int64 {
					n = reflect.ValueOf(v).Int()
				} else {
					n = reflect.ValueOf(v).Uint()
				}
				if exists {
					if reflect.TypeOf(old) != reflect.TypeOf(n) {
						return nil, ErrMixedNumericSumTypes
					}
					var err error
					n, err = numericAdd(old, n, false)
					if err != nil {
						return nil, err
					}
				}
				g.doc[name] = n
			}
		}
	}
	sort.Strings(keys)
	out := make([]Map, 0, len(keys))
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		g := groups[key]
		for _, f := range opts.Projection {
			name := outputName(f)
			if f.Op == OpCount {
				g.doc[name] = g.counts[name]
			} else if f.Op == OpAvg && g.counts[name] > 0 {
				g.doc[name], _ = new(big.Rat).Quo(g.averages[name], big.NewRat(g.counts[name], 1)).Float64()
			} else if _, ok := g.doc[name]; !ok {
				g.doc[name] = nil
			}
		}
		out = append(out, g.doc)
	}
	return out, nil
}

func (q *Query) documents(ctx context.Context, filter Map, opts findOptions) ([]Map, error) {
	var docs []Map
	err := q.collection.read(ctx, func(c *collectionState) error {
		grouped, err := validateOptions(c, opts)
		if err != nil {
			return err
		}
		rows := q.collection.rows(c)
		countOnly := grouped && !opts.HasGroup && len(filter) == 0
		for _, f := range opts.Projection {
			if f.Op != OpCount || f.Field != "*" {
				countOnly = false
			}
		}
		if countOnly {
			doc := Map{}
			count := int64(rows.len())
			for _, f := range opts.Projection {
				doc[outputName(f)] = count
			}
			docs = []Map{doc}
			return ctx.Err()
		}
		ids, err := filtered(ctx, c, rows, filter, findOptions{}, q.collection.operatorSnapshot(), q.collection.tx == nil)
		if err != nil {
			return err
		}
		if grouped {
			docs, err = groupedDocuments(ctx, c, rows, ids, opts)
			return err
		}
		docs = make([]Map, 0, len(ids))
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			row := rows.get(id)
			if err := c.layout.validate(row); err != nil {
				return err
			}
			if !opts.HasSelect {
				d, err := c.layout.decode(row)
				if err != nil {
					return err
				}
				docs = append(docs, d)
				continue
			}
			d := Map{}
			for _, f := range opts.Projection {
				v, has, err := lookup(rowView{c.layout, row}, f.Field)
				if err != nil {
					return err
				}
				if has {
					d[outputName(f)] = v
				}
			}
			docs = append(docs, d)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var sortErr error
	sort.SliceStable(docs, func(i, j int) bool {
		if err := ctx.Err(); err != nil {
			sortErr = err
			return false
		}
		for _, f := range opts.Sort {
			n := compareSort(docs[i][f.Field], docs[j][f.Field])
			if n != 0 {
				if f.Direction == OpDesc {
					return n > 0
				}
				return n < 0
			}
		}
		return false
	})
	if sortErr != nil {
		return nil, sortErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.Skip >= len(docs) {
		return []Map{}, nil
	}
	docs = docs[opts.Skip:]
	if opts.Limit > 0 && opts.Limit < len(docs) {
		docs = docs[:opts.Limit]
	}
	return docs, nil
}
