package jsondb

import "sort"

func referenceQuery(s state, name string, filter Map, fields []sortField) ([]string, error) {
	raw, err := normalize(filter)
	if err != nil {
		return nil, err
	}
	var query Map
	if raw != nil {
		query = raw.(Map)
	}
	matcher := matcher{}
	if _, err := matcher.match(nil, query); err != nil {
		return nil, err
	}
	docs := []Map{}
	for _, doc := range s[name] {
		value, err := normalize(doc)
		if err != nil {
			return nil, err
		}
		normalized := value.(Map)
		matched, err := matcher.match(normalized, query)
		if err != nil {
			return nil, err
		}
		if matched {
			docs = append(docs, normalized)
		}
	}
	sort.Slice(docs, func(i, j int) bool {
		for _, field := range fields {
			cmp := compareJSONValues(docs[i][field.Field], docs[j][field.Field])
			if cmp != 0 {
				if field.Desc {
					return cmp > 0
				}
				return cmp < 0
			}
		}
		return docs[i][Id].(string) < docs[j][Id].(string)
	})
	ids := make([]string, len(docs))
	for i, doc := range docs {
		ids[i] = doc[Id].(string)
	}
	return ids, nil
}
