package main

import (
	"context"
	"fmt"
	"log"

	"github.com/opentoys/pkg/encoding/jsondb"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (err error) {
	db, err := jsondb.Open("data.db", jsondb.WithCompactionThreshold(.8))
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := db.Close(); err == nil {
			err = closeErr
		}
	}()
	rows, err := db.Collection("users").Find(context.Background(), jsondb.Map{
		jsondb.OpSort:  jsondb.Map{"created_on": jsondb.OpDesc},
		jsondb.OpLimit: 10,
	})
	if err != nil {
		return err
	}
	fmt.Println(rows)
	return nil
}
