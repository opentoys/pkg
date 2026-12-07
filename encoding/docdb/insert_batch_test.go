package docdb

import (
	"context"
	"errors"
	"testing"
)

func TestInsertSlice(t *testing.T) {
	type customer struct {
		ID   string `docdb:"_id"`
		Name string `docdb:"name"`
	}
	db := openTest(t)
	c := db.Collection("items")
	must(t, c.AutoSchema(ctx, customer{}))
	must(t, c.Insert(ctx, customer{ID: "a", Name: "one"}))
	must(t, c.Insert(ctx, []*customer{{ID: "b", Name: "two"}, {ID: "c", Name: "three"}}))
	must(t, c.Insert(ctx, []Map{{Id: "d", "name": "four"}}))
	must(t, c.Insert(ctx, []any{customer{ID: "e"}, Map{Id: "f"}}))
	for _, input := range []any{nil, []customer(nil), []customer{}, []*customer{nil}, []customer{{ID: "new"}, {ID: "a"}}, []any{Map{Id: "other"}, Map{Id: "bad", "unknown": 1}}} {
		reject(t, c.Insert(ctx, input))
	}
	if got := find(t, c, nil); len(got) != 6 {
		t.Fatal(got)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := c.Insert(cancelled, []customer{{ID: "x"}}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	tx, err := db.Begin(ctx)
	must(t, err)
	must(t, tx.Collection("items").Insert(ctx, []customer{{ID: "tx1"}, {ID: "tx2"}}))
	must(t, tx.Rollback())
	if got := find(t, c, nil); len(got) != 6 {
		t.Fatal(got)
	}
}
