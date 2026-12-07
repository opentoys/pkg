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
				d[f.name] = nil
				continue
			}
			v = v.Elem()
		}
		d[f.name] = v.Interface()
	}
	return d, nil
}

type Query struct {
	collection *Collection
	filter     Map
	err        error
}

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
	if !target.IsValid() || target.Kind() != reflect.Pointer || target.IsNil() || target.Elem().Kind() != reflect.Slice {
		return errors.New("docdb: Find requires non-nil pointer to slice")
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
	var result reflect.Value
	err = q.collection.read(ctx, func(c *collectionState) error {
		var m *mapping
		if !isMap {
			m = c.mapping(t)
			if m.err != nil {
				return m.err
			}
		}
		rows := q.collection.rows(c)
		ids, err := filtered(ctx, c, rows, filter, opts, q.collection.operatorSnapshot(), q.collection.tx == nil)
		if err != nil {
			return err
		}
		result = reflect.MakeSlice(slice.Type(), 0, len(ids))
		include := false
		for _, visible := range opts.Projection {
			include = include || visible
		}
		visible := func(name string) bool { v, has := opts.Projection[name]; return !(has && !v) && (!include || has) }
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			row := rows.get(id)
			if err := c.layout.validate(row); err != nil {
				return err
			}
			if isMap {
				d := Map{}
				for i, f := range c.layout.fields {
					if !visible(f.Name) {
						continue
					}
					v, has, err := c.layout.value(row, i)
					if err != nil {
						return err
					}
					if has {
						d[f.Name] = v
					}
				}
				result = reflect.Append(result, reflect.ValueOf(d))
				continue
			}
			out := reflect.New(t).Elem()
			for i, f := range m.info.fields {
				if !visible(f.name) {
					continue
				}
				v, has, err := c.layout.value(row, m.positions[i])
				if err != nil {
					return err
				}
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
		return nil
	})
	if err != nil {
		return err
	}
	slice.Set(result)
	return nil
}

// ErrNotFound indicates that One found no matching document.
var ErrNotFound = errors.New("docdb: document not found")

// One returns the first matching document, overriding the query limit.
func (q *Query) One(ctx context.Context, dest any) error {
	if q.err != nil {
		return q.err
	}
	target := reflect.ValueOf(dest)
	if !target.IsValid() || target.Kind() != reflect.Pointer || target.IsNil() || (target.Elem().Kind() != reflect.Struct && target.Elem().Type() != reflect.TypeOf(Map{})) {
		return errors.New("docdb: One requires a non-nil pointer to a struct or Map")
	}
	filter := make(Map, len(q.filter)+1)
	for k, v := range q.filter {
		filter[k] = v
	}
	filter[OpLimit] = 1
	one := &Query{collection: q.collection, filter: filter}
	result := reflect.New(reflect.SliceOf(target.Elem().Type()))
	if err := one.Find(ctx, result.Interface()); err != nil {
		return err
	}
	if result.Elem().Len() == 0 {
		return ErrNotFound
	}
	target.Elem().Set(result.Elem().Index(0))
	return nil
}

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
	filter[OpSelect] = Select{field: true}
	query, opts, err := findQuery(filter)
	if err != nil {
		return err
	}
	var result reflect.Value
	err = q.collection.read(ctx, func(c *collectionState) error {
		pos := c.layout.positions[field]
		if pos == 0 {
			return fmt.Errorf("docdb: unknown field %q", field)
		}
		rows := q.collection.rows(c)
		ids, err := filtered(ctx, c, rows, query, opts, q.collection.operatorSnapshot(), q.collection.tx == nil)
		if err != nil {
			return err
		}
		result = reflect.MakeSlice(target.Elem().Type(), 0, len(ids))
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			row := rows.get(id)
			if err := c.layout.validate(row); err != nil {
				return err
			}
			v, has, err := c.layout.value(row, pos-1)
			if err != nil {
				return err
			}
			out := reflect.New(elem).Elem()
			if has && v != nil {
				if typ.Kind() != reflect.Interface {
					v, err = exact(v, typ)
					if err != nil {
						return fmt.Errorf("docdb: decode field %q: %w", field, err)
					}
				}
				if elem.Kind() == reflect.Pointer {
					out.Set(reflect.New(typ))
					out = out.Elem()
					out.Set(reflect.ValueOf(v))
					out = out.Addr()
				} else {
					out.Set(reflect.ValueOf(v))
				}
			}
			result = reflect.Append(result, out)
		}
		return nil
	})
	if err != nil {
		return err
	}
	target.Elem().Set(result)
	return nil
}
