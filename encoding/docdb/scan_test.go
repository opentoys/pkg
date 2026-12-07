package docdb

import (
	"context"
	"errors"
	"testing"
)

func TestScalarFindAndScan(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "n", Type: TypeInt, Nullable: true})
	count := c.Filter(Map{OpSelect: []SelectField{{Field: "*", Op: OpCount}}})
	total := 42
	must(t, count.Find(ctx, &total))
	if total != 0 {
		t.Fatal(total)
	}
	must(t, c.Insert(ctx, []Map{{Id: "a", "n": 2}, {Id: "b", "n": nil}}))
	must(t, count.Scan(ctx, &total))
	if total != 2 {
		t.Fatal(total)
	}
	q := c.Filter(Map{Id: "a", OpSelect: []SelectField{{Field: "n", Alias: "value"}}})
	var n int64
	must(t, q.Find(ctx, &n))
	if n != 2 {
		t.Fatal(n)
	}
	n = 7
	must(t, c.Filter(Map{Id: "b", OpSelect: []SelectField{{Field: "n"}}}).Scan(ctx, &n))
	if n != 0 {
		t.Fatal(n)
	}
	n = 7
	err := c.Filter(Map{Id: "missing", OpSelect: []SelectField{{Field: "n"}}}).Find(ctx, &n)
	if !errors.Is(err, ErrNotFound) || n != 7 {
		t.Fatal(err, n)
	}
	for _, filter := range []Map{nil, {OpSelect: []SelectField{{Field: "n"}, {Field: Id}}}} {
		n = 7
		if err := c.Filter(filter).Find(ctx, &n); err == nil || n != 7 {
			t.Fatal(filter, err, n)
		}
	}
	var text string
	if err := count.Find(ctx, &text); err == nil {
		t.Fatal("expected conversion error")
	}
	var small int8
	must(t, c.Insert(ctx, Map{Id: "c", "n": 200}))
	if err := c.Filter(Map{Id: "c", OpSelect: []SelectField{{Field: "n"}}}).Find(ctx, &small); err == nil {
		t.Fatal("expected overflow")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := count.Scan(cancelled, &total); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestScalarOne(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, []Map{{Id: "a", "n": 1}, {Id: "b", "n": 2}}))
	q := c.Filter(Map{OpSelect: []SelectField{{Field: "n"}}, OpSort: []SortField{{Field: "n", Direction: OpDesc}}, OpLimit: 0})
	var n int
	must(t, q.One(ctx, &n))
	if n != 2 {
		t.Fatal(n)
	}
	n = 9
	err := c.Filter(Map{Id: "missing", OpSelect: []SelectField{{Field: "n"}}}).One(ctx, &n)
	if !errors.Is(err, ErrNotFound) || n != 9 {
		t.Fatal(err, n)
	}
	n = 9
	err = c.Filter(Map{OpSelect: []SelectField{{Field: "n"}, {Field: Id}}}).One(ctx, &n)
	if err == nil || n != 9 {
		t.Fatal(err, n)
	}
	var count int
	must(t, c.Filter(Map{OpSelect: []SelectField{{Field: "*", Op: OpCount}}}).One(ctx, &count))
	if count != 2 {
		t.Fatal(count)
	}
}

func TestSingleFindAliases(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, []Map{{Id: "a", "n": 1}, {Id: "b", "n": 2}}))
	q := c.Filter(Map{OpSort: []SortField{{Field: "n", Direction: OpDesc}}})
	type row struct {
		N int `docdb:"n"`
	}
	for i, run := range []func(context.Context, any) error{q.Find, q.One, q.Scan} {
		var r row
		must(t, run(ctx, &r))
		if r.N != 2 {
			t.Fatal(r)
		}
		var m Map
		must(t, run(ctx, &m))
		if m["n"] != 2 {
			t.Fatal(m)
		}
		var rows []Map
		must(t, run(ctx, &rows))
		want := 1
		if i == 0 {
			want = 2
		}
		if len(rows) != want || rows[0]["n"] != 2 {
			t.Fatal(rows)
		}
	}
	var rows []Map
	must(t, q.Find(ctx, &rows))
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	scalar := c.Filter(Map{OpSelect: []SelectField{{Field: "n"}}, OpSort: []SortField{{Field: "n", Direction: OpDesc}}})
	for _, run := range []func(context.Context, any) error{scalar.Find, scalar.One, scalar.Scan} {
		var n int
		must(t, run(ctx, &n))
		if n != 2 {
			t.Fatal(n)
		}
	}
	missing := c.Filter(Map{Id: "missing"})
	r := row{N: 99}
	if err := missing.Find(ctx, &r); !errors.Is(err, ErrNotFound) || r.N != 99 {
		t.Fatal(err, r)
	}
}
