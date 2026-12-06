package main

import (
	"context"
	"fmt"
	"log"

	"github.com/opentoys/pkg/encoding/docdb"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (err error) {
	db, err := docdb.Open("data.db", docdb.WithCompactionThreshold(.8))
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := db.Close(); err == nil {
			err = closeErr
		}
	}()
	rows, err := db.Collection("users").Find(context.Background(), docdb.Map{
		docdb.OpSort:  docdb.Map{"created_on": docdb.OpDesc},
		docdb.OpLimit: 10,
	})
	if err != nil {
		return err
	}
	fmt.Println(rows)
	return nil
}
