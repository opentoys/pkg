package docdb

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"strings"
)

// countOnly retains the constant-time source count path.
func countOnly(spec Map) (string, bool) {
	if len(spec) != 2 {
		return "", false
	}
	id, has := spec[Id]
	if !has || id != nil {
		return "", false
	}
	for name, value := range spec {
		if name == Id {
			continue
		}
		if !validName(name) {
			return "", false
		}
		ops, ok := value.(Map)
		if !ok || len(ops) != 1 {
			return "", false
		}
		arg, ok := ops[OpCount].(Map)
		if ok && len(arg) == 0 {
			return name, true
		}
	}
	return "", false
}

type accumulator struct {
	op         string
	expression any
}
type groupState struct {
	doc      Map
	counts   map[string]int64
	averages map[string]*big.Rat
}

func groupDocuments(visit func(func(any) error) error, spec Map) ([]Map, error) {
	id, has := spec[Id]
	if !has {
		return nil, errors.New("docdb: group requires _id")
	}
	reference := func(v any) bool { s, ok := v.(string); return ok && strings.HasPrefix(s, Op) && len(s) > 1 }
	if id != nil && !reference(id) {
		return nil, errors.New("docdb: group _id must be null or field reference")
	}
	acc := map[string]accumulator{}
	for name, v := range spec {
		if name == Id {
			continue
		}
		if !validName(name) {
			return nil, errors.New("docdb: invalid accumulator name")
		}
		ops, ok := v.(Map)
		if !ok || len(ops) != 1 {
			return nil, errors.New("docdb: invalid accumulator")
		}
		for op, arg := range ops {
			switch op {
			case OpCount:
				m, ok := arg.(Map)
				if !ok || len(m) != 0 {
					return nil, errors.New("docdb: count requires empty object")
				}
			case OpSum, OpAvg, OpMin, OpMax:
				if !reference(arg) {
					if _, ok := number(arg); !ok {
						return nil, errors.New("docdb: accumulator requires number or field reference")
					}
				}
			default:
				return nil, fmt.Errorf("docdb: unsupported accumulator %s", op)
			}
			acc[name] = accumulator{op, arg}
		}
	}
	groups := map[string]*groupState{}
	err := visit(func(d any) error {
		var keyValue any
		if id != nil {
			v, _, err := lookup(d, id.(string)[1:])
			if err != nil {
				return err
			}
			keyValue = v
		}
		key := fmt.Sprintf("%T:%s", keyValue, indexKey(keyValue))
		g := groups[key]
		if g == nil {
			g = &groupState{doc: Map{Id: keyValue}, counts: map[string]int64{}}
			groups[key] = g
		}
		for name, a := range acc {
			if a.op == OpCount {
				v, err := numericAdd(g.counts[name], int64(1), false)
				if err != nil {
					return err
				}
				g.counts[name] = v.(int64)
				g.doc[name] = v
				continue
			}
			v := a.expression
			if reference(v) {
				var err error
				v, _, err = lookup(d, v.(string)[1:])
				if err != nil {
					return err
				}
			}
			if v == nil {
				continue
			}
			r, ok := number(v)
			if !ok {
				return nilNumeric(a.op)
			}
			old, exists := g.doc[name]
			switch a.op {
			case OpMin, OpMax:
				cmp, _ := compare(v, old)
				if !exists || a.op == OpMin && cmp < 0 || a.op == OpMax && cmp > 0 {
					g.doc[name] = v
				}
			case OpAvg:
				if g.averages == nil {
					g.averages = map[string]*big.Rat{}
				}
				if g.averages[name] == nil {
					g.averages[name] = new(big.Rat)
				}
				g.averages[name].Add(g.averages[name], r)
				g.counts[name]++
			case OpSum:
				var n any
				k := reflect.TypeOf(v).Kind()
				if k == reflect.Float32 || k == reflect.Float64 {
					f, _ := r.Float64()
					n = f
				} else if k >= reflect.Int && k <= reflect.Int64 {
					n = reflect.ValueOf(v).Int()
				} else {
					n = reflect.ValueOf(v).Uint()
				}
				if exists {
					if reflect.TypeOf(old) != reflect.TypeOf(n) {
						return errors.New("docdb: mixed numeric sum types")
					}
					sum, err := numericAdd(old, n, false)
					if err != nil {
						return err
					}
					g.doc[name] = sum
				} else {
					g.doc[name] = n
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Map, 0, len(keys))
	for _, k := range keys {
		g := groups[k]
		for name, a := range acc {
			if a.op == OpAvg && g.counts[name] > 0 {
				sum := g.averages[name]
				sum.Quo(sum, big.NewRat(g.counts[name], 1))
				g.doc[name], _ = sum.Float64()
			}
			if _, ok := g.doc[name]; !ok {
				if a.op == OpCount || a.op == OpSum {
					g.doc[name] = int64(0)
				} else {
					g.doc[name] = nil
				}
			}
		}
		out = append(out, g.doc)
	}
	return out, nil
}
func nilNumeric(op string) error { return fmt.Errorf("docdb: %s requires numeric values", op) }
func (c *Collection) Aggregate(ctx context.Context, pipeline []Map) ([]Map, error) {
	raw, err := normalize(pipeline)
	if err != nil {
		return nil, err
	}
	stages := raw.([]any)
	// Source matching and grouping read slots directly, without materializing documents.
	var docs []Map
	err = c.read(ctx, func(s *collectionState) error {
		rows := c.rows(s)
		if len(stages) > 0 {
			if stage, ok := stages[0].(Map); ok && len(stage) == 1 {
				if spec, ok := stage[OpGroup].(Map); ok {
					if name, ok := countOnly(spec); ok {
						docs = []Map{}
						if n := rows.len(); n > 0 {
							docs = append(docs, Map{Id: nil, name: int64(n)})
						}
						stages = stages[1:]
						return nil
					}
				}
			}
		}

		ids, err := filtered(ctx, s, rows, nil, findOptions{}, c.operatorSnapshot(), c.tx == nil)
		if err != nil {
			return err
		}
		matcher := matcher{operators: c.operatorSnapshot()}
		for len(stages) > 0 {
			stage, ok := stages[0].(Map)
			if !ok || len(stage) != 1 {
				return errors.New("docdb: pipeline stage requires one operator")
			}
			arg, match := stage[OpMatch]
			if !match {
				break
			}
			q, ok := arg.(Map)
			if !ok {
				return errors.New("docdb: match requires object")
			}
			if _, err := matcher.match(nil, q); err != nil {
				return err
			}
			result := make([]string, 0, len(ids))
			for _, id := range ids {
				if err := ctx.Err(); err != nil {
					return err
				}
				yes, err := matcher.match(rowView{s.layout, rows.get(id)}, q)
				if err != nil {
					return err
				}
				if yes {
					result = append(result, id)
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			ids = result
			stages = stages[1:]
		}
		if len(stages) > 0 {
			stage, ok := stages[0].(Map)
			if !ok || len(stage) != 1 {
				return errors.New("docdb: invalid stage")
			}
			if spec, has := stage[OpGroup]; has {
				m, ok := spec.(Map)
				if !ok {
					return errors.New("docdb: group requires object")
				}
				docs, err = groupDocuments(func(fn func(any) error) error {
					for _, id := range ids {
						if err := ctx.Err(); err != nil {
							return err
						}
						if err := fn(rowView{s.layout, rows.get(id)}); err != nil {
							return err
						}
					}
					return nil
				}, m)
				stages = stages[1:]
				return err
			}
		}
		docs = make([]Map, 0, len(ids))
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			d, err := s.layout.decode(rows.get(id))
			if err != nil {
				return err
			}
			docs = append(docs, d)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, v := range stages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stage, ok := v.(Map)
		if !ok || len(stage) != 1 {
			return nil, errors.New("docdb: invalid stage")
		}
		for op, arg := range stage {
			switch op {
			case OpMatch:
				q, ok := arg.(Map)
				if !ok {
					return nil, errors.New("docdb: match requires object")
				}
				m := matcher{operators: c.operatorSnapshot()}
				if _, err := m.match(nil, q); err != nil {
					return nil, err
				}
				out := make([]Map, 0, len(docs))
				for _, d := range docs {
					yes, err := m.match(d, q)
					if err != nil {
						return nil, err
					}
					if yes {
						out = append(out, d)
					}
				}
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				docs = out
			case OpGroup:
				spec, ok := arg.(Map)
				if !ok {
					return nil, errors.New("docdb: group requires object")
				}
				docs, err = groupDocuments(func(fn func(any) error) error {
					for _, d := range docs {
						if err := fn(d); err != nil {
							return err
						}
					}
					return nil
				}, spec)
				if err != nil {
					return nil, err
				}
			case OpSort:
				spec, ok := arg.(Map)
				if !ok {
					return nil, errors.New("docdb: sort requires object")
				}
				_, opts, err := findQuery(Map{OpSort: spec})
				if err != nil {
					return nil, err
				}
				sort.SliceStable(docs, func(i, j int) bool {
					for _, f := range opts.Sort {
						n := compareSort(docs[i][f.Field], docs[j][f.Field])
						if n != 0 {
							if f.Desc {
								return n > 0
							}
							return n < 0
						}
					}
					return false
				})
			case OpSkip, OpLimit:
				n, err := countArgument(arg)
				if err != nil || op == OpLimit && n == 0 {
					return nil, errors.New("docdb: invalid pagination")
				}
				n = min(n, len(docs))
				if op == OpSkip {
					docs = docs[n:]
				} else {
					docs = docs[:n]
				}
			default:
				return nil, fmt.Errorf("docdb: unsupported stage %s", op)
			}
		}
	}
	return docs, nil
}
