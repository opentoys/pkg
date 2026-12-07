package docdb

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestOneAndPluck(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "name", Type: TypeString, Nullable: true}, Field{Name: "age", Type: TypeInt})
	must(t, c.Insert(ctx, []any{Map{Id: "a", "name": "Ada", "age": 1}, Map{Id: "b", "name": nil, "age": 2}, Map{Id: "c", "age": 3}}))
	q := c.Filter(Map{OpSort: []SortField{{Field: "age", Direction: OpDesc}}, OpLimit: 2, OpSelect: []SelectField{{Field: "age"}}})
	var one Map
	must(t, q.One(ctx, &one))
	if len(one) != 1 || one["age"] != 3 {
		t.Fatal(one)
	}
	var rows []Map
	must(t, q.Find(ctx, &rows))
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	var ages []int
	must(t, q.Pluck(ctx, "age", &ages))
	if !reflect.DeepEqual(ages, []int{3, 2}) {
		t.Fatal(ages)
	}
	var names []*string
	must(t, c.Filter(nil).Pluck(ctx, "name", &names))
	if len(names) != 3 || names[0] == nil || *names[0] != "Ada" || names[1] != nil || names[2] != nil {
		t.Fatal(names)
	}
	type item struct {
		ID  string `docdb:"_id"`
		Age int    `docdb:"age"`
	}
	var itemOne item
	must(t, c.Filter(Map{Id: "a", OpLimit: 0}).One(ctx, &itemOne))
	if itemOne.ID != "a" || itemOne.Age != 1 {
		t.Fatal(itemOne)
	}
	sentinel := item{ID: "unchanged"}
	err := c.Filter(Map{Id: "missing"}).One(ctx, &sentinel)
	if !errors.Is(err, ErrNotFound) || sentinel.ID != "unchanged" {
		t.Fatal(err, sentinel)
	}
	empty := []string{"old"}
	must(t, c.Filter(Map{Id: "missing"}).Pluck(ctx, "name", &empty))
	if empty == nil || len(empty) != 0 {
		t.Fatal(empty)
	}
}

func TestOneAndPluckErrors(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "age", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "a", "age": 3}))
	reject(t, c.Filter(nil).One(ctx, nil))
	reject(t, c.Filter(nil).One(ctx, &[]Map{}))
	var v []string
	reject(t, c.Filter(nil).Pluck(ctx, "missing", &v))
	reject(t, c.Filter(nil).Pluck(ctx, "age", &v))
	reject(t, c.Filter(nil).Pluck(ctx, "age", nil))
	var row Map
	reject(t, c.Filter(Map{OpSkip: -1}).One(ctx, &row))
	var n []int
	reject(t, c.Filter(Map{OpSkip: -1}).Pluck(ctx, "age", &n))
	if len(v) != 0 || len(n) != 0 {
		t.Fatal("error changed result")
	}
}

func TestOneAndPluckTransaction(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "age", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "a", "age": 1}))
	tx, err := db.Begin(ctx)
	must(t, err)
	defer func() {
		if tx.active {
			_ = tx.Rollback()
		}
	}()
	tc := tx.Collection("items")
	must(t, tc.Insert(ctx, Map{Id: "b", "age": 2}))
	var row Map
	must(t, tc.Filter(Map{Id: "b"}).One(ctx, &row))
	if row["age"] != 2 {
		t.Fatal(row)
	}
	var ages []int
	must(t, tc.Filter(nil).Pluck(ctx, "age", &ages))
	if !reflect.DeepEqual(ages, []int{1, 2}) {
		t.Fatal(ages)
	}
	must(t, tx.Rollback())
}

func TestPluckCancelled(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "name", Type: TypeString})
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	names := []string{"unchanged"}
	if err := c.Filter(nil).Pluck(cancelled, "name", &names); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(names, []string{"unchanged"}) {
		t.Fatal(names)
	}
}
