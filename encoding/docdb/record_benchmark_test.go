package docdb

import (
	"fmt"
	"testing"
)

func BenchmarkRecord(b *testing.B) {
	for _, tc := range []struct{ size, count int }{{128, 1}, {8192, 1}, {128, 16}} {
		b.Run(fmt.Sprintf("%dx%d", tc.count, tc.size), func(b *testing.B) {
			record := codecRecord{Batch: &aofBatch{}}
			for i := 0; i < tc.count; i++ {
				row := make([]byte, tc.size)
				for j := range row {
					row[j] = byte((i*31 + j*17) % 256)
				}
				record.Batch.Operations = append(record.Batch.Operations, aofOperation{Collection: "items", ID: fmt.Sprintf("id-%d", i), Row: row, Insert: true})
			}
			db := &DB{}
			encoded, err := db.customRecord(record)
			if err != nil {
				b.Fatal(err)
			}
			b.Run("encode", func(b *testing.B) {
				b.ReportAllocs()
				b.ReportMetric(float64(len(encoded)), "record-B")
				for i := 0; i < b.N; i++ {
					if _, err := db.customRecord(record); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("decode", func(b *testing.B) {
				b.ReportAllocs()
				b.ReportMetric(float64(len(encoded)), "record-B")
				for i := 0; i < b.N; i++ {
					if _, err := db.decodeRecord(encoded[headerSize:]); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}
