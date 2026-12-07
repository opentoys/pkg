package docdb

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
)

type structField struct {
	name    string
	index   int
	typ     reflect.Type
	pointer bool
}
type structInfo struct {
	fields []structField
	err    error
}

var structCache sync.Map

func supported(t reflect.Type) bool {
	for _, s := range scalarTypes {
		if t == s {
			return true
		}
	}
	return false
}
func metadata(t reflect.Type) *structInfo {
	if v, ok := structCache.Load(t); ok {
		return v.(*structInfo)
	}
	info := &structInfo{}
	seen := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := f.Name
		if tag, ok := f.Tag.Lookup("docdb"); ok {
			if tag == "-" {
				continue
			}
			if tag == "" || strings.Contains(tag, ",") {
				info.err = fmt.Errorf("docdb: invalid tag on %s", f.Name)
				break
			}
			name = tag
		}
		typ := f.Type
		pointer := typ.Kind() == reflect.Pointer
		if pointer {
			typ = typ.Elem()
		}
		if !validName(name) || seen[name] || !supported(typ) {
			info.err = fmt.Errorf("docdb: invalid, duplicate or unsupported field %s", name)
			break
		}
		seen[name] = true
		info.fields = append(info.fields, structField{name, i, typ, pointer})
	}
	v, _ := structCache.LoadOrStore(t, info)
	return v.(*structInfo)
}

type mapping struct {
	info      *structInfo
	positions []int
	err       error
}

func (c *collectionState) mapping(t reflect.Type) *mapping {
	if v, ok := c.mappings.Load(t); ok {
		return v.(*mapping)
	}
	info := metadata(t)
	m := &mapping{info: info, err: info.err}
	if m.err == nil {
		for _, f := range info.fields {
			pos := c.layout.positions[f.name]
			if pos == 0 {
				m.err = fmt.Errorf("docdb: unknown field %q", f.name)
				break
			}
			m.positions = append(m.positions, pos-1)
		}
	}
	v, _ := c.mappings.LoadOrStore(t, m)
	return v.(*mapping)
}
func (c *collectionState) input(value any) (Map, error) {
	if value == nil {
		return nil, errors.New("docdb: nil document")
	}
	if d, ok := value.(Map); ok {
		if d == nil {
			return nil, errors.New("docdb: nil document")
		}
		return d, nil
	}
	x := reflect.ValueOf(value)
	if x.Kind() == reflect.Pointer {
		if x.IsNil() {
			return nil, errors.New("docdb: nil document")
		}
		x = x.Elem()
	}
	if x.Kind() != reflect.Struct {
		return nil, errors.New("docdb: document must be Map or struct")
	}
	m := c.mapping(x.Type())
	if m.err != nil {
		return nil, m.err
	}
	d := make(Map, len(m.info.fields))
	for _, f := range m.info.fields {
		v := x.Field(f.index)
		if f.pointer {
			if v.IsNil() {
				if f.name != Id {
					d[f.name] = nil
				}
				continue
			}
			v = v.Elem()
		}
		if f.name == Id && v.Kind() == reflect.String && v.Len() == 0 {
			continue
		}
		d[f.name] = v.Interface()
	}
	return d, nil
}

// Query is a reusable collection query. Chain methods return independent queries.
type Query struct {
	collection *Collection
	filter     Map
	err        error
}

// Filter creates a query using a copy of the supplied filter.
func (c *Collection) Filter(filter Map) *Query {
	v, err := normalize(filter)
	q := &Query{collection: c, err: err}
	if v != nil && err == nil {
		q.filter = v.(Map)
	}
	return q
}
func (q *Query) Find(ctx context.Context, dest any) error {
	if q.err != nil {
		return q.err
	}
	target := reflect.ValueOf(dest)
	if !target.IsValid() || target.Kind() != reflect.Pointer || target.IsNil() {
		return errors.New("docdb: Find requires a non-nil pointer")
	}
	value := target.Elem()
	if supported(value.Type()) {
		return q.scanScalar(ctx, value)
	}
	if value.Kind() == reflect.Struct || value.Type() == reflect.TypeOf(Map{}) {
		result := reflect.New(reflect.SliceOf(value.Type()))
		if err := q.Find(ctx, result.Interface()); err != nil {
			return err
		}
		if result.Elem().Len() == 0 {
			return ErrNotFound
		}
		value.Set(result.Elem().Index(0))
		return nil
	}
	if value.Kind() != reflect.Slice {
		return errors.New("docdb: Find requires a pointer to a slice, struct, Map or scalar")
	}
	slice := target.Elem()
	elem := slice.Type().Elem()
	mapType := reflect.TypeOf(Map{})
	pointer := elem.Kind() == reflect.Pointer
	t := elem
	if pointer {
		t = t.Elem()
	}
	isMap := elem == mapType
	if !isMap && t.Kind() != reflect.Struct {
		return errors.New("docdb: Find requires []struct, []*struct or []Map")
	}
	filter, opts, err := findQuery(q.filter)
	if err != nil {
		return err
	}
	if !isMap && !opts.HasSelect && !opts.HasGroup {
		if err := q.collection.read(ctx, func(c *collectionState) error { return c.mapping(t).err }); err != nil {
			return err
		}
	}
	docs, err := q.documents(ctx, filter, opts)
	if err != nil {
		return err
	}
	var info *structInfo
	if !isMap {
		info = metadata(t)
		if info.err != nil {
			return info.err
		}
	}
	result := reflect.MakeSlice(slice.Type(), 0, len(docs))
	for _, doc := range docs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if isMap {
			result = reflect.Append(result, reflect.ValueOf(doc))
			continue
		}
		out := reflect.New(t).Elem()
		for _, f := range info.fields {
			v, has := doc[f.name]
			if !has || v == nil {
				continue
			}
			v, err = exact(v, f.typ)
			if err != nil {
				return fmt.Errorf("docdb: decode field %q: %w", f.name, err)
			}
			dst := out.Field(f.index)
			if f.pointer {
				dst.Set(reflect.New(f.typ))
				dst = dst.Elem()
			}
			dst.Set(reflect.ValueOf(v))
		}
		if pointer {
			result = reflect.Append(result, out.Addr())
		} else {
			result = reflect.Append(result, out)
		}
	}
	slice.Set(result)
	return nil
}

// Scan writes at most one query result to a destination supported by Find.
func (q *Query) Scan(ctx context.Context, dest any) error { return q.Limit(1).Find(ctx, dest) }

func (q *Query) scanScalar(ctx context.Context, target reflect.Value) error {
	filter, opts, err := findQuery(q.filter)
	if err != nil {
		return err
	}
	if !opts.HasSelect || len(opts.Projection) != 1 {
		return errors.New("docdb: scalar result requires exactly one selected field")
	}
	docs, err := q.documents(ctx, filter, opts)
	if err != nil {
		return err
	}
	if len(docs) == 0 {
		return ErrNotFound
	}
	name := outputName(opts.Projection[0])
	value := docs[0][name]
	if value == nil {
		target.SetZero()
		return nil
	}
	value, err = exact(value, target.Type())
	if err != nil {
		return fmt.Errorf("docdb: decode field %q: %w", name, err)
	}
	target.Set(reflect.ValueOf(value))
	return nil
}

// ErrNotFound indicates that One found no matching document.
var ErrNotFound = errors.New("docdb: document not found")

// One writes at most one query result to a destination supported by Find.
func (q *Query) One(ctx context.Context, dest any) error { return q.Limit(1).Find(ctx, dest) }

// Pluck returns one field from each matching document, overriding projection.
func (q *Query) Pluck(ctx context.Context, field string, dest any) error {
	if q.err != nil {
		return q.err
	}
	target := reflect.ValueOf(dest)
	if !target.IsValid() || target.Kind() != reflect.Pointer || target.IsNil() || target.Elem().Kind() != reflect.Slice {
		return errors.New("docdb: Pluck requires a non-nil pointer to a slice")
	}
	elem := target.Elem().Type().Elem()
	typ := elem
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if !supported(typ) && typ != reflect.TypeOf((*any)(nil)).Elem() {
		return errors.New("docdb: unsupported Pluck element type")
	}
	filter := make(Map, len(q.filter)+1)
	for k, v := range q.filter {
		filter[k] = v
	}
	optsFilter, opts, err := findQuery(filter)
	if err != nil {
		return err
	}
	grouped := opts.HasGroup
	for _, f := range opts.Projection {
		if f.Op != "" {
			grouped = true
		}
	}
	if !grouped {
		original := opts.Projection
		opts.Projection = []SelectField{{Field: field}}
		seen := map[string]bool{field: true}
		for _, sort := range opts.Sort {
			if seen[sort.Field] {
				continue
			}
			seen[sort.Field] = true
			f := SelectField{Field: sort.Field}
			for _, selected := range original {
				if outputName(selected) == sort.Field {
					f = selected
					break
				}
			}
			opts.Projection = append(opts.Projection, f)
		}
		opts.HasSelect = true
	}
	docs, err := q.documents(ctx, optsFilter, opts)
	if err != nil {
		return err
	}
	if grouped {
		found := false
		for _, f := range opts.Projection {
			if outputName(f) == field {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("docdb: unknown output field %q", field)
		}
	}
	result := reflect.MakeSlice(target.Elem().Type(), 0, len(docs))
	for _, doc := range docs {
		if err := ctx.Err(); err != nil {
			return err
		}
		v := doc[field]
		out := reflect.New(elem).Elem()
		if v != nil {
			if typ.Kind() != reflect.Interface {
				v, err = exact(v, typ)
				if err != nil {
					return fmt.Errorf("docdb: decode field %q: %w", field, err)
				}
			}
			if elem.Kind() == reflect.Pointer {
				out.Set(reflect.New(typ))
				out.Elem().Set(reflect.ValueOf(v))
			} else {
				out.Set(reflect.ValueOf(v))
			}
		}
		result = reflect.Append(result, out)
	}
	target.Elem().Set(result)
	return nil
}
