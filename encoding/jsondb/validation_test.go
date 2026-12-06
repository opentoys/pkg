package jsondb

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenInvalidOptions(t *testing.T) {
	for _, option := range []Option{nil, WithCompactionThreshold(math.NaN()), WithCompactionThreshold(math.Inf(1)), WithCompactionThreshold(math.Inf(-1)), WithCompactionThreshold(0), WithCompactionThreshold(1)} {
		path := filepath.Join(t.TempDir(), "db")
		db, err := Open(path, option)
		if err == nil {
			db.Close()
			t.Fatal("accepted invalid option")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("invalid option touched file: %v", err)
		}
	}
}

func TestSortConstantsAndExists(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("docs")
	if err := c.Insert(ctx, Map{Id: "a", "n": 1, "v": nil}, Map{Id: "b", "n": 2}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		direction bool
		first     string
	}{{OpAsc, "a"}, {OpDesc, "b"}} {
		rows, err := c.Find(ctx, Map{OpSort: Map{"n": tc.direction}})
		if err != nil || len(rows) != 2 || rows[0][Id] != tc.first {
			t.Fatalf("sort: %v %v", rows, err)
		}
	}
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := c.CreateIndex(ctx, "v", IndexHashTable); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct {
			exists bool
			id     string
		}{{true, "a"}, {false, "b"}} {
			filter := Map{"v": Map{OpExists: tc.exists}}
			rows, err := c.Find(ctx, filter)
			if err != nil || len(rows) != 1 || rows[0][Id] != tc.id {
				t.Fatalf("exists: %v %v", rows, err)
			}
			rows, err = c.Aggregate(ctx, []Map{{OpMatch: filter}})
			if err != nil || len(rows) != 1 || rows[0][Id] != tc.id {
				t.Fatalf("aggregate exists: %v %v", rows, err)
			}
		}
		for _, c := range []*Collection{c, db.Collection("empty")} {
			if _, err := c.Find(ctx, Map{"v": Map{OpExists: 1}}); err == nil {
				t.Fatal("accepted invalid exists operand")
			}
		}
	}
	if err := db.Transaction(ctx, func(tx *Tx) error {
		n, err := tx.Collection("docs").Update(ctx, Map{"v": Map{OpExists: false}}, Map{"v": Map{OpSet: nil}})
		if err != nil || n != 1 {
			t.Fatalf("transaction exists: %d %v", n, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Delete(ctx, Map{"v": Map{OpExists: true}}); err != nil || n != 2 {
		t.Fatalf("delete exists: %d %v", n, err)
	}
}

func TestDocumentFieldValidation(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	c := db.Collection("docs")
	for _, field := range []string{"", "$hidden"} {
		if err := c.Insert(ctx, Map{Id: "valid"}, Map{Id: "invalid", field: 1}); err == nil {
			t.Fatal("accepted invalid document field")
		}
		rows, err := c.Find(ctx, nil)
		if err != nil || len(rows) != 0 {
			t.Fatalf("partial insert: %v %v", rows, err)
		}
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		insertErr := tx.Collection("docs").Insert(ctx, Map{Id: "valid"}, Map{Id: "invalid", field: 1})
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if insertErr == nil {
			t.Fatal("transaction accepted invalid field")
		}
		rows, err = c.Find(ctx, nil)
		if err != nil || len(rows) != 0 {
			t.Fatalf("partial transaction insert: %v %v", rows, err)
		}
	}
	if err := c.Insert(ctx, Map{Id: "nested", "a.b": 1, "nested": Map{"": 1, "$key": 2}}); err != nil {
		t.Fatal(err)
	}
	// Write a legacy record directly to verify the new insertion rule does not block replay.
	if _, err := db.appendBatch(ctx, aofBatch{Operations: []aofOperation{{Collection: "docs", ID: "legacy", Insert: Map{Id: "legacy", "": 1, "$hidden": 2}}}}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Collection("docs").Find(ctx, Map{Id: "legacy"})
	if err != nil || len(rows) != 1 || rows[0]["$hidden"] != float64(2) {
		t.Fatalf("legacy replay: %v %v", rows, err)
	}
	if err := db.Compact(); err != nil {
		t.Fatal(err)
	}
}
