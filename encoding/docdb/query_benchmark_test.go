package docdb

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func BenchmarkFilterAndGroup(b *testing.B) {
	ctx := context.Background()
	db, err := Open(filepath.Join(b.TempDir(), "db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("items")
	if err = c.Create(ctx, Schema{Fields: []Field{{Name: "n", Type: TypeInt}, {Name: "g", Type: TypeInt}}}); err != nil {
		b.Fatal(err)
	}
	docs := make([]any, 2000)
	for i := range docs {
		docs[i] = Map{Id: fmt.Sprint(i), "n": i, "g": i % 100}
	}
	if err = c.Insert(ctx, docs); err != nil {
		b.Fatal(err)
	}
	if err = c.Index(ctx, Index{Field: "n", Type: IndexSkipTable}); err != nil {
		b.Fatal(err)
	}
	b.Run("indexed", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var out []Map
			if err := c.Filter(Map{"n": Map{OpGte: 1900}}).Find(ctx, &out); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("group", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var out []Map
			if err := c.Filter(Map{OpGroup: []string{"g"}, OpSelect: []SelectField{{Field: "*", Alias: "n", Op: OpCount}}}).Find(ctx, &out); err != nil {
				b.Fatal(err)
			}
		}
	})
}
