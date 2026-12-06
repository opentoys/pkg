package main

import (
	"context"

	"github.com/opentoys/pkg/encoding/jsondb"
)

func main() {
	db, e := jsondb.Open("data.db", jsondb.WithCompactionThreshold(.8), jsondb.WithMemCodec(jsondb.JSONMemCodec{}), jsondb.WithDiskCodec("jsonzip", jsondb.JsonZip{}))
	if e != nil {
		panic(e)
	}
	defer db.Close()

	tx, e := db.Begin(context.Background())
	if e != nil {
		return
	}
	defer tx.Rollback()

	users := tx.Collection("users")

	users.Find(context.Background(), jsondb.Map{
		jsondb.OpSort:  jsondb.Map{"created_on": false},
		jsondb.OpSkip:  0,
		jsondb.OpLimit: 0,
	})

	users.Update(context.Background(), jsondb.Map{}, jsondb.Map{})

	users.Delete(context.Background(), jsondb.Map{})

	users.Update(context.Background(), jsondb.Map{}, jsondb.Map{})

	tx.Commit()
}
