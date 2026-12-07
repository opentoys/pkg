package docdb

import (
	"context"
	"errors"
	"os"
	"reflect"
	"sync"
	"testing"
)

func TestAutoSchema(t *testing.T) {
	type original struct {
		ID      string   `docdb:"_id"`
		Name    string   `docdb:"name"`
		Ignored chan int `docdb:"-"`
	}
	type expanded struct {
		ID   string  `docdb:"_id"`
		Name string  `docdb:"name"`
		Age  int     `docdb:"age"`
		Note *string `docdb:"note"`
		Data []byte  `docdb:"data"`
	}
	db := openTest(t)
	c := db.Collection("items")
	must(t, c.AutoSchema(ctx, (*original)(nil)))
	must(t, c.Insert(ctx, original{ID: "a", Name: "Ada"}))
	before, err := os.Stat(db.path)
	must(t, err)
	must(t, c.AutoSchema(ctx, original{}))
	after, err := os.Stat(db.path)
	must(t, err)
	if before.Size() != after.Size() {
		t.Fatal("unchanged schema wrote log")
	}
	must(t, c.AutoSchema(ctx, &expanded{}))
	must(t, c.Insert(ctx, expanded{ID: "b", Name: "Bob", Age: 2}))
	rows := find(t, c, nil)
	if len(rows) != 2 || rows[0]["name"] != "Ada" || rows[1]["data"] != nil {
		t.Fatal(rows)
	}
	must(t, c.AutoSchema(ctx, original{}))
	must(t, db.Close())
	reopened, err := Open(db.path)
	must(t, err)
	defer reopened.Close()
	if got := find(t, reopened.Collection("items"), nil); !reflect.DeepEqual(got, rows) {
		t.Fatalf("replay: %v", got)
	}
}

func TestAutoSchemaRejectsIncompatibleAndInvalid(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "name", Type: TypeString})
	for _, model := range []any{nil, 1, struct {
		Name int `docdb:"name"`
	}{}, struct {
		Name *string `docdb:"name"`
	}{}, struct {
		ID int `docdb:"_id"`
	}{}, struct{ Bad []int }{}} {
		reject(t, c.AutoSchema(ctx, model))
	}
	type mixed struct {
		Added int `docdb:"added"`
		Name  int `docdb:"name"`
	}
	reject(t, c.AutoSchema(ctx, mixed{}))
	if db.data["items"].layout.positions["added"] != 0 {
		t.Fatal("partial schema change")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := c.AutoSchema(cancelled, mixed{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	tx, err := db.Begin(ctx)
	must(t, err)
	err = tx.Collection("items").AutoSchema(ctx, mixed{})
	must(t, tx.Rollback())
	reject(t, err)
}

func TestAutoSchemaConcurrent(t *testing.T) {
	db := openTest(t)
	c := db.Collection("items")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.AutoSchema(ctx, struct{ Name string }{}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}

func TestAutoSchemaInsertWithZeroID(t *testing.T) {
	type customer struct {
		ID   string `docdb:"_id"`
		Name string `docdb:"name"`
	}
	type pointerCustomer struct {
		ID   *string `docdb:"_id"`
		Name string  `docdb:"name"`
	}
	db := openTest(t)
	c := db.Collection("customers")
	must(t, c.AutoSchema(ctx, customer{}))
	input := customer{Name: "name 2"}
	must(t, c.Insert(ctx, []any{&input, pointerCustomer{Name: "other"}}))
	var got customer
	must(t, c.Filter(Map{"name": "name 2"}).One(ctx, &got))
	if len(got.ID) != 32 || input.ID != "" {
		t.Fatalf("got %#v, input %#v", got, input)
	}
	reject(t, c.Insert(ctx, Map{Id: "", "name": "invalid"}))
	must(t, db.Close())
	reopened, err := Open(db.path)
	must(t, err)
	defer reopened.Close()
	must(t, reopened.Collection("customers").Filter(Map{"name": "name 2"}).One(ctx, &got))
	if len(got.ID) != 32 {
		t.Fatal(got)
	}
}
