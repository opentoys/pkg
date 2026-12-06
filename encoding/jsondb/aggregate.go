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
		var filters []any
		for len(stages) > 0 {
			stage, ok := stages[0].(map[string]any)
			if !ok || len(stage) != 1 {
				break
			}
			if skip, ok := stage[OpSkip].(float64); ok && skip == 0 {
				stages = stages[1:]
				continue
			}
			if arg, ok := stage[OpMatch]; ok {
				filter, ok := arg.(map[string]any)
				if !ok {
					return nil, errors.New("jsondb: $match requires an object")
				}
				if _, err := matcher.match(nil, filter); err != nil {
					return nil, err
				}
				filters = append(filters, filter)
				stages = stages[1:]
				continue
			}
			break
		}
		if len(filters) == 1 {
			first = filters[0].(map[string]any)
		} else if len(filters) > 1 {
			first = Map{OpAnd: filters}
		}
	}
	var docs []Map
	var source map[string][]byte
	var ids []string
	if len(stages) > 0 {
		if stage, ok := stages[0].(map[string]any); ok && len(stage) == 1 {
			if spec, ok := stage[OpGroup].(map[string]any); ok {
				docs, err = c.aggregateGroupSource(ctx, first, spec, matcher.operators)
				stages = stages[1:]
			}
		}
	}
	if docs == nil && err == nil {
		err = c.read(ctx, func(s byteState) error {
			var err error
			ids, err = c.database().filteredBytes(s, c.name, first, findOptions{}, matcher.operators, c.queryIndexes())
			if err != nil {
				return err
			}
			// Committed and staged bytes are immutable, so references preserve the pipeline snapshot.
			source = make(map[string][]byte, len(ids))
			for _, id := range ids {
				source[id] = s[c.name][id]
			}
			return nil
		})
	}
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
				if source != nil {
					matchedIDs := make([]string, 0, len(ids))
					for _, id := range ids {
						yes, err := matcher.matchFields(func(field string) (any, bool, error) { return c.database().memCodec.Get(source[id], field) }, true, filter)
						if err != nil {
							return nil, err
						}
						if yes {
							matchedIDs = append(matchedIDs, id)
						}
					}
					ids = matchedIDs
					continue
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
				if source != nil {
					docs, err = aggregateGroupFields(len(ids), func(i int, field string) (any, error) {
						value, _, err := c.database().memCodec.Get(source[ids[i]], field)
						return value, err
					}, spec)
					if err != nil {
						return nil, err
					}
					docs, err = isolateDocuments(docs)
					if err != nil {
						return nil, err
					}
					source = nil
					continue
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
					if source != nil {
						type row struct {
							id    string
							value any
						}
						rows := make([]row, len(ids))
						for i, id := range ids {
							value, _, err := c.database().memCodec.Get(source[id], field)
							if err != nil {
								return nil, err
							}
							rows[i] = row{id: id, value: value}
						}
						sort.SliceStable(rows, func(i, j int) bool {
							cmp := compareJSONValues(rows[i].value, rows[j].value)
							if n < 0 {
								return cmp > 0
							}
							return cmp < 0
						})
						for i := range rows {
							ids[i] = rows[i].id
						}
						continue
					}
					sort.SliceStable(docs, func(i, j int) bool {
						cmp := compareJSONValues(docs[i][field], docs[j][field])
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
				if source != nil {
					count = min(count, len(ids))
					if op == OpSkip {
						ids = ids[count:]
					} else {
						ids = ids[:count]
					}
					continue
				}
				count = min(count, len(docs))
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
	if source != nil {
		return c.database().decodeDocuments(source, ids)
	}
	return docs, nil
}

func (c *Collection) aggregateGroupSource(ctx context.Context, filter, spec Map, operators map[string]Operator) ([]Map, error) {
	var out []Map
	err := c.read(ctx, func(s byteState) error {
		if filter == nil {
			if name, ok := countOnly(spec); ok {
				if err := ctx.Err(); err != nil {
					return err
				}
				out = []Map{}
				if n := len(s[c.name]); n > 0 {
					out = append(out, Map{Id: nil, name: float64(n)})
				}
				return nil
			}
		}
		ids, err := c.database().filteredBytes(s, c.name, filter, findOptions{}, operators, c.queryIndexes())
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		out, err = aggregateGroupFields(len(ids), func(i int, field string) (any, error) {
			value, _, err := c.database().memCodec.Get(s[c.name][ids[i]], field)
			return value, err
		}, spec)
		if err != nil {
			return err
		}
		out, err = isolateDocuments(out)
		return err
	})
	return out, err
}

func countOnly(spec Map) (string, bool) {
	if len(spec) != 2 {
		return "", false
	}
	id, ok := spec[Id]
	if !ok || id != nil {
		return "", false
	}
	for name, value := range spec {
		if name == Id {
			continue
		}
		if name == "" || strings.HasPrefix(name, Op) {
			return "", false
		}
		ops, ok := value.(map[string]any)
		if !ok || len(ops) != 1 {
			return "", false
		}
		if count, ok := ops[OpCount].(map[string]any); ok && len(count) == 0 {
			return name, true
		}
		if sum, ok := ops[OpSum].(float64); ok && sum == 1 {
			return name, true
		}
	}
	return "", false
}

type accumulator struct {
	op         string
	expression any
}

func aggregateGroup(docs []Map, spec Map) ([]Map, error) {
	return aggregateGroupFields(len(docs), func(i int, field string) (any, error) { return docs[i][field], nil }, spec)
}

func aggregateGroupFields(count int, get func(int, string) (any, error), spec Map) ([]Map, error) {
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
	for i := 0; i < count; i++ {
		var keyValue any
		var err error
		if field, ok := id.(string); ok {
			keyValue, err = get(i, field[1:])
			if err != nil {
				return nil, err
			}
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
				v, err = get(i, field[1:])
				if err != nil {
					return nil, err
				}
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
