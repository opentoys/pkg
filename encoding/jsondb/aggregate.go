package jsondb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Aggregate executes an ordered pipeline over a snapshot of the collection.
func (c *Collection) Aggregate(ctx context.Context, pipeline []Map) ([]Map, error) {
	raw, err := normalize(pipeline)
	if err != nil {
		return nil, err
	}
	var stages []any
	if raw != nil {
		stages = raw.([]any)
	}
	matcher := matcher{operators: c.operatorSnapshot()}
	var first Map
	if len(stages) > 0 && len(matcher.operators) == 0 && ctx != nil && ctx.Err() == nil {
		if stage, ok := stages[0].(map[string]any); ok && len(stage) == 1 {
			if arg, ok := stage[OpMatch]; ok {
				filter, ok := arg.(map[string]any)
				if !ok {
					return nil, errors.New("jsondb: $match requires an object")
				}
				if _, err := matcher.match(nil, filter); err != nil {
					return nil, err
				}
				first = filter
				stages = stages[1:]
			}
		}
	}
	docs, err := c.Find(ctx, first, nil)
	if err != nil {
		return nil, err
	}
	for _, item := range stages {
		stage, ok := item.(map[string]any)
		if !ok || len(stage) != 1 {
			return nil, errors.New("jsondb: each pipeline stage must contain one operator")
		}
		for op, arg := range stage {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			switch op {
			case OpMatch:
				filter, ok := arg.(map[string]any)
				if !ok {
					return nil, errors.New("jsondb: $match requires an object")
				}
				if _, err := matcher.match(nil, filter); err != nil {
					return nil, err
				}
				result := make([]Map, 0, len(docs))
				for _, doc := range docs {
					yes, err := matcher.match(doc, filter)
					if err != nil {
						return nil, err
					}
					if yes {
						result = append(result, doc)
					}
				}
				docs = result
			case OpGroup:
				spec, ok := arg.(map[string]any)
				if !ok {
					return nil, errors.New("jsondb: $group requires an object")
				}
				docs, err = aggregateGroup(docs, spec)
				if err != nil {
					return nil, err
				}
			case OpSort:
				spec, ok := arg.(map[string]any)
				if !ok || len(spec) != 1 {
					return nil, errors.New("jsondb: $sort requires one field")
				}
				for field, direction := range spec {
					n, ok := direction.(float64)
					if field == "" || !ok || (n != 1 && n != -1) {
						return nil, errors.New("jsondb: invalid $sort")
					}
					sort.SliceStable(docs, func(i, j int) bool {
						a, b := docs[i][field], docs[j][field]
						cmp, ok := compare(a, b)
						if !ok {
							x, _ := json.Marshal(a)
							y, _ := json.Marshal(b)
							cmp = strings.Compare(string(x), string(y))
						}
						if n < 0 {
							return cmp > 0
						}
						return cmp < 0
					})
				}
			case OpSkip, OpLimit:
				n, ok := arg.(float64)
				if !ok || n < 0 || math.Trunc(n) != n || n >= float64(math.MaxInt) || (op == OpLimit && n == 0) {
					return nil, fmt.Errorf("jsondb: invalid %s", op)
				}
				count := int(n)
				if count > len(docs) {
					count = len(docs)
				}
				if op == OpSkip {
					docs = docs[count:]
				} else {
					docs = docs[:count]
				}
			default:
				return nil, fmt.Errorf("jsondb: unsupported pipeline stage %s", op)
			}
		}
	}
	return docs, nil
}

type accumulator struct {
	op         string
	expression any
}

func aggregateGroup(docs []Map, spec Map) ([]Map, error) {
	id, ok := spec[Id]
	if !ok {
		return nil, errors.New("jsondb: $group requires _id")
	}
	if id != nil {
		field, ok := id.(string)
		if !ok || !strings.HasPrefix(field, Op) || len(field) == 1 {
			return nil, errors.New("jsondb: group _id must be null or a field reference")
		}
	}
	accumulators := map[string]accumulator{}
	for name, expression := range spec {
		if name == Id {
			continue
		}
		if name == "" || strings.HasPrefix(name, Op) {
			return nil, errors.New("jsondb: invalid accumulator name")
		}
		obj, ok := expression.(map[string]any)
		if !ok || len(obj) != 1 {
			return nil, errors.New("jsondb: invalid accumulator")
		}
		for op, arg := range obj {
			switch op {
			case OpSum, OpAvg, OpMin, OpMax:
				if field, ok := arg.(string); ok {
					if !strings.HasPrefix(field, Op) || len(field) == 1 {
						return nil, errors.New("jsondb: invalid field reference")
					}
				} else if _, ok := arg.(float64); !ok {
					return nil, errors.New("jsondb: accumulator requires a field reference or number")
				}
			case OpCount:
				m, ok := arg.(map[string]any)
				if !ok || len(m) != 0 {
					return nil, errors.New("jsondb: $count requires an empty object")
				}
			default:
				return nil, fmt.Errorf("jsondb: unsupported accumulator %s", op)
			}
			accumulators[name] = accumulator{op, arg}
		}
	}
	type groupState struct {
		doc    Map
		counts map[string]int
	}
	groups := map[string]*groupState{}
	keys := []string{}
	for _, d := range docs {
		var keyValue any
		if field, ok := id.(string); ok {
			keyValue = d[field[1:]]
		}
		b, err := json.Marshal(keyValue)
		if err != nil {
			return nil, err
		}
		key := string(b)
		g := groups[key]
		if g == nil {
			g = &groupState{doc: Map{Id: keyValue}, counts: map[string]int{}}
			groups[key] = g
			keys = append(keys, key)
		}
		for name, a := range accumulators {
			if a.op == OpCount {
				g.counts[name]++
				g.doc[name] = float64(g.counts[name])
				continue
			}
			v := a.expression
			if field, ok := v.(string); ok {
				v = d[field[1:]]
			}
			if v == nil {
				continue
			}
			n, ok := v.(float64)
			if !ok {
				return nil, fmt.Errorf("jsondb: %s requires numeric values", a.op)
			}
			old, exists := g.doc[name].(float64)
			switch a.op {
			case OpSum, OpAvg:
				g.doc[name] = old + n
				g.counts[name]++
			case OpMin:
				if !exists || n < old {
					g.doc[name] = n
				}
			case OpMax:
				if !exists || n > old {
					g.doc[name] = n
				}
			}
		}
	}
	sort.Strings(keys)
	out := make([]Map, 0, len(keys))
	for _, key := range keys {
		g := groups[key]
		for name, a := range accumulators {
			if a.op == OpAvg && g.counts[name] > 0 {
				g.doc[name] = g.doc[name].(float64) / float64(g.counts[name])
			}
			if _, ok := g.doc[name]; !ok {
				if a.op == OpSum || a.op == OpCount {
					g.doc[name] = float64(0)
				} else {
					g.doc[name] = nil
				}
			}
		}
		out = append(out, g.doc)
	}
	return out, nil
}
