package docdb

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestStorageBenchmark is opt-in because it writes 100,000 documents per case.
// Run DOCDB_BENCH=1 go test ./encoding/docdb -run '^TestStorageBenchmark$' -v -count=1.
func TestStorageBenchmark(t *testing.T) {
	if os.Getenv("DOCDB_BENCH") != "1" {
		t.Skip("set DOCDB_BENCH=1")
	}
	ctx := context.Background()
	for _, width := range []int{0, 32, 128} {
		runtime.GC()
		var before runtime.MemStats
		runtime.ReadMemStats(&before)
		db, err := Open(filepath.Join(t.TempDir(), fmt.Sprint(width)))
		if err != nil {
			t.Fatal(err)
		}
		cols := make([]*Collection, 10)
		for k := range cols {
			cols[k] = db.Collection(fmt.Sprintf("c%d", k))
			fields := make([]Field, 19)
			for j := range fields {
				typ := TypeInt64
				if width > 0 {
					typ = TypeString
				}
				fields[j] = Field{Name: fmt.Sprintf("f%02d", j), Type: typ}
			}
			if err := cols[k].Create(ctx, Schema{Fields: fields}); err != nil {
				t.Fatal(err)
			}
			for start := 0; start < 10000; start += 1000 {
				docs := make([]any, 1000)
				for r := range docs {
					i := start + r
					d := Map{Id: fmt.Sprintf("%010d", i)}
					for j := 0; j < 19; j++ {
						var v any = int64(i + j)
						if width > 0 {
							s := fmt.Sprint(i + j)
							v = strings.Repeat("0", width-len(s)) + s
						}
						d[fmt.Sprintf("f%02d", j)] = v
					}
					docs[r] = d
				}
				if err := cols[k].Insert(ctx, docs); err != nil {
					t.Fatal(err)
				}
			}
		}
		runtime.GC()
		var plain runtime.MemStats
		runtime.ReadMemStats(&plain)
		for _, c := range cols {
			if err := c.Index(ctx, Index{Field: "f00", Type: IndexSkipTable}); err != nil {
				t.Fatal(err)
			}
		}
		runtime.GC()
		var indexed runtime.MemStats
		runtime.ReadMemStats(&indexed)
		t.Logf("RESULT width=%d heap=%d index_delta=%d indexed_heap=%d", width, int64(plain.HeapAlloc)-int64(before.HeapAlloc), int64(indexed.HeapAlloc)-int64(plain.HeapAlloc), int64(indexed.HeapAlloc)-int64(before.HeapAlloc))
		var threshold any = int64(9900)
		if width > 0 {
			threshold = strings.Repeat("0", width-4) + "9900"
		}
		counter := int64(40)

		work := []struct {
			name string
			run  func() error
		}{
			{"query", func() error { var out []Map; return cols[0].Filter(Map{"f00": Map{OpGte: threshold}}).Find(ctx, &out) }},
			{"update", func() error {
				counter++
				var changed any = counter % 2
				if width > 0 {
					changed = strings.Repeat("0", width-1) + fmt.Sprint(counter%2)
				}
				_, err := cols[0].Update(ctx, Map{Id: "0000000000"}, Map{"f01": changed})
				return err
			}},
			{"aggregate", func() error {
				_, err := queryForTest(cols[0], ctx, Map{OpSelect: []SelectField{{Field: "*", Alias: "n", Op: OpCount}}})
				return err
			}},
		}
		work = append(work, struct {
			name string
			run  func() error
		}{"group", func() error {
			_, err := queryForTest(cols[0], ctx, Map{OpGroup: []string{"f01"}, OpSelect: []SelectField{{Field: "*", Alias: "n", Op: OpCount}}})
			return err
		}})

		for _, w := range work {
			if err := w.run(); err != nil {
				t.Fatal(err)
			}
			runtime.GC()
			var a, b runtime.MemStats
			runtime.ReadMemStats(&a)
			start := time.Now()
			const runs = 10
			for range runs {
				if err := w.run(); err != nil {
					t.Fatal(err)
				}
			}
			elapsed := time.Since(start)
			runtime.ReadMemStats(&b)
			t.Logf("RESULT width=%d op=%s ns=%d bytes=%d allocs=%d", width, w.name, elapsed.Nanoseconds()/runs, (b.TotalAlloc-a.TotalAlloc)/runs, (b.Mallocs-a.Mallocs)/runs)
		}
		runtime.KeepAlive(db)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
