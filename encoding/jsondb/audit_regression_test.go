package jsondb

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestAuditQueryRegressions(t *testing.T) {
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	c := db.Collection("docs")
	if err := c.Insert(ctx, Map{"_id": "a", "n": 1, "secret": nil}, Map{"_id": "b", "n": 2}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		projection any
		secret     bool
	}{{Select{"secret": false}, false}, {Map{"secret": false}, false}, {nil, true}, {Select{}, true}} {
		rows, err := c.Find(ctx, Map{OpSelect: tc.projection})
		if err != nil || len(rows) != 2 {
			t.Fatalf("projection %v: %v %v", tc.projection, rows, err)
		}
		if _, exists := rows[0]["secret"]; exists != tc.secret {
			t.Fatalf("projection %v: unexpected fields %v", tc.projection, rows[0])
		}
	}
	for _, projection := range []any{42, "secret", []any{}, Map{"secret": 0}} {
		if _, err := c.Find(ctx, Map{OpSelect: projection}); err == nil {
			t.Fatalf("accepted projection %v", projection)
		}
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
	// Exercise both scan and indexed candidate selection; null is present.
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := c.CreateIndex(ctx, "secret", IndexHashTable); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct {
			exists bool
			id     string
		}{{true, "a"}, {false, "b"}} {
			rows, err := c.Find(ctx, Map{"secret": Map{OpExists: tc.exists}})
			if err != nil || len(rows) != 1 || rows[0][Id] != tc.id {
				t.Fatalf("exists: %v %v", rows, err)
			}
		}
		if _, err := c.Find(ctx, Map{"secret": Map{OpExists: 1}}); err == nil {
			t.Fatal("accepted invalid exists operand")
		}
	}
	rows, err := c.Aggregate(ctx, []Map{{OpMatch: Map{"secret": Map{OpExists: true}}}})
	if err != nil || len(rows) != 1 || rows[0][Id] != "a" {
		t.Fatalf("aggregate exists: %v %v", rows, err)
	}
	if n, err := c.Update(ctx, Map{"secret": Map{OpExists: false}}, Map{"secret": Map{OpSet: nil}}); err != nil || n != 1 {
		t.Fatalf("update exists: %d %v", n, err)
	}
	if n, err := c.Delete(ctx, Map{"secret": Map{OpExists: true}}); err != nil || n != 2 {
		t.Fatalf("delete exists: %d %v", n, err)
	}
	if err := db.RegisterOperator(OpSelect, func(any, bool, any) (bool, error) { return true, nil }); err == nil {
		t.Fatal("registered reserved select")
	}
}

func TestInvalidCompactionThreshold(t *testing.T) {
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 0, 1, -1} {
		path := filepath.Join(t.TempDir(), "db")
		db, err := openTestDB(path, WithCompactionThreshold(value))
		if err == nil {
			db.Close()
			t.Fatalf("accepted threshold %v", value)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("invalid option touched file: %v", err)
		}
	}
}
