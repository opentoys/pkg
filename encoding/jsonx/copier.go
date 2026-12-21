package jsonx

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// ============================================================
// Errors
// ============================================================

var (
	ErrInvalidCopyDestination = errors.New("copier: destination must be a non-nil pointer")
	ErrInvalidCopyFrom        = errors.New("copier: source must not be nil")
	ErrNotSupported           = errors.New("copier: conversion not supported")
	ErrMapKeyNotMatch         = errors.New("copier: map key cannot be converted")
	ErrArrayLengthMismatch    = errors.New("copier: array length mismatch")
)

// ============================================================
// Public API
// ============================================================

type Option struct {
	IgnoreEmpty      bool
	CaseSensitive    bool
	DeepCopy         bool
	Converters       []TypeConverter
	FieldNameMapping []FieldNameMapping
}

type TypeConverter struct {
	SrcType interface{}
	DstType interface{}
	Fn      func(src interface{}) (dst interface{}, err error)
}

type FieldNameMapping struct {
	SrcType interface{}
	DstType interface{}
	Mapping map[string]string
}

type typePair struct {
	src reflect.Type
	dst reflect.Type
}

// ============================================================
// Struct metadata cache
// ============================================================

type structCacheKey struct {
	src           reflect.Type
	dst           reflect.Type
	caseSensitive bool
	mapping       string
}

type fieldPlan struct {
	srcIndex []int
	dstIndex []int
	srcName  string
	dstName  string
}

type structPlan struct {
	fields []fieldPlan
}

var planCache, cacheHits, cacheMisses = sync.Map{}, atomic.Uint64{}, atomic.Uint64{}

type CacheStats struct {
	Hits    uint64
	Misses  uint64
	Entries int
}

func StructCacheStats() CacheStats {
	n := 0

	planCache.Range(func(_, _ interface{}) bool {
		n++
		return true
	})

	return CacheStats{
		Hits:    cacheHits.Load(),
		Misses:  cacheMisses.Load(),
		Entries: n,
	}
}

func ClearStructCache() {
	planCache.Range(func(k, _ interface{}) bool {
		planCache.Delete(k)
		return true
	})

	cacheHits.Store(0)
	cacheMisses.Store(0)
}

func ResetStructCache() {
	ClearStructCache()
}

// ============================================================
// Mapping helpers
// ============================================================

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}

	out := make(map[string]string, len(in))

	for k, v := range in {
		out[k] = v
	}

	return out
}

func mappingFingerprint(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}

	keys := make([]string, 0, len(m))

	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	var b strings.Builder

	for _, k := range keys {
		fmt.Fprintf(
			&b,
			"%d:%s%d:%s",
			len(k), k,
			len(m[k]), m[k],
		)
	}

	return b.String()
}

// ============================================================
// Struct Plan
// ============================================================

func getStructPlan(src reflect.Type, dst reflect.Type, caseSensitive bool, mapping map[string]string) *structPlan {
	key := structCacheKey{
		src:           src,
		dst:           dst,
		caseSensitive: caseSensitive,
		mapping:       mappingFingerprint(mapping),
	}

	if v, ok := planCache.Load(key); ok {
		cacheHits.Add(1)
		return v.(*structPlan)
	}

	plan := buildStructPlan(
		src,
		dst,
		caseSensitive,
		mapping,
	)

	actual, loaded := planCache.LoadOrStore(key, plan)

	if loaded {
		cacheHits.Add(1)
	} else {
		cacheMisses.Add(1)
	}

	return actual.(*structPlan)
}

func buildStructPlan(src reflect.Type, dst reflect.Type, caseSensitive bool, mapping map[string]string) *structPlan {
	plan := &structPlan{
		fields: make([]fieldPlan, 0, src.NumField()),
	}

	for i := 0; i < src.NumField(); i++ {
		sf := src.Field(i)

		if !sf.IsExported() {
			continue
		}

		if ignoredTag(sf.Tag.Get("copier")) {
			continue
		}

		dstName := tagName(sf)

		if mapped, ok := mapping[sf.Name]; ok {
			dstName = mapped
		}

		// Struct -> Map
		if dst.Kind() == reflect.Map {
			if dst.Key().Kind() != reflect.String {
				continue
			}

			plan.fields = append(plan.fields, fieldPlan{
				srcIndex: append([]int(nil), sf.Index...),
				srcName:  sf.Name,
				dstName:  dstName,
			})

			continue
		}

		// Struct -> Struct
		if dst.Kind() != reflect.Struct {
			continue
		}

		df, ok := findStructField(
			dst,
			dstName,
			caseSensitive,
		)

		if !ok || !df.IsExported() {
			continue
		}

		plan.fields = append(plan.fields, fieldPlan{
			srcIndex: append([]int(nil), sf.Index...),
			dstIndex: append([]int(nil), df.Index...),
			srcName:  sf.Name,
			dstName:  dstName,
		})
	}

	return plan
}

func findStructField(t reflect.Type, name string, caseSensitive bool) (reflect.StructField, bool) {
	if f, ok := t.FieldByName(name); ok {
		return f, true
	}

	if caseSensitive {
		return reflect.StructField{}, false
	}

	for _, f := range reflect.VisibleFields(t) {
		if strings.EqualFold(f.Name, name) {
			return f, true
		}
	}

	return reflect.StructField{}, false
}

// ============================================================
// Tag helpers
// ============================================================

func ignoredTag(tag string) bool {
	for _, part := range strings.Split(tag, ",") {
		if strings.TrimSpace(part) == "-" {
			return true
		}
	}

	return false
}

func tagName(field reflect.StructField) string {
	parts := strings.Split(field.Tag.Get("copier"), ",")
	name := strings.TrimSpace(parts[0])

	if name == "" || name == "-" {
		return field.Name
	}

	return name
}

// ============================================================
// Copy entry
// ============================================================

func Copy(dst, src interface{}) error {
	return CopyWithOption(dst, src, Option{})
}

func CopyWithOption(dst interface{}, src interface{}, opt Option) error {
	if dst == nil {
		return ErrInvalidCopyDestination
	}

	dv := reflect.ValueOf(dst)

	if dv.Kind() != reflect.Ptr || dv.IsNil() {
		return ErrInvalidCopyDestination
	}

	if src == nil {
		return ErrInvalidCopyFrom
	}

	ctx := &copyContext{
		opt:        opt,
		converters: make(map[typePair]TypeConverter),
		mappings:   make(map[typePair]map[string]string),
		visited:    make(map[visitKey]reflect.Value),
	}

	for _, cv := range opt.Converters {
		if cv.SrcType == nil ||
			cv.DstType == nil ||
			cv.Fn == nil {
			continue
		}

		ctx.converters[typePair{
			src: reflect.TypeOf(cv.SrcType),
			dst: reflect.TypeOf(cv.DstType),
		}] = cv
	}

	for _, fm := range opt.FieldNameMapping {
		if fm.SrcType == nil || fm.DstType == nil {
			continue
		}

		ctx.mappings[typePair{
			src: reflect.TypeOf(fm.SrcType),
			dst: reflect.TypeOf(fm.DstType),
		}] = cloneStringMap(fm.Mapping)
	}

	return ctx.copy(
		dv.Elem(),
		reflect.ValueOf(src),
	)
}

// ============================================================
// Copy context
// ============================================================

type visitKey struct {
	ptr              uintptr
	srcType          reflect.Type
	dstType          reflect.Type
	kind             reflect.Kind
	length, capacity int
}

type copyContext struct {
	opt        Option
	converters map[typePair]TypeConverter
	mappings   map[typePair]map[string]string
	visited    map[visitKey]reflect.Value
}

func makeVisitKey(v reflect.Value, dst reflect.Type) (visitKey, bool) {
	if !v.IsValid() {
		return visitKey{}, false
	}

	k := v.Kind()

	switch k {
	case reflect.Ptr, reflect.Map, reflect.Slice:
		if v.IsNil() {
			return visitKey{}, false
		}
	default:
		return visitKey{}, false
	}

	ptr := uintptr(v.UnsafePointer())

	if ptr == 0 {
		return visitKey{}, false
	}

	key := visitKey{
		ptr:     ptr,
		srcType: v.Type(),
		dstType: dst,
		kind:    k,
	}

	if k == reflect.Slice {
		key.length = v.Len()
		key.capacity = v.Cap()
	}

	return key, true
}

// ============================================================
// Main recursive dispatcher
// ============================================================

func (c *copyContext) copy(dst reflect.Value, src reflect.Value) error {
	if !dst.IsValid() || !dst.CanSet() {
		return ErrInvalidCopyDestination
	}

	if !src.IsValid() {
		return ErrInvalidCopyFrom
	}

	// Unwrap interface.
	for src.Kind() == reflect.Interface {
		if src.IsNil() {
			return c.setZero(dst)
		}

		src = src.Elem()
	}

	if c.opt.IgnoreEmpty && isEmptyValue(src) {
		return nil
	}

	// Converter.
	if ok, err := c.convert(dst, src); ok || err != nil {
		return err
	}

	// Interface destination.
	if dst.Kind() == reflect.Interface {
		return c.copyInterface(dst, src)
	}

	// Pointer destination.
	if dst.Kind() == reflect.Ptr {
		return c.copyPointer(dst, src)
	}

	// Unwrap source pointer.
	if src.Kind() == reflect.Ptr {
		if src.IsNil() {
			return c.setZero(dst)
		}

		src = src.Elem()
	}

	// Nil Map / Slice.
	if src.Kind() == reflect.Map && src.IsNil() {
		return c.setZero(dst)
	}

	if src.Kind() == reflect.Slice && src.IsNil() {
		return c.setZero(dst)
	}

	// Shallow copy when DeepCopy is disabled.
	if !c.opt.DeepCopy &&
		src.Type().AssignableTo(dst.Type()) {
		dst.Set(src)
		return nil
	}

	// SQL Scanner.
	if dst.CanAddr() {
		if scanner, ok := dst.Addr().Interface().(sql.Scanner); ok {
			if src.CanInterface() {
				return scanner.Scan(src.Interface())
			}
		}
	}

	// Type dispatch.
	switch dst.Kind() {

	case reflect.Map:
		switch src.Kind() {
		case reflect.Map:
			return c.copyMap(dst, src)

		case reflect.Struct:
			return c.copyStructToMap(dst, src)
		}

	case reflect.Struct:
		switch src.Kind() {
		case reflect.Struct:
			return c.copyStruct(dst, src)

		case reflect.Map:
			return c.copyMapToStruct(dst, src)
		}

	case reflect.Slice:
		if src.Kind() == reflect.Slice ||
			src.Kind() == reflect.Array {
			return c.copySlice(dst, src)
		}

	case reflect.Array:
		if src.Kind() == reflect.Slice ||
			src.Kind() == reflect.Array {
			return c.copyArray(dst, src)
		}
	}

	// SQL Valuer.
	if src.CanInterface() {
		if valuer, ok := src.Interface().(driver.Valuer); ok {
			value, err := valuer.Value()
			if err != nil {
				return err
			}

			if value == nil {
				return c.setZero(dst)
			}

			rv := reflect.ValueOf(value)

			if rv.Type().AssignableTo(dst.Type()) {
				dst.Set(rv)
				return nil
			}

			if rv.Type().ConvertibleTo(dst.Type()) {
				dst.Set(rv.Convert(dst.Type()))
				return nil
			}
		}
	}

	// Basic type conversion.
	if src.Type().ConvertibleTo(dst.Type()) {
		dst.Set(src.Convert(dst.Type()))
		return nil
	}

	return fmt.Errorf(
		"%w: %v -> %v",
		ErrNotSupported,
		src.Type(),
		dst.Type(),
	)
}

func (c *copyContext) setZero(dst reflect.Value) error {
	dst.Set(reflect.Zero(dst.Type()))
	return nil
}

// ============================================================
// Converter
// ============================================================

func (c *copyContext) convert(dst reflect.Value, src reflect.Value) (bool, error) {
	cv, ok := c.converters[typePair{
		src: src.Type(),
		dst: dst.Type(),
	}]

	if !ok {
		return false, nil
	}

	if !src.CanInterface() {
		return true, ErrNotSupported
	}

	result, err := cv.Fn(src.Interface())
	if err != nil {
		return true, err
	}

	if result == nil {
		return true, c.setZero(dst)
	}

	rv := reflect.ValueOf(result)

	if !rv.Type().AssignableTo(dst.Type()) {
		return true, fmt.Errorf(
			"converter result %v cannot assign to %v",
			rv.Type(),
			dst.Type(),
		)
	}

	dst.Set(rv)
	return true, nil
}

// ============================================================
// Interface
// ============================================================

func (c *copyContext) copyInterface(dst reflect.Value, src reflect.Value) error {
	if !src.Type().AssignableTo(dst.Type()) {
		return fmt.Errorf(
			"%w: %v does not implement %v",
			ErrNotSupported,
			src.Type(),
			dst.Type(),
		)
	}

	if !c.opt.DeepCopy || !isReferenceKind(src.Kind()) {
		dst.Set(src)
		return nil
	}

	out := reflect.New(src.Type()).Elem()

	if err := c.copy(out, src); err != nil {
		return err
	}

	dst.Set(out)
	return nil
}

// ============================================================
// Pointer
// ============================================================

func (c *copyContext) copyPointer(dst reflect.Value, src reflect.Value) error {
	if src.Kind() == reflect.Ptr {
		if src.IsNil() {
			return c.setZero(dst)
		}

		if c.opt.DeepCopy {
			if key, ok := makeVisitKey(src, dst.Type()); ok {
				if old, found := c.visited[key]; found {
					dst.Set(old)
					return nil
				}

				out := reflect.New(dst.Type().Elem())

				c.visited[key] = out
				dst.Set(out)

				return c.copy(out.Elem(), src.Elem())
			}
		}

		src = src.Elem()
	}

	if dst.IsNil() {
		dst.Set(reflect.New(dst.Type().Elem()))
	}

	return c.copy(dst.Elem(), src)
}

// ============================================================
// Map -> Map
// ============================================================

func (c *copyContext) copyMap(dst reflect.Value, src reflect.Value) error {
	if src.IsNil() {
		return c.setZero(dst)
	}

	if !src.Type().Key().AssignableTo(dst.Type().Key()) &&
		!src.Type().Key().ConvertibleTo(dst.Type().Key()) {
		return fmt.Errorf(
			"%w: %v -> %v",
			ErrMapKeyNotMatch,
			src.Type().Key(),
			dst.Type().Key(),
		)
	}

	if c.opt.DeepCopy {
		if key, ok := makeVisitKey(src, dst.Type()); ok {
			if old, found := c.visited[key]; found {
				dst.Set(old)
				return nil
			}

			if dst.IsNil() {
				dst.Set(reflect.MakeMapWithSize(
					dst.Type(),
					src.Len(),
				))
			}

			c.visited[key] = dst
		}
	}

	if dst.IsNil() {
		dst.Set(reflect.MakeMapWithSize(
			dst.Type(),
			src.Len(),
		))
	}

	iter := src.MapRange()

	for iter.Next() {
		srcKey := iter.Key()
		srcValue := iter.Value()

		dstKey := reflect.New(dst.Type().Key()).Elem()

		if err := c.copy(dstKey, srcKey); err != nil {
			return fmt.Errorf("map key: %w", err)
		}

		dstValue := reflect.New(dst.Type().Elem()).Elem()

		// Preserve existing values for nested map merging.
		old := dst.MapIndex(dstKey)

		if old.IsValid() {
			if err := c.copy(dstValue, old); err != nil {
				return err
			}
		}

		if c.opt.IgnoreEmpty && isEmptyValue(srcValue) {
			continue
		}

		if err := c.copy(dstValue, srcValue); err != nil {
			return fmt.Errorf(
				"map value [%v]: %w",
				safeInterface(srcKey),
				err,
			)
		}

		dst.SetMapIndex(dstKey, dstValue)
	}

	return nil
}

// ============================================================
// Slice
// ============================================================

func (c *copyContext) copySlice(dst reflect.Value, src reflect.Value) error {
	if src.Kind() == reflect.Slice && src.IsNil() {
		return c.setZero(dst)
	}

	if src.Kind() == reflect.Slice && c.opt.DeepCopy {
		if key, ok := makeVisitKey(src, dst.Type()); ok {
			if old, found := c.visited[key]; found {
				dst.Set(old)
				return nil
			}
		}
	}

	out := reflect.MakeSlice(
		dst.Type(),
		src.Len(),
		src.Len(),
	)

	if src.Kind() == reflect.Slice && c.opt.DeepCopy {
		if key, ok := makeVisitKey(src, dst.Type()); ok {
			c.visited[key] = out
		}
	}

	for i := 0; i < src.Len(); i++ {
		if err := c.copy(out.Index(i), src.Index(i)); err != nil {
			return fmt.Errorf("slice index %d: %w", i, err)
		}
	}

	dst.Set(out)
	return nil
}

// ============================================================
// Array
// ============================================================

func (c *copyContext) copyArray(dst reflect.Value, src reflect.Value) error {
	if src.Len() != dst.Len() {
		return ErrArrayLengthMismatch
	}

	for i := 0; i < src.Len(); i++ {
		if err := c.copy(dst.Index(i), src.Index(i)); err != nil {
			return fmt.Errorf("array index %d: %w", i, err)
		}
	}

	return nil
}

// ============================================================
// Struct -> Struct
// ============================================================

func (c *copyContext) copyStruct(dst reflect.Value, src reflect.Value) error {
	mapping := c.mappings[typePair{
		src: src.Type(),
		dst: dst.Type(),
	}]

	plan := getStructPlan(
		src.Type(),
		dst.Type(),
		c.opt.CaseSensitive,
		mapping,
	)

	for _, field := range plan.fields {
		srcField, ok := valueByIndex(
			src,
			field.srcIndex,
		)

		if !ok {
			continue
		}

		if c.opt.IgnoreEmpty && isEmptyValue(srcField) {
			continue
		}

		dstField, ok := valueByIndexAlloc(
			dst,
			field.dstIndex,
		)

		if !ok || !dstField.CanSet() {
			continue
		}

		if err := c.copy(dstField, srcField); err != nil {
			return fmt.Errorf(
				"field %s -> %s: %w",
				field.srcName,
				field.dstName,
				err,
			)
		}
	}

	return nil
}

// ============================================================
// Struct -> Map
// ============================================================

func (c *copyContext) copyStructToMap(dst reflect.Value, src reflect.Value) error {
	if dst.Type().Key().Kind() != reflect.String {
		return fmt.Errorf(
			"%w: Struct -> Map requires string keys",
			ErrNotSupported,
		)
	}

	if dst.IsNil() {
		dst.Set(reflect.MakeMap(dst.Type()))
	}

	mapping := c.mappings[typePair{
		src: src.Type(),
		dst: dst.Type(),
	}]

	// Struct -> Map also uses cached metadata.
	plan := getStructPlan(
		src.Type(),
		dst.Type(),
		c.opt.CaseSensitive,
		mapping,
	)

	for _, field := range plan.fields {
		srcValue, ok := valueByIndex(
			src,
			field.srcIndex,
		)

		if !ok {
			continue
		}

		if c.opt.IgnoreEmpty && isEmptyValue(srcValue) {
			continue
		}

		key := reflect.New(dst.Type().Key()).Elem()

		name := reflect.ValueOf(field.dstName)

		if name.Type().AssignableTo(key.Type()) {
			key.Set(name)
		} else if name.Type().ConvertibleTo(key.Type()) {
			key.Set(name.Convert(key.Type()))
		} else {
			continue
		}

		value := reflect.New(dst.Type().Elem()).Elem()

		// Preserve existing destination value.
		if old := dst.MapIndex(key); old.IsValid() {
			if err := c.copy(value, old); err != nil {
				return err
			}
		}

		if err := c.copy(value, srcValue); err != nil {
			return fmt.Errorf(
				"field %s: %w",
				field.srcName,
				err,
			)
		}

		dst.SetMapIndex(key, value)
	}

	return nil
}

// ============================================================
// Map -> Struct
// ============================================================

func (c *copyContext) copyMapToStruct(dst reflect.Value, src reflect.Value) error {
	if src.Type().Key().Kind() != reflect.String {
		return fmt.Errorf(
			"%w: Map -> Struct requires string keys",
			ErrNotSupported,
		)
	}

	iter := src.MapRange()

	for iter.Next() {
		name := iter.Key().String()
		srcValue := iter.Value()

		field, ok := findStructField(
			dst.Type(),
			name,
			c.opt.CaseSensitive,
		)

		if !ok || !field.IsExported() {
			continue
		}

		dstValue, ok := valueByIndexAlloc(
			dst,
			field.Index,
		)

		if !ok || !dstValue.CanSet() {
			continue
		}

		if c.opt.IgnoreEmpty && isEmptyValue(srcValue) {
			continue
		}

		if err := c.copy(dstValue, srcValue); err != nil {
			return fmt.Errorf(
				"map field %s: %w",
				name,
				err,
			)
		}
	}

	return nil
}

// ============================================================
// Reflection helpers
// ============================================================

func valueByIndex(v reflect.Value, index []int) (reflect.Value, bool) {
	for _, i := range index {
		for v.Kind() == reflect.Ptr {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}

		if v.Kind() != reflect.Struct || i >= v.NumField() {
			return reflect.Value{}, false
		}

		v = v.Field(i)
	}

	return v, v.IsValid()
}

func valueByIndexAlloc(v reflect.Value, index []int) (reflect.Value, bool) {
	for pos, i := range index {
		for v.Kind() == reflect.Ptr {
			if v.IsNil() {
				if !v.CanSet() {
					return reflect.Value{}, false
				}

				v.Set(reflect.New(v.Type().Elem()))
			}

			v = v.Elem()
		}

		if v.Kind() != reflect.Struct || i >= v.NumField() {
			return reflect.Value{}, false
		}

		v = v.Field(i)

		if pos < len(index)-1 && !v.CanSet() {
			return reflect.Value{}, false
		}
	}

	return v, v.IsValid()
}

func isReferenceKind(k reflect.Kind) bool {
	switch k {
	case reflect.Map, reflect.Slice, reflect.Ptr, reflect.Interface:
		return true
	}

	return false
}

func isEmptyValue(v reflect.Value) bool {
	if !v.IsValid() {
		return true
	}

	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			return true
		}
		return isEmptyValue(v.Elem())
	}

	return v.IsZero()
}

func safeInterface(v reflect.Value) interface{} {
	if v.IsValid() && v.CanInterface() {
		return v.Interface()
	}

	return "<unexported>"
}
