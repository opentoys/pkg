package docdb

import (
	"fmt"
	"path/filepath"
	"testing"
)

// Each operation stages 200 individual inserts and rolls back, excluding disk sync.
func BenchmarkTransactionInsert(b *testing.B) {
	for _, size := range []int{0, 10000, 100000} {
		b.Run(fmt.Sprintf("base=%d", size), func(b *testing.B) {
			db, err := Open(filepath.Join(b.TempDir(), "data"))
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() {
				if err := db.Close(); err != nil {
					b.Error(err)
				}
			})
			c := db.Collection("items")
			if err := c.Create(ctx, Schema{}); err != nil {
				b.Fatal(err)
			}
			if size > 0 {
				docs := make([]any, size)
				for i := range docs {
					docs[i] = Map{Id: fmt.Sprintf("base%d", i)}
				}
				if err := c.Insert(ctx, docs...); err != nil {
					b.Fatal(err)
				}
			}
			docs := make([]any, 200)
			for i := range docs {
				docs[i] = Map{Id: fmt.Sprintf("new%d", i)}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				tx, err := db.Begin(ctx)
				if err != nil {
					b.Fatal(err)
				}
				c := tx.Collection("items")
				for _, doc := range docs {
					if err := c.Insert(ctx, doc); err != nil {
						tx.Rollback()
						b.Fatal(err)
					}
				}
				if err := tx.Rollback(); err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
		})
	}
}
