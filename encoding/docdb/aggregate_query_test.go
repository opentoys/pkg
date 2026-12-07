package docdb

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestAggregateFindAndOne(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "age", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "a", "age": 1}, Map{Id: "b", "age": 2}))
	pipeline := []Map{{OpMatch: Map{"age": Map{OpGt: 0}}}, {OpGroup: Map{Id: nil, "total": Map{OpSum: "$age"}, "count": Map{OpCount: Map{}}}}}
	q := c.Aggregate(pipeline)
	pipeline[0][OpMatch] = Map{"age": 999}
	type result struct {
		Total   int64   `docdb:"total"`
		Count   int64   `docdb:"count"`
		Missing *string `docdb:"missing"`
	}
	var rows []result
	must(t, q.Find(ctx, &rows))
	if len(rows) != 1 || rows[0].Total != 3 || rows[0].Count != 2 || rows[0].Missing != nil {
		t.Fatal(rows)
	}
	var pointers []*result
	must(t, q.Find(ctx, &pointers))
	if len(pointers) != 1 || pointers[0].Total != 3 {
		t.Fatal(pointers)
	}
	var one result
	must(t, q.One(ctx, &one))
	if !reflect.DeepEqual(one, rows[0]) {
		t.Fatal(one)
	}
	var maps []Map
	must(t, q.Find(ctx, &maps))
	if len(maps) != 1 || maps[0]["total"] != int64(3) {
		t.Fatal(maps)
	}
	var m Map
	must(t, q.One(ctx, &m))
	if !reflect.DeepEqual(m, maps[0]) {
		t.Fatal(m)
	}
	var all []Map
	must(t, c.Aggregate(nil).Find(ctx, &all))
	if len(all) != 2 {
		t.Fatal(all)
	}
	empty := c.Aggregate([]Map{{OpMatch: Map{Id: "missing"}}})
	one.Total = 99
	if err := empty.One(ctx, &one); !errors.Is(err, ErrNotFound) || one.Total != 99 {
		t.Fatal(err, one)
	}
	all = nil
	must(t, empty.Find(ctx, &all))
	if all == nil || len(all) != 0 {
		t.Fatal(all)
	}
}

func TestAggregateQueryErrors(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "age", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "a", "age": 1}))
	q := c.Aggregate([]Map{{OpGroup: Map{Id: nil, "total": Map{OpCount: Map{}}}}})
	var bad []struct {
		Total string `docdb:"total"`
	}
	bad = append(bad, struct {
		Total string `docdb:"total"`
	}{Total: "keep"})
	reject(t, q.Find(ctx, &bad))
	if bad[0].Total != "keep" {
		t.Fatal(bad)
	}
	reject(t, q.Find(ctx, nil))
	reject(t, q.One(ctx, &[]Map{}))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	var rows []Map
	if err := q.Find(cancelled, &rows); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	invalid := c.Aggregate([]Map{{OpMatch: Map{"age": make(chan int)}}})
	reject(t, invalid.Find(ctx, &rows))
	var one Map
	reject(t, invalid.One(ctx, &one))
}
