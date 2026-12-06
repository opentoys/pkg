package jsondb

import (
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

type sortField struct {
	Field string
	Desc  bool
}

type findOptions struct {
	Projection  Select
	Sort        []sortField
	Skip, Limit int
}

func normalize(v any) (any, error) {
	b, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	var out any
	e = json.Unmarshal(b, &out)
	return out, e
}

func compare(a, b any) (int, bool) {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		if !ok {
			return 0, false
		}
		if x < y {
			return -1, true
		}
		if x > y {
			return 1, true
		}
		return 0, true
	case string:
		y, ok := b.(string)
		if !ok {
			return 0, false
		}
		return strings.Compare(x, y), true
	}
	return 0, false
}

type matcher struct {
	operators map[string]Operator
	regexps   map[string]*regexp.Regexp
}

func (matcher *matcher) match(d Map, q Map) (bool, error) {
	result := true
	for k, v := range q {
		if k == OpAnd || k == OpOr || k == OpNor {
			a, ok := v.([]any)
			if !ok || len(a) == 0 {
				return false, fmt.Errorf("jsondb: %s requires a nonempty array", k)
			}
			matched := k == OpAnd
			for _, item := range a {
				sub, ok := item.(map[string]any)
				if !ok {
					return false, errors.New("jsondb: invalid logical filter")
				}
				m, e := matcher.match(d, sub)
				if e != nil {
					return false, e
				}
				if k == OpAnd {
					matched = matched && m
				} else {
					matched = matched || m
				}
			}
			if k == OpNor {
				matched = !matched
			}
			result = result && matched
			continue
		}
		if strings.HasPrefix(k, Op) {
			return false, fmt.Errorf("jsondb: unsupported operator %s", k)
		}
		actual, exists := d[k]
		ops, ok := v.(map[string]any)
		isOp := false
		if ok {
			for op := range ops {
				if strings.HasPrefix(op, Op) {
					isOp = true
				}
			}
		}
		if !isOp {
			result = result && exists && reflect.DeepEqual(actual, v)
			continue
		}
		for op, want := range ops {
			var m bool
			switch op {
			case OpExists:
				wantExists, ok := want.(bool)
				if !ok {
					return false, errors.New("jsondb: $exists requires a boolean")
				}
				m = exists == wantExists
			case OpSize:
				if conditions, ok := want.(map[string]any); ok {
					if len(conditions) == 0 {
						return false, errors.New("jsondb: $size requires a length or comparison")
					}
					for operator, value := range conditions {
						n, ok := value.(float64)
						if !ok || n < 0 || math.Trunc(n) != n {
							return false, errors.New("jsondb: invalid $size length")
						}
						switch operator {
						case OpEq, OpNe, OpGt, OpGte, OpLt, OpLte:
						default:
							return false, fmt.Errorf("jsondb: unsupported $size operator %s", operator)
						}
					}
				} else if n, ok := want.(float64); !ok || n < 0 || math.Trunc(n) != n {
					return false, errors.New("jsondb: invalid $size length")
				}
				array, ok := actual.([]any)
				length := Map{}
				if ok && exists {
					length["value"] = float64(len(array))
				}
				matched, err := matcher.match(length, Map{"value": want})
				if err != nil {
					return false, err
				}
				m = ok && exists && matched
			case OpInclude:
				if _, err := matcher.match(nil, Map{"value": want}); err != nil {
					return false, err
				}
				if array, ok := actual.([]any); ok && exists {
					for _, value := range array {
						matched, err := matcher.match(Map{"value": value}, Map{"value": want})
						if err != nil {
							return false, err
						}
						if matched {
							m = true
							break
						}
					}
				}
			case OpRegex:
				pattern, ok := want.(string)
				if !ok {
					return false, errors.New("jsondb: $regex requires a string")
				}
				re := matcher.regexps[pattern]
				if re == nil {
					var err error
					re, err = regexp.Compile(pattern)
					if err != nil {
						return false, fmt.Errorf("jsondb: invalid $regex: %w", err)
					}
					if matcher.regexps == nil {
						matcher.regexps = make(map[string]*regexp.Regexp)
					}
					matcher.regexps[pattern] = re
				}
				str, ok := actual.(string)
				m = exists && ok && re.MatchString(str)
			case OpType:
				typ, ok := want.(string)
				if !ok {
					return false, errors.New("jsondb: $type requires a string")
				}
				switch typ {
				case "null":
					m = actual == nil
				case "string":
					_, m = actual.(string)
				case "number", "double":
					_, m = actual.(float64)
				case "bool", "boolean":
					_, m = actual.(bool)
				case "object":
					_, m = actual.(map[string]any)
				case "array":
					_, m = actual.([]any)
				default:
					return false, fmt.Errorf("jsondb: unsupported $type %s", typ)
				}
				m = exists && m
			case OpNot:
				sub, ok := want.(map[string]any)
				if !ok || len(sub) == 0 {
					return false, errors.New("jsondb: $not requires an operator object")
				}
				for k := range sub {
					if !strings.HasPrefix(k, Op) {
						return false, errors.New("jsondb: $not requires an operator object")
					}
				}
				matched, err := matcher.match(d, Map{k: sub})
				if err != nil {
					return false, err
				}
				m = !matched
			case OpEq:
				m = exists && reflect.DeepEqual(actual, want)
			case OpNe:
				m = !exists || !reflect.DeepEqual(actual, want)
			case OpGt, OpGte, OpLt, OpLte:
				c, ok := compare(actual, want)
				if ok && exists {
					switch op {
					case OpGt:
						m = c > 0
					case OpGte:
						m = c >= 0
					case OpLt:
						m = c < 0
					case OpLte:
						m = c <= 0
					}
				}
			case OpIn, OpNin:
				a, ok := want.([]any)
				if !ok {
					return false, fmt.Errorf("jsondb: %s requires an array", op)
				}
				for _, x := range a {
					if exists && reflect.DeepEqual(actual, x) {
						m = true
					}
				}
				if op == OpNin {
					m = !m
				}
			default:
				fn, ok := matcher.operators[op]
				if !ok {
					return false, fmt.Errorf("jsondb: unsupported operator %s", op)
				}
				if d != nil {
					valueCopy, err := normalize(actual)
					if err != nil {
						return false, err
					}
					operandCopy, err := normalize(want)
					if err != nil {
						return false, err
					}
					m, err = fn(valueCopy, exists, operandCopy)
					if err != nil {
						return false, err
					}
				}
			}
			result = result && m
		}
	}
	return result, nil
}

type resultHeap struct {
	docs []Map
	less func(Map, Map) bool
}

func (h resultHeap) Len() int           { return len(h.docs) }
func (h resultHeap) Less(i, j int) bool { return h.less(h.docs[j], h.docs[i]) }
func (h resultHeap) Swap(i, j int)      { h.docs[i], h.docs[j] = h.docs[j], h.docs[i] }
func (h *resultHeap) Push(v any)        { h.docs = append(h.docs, v.(Map)) }
func (h *resultHeap) Pop() any          { n := len(h.docs) - 1; v := h.docs[n]; h.docs = h.docs[:n]; return v }

func filtered(s state, name string, filter Map, opts findOptions, operators map[string]Operator, indexes *collectionIndexes) ([]Map, error) {
	if opts.Skip < 0 || opts.Limit < 0 {
		return nil, errors.New("jsondb: negative pagination")
	}
	v, e := normalize(filter)
	if e != nil {
		return nil, e
	}
	q := Map{}
	if v != nil {
		var ok bool
		q, ok = v.(map[string]any)
		if !ok {
			return nil, errors.New("jsondb: invalid filter")
		}
	}
	matcher := matcher{operators: operators}
	if _, e = matcher.match(nil, q); e != nil {
		return nil, e
	}
	for _, s := range opts.Sort {
		if s.Field == "" {
			return nil, errors.New("jsondb: empty sort field")
		}
	}
	out := []Map{}
	docs := s[name]
	less := func(a, b Map) bool {
		for _, field := range opts.Sort {
			x, y := a[field.Field], b[field.Field]
			c, ok := compare(x, y)
			if !ok {
				xb, _ := json.Marshal(x)
				yb, _ := json.Marshal(y)
				c = strings.Compare(string(xb), string(yb))
			}
			if c != 0 {
				if field.Desc {
					return c > 0
				}
				return c < 0
			}
		}
		return a[Id].(string) < b[Id].(string)
	}
	// Mixed types can make the existing comparison non-transitive.
	useHeap := opts.Limit > 0 && opts.Skip <= math.MaxInt-opts.Limit && opts.Skip+opts.Limit < len(docs)/2
	if useHeap {
		for _, field := range opts.Sort {
			kind := ""
			for _, d := range docs {
				var k string
				switch d[field.Field].(type) {
				case float64:
					k = "number"
				case string:
					k = "string"
				default:
					k = "other"
				}
				if kind != "" && kind != k {
					useHeap = false
					break
				}
				kind = k
			}
			if !useHeap {
				break
			}
		}
	}
	h := &resultHeap{less: less}
	keep := opts.Skip + opts.Limit
	var ids idSet
	if len(operators) == 0 {
		ids = candidates(indexes, q)
	}
	visit := func(d Map) error {
		ok, e := matcher.match(d, q)
		if e != nil {
			return e
		}
		if ok {
			if !useHeap {
				out = append(out, d)
			} else if h.Len() < keep {
				heap.Push(h, d)
			} else if less(d, h.docs[0]) {
				h.docs[0] = d
				heap.Fix(h, 0)
			}
		}
		return nil
	}
	if ids == nil {
		for _, d := range docs {
			if e := visit(d); e != nil {
				return nil, e
			}
		}
	} else {
		for id := range ids {
			if e := visit(docs[id]); e != nil {
				return nil, e
			}
		}
	}
	if useHeap {
		out = h.docs
	}
	sort.Slice(out, func(i, j int) bool { return less(out[i], out[j]) })
	if opts.Skip >= len(out) {
		return []Map{}, nil
	}
	out = out[opts.Skip:]
	if opts.Limit > 0 && len(out) > opts.Limit {
		out = out[:opts.Limit]
	}
	return out, nil
}

func findQuery(filter Map) (Map, findOptions, error) {
	v, err := normalize(filter)
	if err != nil {
		return nil, findOptions{}, err
	}
	q := Map{}
	if v != nil {
		q = v.(map[string]any)
	}
	var opts findOptions
	if value, exists := q[OpSelect]; exists && value != nil {
		fields, ok := value.(map[string]any)
		if !ok {
			return nil, opts, errors.New("jsondb: $select requires an object of booleans")
		}
		opts.Projection = make(Select, len(fields))
		for field, value := range fields {
			visible, ok := value.(bool)
			if !ok {
				return nil, opts, errors.New("jsondb: $select requires boolean values")
			}
			opts.Projection[field] = visible
		}
	}
	delete(q, OpSelect)
	for _, key := range []string{OpSkip, OpLimit} {
		if value, ok := q[key]; ok {
			n, ok := value.(float64)
			if !ok || n < 0 || n != math.Trunc(n) || n >= float64(math.MaxInt) {
				return nil, opts, fmt.Errorf("jsondb: invalid %s", key)
			}
			if key == OpSkip {
				opts.Skip = int(n)
			} else {
				opts.Limit = int(n)
			}
			delete(q, key)
		}
	}
	if value, ok := q[OpSort]; ok {
		fields, ok := value.(map[string]any)
		if !ok || len(fields) == 0 {
			return nil, opts, errors.New("jsondb: $sort requires a nonempty object")
		}
		keys := make([]string, 0, len(fields))
		for field := range fields {
			keys = append(keys, field)
		}
		sort.Strings(keys)
		for _, field := range keys {
			if field == "" {
				return nil, opts, errors.New("jsondb: empty sort field")
			}
			var desc bool
			switch direction := fields[field].(type) {
			case bool:
				desc = !direction
			case float64:
				if direction != 1 && direction != -1 {
					return nil, opts, errors.New("jsondb: invalid sort direction")
				}
				desc = direction < 0
			default:
				return nil, opts, errors.New("jsondb: invalid sort direction")
			}
			opts.Sort = append(opts.Sort, sortField{Field: field, Desc: desc})
		}
		delete(q, OpSort)
	}
	return q, opts, nil
}
