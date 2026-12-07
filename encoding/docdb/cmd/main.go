package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/opentoys/pkg/encoding/docdb"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() (err error) {
	dir, err := os.MkdirTemp("", "docdb-example-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := docdb.Open(filepath.Join(dir, "data.db"))
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := db.Close(); err == nil {
			err = closeErr
		}
	}()
	ctx := context.Background()
	col := db.Collection("users")
	err = col.Create(ctx, docdb.Schema{Fields: []docdb.Field{{Name: "age", Type: docdb.TypeInt}, {Name: "name", Type: docdb.TypeString}}, Indexes: []docdb.Index{{Field: "age", Type: docdb.IndexSkipTable}}})
	if err != nil {
		return err
	}
	type User struct {
		ID   string `docdb:"_id"`
		Age  int    `docdb:"age"`
		Name string `docdb:"name"`
	}
	if err = col.Insert(ctx, []any{User{ID: "ada", Age: 28, Name: "Ada"}, docdb.Map{"age": 17, "name": "Bob"}}); err != nil {
		return err
	}
	var users []User
	if err = col.Filter(docdb.Map{"age": docdb.Map{docdb.OpGte: 18}, docdb.OpSort: []docdb.SortField{{Field: "age", Direction: docdb.OpDesc}}}).Find(ctx, &users); err != nil {
		return err
	}
	fmt.Println(users)
	return nil
}
