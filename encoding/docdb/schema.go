package docdb

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"unicode/utf8"
)

type ChangeOp uint8

const (
	Add ChangeOp = iota
	Mod
	Del
)

type Schema struct {
	Fields  []Field
	Indexes []Index
}
type Field struct {
	Op       ChangeOp
	Name     string
	Type     FieldType
	Required bool
	Nullable bool
}
type Index struct {
	Op    ChangeOp
	Field string
	Type  string
}

// Definitions intentionally omit change operations from the current schema.
type fieldDef struct {
	Name     string
	Type     FieldType
	Required bool
	Nullable bool
}
type indexDef struct {
	Field string
	Type  string
}
type definition struct {
	Name    string
	Fields  []fieldDef
	Indexes []indexDef
}
type collectionState struct {
	definition
	layout    *layout
	rows      map[string][]byte
	indexData *collectionIndexes
	mappings  sync.Map
}
type schemaChange struct {
	Name   string
	Create *Schema       `json:",omitempty"`
	Fields []fieldChange `json:",omitempty"`
	Index  *indexChange  `json:",omitempty"`
}

// Log requests retain Op while current definitions do not.
type fieldChange struct {
	Op       ChangeOp
	Name     string
	Type     FieldType
	Required bool
	Nullable bool
}
type indexChange struct {
	Op    ChangeOp
	Field string
	Type  string
}

func validID(s string) bool   { return s != "" && utf8.ValidString(s) }
func validName(s string) bool { return validID(s) && !strings.HasPrefix(s, Op) }
func fieldsOf(d definition) []Field {
	out := make([]Field, len(d.Fields))
	for i, f := range d.Fields {
		out[i] = Field{Name: f.Name, Type: f.Type, Required: f.Required, Nullable: f.Nullable}
	}
	return out
}
func makeCollection(d definition, rows map[string][]byte) (*collectionState, error) {
	if !validName(d.Name) {
		return nil, errors.New("docdb: invalid collection name")
	}
	l, err := newLayout(fieldsOf(d))
	if err != nil {
		return nil, err
	}
	id := l.positions[Id]
	if id == 0 {
		return nil, errors.New("docdb: missing _id definition")
	}
	f := l.fields[id-1]
	if f.Type != TypeString || !f.Required || f.Nullable {
		return nil, errors.New("docdb: _id must be required non-null string")
	}
	c := &collectionState{definition: d, layout: l, rows: rows}
	if c.rows == nil {
		c.rows = map[string][]byte{}
	}
	for id, row := range rows {
		if err := l.validate(row); err != nil {
			return nil, err
		}
		v, _, err := l.value(row, l.positions[Id]-1)
		if err != nil || v != id || !validID(id) {
			return nil, errors.New("docdb: row _id mismatch")
		}
	}
	err = buildIndexes(c)
	return c, err
}
func createDefinition(name string, s Schema) (definition, error) {
	d := definition{Name: name}
	hasID := false
	for _, f := range s.Fields {
		if f.Op != Add {
			return d, errors.New("docdb: Create accepts Add only")
		}
		hasID = hasID || f.Name == Id
		d.Fields = append(d.Fields, fieldDef{f.Name, f.Type, f.Required, f.Nullable})
	}
	if !hasID {
		d.Fields = append([]fieldDef{{Id, TypeString, true, false}}, d.Fields...)
	}
	for _, i := range s.Indexes {
		if i.Op != Add {
			return d, errors.New("docdb: Create accepts Add indexes only")
		}
		d.Indexes = append(d.Indexes, indexDef{i.Field, i.Type})
	}
	return d, nil
}
func changeDefinition(old *collectionState, change schemaChange) (*collectionState, error) {
	if change.Create != nil {
		if old != nil {
			return nil, errors.New("docdb: collection already exists")
		}
		d, err := createDefinition(change.Name, *change.Create)
		if err != nil {
			return nil, err
		}
		return makeCollection(d, nil)
	}
	if old == nil {
		return nil, errors.New("docdb: collection not created")
	}
	d := old.definition
	d.Fields = append([]fieldDef(nil), d.Fields...)
	d.Indexes = append([]indexDef(nil), d.Indexes...)
	seen := map[string]bool{}
	for _, f := range change.Fields {
		if seen[f.Name] || f.Name == Id || !validName(f.Name) {
			return nil, errors.New("docdb: duplicate or immutable field")
		}
		seen[f.Name] = true
		pos := -1
		for i, v := range d.Fields {
			if v.Name == f.Name {
				pos = i
				break
			}
		}
		switch f.Op {
		case Add:
			if pos >= 0 {
				return nil, errors.New("docdb: field already exists")
			}
			if f.Required && len(old.rows) > 0 {
				return nil, errors.New("docdb: cannot add required field with data")
			}
			d.Fields = append(d.Fields, fieldDef{f.Name, f.Type, f.Required, f.Nullable})
		case Mod:
			if pos < 0 {
				return nil, errors.New("docdb: field missing")
			}
			if len(old.rows) > 0 && d.Fields[pos].Type != f.Type {
				return nil, errors.New("docdb: cannot change type with data")
			}
			d.Fields[pos] = fieldDef{f.Name, f.Type, f.Required, f.Nullable}
		case Del:
			if pos < 0 {
				return nil, errors.New("docdb: field missing")
			}
			for _, idx := range d.Indexes {
				if idx.Field == f.Name {
					return nil, errors.New("docdb: remove index before field")
				}
			}
			d.Fields = append(d.Fields[:pos], d.Fields[pos+1:]...)
		default:
			return nil, errors.New("docdb: invalid field operation")
		}
	}
	if i := change.Index; i != nil {
		if i.Field == Id {
			return nil, errors.New("docdb: immutable _id index")
		}
		pos := -1
		for n, v := range d.Indexes {
			if v.Field == i.Field {
				pos = n
				break
			}
		}
		switch i.Op {
		case Add:
			if pos >= 0 {
				return nil, errors.New("docdb: index exists")
			}
			d.Indexes = append(d.Indexes, indexDef{i.Field, i.Type})
		case Mod:
			if pos < 0 {
				return nil, errors.New("docdb: index missing")
			}
			d.Indexes[pos] = indexDef{i.Field, i.Type}
		case Del:
			if pos < 0 {
				return nil, errors.New("docdb: index missing")
			}
			d.Indexes = append(d.Indexes[:pos], d.Indexes[pos+1:]...)
		default:
			return nil, errors.New("docdb: invalid index operation")
		}
		idx := &collectionIndexes{fields: make(map[string]*fieldIndex, len(old.indexData.fields)), ids: old.indexData.ids, numbers: old.indexData.numbers, free: old.indexData.free}
		for field, index := range old.indexData.fields {
			idx.fields[field] = index
		}
		delete(idx.fields, i.Field)
		if i.Op != Del {
			if old.layout.positions[i.Field] == 0 {
				return nil, errors.New("docdb: unknown index field")
			}
			index := &fieldIndex{kind: i.Type}
			switch i.Type {
			case IndexHashTable:
				index.hash = map[string]map[uint32]struct{}{}
			case IndexSkipTable, IndexUnique:
				index.tree = &skipList[string]{}
			case IndexInvertedRoaring:
				index.values = map[string]*bitmap{}
			default:
				return nil, errors.New("docdb: invalid index type")
			}
			single := &collectionState{layout: old.layout, indexData: &collectionIndexes{fields: map[string]*fieldIndex{i.Field: index}}}
			for id, row := range old.rows {
				value, has, err := old.layout.value(row, old.layout.positions[i.Field]-1)
				if err != nil {
					return nil, err
				}
				if has && i.Type == IndexUnique && index.tree.lookup(OpEq, indexKey(value)).count != 0 {
					return nil, fmt.Errorf("docdb: duplicate unique field %q", i.Field)
				}
				single.indexRow(row, old.indexData.numbers[id], true)
			}
			idx.fields[i.Field] = index
		}
		return &collectionState{definition: d, layout: old.layout, rows: old.rows, indexData: idx}, nil
	}
	l, err := newLayout(fieldsOf(d))
	if err != nil {
		return nil, err
	}
	rows := make(map[string][]byte, len(old.rows))
	for id, row := range old.rows {
		rows[id], err = l.encodeWith(func(i int) (any, bool, error) {
			pos := old.layout.positions[l.fields[i].Name]
			if pos == 0 {
				return nil, false, nil
			}
			return old.layout.value(row, pos-1)
		})
		if err != nil {
			return nil, err
		}
	}
	return makeCollection(d, rows)
}
func (c *Collection) schemaWrite(ctx context.Context, change schemaChange) error {
	if c.tx != nil {
		return errors.New("docdb: schema management in transaction")
	}
	if err := checkContext(ctx); err != nil {
		return err
	}
	db := c.db
	db.mu.Lock()
	defer db.mu.Unlock()
	return c.schemaWriteLocked(ctx, change)
}

func (c *Collection) schemaWriteLocked(ctx context.Context, change schemaChange) error {
	db := c.db
	if err := ctx.Err(); err != nil {
		return err
	}
	if db.closed {
		return errors.New("docdb: closed")
	}
	s := db.data[c.name]
	if change.Create != nil && s != nil {
		return errors.New("docdb: collection already exists")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	next, err := changeDefinition(s, change)
	if err != nil {
		return err
	}
	if err := db.check(); err != nil {
		return err
	}
	n, err := db.appendBatch(ctx, aofBatch{Schema: &change})
	if err != nil {
		return err
	}
	if s == nil {
		db.data[c.name] = next
	} else {
		s.definition, s.layout, s.rows, s.indexData = next.definition, next.layout, next.rows, next.indexData
		s.mappings = sync.Map{}
	}
	db.finishWrite(n, db.live+int64(n))
	db.autoCompact(ctx)
	return nil
}

// AutoSchema creates a collection from a struct or adds its missing fields.
// Existing fields are not removed or changed.
func (c *Collection) AutoSchema(ctx context.Context, model any) error {
	if c.tx != nil {
		return errors.New("docdb: schema management in transaction")
	}
	if err := checkContext(ctx); err != nil {
		return err
	}
	t := reflect.TypeOf(model)
	if t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return errors.New("docdb: AutoSchema requires a struct or pointer to struct")
	}
	info := metadata(t)
	if info.err != nil {
		return info.err
	}
	fields := make([]Field, 0, len(info.fields))
	for _, f := range info.fields {
		var kind FieldType
		for name, typ := range scalarTypes {
			if typ == f.typ {
				kind = name
				break
			}
		}
		field := Field{Name: f.name, Type: kind, Nullable: f.pointer || kind == TypeBytes}
		if field.Name == Id {
			if kind != TypeString {
				return errors.New("docdb: _id must be a string")
			}
			field.Required, field.Nullable = true, false
		}
		fields = append(fields, field)
	}
	db := c.db
	db.mu.Lock()
	defer db.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := db.check(); err != nil {
		return err
	}
	s := db.data[c.name]
	if s == nil {
		return c.schemaWriteLocked(ctx, schemaChange{Name: c.name, Create: &Schema{Fields: fields}})
	}
	change := schemaChange{Name: c.name}
	for _, f := range fields {
		pos := s.layout.positions[f.Name]
		if pos == 0 {
			change.Fields = append(change.Fields, fieldChange(f))
			continue
		}
		existing := s.layout.fields[pos-1]
		if existing.Type != f.Type || f.Nullable && !existing.Nullable {
			return fmt.Errorf("docdb: incompatible existing field %q", f.Name)
		}
	}
	if len(change.Fields) == 0 {
		return nil
	}
	return c.schemaWriteLocked(ctx, change)
}
func (c *Collection) Create(ctx context.Context, s Schema) error {
	return c.schemaWrite(ctx, schemaChange{Name: c.name, Create: &s})
}
func (c *Collection) Alter(ctx context.Context, fields []Field) error {
	if len(fields) == 0 {
		return errors.New("docdb: empty Alter")
	}
	changes := make([]fieldChange, len(fields))
	for i, f := range fields {
		changes[i] = fieldChange(f)
	}
	return c.schemaWrite(ctx, schemaChange{Name: c.name, Fields: changes})
}
func (c *Collection) Index(ctx context.Context, i Index) error {
	return c.schemaWrite(ctx, schemaChange{Name: c.name, Index: &indexChange{i.Op, i.Field, i.Type}})
}
func (c *Collection) Indexes(ctx context.Context) ([]Index, error) {
	var out []Index
	err := c.read(ctx, func(s *collectionState) error {
		out = make([]Index, len(s.Indexes))
		for n, i := range s.Indexes {
			out[n] = Index{Field: i.Field, Type: i.Type}
		}
		return nil
	})
	return out, err
}
func checkContext(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("docdb: nil context")
	}
	return ctx.Err()
}
