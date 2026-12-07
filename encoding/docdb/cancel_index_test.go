package docdb

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestScanCancellation(t *testing.T) {
	for _, operation := range []string{"find", "update", "delete", "aggregate"} {
		t.Run(operation, func(t *testing.T) {
			db := openTest(t)
			c := createTest(t, db, Field{Name: "n", Type: TypeInt})
			for i := 0; i < 10; i++ {
				must(t, c.Insert(ctx, Map{"n": i}))
			}
			scan, cancel := context.WithCancel(ctx)
			defer cancel()
			calls := 0
			must(t, db.RegisterOperator("$cancel", func(any, bool, any) (bool, error) { calls++; cancel(); return false, nil }))
			filter := Map{"n": Map{"$cancel": true}}
			var err error
			switch operation {
			case "find":
				var rows []Map
				err = c.Filter(filter).Find(scan, &rows)
			case "update":
				_, err = c.Update(scan, filter, Map{"n": 42})
			case "delete":
				_, err = c.Delete(scan, filter)
			case "aggregate":
				_, err = aggregateForTest(c, scan, []Map{{OpMatch: filter}})
			}
			if !errors.Is(err, context.Canceled) || calls != 1 {
				t.Fatalf("err=%v calls=%d", err, calls)
			}
			if len(find(t, c, nil)) != 10 {
				t.Fatal("canceled scan changed data")
			}
		})
	}
}
func TestIndexChangesReuseRowsAndPreserveOtherIndexes(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "n", Type: TypeInt}, Field{Name: "other", Type: TypeString})
	must(t, c.Insert(ctx, Map{Id: "a", "n": 1, "other": "x"}, Map{Id: "b", "n": 1, "other": "y"}))
	must(t, c.Index(ctx, Index{Field: "other", Type: IndexHashTable}))
	before := db.data[c.name]
	row := &before.rows["a"][0]
	existing := before.indexData.fields["other"]
	must(t, c.Index(ctx, Index{Field: "n", Type: IndexSkipTable}))
	current := db.data[c.name]
	if &current.rows["a"][0] != row || current.layout != before.layout || current.indexData.fields["other"] != existing {
		t.Fatal("index change rebuilt unrelated data")
	}
	reject(t, c.Index(ctx, Index{Op: Mod, Field: "n", Type: IndexUnique}))
	if db.data[c.name] != current {
		t.Fatal("failed index change published")
	}
	_, err := c.Update(ctx, Map{Id: "b"}, Map{"n": 2})
	must(t, err)
	must(t, c.Index(ctx, Index{Op: Mod, Field: "n", Type: IndexUnique}))
	reject(t, c.Insert(ctx, Map{"n": 1}))
	must(t, c.Index(ctx, Index{Op: Del, Field: "n"}))
	want := find(t, c, nil)
	must(t, db.Close())
	db2, err := Open(db.path)
	must(t, err)
	defer db2.Close()
	if got := find(t, db2.Collection("items"), nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("replay: %v", got)
	}
}
