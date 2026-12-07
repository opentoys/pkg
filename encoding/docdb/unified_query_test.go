package docdb

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestUnifiedGroupedQuery(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "region", Type: TypeString}, Field{Name: "kind", Type: TypeString}, Field{Name: "n", Type: TypeInt, Nullable: true})
	must(t, c.Insert(ctx, []Map{
		{Id: "a", "region": "west", "kind": "a", "n": 2}, {Id: "b", "region": "west", "kind": "a", "n": 4},
		{Id: "c", "region": "west", "kind": "b", "n": nil}, {Id: "d", "region": "east", "kind": "a"},
	}))
	fields := []SelectField{{Field: "region", Alias: "r"}, {Field: "kind"}, {Field: "*", Alias: "rows", Op: OpCount}, {Field: "n", Alias: "present", Op: OpCount}, {Field: "n", Alias: "sum", Op: OpSum}, {Field: "n", Alias: "avg", Op: OpAvg}, {Field: "n", Alias: "min", Op: OpMin}, {Field: "n", Alias: "max", Op: OpMax}}
	order := []SortField{{Field: "r", Direction: OpDesc}, {Field: "kind", Direction: OpAsc}}
	filter := Map{OpGroup: []string{"region", "kind"}, OpSelect: fields, OpSort: order}
	q := c.Filter(filter)
	fields[0].Alias = "changed"
	order[0].Direction = OpAsc
	filter[OpGroup].([]string)[0] = "kind"
	var rows []Map
	must(t, q.Find(ctx, &rows))
	want := []Map{{"r": "west", "kind": "a", "rows": int64(2), "present": int64(2), "sum": int64(6), "avg": float64(3), "min": 2, "max": 4}, {"r": "west", "kind": "b", "rows": int64(1), "present": int64(0), "sum": nil, "avg": nil, "min": nil, "max": nil}, {"r": "east", "kind": "a", "rows": int64(1), "present": int64(0), "sum": nil, "avg": nil, "min": nil, "max": nil}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %#v", rows)
	}
	var one Map
	must(t, q.One(ctx, &one))
	if !reflect.DeepEqual(one, want[0]) {
		t.Fatal(one)
	}
	var counts []int64
	must(t, q.Pluck(ctx, "present", &counts))
	if !reflect.DeepEqual(counts, []int64{2, 0, 0}) {
		t.Fatal(counts)
	}
	var again []Map
	must(t, q.Find(ctx, &again))
	if !reflect.DeepEqual(again, want) {
		t.Fatal(again)
	}
	page := c.Filter(Map{OpGroup: []string{"region", "kind"}, OpSelect: []SelectField{{Field: "region"}, {Field: "kind"}}, OpSort: []SortField{{Field: "region", Direction: OpDesc}, {Field: "kind", Direction: OpDesc}}, OpSkip: 1, OpLimit: 1})
	must(t, page.Find(ctx, &rows))
	if !reflect.DeepEqual(rows, []Map{{"region": "west", "kind": "a"}}) {
		t.Fatal(rows)
	}
}

func TestUnifiedEmptyAndInvalid(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "n", Type: TypeInt, Nullable: true}, Field{Name: "s", Type: TypeString})
	selections := []SelectField{{Field: "*", Alias: "all", Op: OpCount}, {Field: "n", Alias: "present", Op: OpCount}, {Field: "n", Alias: "sum", Op: OpSum}, {Field: "n", Alias: "avg", Op: OpAvg}, {Field: "n", Alias: "min", Op: OpMin}, {Field: "n", Alias: "max", Op: OpMax}}
	var rows []Map
	must(t, c.Filter(Map{OpSelect: selections}).Find(ctx, &rows))
	if !reflect.DeepEqual(rows, []Map{{"all": int64(0), "present": int64(0), "sum": nil, "avg": nil, "min": nil, "max": nil}}) {
		t.Fatal(rows)
	}
	must(t, c.Filter(Map{OpGroup: []string{"n"}, OpSelect: selections}).Find(ctx, &rows))
	if len(rows) != 0 {
		t.Fatal(rows)
	}
	invalid := []Map{
		{OpSelect: Map{"n": true}}, {OpSort: Map{"n": true}}, {OpGroup: []string{}}, {OpSelect: []SelectField{}},
		{OpSelect: []SelectField{{Field: "missing"}}}, {OpSelect: []SelectField{{Field: "n"}, {Field: "s", Alias: "n"}}},
		{OpSelect: []SelectField{{Field: "n", Op: "$bad"}}}, {OpSelect: []SelectField{{Field: "*", Op: OpSum}}},
		{OpGroup: []string{"n"}, OpSelect: []SelectField{{Field: "s"}}}, {OpSelect: []SelectField{{Field: "n"}, {Field: "*", Op: OpCount}}},
		{OpGroup: []string{"missing"}, OpSelect: selections}, {OpSort: []SortField{{Field: "missing"}}},
		{OpSelect: []SelectField{{Field: "n"}}, OpSort: []SortField{{Field: "s"}}},
	}
	for _, f := range invalid {
		if err := c.Filter(f).Find(ctx, &rows); err == nil {
			t.Fatalf("accepted %#v", f)
		}
	}
	must(t, c.Insert(ctx, Map{"s": "text"}))
	must(t, c.Filter(Map{"s": Map{OpIn: []string{"text"}}}).Find(ctx, &rows))
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	if err := c.Filter(Map{OpSelect: []SelectField{{Field: "s", Op: OpSum}}}).Find(ctx, &rows); err == nil {
		t.Fatal("expected type error")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := c.Filter(Map{OpSelect: selections}).Find(cancelled, &rows); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestUnifiedTransactionAndAliases(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "a", "n": 1}))
	tx, err := db.Begin(ctx)
	must(t, err)
	defer tx.Rollback()
	tc := tx.Collection("items")
	must(t, tc.Insert(ctx, Map{Id: "b", "n": 2}))
	q := tc.Filter(Map{OpSelect: []SelectField{{Field: "n", Alias: "value"}}, OpSort: []SortField{{Field: "value", Direction: OpDesc}}})
	var rows []Map
	must(t, q.Find(ctx, &rows))
	if !reflect.DeepEqual(rows, []Map{{"value": 2}, {"value": 1}}) {
		t.Fatal(rows)
	}
	var sum Map
	must(t, tc.Filter(Map{OpSelect: []SelectField{{Field: "n", Alias: "total", Op: OpSum}}}).One(ctx, &sum))
	if sum["total"] != int64(3) {
		t.Fatal(sum)
	}
}
