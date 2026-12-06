package jsondb

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Run with -benchtime=1x; retained-B/doc measures live heap after GC.
func BenchmarkRetainedDocuments(b *testing.B) {
	const count = 10000
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	db, err := openTestDB(filepath.Join(b.TempDir(), "db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	docs := make([]Map, count)
	for i := range docs {
		docs[i] = Map{Id: fmt.Sprint(i), "group": i % 100, "payload": strings.Repeat("x", 256)}
	}
	if err = db.Collection("c").Insert(context.Background(), docs...); err != nil {
		b.Fatal(err)
	}
	docs = nil
	runtime.GC()
	runtime.GC() // Drop temporary JSON encoder buffers from sync.Pool.
	runtime.ReadMemStats(&after)
	b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc))/count, "retained-B/doc")
	runtime.KeepAlive(db)
}
