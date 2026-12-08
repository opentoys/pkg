package docdb

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

type findOptions struct {
	Projection  []SelectField
	Group       []string
	HasSelect   bool
	HasGroup    bool
	Sort        []SortField
	Skip, Limit int
}

// normalize clones user expressions without changing numeric or byte types.
func normalize(v any) (any, error) { return cloneExpression(v, 0) }
func cloneExpression(v any, depth int) (any, error) {
	if depth > 100 {
		return nil, ErrExpressionNestingTooDeepOrCyclic
	}
	if v == nil {
		return nil, nil
	}
	switch v := v.(type) {
	case *regexp.Regexp:
		if v == nil {
			return nil, ErrNilRegularExpression
		}
		return v.Copy(), nil
	case []SelectField:
		return append([]SelectField{}, v...), nil
	case []SortField:
		return append([]SortField{}, v...), nil
	}
	x := reflect.ValueOf(v)
	switch x.Kind() {
	case reflect.Map:
		if x.Type().Key().Kind() != reflect.String {
			return nil, ErrExpressionMapKeysMustBeStrings
		}
		out := Map{}
		iter := x.MapRange()
		for iter.Next() {
			if iter.Key().String() == OpGroup {
				if fields, ok := iter.Value().Interface().([]string); ok {
					out[OpGroup] = append([]string{}, fields...)
					continue
				}
			}
			v, err := cloneExpression(iter.Value().Interface(), depth+1)
			if err != nil {
				return nil, err
			}
			out[iter.Key().String()] = v
		}
		return out, nil
	case reflect.Slice, reflect.Array:
		if b, ok := v.([]byte); ok {
			if b == nil {
				return []byte(nil), nil
			}
			return append([]byte{}, b...), nil
		}
		out := make([]any, x.Len())
		for i := range out {
			v, err := cloneExpression(x.Index(i).Interface(), depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case reflect.String, reflect.Bool:
		return v, nil
	default:
		if _, ok := number(v); ok {
			return v, nil
		}
		return nil, withError(ErrUnsupportedExpressionType, fmt.Errorf("docdb: unsupported expression type %T", v))
	}
}
func compare(a, b any) (int, bool) {
	if x, ok := number(a); ok {
		y, ok := number(b)
		if !ok {
			return 0, false
		}
		return x.Cmp(y), true
	}
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		return strings.Compare(x, y), ok
	case []byte:
		y, ok := b.([]byte)
		return bytes.Compare(x, y), ok
	case bool:
		y, ok := b.(bool)
		if x == y {
			return 0, ok
		}
		if !x {
			return -1, ok
		}
		return 1, ok
	}
	return 0, false
}
func compareSort(a, b any) int {
	if a == nil {
		if b == nil {
			return 0
		}
		return -1
	}
	if b == nil {
		return 1
	}
	n, _ := compare(a, b)
	return n
}
func equal(a, b any) bool {
	if c, ok := compare(a, b); ok {
		return c == 0
	}
	return reflect.DeepEqual(a, b)
}

type rowView struct {
	layout *layout
	row    []byte
}

func lookup(d any, key string) (any, bool, error) {
	switch d := d.(type) {
	case rowView:
		i := d.layout.positions[key]
		if i == 0 {
			return nil, false, nil
		}
		return d.layout.value(d.row, i-1)
	case Map:
		v, has := d[key]
		return v, has, nil
	case nil:
		return nil, false, nil
	}
	return nil, false, ErrInvalidDocumentView
}

type matcher struct {
	operators map[string]Operator
	regexps   map[string]*regexp.Regexp
}

func (matcher *matcher) match(d any, q Map) (bool, error) {
	result := true
	for k, v := range q {
		if k == OpAnd || k == OpOr || k == OpNor {
			a, ok := v.([]any)
			if !ok || len(a) == 0 {
				return false, withError(ErrOperatorRequiresNonemptyArray, fmt.Errorf("docdb: %s requires a nonempty array", k))
			}
			matched := k == OpAnd
			for _, item := range a {
				sub, ok := item.(map[string]any)
				if !ok {
					return false, ErrInvalidLogicalFilter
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
			return false, withError(ErrUnsupportedOperator, fmt.Errorf("docdb: unsupported operator %s", k))
		}
		actual, exists, err := lookup(d, k)
		if err != nil {
			return false, err
		}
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
			result = result && exists && equal(actual, v)
			continue
		}
		for op, want := range ops {
			var m bool
			switch op {
			case OpExists:
				wantExists, ok := want.(bool)
				if !ok {
					return false, ErrOpExistsRequiresABoolean
				}
				m = exists == wantExists
			case OpRegex:
				var re *regexp.Regexp
				switch pattern := want.(type) {
				case *regexp.Regexp:
					if pattern == nil {
						return false, ErrNilRegularExpression
					}
					re = pattern
				case string:
					re = matcher.regexps[pattern]
					if re == nil {
						var err error
						re, err = regexp.Compile(pattern)
						if err != nil {
							return false, withError(ErrInvalidRegex, fmt.Errorf("docdb: invalid $regex: %w", err))
						}
						if matcher.regexps == nil {
							matcher.regexps = make(map[string]*regexp.Regexp)
						}
						matcher.regexps[pattern] = re
					}
				default:
					return false, ErrOpRegexRequiresAStringOrCompiledRegularExpression
				}
				str, ok := actual.(string)
				m = exists && ok && re.MatchString(str)
			case OpType:
				typ, ok := want.(string)
				if !ok {
					return false, ErrOpTypeRequiresAString
				}
				if typ == "null" {
					m = actual == nil
				} else {
					t, ok := scalarTypes[FieldType(typ)]
					if !ok {
						return false, withError(ErrUnsupportedTypeOperator, fmt.Errorf("docdb: unsupported $type %s", typ))
					}
					m = reflect.TypeOf(actual) == t
				}
				m = exists && m
			case OpNot:
				sub, ok := want.(map[string]any)
				if !ok || len(sub) == 0 {
					return false, ErrOpNotRequiresAnOperatorObject
				}
				for k := range sub {
					if !strings.HasPrefix(k, Op) {
						return false, ErrOpNotRequiresAnOperatorObject
					}
				}
				matched, err := matcher.match(d, Map{k: sub})
				if err != nil {
					return false, err
				}
				m = !matched
			case OpEq:
				m = exists && equal(actual, want)
			case OpNe:
				m = !exists || !equal(actual, want)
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
					return false, withError(ErrOperatorRequiresArray, fmt.Errorf("docdb: %s requires an array", op))
				}
				for _, x := range a {
					if exists && equal(actual, x) {
						m = true
					}
				}
				if op == OpNin {
					m = !m
				}
			default:
				fn, ok := matcher.operators[op]
				if !ok {
					return false, withError(ErrUnsupportedOperator, fmt.Errorf("docdb: unsupported operator %s", op))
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

func filtered(ctx context.Context, c *collectionState, rows rowSet, filter Map, opts findOptions, operators map[string]Operator, useIndex bool) ([]string, error) {
	if opts.Skip < 0 || opts.Limit < 0 {
		return nil, ErrNegativePagination
	}
	v, err := normalize(filter)
	if err != nil {
		return nil, err
	}
	q := Map{}
	if v != nil {
		q = v.(Map)
	}
	m := matcher{operators: operators}
	if _, err = m.match(nil, q); err != nil {
		return nil, err
	}
	out := []string{}
	var candidates map[string]struct{}
	if useIndex && len(operators) == 0 {
		candidates, err = c.candidates(ctx, q)
		if err != nil {
			return nil, err
		}
	}
	visit := func(id string, row []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		yes, err := m.match(rowView{c.layout, row}, q)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if yes {
			out = append(out, id)
		}
		return nil
	}
	if candidates == nil {
		if err = rows.each(visit); err != nil {
			return nil, err
		}
	} else {
		for id := range candidates {
			if err = visit(id, rows.get(id)); err != nil {
				return nil, err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var sortErr error
	sort.Slice(out, func(i, j int) bool {
		if sortErr != nil {
			return false
		}
		if err := ctx.Err(); err != nil {
			sortErr = err
			return false
		}
		for _, f := range opts.Sort {
			a, _, e := lookup(rowView{c.layout, rows.get(out[i])}, f.Field)
			if e != nil {
				sortErr = e
			}
			b, _, e := lookup(rowView{c.layout, rows.get(out[j])}, f.Field)
			if e != nil {
				sortErr = e
			}
			n := compareSort(a, b)
			if n != 0 {
				if f.Direction == OpDesc {
					return n > 0
				}
				return n < 0
			}
		}
		return out[i] < out[j]
	})
	if sortErr != nil {
		return nil, sortErr
	}
	if opts.Skip >= len(out) {
		return []string{}, nil
	}
	out = out[opts.Skip:]
	if opts.Limit > 0 && len(out) > opts.Limit {
		out = out[:opts.Limit]
	}
	return out, nil
}
func countArgument(v any) (int, error) {
	x, err := exact(v, reflect.TypeOf(int(0)))
	if err != nil || x == nil {
		return 0, ErrInvalidCount
	}
	n := x.(int)
	if n < 0 {
		return 0, ErrNegativeCount
	}
	return n, nil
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
	if value, exists := q[OpSelect]; exists {
		opts.HasSelect = true
		var ok bool
		opts.Projection, ok = value.([]SelectField)
		if !ok || len(opts.Projection) == 0 {
			return nil, opts, ErrOpSelectRequiresANonemptySliceSelectField
		}
	}
	delete(q, OpSelect)
	if value, exists := q[OpGroup]; exists {
		opts.HasGroup = true
		var ok bool
		opts.Group, ok = value.([]string)
		if !ok || len(opts.Group) == 0 {
			return nil, opts, ErrOpGroupRequiresANonemptySliceString
		}
	}
	delete(q, OpGroup)
	for _, key := range []string{OpSkip, OpLimit} {
		if value, ok := q[key]; ok {
			n, err := countArgument(value)
			if err != nil {
				return nil, opts, withError(ErrInvalidOption, fmt.Errorf("docdb: invalid %s", key))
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
		fields, ok := value.([]SortField)
		if !ok || len(fields) == 0 {
			return nil, opts, ErrOpSortRequiresANonemptySliceSortField
		}
		for _, f := range fields {
			if !validName(f.Field) {
				return nil, opts, ErrInvalidSortField
			}
			opts.Sort = append(opts.Sort, f)
		}
		delete(q, OpSort)
	}
	return q, opts, nil
}
