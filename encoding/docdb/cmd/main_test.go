package main

import (
	"context"
	"fmt"
	"testing"

	"github.com/opentoys/pkg/encoding/docdb"
)

type Field = docdb.SelectField

type Customer struct {
	Id         string `docdb:"_id"`
	Name       string `docdb:"name"`
	Phone      string `docdb:"phone"`
	CreatedOn  string `docdb:"created_on"`
	ModifiedOn string `docdb:"modified_on"`
	Age        uint8  `docdb:"age"`
}

// 137,447
func TestXxx(t *testing.T) {
	var ctx = context.Background()
	db, e := docdb.Open("data.db", docdb.WithCodec("gzip", docdb.GzipCodec{}))
	if e != nil {
		panic(e)
	}

	db.RegisterOperator("maxn", func(value any, exists bool, operand any) (ok bool, e error) {
		return
	})

	users := db.Collection("users")
	if e = users.AutoSchema(ctx, &Customer{}); e != nil {
		panic(e)
	}

	// var items = make([]*Customer, 0, 10000)
	// for k := range 10000 {
	// 	fmt.Println(k)
	// 	items = append(items, &Customer{
	// 		Name:       "name " + strconv.FormatInt(int64(k), 10),
	// 		Phone:      "1234567890 " + strconv.FormatInt(int64(k), 10),
	// 		CreatedOn:  time.Now().String(),
	// 		ModifiedOn: time.Now().String(),
	// 		Age:        uint8((k + 1) % 100),
	// 	})
	// }
	// e = users.Insert(ctx, items)
	// fmt.Println(e)

	var one Customer
	if e = users.Filter(docdb.Map{"name": "name 2"}).One(ctx, &one); e != nil {
		panic(e)
	}
	fmt.Println(one)

	var sum struct {
		Total int `docdb:"total"`
	}
	if e = users.Filter(docdb.Map{}).
		Where(docdb.Map{
			"age": docdb.OpLtef(uint8(18)),
		}).
		Select(docdb.OpCountf("*", "total"), Field{Field: "name"}).
		One(ctx, &sum); e != nil {
		panic(e)
	}
	fmt.Println(sum)
}
