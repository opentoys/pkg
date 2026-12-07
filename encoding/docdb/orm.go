package docdb

// with returns an independent query with one option changed.
func (q *Query) with(key string, value any) *Query {
	filter := make(Map, len(q.filter)+1)
	for k, v := range q.filter {
		filter[k] = v
	}
	filter[key] = value
	return &Query{collection: q.collection, filter: filter, err: q.err}
}

// Select replaces the selected fields.
func (q *Query) Select(fields ...SelectField) *Query {
	return q.with(OpSelect, append([]SelectField{}, fields...))
}

// Group replaces the source fields used to form groups.
func (q *Query) Group(fields ...string) *Query {
	return q.with(OpGroup, append([]string{}, fields...))
}

// Where adds a condition combined with the existing filter using AND.
func (q *Query) Where(where Map) *Query {
	value, err := normalize(where)
	if err != nil {
		next := *q
		if next.err == nil {
			next.err = err
		}
		return &next
	}
	conditions := []any{value}
	if previous, ok := q.filter[OpAnd]; ok {
		if list, ok := previous.([]any); ok {
			conditions = append(append([]any{}, list...), value)
		} else {
			conditions = []any{Map{OpAnd: previous}, value}
		}
	}
	return q.with(OpAnd, conditions)
}

// Skip sets the number of results to skip.
func (q *Query) Skip(skip int) *Query { return q.with(OpSkip, skip) }

// Limit sets the maximum number of results; zero means unlimited.
func (q *Query) Limit(limit int) *Query { return q.with(OpLimit, limit) }

// Sort appends an output field in priority order.
func (q *Query) Sort(field string, direction bool) *Query {
	var fields []SortField
	if previous, ok := q.filter[OpSort]; ok {
		var valid bool
		fields, valid = previous.([]SortField)
		if !valid {
			return q
		}
	}
	fields = append(append([]SortField{}, fields...), SortField{Field: field, Direction: direction})
	return q.with(OpSort, fields)
}
