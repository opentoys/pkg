package jsonx_test

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/opentoys/pkg/encoding/jsonx"
)

func TestCopyValidationAndCollections(t *testing.T) {
	if err := jsonx.Copy(nil, 1); !errors.Is(err, jsonx.ErrInvalidCopyDestination) {
		t.Fatal(err)
	}
	if err := jsonx.Copy(1, 1); !errors.Is(err, jsonx.ErrInvalidCopyDestination) {
		t.Fatal(err)
	}
	var p *int
	if err := jsonx.Copy(p, 1); !errors.Is(err, jsonx.ErrInvalidCopyDestination) {
		t.Fatal(err)
	}
	var out int
	if err := jsonx.Copy(&out, nil); !errors.Is(err, jsonx.ErrInvalidCopyFrom) {
		t.Fatal(err)
	}
	var src *int
	out = 9
	if err := jsonx.Copy(&out, src); err != nil || out != 0 {
		t.Fatal(out, err)
	}
	var a [2]int
	if err := jsonx.Copy(&a, []int{1}); !errors.Is(err, jsonx.ErrArrayLengthMismatch) {
		t.Fatal(err)
	}
	var bad map[int]int
	if err := jsonx.Copy(&bad, map[struct{}]int{{}: 1}); !errors.Is(err, jsonx.ErrMapKeyNotMatch) {
		t.Fatal(err)
	}
	var slice []int
	if err := jsonx.Copy(&slice, []int{}); err != nil || slice == nil || len(slice) != 0 {
		t.Fatal(slice, err)
	}
	slice = []int{1}
	var nilSlice []int
	if err := jsonx.Copy(&slice, nilSlice); err != nil || slice != nil {
		t.Fatal(slice, err)
	}
}

func TestCopyDeepCyclesAndAliasing(t *testing.T) {
	type node struct {
		N      int
		Next   *node
		Values []int
		Map    map[string]int
	}
	src := &node{N: 1, Values: []int{2}, Map: map[string]int{"a": 3}}
	src.Next = src
	var dst *node
	if err := jsonx.CopyWithOption(&dst, src, jsonx.Option{DeepCopy: true}); err != nil {
		t.Fatal(err)
	}
	if dst == src || dst.Next != dst || !reflect.DeepEqual(dst.Values, src.Values) {
		t.Fatal("cycle or values not copied")
	}
	dst.Values[0] = 9
	dst.Map["a"] = 10
	if src.Values[0] != 2 || src.Map["a"] != 3 {
		t.Fatal("deep copy aliases source")
	}
	var shallow []int
	if err := jsonx.Copy(&shallow, src.Values); err != nil {
		t.Fatal(err)
	}
	shallow[0] = 8
	if src.Values[0] != 8 {
		t.Fatal("expected shallow copy")
	}
}

func TestCopyOptionsAndCache(t *testing.T) {
	type source struct {
		Name    string
		Empty   string
		Ignored string `copier:"-"`
		Alias   string `copier:"Title"`
	}
	type target struct {
		NAME    string
		Empty   string
		Ignored string
		Title   string
		Renamed string
	}
	src := source{Name: "Ada", Alias: "Ms", Ignored: "no"}
	var dst target
	dst.Empty = "keep"
	if err := jsonx.CopyWithOption(&dst, src, jsonx.Option{IgnoreEmpty: true}); err != nil {
		t.Fatal(err)
	}
	if dst.NAME != "Ada" || dst.Title != "Ms" || dst.Ignored != "" || dst.Empty != "keep" {
		t.Fatal(dst)
	}
	opt := jsonx.Option{CaseSensitive: true, FieldNameMapping: []jsonx.FieldNameMapping{{SrcType: source{}, DstType: target{}, Mapping: map[string]string{"Name": "Renamed"}}}}
	jsonx.ClearStructCache()
	var a, b target
	if err := jsonx.CopyWithOption(&a, src, opt); err != nil {
		t.Fatal(err)
	}
	if err := jsonx.CopyWithOption(&b, src, opt); err != nil {
		t.Fatal(err)
	}
	stats := jsonx.StructCacheStats()
	if a.Renamed != "Ada" || a.NAME != "" || stats.Misses != 1 || stats.Hits < 1 || stats.Entries != 1 {
		t.Fatal(a, stats)
	}
	jsonx.ResetStructCache()
	if stats = jsonx.StructCacheStats(); stats.Entries != 0 || stats.Hits != 0 || stats.Misses != 0 {
		t.Fatal(stats)
	}
}

func TestCopyConverters(t *testing.T) {
	fail := errors.New("conversion failed")
	opt := jsonx.Option{Converters: []jsonx.TypeConverter{{SrcType: "", DstType: int(0), Fn: func(v any) (any, error) {
		if v == "bad" {
			return nil, fail
		}
		return len(v.(string)), nil
	}}}}
	var n int
	if err := jsonx.CopyWithOption(&n, "abc", opt); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	if err := jsonx.CopyWithOption(&n, "bad", opt); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	opt.Converters[0].Fn = func(any) (any, error) { return "wrong", nil }
	if err := jsonx.CopyWithOption(&n, "x", opt); err == nil || !strings.Contains(err.Error(), "cannot assign") {
		t.Fatal(err)
	}
}

func TestCopyStructMapAndPointers(t *testing.T) {
	type Person struct {
		Name   string `copier:"name"`
		Age    int
		Secret string `copier:"-"`
	}
	src := Person{Name: "Ada", Age: 18, Secret: "hidden"}
	var m map[string]any
	if err := jsonx.Copy(&m, src); err != nil {
		t.Fatal(err)
	}
	if m["name"] != "Ada" || m["Age"] != 18 {
		t.Fatal(m)
	}
	if _, ok := m["Secret"]; ok {
		t.Fatal(m)
	}
	var out struct {
		Name string
		Age  int
	}
	if err := jsonx.Copy(&out, map[string]any{"name": "Bob", "age": 12, "unknown": true}); err != nil || out.Name != "Bob" || out.Age != 12 {
		t.Fatal(out, err)
	}
	var ptr *int
	if err := jsonx.Copy(&ptr, 3); err != nil || ptr == nil || *ptr != 3 {
		t.Fatal(ptr, err)
	}
	var noKeys map[int]any
	if err := jsonx.Copy(&noKeys, src); !errors.Is(err, jsonx.ErrNotSupported) {
		t.Fatal(err)
	}
}

func TestCopyMapCycle(t *testing.T) {
	source := map[string]any{}
	source["self"] = source
	source["items"] = []int{1, 2}
	var target map[string]any
	if err := jsonx.CopyWithOption(&target, source, jsonx.Option{DeepCopy: true}); err != nil {
		t.Fatal(err)
	}
	self := target["self"].(map[string]any)
	self["copied"] = true
	if target["copied"] != true {
		t.Fatal("cycle was not preserved")
	}
	if _, ok := source["copied"]; ok {
		t.Fatal("source was mutated")
	}
	target["items"].([]int)[0] = 99
	if source["items"].([]int)[0] != 1 {
		t.Fatal("nested slice shared")
	}
}

func TestCopySQLValuesAndMapMerge(t *testing.T) {
	var nullable sql.NullString
	if err := jsonx.Copy(&nullable, "hello"); err != nil || !nullable.Valid || nullable.String != "hello" {
		t.Fatal(nullable, err)
	}
	var text string
	if err := jsonx.Copy(&text, sql.NullString{String: "Ada", Valid: true}); err != nil || text != "Ada" {
		t.Fatal(text, err)
	}
	text = "old"
	if err := jsonx.Copy(&text, sql.NullString{}); err != nil || text != "" {
		t.Fatal(text, err)
	}
	dst := map[string]map[string]int{"user": {"existing": 1}}
	src := map[string]map[string]int{"user": {"new": 2}}
	if err := jsonx.CopyWithOption(&dst, src, jsonx.Option{DeepCopy: true}); err != nil {
		t.Fatal(err)
	}
	if dst["user"]["existing"] != 1 || dst["user"]["new"] != 2 {
		t.Fatal(dst)
	}
}

func TestCopyConverterNilAndUnsupported(t *testing.T) {
	opt := jsonx.Option{Converters: []jsonx.TypeConverter{{SrcType: "", DstType: int(0), Fn: func(any) (any, error) { return nil, nil }}}}
	n := 10
	if err := jsonx.CopyWithOption(&n, "x", opt); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	var dst struct{ Name string }
	if err := jsonx.Copy(&dst, []int{1}); !errors.Is(err, jsonx.ErrNotSupported) {
		t.Fatal(err)
	}
}
