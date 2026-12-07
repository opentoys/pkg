package docdb

import (
	"reflect"
	"testing"
)

func TestQueryChain(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "age", Type: TypeInt}, Field{Name: "name", Type: TypeString})
	must(t, c.Insert(ctx, []Map{{Id: "a", "age": 10, "name": "A"}, {Id: "b", "age": 20, "name": "B"}, {Id: "c", "age": 30, "name": "C"}}))
	base := c.Filter(Map{"age": Map{OpGt: 10}, OpAnd: []Map{{"age": Map{OpLt: 40}}}})
	q := base.Where(Map{"name": "B"}).Select(SelectField{Field: "name"}, SelectField{Field: "age"}).Sort("age", OpDesc).Skip(0).Limit(1)
	var rows []Map
	must(t, q.Find(ctx, &rows))
	if !reflect.DeepEqual(rows, []Map{{"name": "B", "age": 20}}) {
		t.Fatal(rows)
	}
	var baseRows []Map
	must(t, base.Find(ctx, &baseRows))
	if len(baseRows) != 2 || baseRows[0]["name"] != "B" || len(baseRows[0]) != 3 {
		t.Fatal(baseRows)
	}
	q = c.Filter(nil).Sort("age", OpDesc).Sort("name", OpAsc)
	must(t, q.Find(ctx, &rows))
	if len(rows) != 3 || rows[0]["age"] != 30 {
		t.Fatal(rows)
	}
	var one Map
	must(t, q.One(ctx, &one))
	if one["age"] != 30 {
		t.Fatal(one)
	}
	var ages []int
	must(t, q.Limit(2).Pluck(ctx, "age", &ages))
	if !reflect.DeepEqual(ages, []int{30, 20}) {
		t.Fatal(ages)
	}
}

func TestQueryChainGroupAndReuse(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "age", Type: TypeInt})
	must(t, c.Insert(ctx, []Map{{Id: "a", "age": 10}, {Id: "b", "age": 20}, {Id: "c", "age": 20}}))
	condition := Map{"age": Map{OpGt: 10}}
	fields := []SelectField{{Field: "age"}, {Field: "*", Alias: "total", Op: OpCount}}
	groups := []string{"age"}
	base := c.Filter(nil).Where(condition).Group(groups...).Select(fields...).Sort("total", OpDesc)
	condition["age"].(Map)[OpGt] = 99
	groups[0] = "bad"
	fields[0].Field = "bad"
	var row Map
	must(t, base.Limit(1).One(ctx, &row))
	if row["age"] != 20 || row["total"] != int64(2) {
		t.Fatal(row)
	}
	var totals []int64
	must(t, base.Pluck(ctx, "total", &totals))
	if !reflect.DeepEqual(totals, []int64{2}) {
		t.Fatal(totals)
	}
	var rows []Map
	must(t, base.Find(ctx, &rows))
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	reject(t, c.Filter(nil).Where(Map{"age": make(chan int)}).Find(ctx, &rows))
	reject(t, c.Filter(Map{OpSort: Map{"age": true}}).Sort("age", OpAsc).Find(ctx, &rows))
	reject(t, c.Filter(nil).Where(Map{OpOr: []Map{}}).Find(ctx, &rows))
}
