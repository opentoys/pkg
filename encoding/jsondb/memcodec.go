package jsondb

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
)

// MemCodec stores documents and accesses literal top-level fields. Get must be
// read-only; Get and Decode must support concurrent reads. Values use the JSON data model.
// Set and Delete may mutate their input; their returned slice is authoritative.
type MemCodec interface {
	Encode(any) ([]byte, error)
	Decode([]byte, any) error
	Get([]byte, string) (any, bool, error)
	Set([]byte, string, any) ([]byte, error)
	Delete([]byte, string) ([]byte, error)
}

// JSONMemCodec stores JSON documents with float64 numbers.
type JSONMemCodec struct{}

func (JSONMemCodec) Encode(v any) ([]byte, error) { return json.Marshal(v) }
func (JSONMemCodec) Decode(b []byte, v any) error { return json.Unmarshal(b, v) }

func jsonObject(b []byte) error {
	if !GJsonValidBytes(b) || bytes.TrimSpace(b)[0] != '{' {
		return errors.New("jsondb: invalid JSON document")
	}
	return nil
}
func (JSONMemCodec) Get(b []byte, k string) (any, bool, error) {
	if err := jsonObject(b); err != nil {
		return nil, false, err
	}
	var r JsonResult
	if k == "" {
		GJsonParseBytes(b).ForEach(func(key, value JsonResult) bool {
			if key.String() == k {
				r = value
				return false
			}
			return true
		})
	} else {
		r = GJsonGetBytes(b, GJsonEscape(k))
	}
	if !r.Exists() {
		return nil, false, nil
	}
	v := r.Value()
	// GJson accepts overflowing numbers; the document model requires finite float64 values.
	if !validCodecValue(v) {
		return nil, false, errors.New("jsondb: field value outside JSON data model")
	}
	return v, true, nil
}
func literalSetPath(k string) string {
	var b strings.Builder
	b.WriteByte(':')
	for _, r := range k {
		b.WriteByte('\\')
		b.WriteRune(r)
	}
	return b.String()
}
func (JSONMemCodec) Set(b []byte, k string, v any) ([]byte, error) {
	if err := jsonObject(b); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return SJsonSetRawBytes(b, literalSetPath(k), raw)
}
func (JSONMemCodec) Delete(b []byte, k string) ([]byte, error) {
	if _, exists, err := (JSONMemCodec{}).Get(b, k); err != nil {
		return nil, err
	} else if !exists {
		return b, nil
	}
	return SJsonDeleteBytes(b, literalSetPath(k))
}
func nilCodec(v any) bool {
	if v == nil {
		return true
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Interface, reflect.Chan:
		return r.IsNil()
	}
	return false
}

// WithMemCodec selects the in-memory document representation independently of disk records.
func WithMemCodec(codec MemCodec) Option {
	return func(db *DB) {
		if nilCodec(codec) {
			db.codecErr = errors.New("jsondb: invalid memory codec")
			return
		}
		db.memCodec = codec
	}
}

// byteState stores opaque documents; only MemCodec may interpret their bytes.
type byteState map[string]map[string][]byte

func (c *Collection) database() *DB {
	if c.tx != nil {
		return c.tx.db
	}
	return c.db
}
func cloneDocumentBytes(b []byte) []byte {
	// Nil marks transaction deletion; an empty codec representation is still a document.
	out := make([]byte, len(b))
	copy(out, b)
	return out
}
func (db *DB) encodeDocument(d Map) ([]byte, error) {
	b, err := db.memCodec.Encode(d)
	if err != nil {
		return nil, err
	}
	return cloneDocumentBytes(b), nil
}
func (db *DB) decodeDocument(b []byte) (Map, error) {
	var d Map
	err := db.memCodec.Decode(b, &d)
	return d, err
}

// decodeDocuments is the result boundary; internal queries keep document bytes and IDs.
func (db *DB) decodeDocuments(docs map[string][]byte, ids []string) ([]Map, error) {
	out := make([]Map, 0, len(ids))
	for _, id := range ids {
		doc, err := db.decodeDocument(docs[id])
		if err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return isolateDocuments(out)
}
func isolateDocuments(docs []Map) ([]Map, error) {
	value, err := normalize(docs)
	if err != nil {
		return nil, err
	}
	out := make([]Map, 0, len(docs))
	for _, doc := range value.([]any) {
		out = append(out, doc.(Map))
	}
	return out, nil
}
func (db *DB) encodeState(s state) (byteState, error) {
	out := byteState{}
	for name, docs := range s {
		out[name] = map[string][]byte{}
		for id, d := range docs {
			b, err := db.encodeDocument(d)
			if err != nil {
				return nil, err
			}
			out[name][id] = b
		}
	}
	return out, nil
}
func (db *DB) decodeState(s byteState) (state, error) {
	out := state{}
	for name, docs := range s {
		out[name] = map[string]Map{}
		for id, b := range docs {
			d, err := db.decodeDocument(b)
			if err != nil {
				return nil, err
			}
			out[name][id] = d
		}
	}
	return out, nil
}

func (db *DB) filteredBytes(s byteState, name string, q Map, opts findOptions, ops map[string]Operator, idx *collectionIndexes) ([]string, error) {
	if opts.Skip < 0 || opts.Limit < 0 {
		return nil, errors.New("jsondb: negative pagination")
	}
	for _, field := range opts.Sort {
		if field.Field == "" {
			return nil, errors.New("jsondb: empty sort field")
		}
	}
	v, err := normalize(q)
	if err != nil {
		return nil, err
	}
	if v != nil {
		q = v.(Map)
	}
	m := matcher{operators: ops}
	if _, err = m.match(nil, q); err != nil {
		return nil, err
	}
	var candidatesIDs idSet
	if len(ops) == 0 {
		candidatesIDs = candidates(idx, q)
	}
	ids := []string{}
	visit := func(id string, b []byte) error {
		matched, err := m.matchFields(func(k string) (any, bool, error) { return db.memCodec.Get(b, k) }, true, q)
		if err != nil {
			return err
		}
		if matched {
			ids = append(ids, id)
		}
		return nil
	}
	if candidatesIDs == nil {
		for id, b := range s[name] {
			if err = visit(id, b); err != nil {
				return nil, err
			}
		}
	} else {
		for id := range candidatesIDs {
			if err = visit(id, s[name][id]); err != nil {
				return nil, err
			}
		}
	}
	bounded := opts.Limit > 0 && opts.Skip <= math.MaxInt-opts.Limit && opts.Skip+opts.Limit < len(ids)/2
	keep := opts.Skip + opts.Limit
	if len(opts.Sort) == 0 {
		ids = sortQueryValues(ids, keep, bounded, func(a, b string) bool { return a < b })
	} else {
		type row struct {
			id     string
			values []any
		}
		rows := make([]row, len(ids))
		for i, id := range ids {
			rows[i] = row{id: id, values: make([]any, len(opts.Sort))}
			for j, field := range opts.Sort {
				value, _, err := db.memCodec.Get(s[name][id], field.Field)
				if err != nil {
					return nil, err
				}
				rows[i].values[j] = value
			}
		}
		// Mixed-type comparisons can be non-transitive, so preserve the full-sort fallback.
		if bounded {
			for k := range opts.Sort {
				kind := ""
				for _, row := range rows {
					current := "other"
					switch row.values[k].(type) {
					case float64:
						current = "number"
					case string:
						current = "string"
					}
					if kind != "" && kind != current {
						bounded = false
						break
					}
					kind = current
				}
				if !bounded {
					break
				}
			}
		}
		rows = sortQueryValues(rows, keep, bounded, func(a, b row) bool {
			for k, field := range opts.Sort {
				x, y := a.values[k], b.values[k]
				cmp := compareJSONValues(x, y)
				if cmp != 0 {
					if field.Desc {
						return cmp > 0
					}
					return cmp < 0
				}
			}
			return a.id < b.id
		})
		ids = ids[:len(rows)]
		for i := range rows {
			ids[i] = rows[i].id
		}
	}
	if opts.Skip >= len(ids) {
		return []string{}, nil
	}
	ids = ids[opts.Skip:]
	if opts.Limit > 0 && len(ids) > opts.Limit {
		ids = ids[:opts.Limit]
	}
	return ids, nil
}
func (db *DB) updateBytes(b []byte, u Map) ([]byte, error) {
	b = bytes.Clone(b)
	for k, x := range u {
		if ops, ok := x.(Map); ok {
			if _, ok := ops[OpUnset]; ok {
				next, err := db.memCodec.Delete(b, k)
				if err != nil {
					return nil, err
				}
				b = next
				continue
			}
			if v, ok := ops[OpSet]; ok {
				x = v
			} else {
				v, inc := ops[OpInc]
				if !inc {
					v, inc = ops[OpDcr]
					if inc {
						v = -v.(float64)
					}
				}
				if inc {
					old := float64(0)
					current, exists, err := db.memCodec.Get(b, k)
					if err != nil {
						return nil, err
					}
					if exists {
						var ok bool
						old, ok = current.(float64)
						if !ok {
							return nil, errors.New("jsondb: $inc target is not numeric")
						}
					}
					x = old + v.(float64)
				}
			}
		}
		next, err := db.memCodec.Set(b, k, x)
		if err != nil {
			return nil, err
		}
		b = next
	}
	return cloneDocumentBytes(b), nil
}

func (db *DB) snapshotRecord() ([]byte, error) {
	s, err := db.decodeState(db.data)
	if err != nil {
		return nil, err
	}
	record := codecRecord{Snapshot: &snapshot{Data: s, Indexes: db.indexDefs}}
	return db.customRecord(record)
}

func byteIDs(docs map[string][]byte) idSet {
	ids := make(idSet, len(docs))
	for id := range docs {
		ids[id] = struct{}{}
	}
	return ids
}
