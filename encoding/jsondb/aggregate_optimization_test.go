package jsondb

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAggregateOptimizedPaths(t *testing.T) {
	ctx := context.Background()
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("x")
	group := Map{OpGroup: Map{Id: nil, "count": Map{OpCount: Map{}}}}
	got, err := c.Aggregate(ctx, []Map{group})
	if err != nil || len(got) != 0 {
		t.Fatalf("empty count: %v %v", got, err)
	}
	if err = c.Insert(ctx, Map{Id: "a", "n": 0, "key": Map{"nested": []any{"a"}}, "value": 1e16}, Map{Id: "b", "n": 1, "key": Map{"nested": []any{"a"}}, "value": -1e16}, Map{Id: "c", "n": 1, "key": Map{"nested": []any{"a"}}, "value": 1}); err != nil {
		t.Fatal(err)
	}
	if err = c.CreateIndex(ctx, "n", IndexHashTable); err != nil {
		t.Fatal(err)
	}
	got, err = c.Aggregate(ctx, []Map{group})
	if err != nil || !reflect.DeepEqual(got, []Map{{Id: nil, "count": float64(3)}}) {
		t.Fatalf("count: %v %v", got, err)
	}
	got, err = c.Aggregate(ctx, []Map{{OpSkip: 0}, {OpMatch: Map{"n": 1}}, {OpMatch: Map{Id: Map{OpGte: "b"}}}, group})
	if err != nil || len(got) != 1 || got[0]["count"] != float64(2) {
		t.Fatalf("combined match: %v %v", got, err)
	}
	got, err = c.Aggregate(ctx, []Map{{OpSkip: 1}, {OpMatch: Map{"n": 1}}, group})
	if err != nil || len(got) != 1 || got[0]["count"] != float64(2) {
		t.Fatalf("skip order: %v %v", got, err)
	}
	got, err = c.Aggregate(ctx, []Map{{OpGroup: Map{Id: "$key", "total": Map{OpSum: "$value"}}}})
	if err != nil || len(got) != 1 || got[0]["total"] != float64(1) {
		t.Fatalf("group order: %v %v", got, err)
	}
	got[0][Id].(map[string]any)["nested"].([]any)[0] = "changed"
	docs, err := c.Find(ctx, Map{Id: "a"})
	if err != nil || docs[0]["key"].(map[string]any)["nested"].([]any)[0] != "a" {
		t.Fatalf("result aliases database: %v %v", docs, err)
	}
	err = db.Transaction(ctx, func(tx *Tx) error {
		if err := tx.Collection("x").Insert(ctx, Map{Id: "d"}); err != nil {
			return err
		}
		got, err := tx.Collection("x").Aggregate(ctx, []Map{group})
		if err != nil || len(got) != 1 || got[0]["count"] != float64(4) {
			return fmt.Errorf("transaction count: %v %v", got, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Aggregate(ctx, []Map{{OpSkip: 0}, {OpMatch: Map{"n": Map{"$bad": 1}}}, group}); err == nil {
		t.Fatal("invalid pushed match accepted")
	}
}

func BenchmarkAggregateOptimized(b *testing.B) {
	ctx := context.Background()
	db, err := openTestDB(filepath.Join(b.TempDir(), "db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("items")
	docs := make([]Map, 10000)
	for i := range docs {
		docs[i] = Map{Id: fmt.Sprint(i), "n": i % 1000, "group": fmt.Sprint(i % 100), "payload": strings.Repeat("x", 40)}
	}
	if err = c.Insert(ctx, docs...); err != nil {
		b.Fatal(err)
	}
	if err = c.CreateIndex(ctx, "n", IndexHashTable); err != nil {
		b.Fatal(err)
	}
	count := Map{OpGroup: Map{Id: nil, "count": Map{OpCount: Map{}}}}
	for _, tc := range []struct {
		name     string
		pipeline []Map
	}{{"count", []Map{count}}, {"skip_zero_match", []Map{{OpSkip: 0}, {OpMatch: Map{"n": 0}}, count}}, {"group", []Map{{OpGroup: Map{Id: "$group", "count": Map{OpCount: Map{}}}}}}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := c.Aggregate(ctx, tc.pipeline); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
