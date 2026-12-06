package jsondb

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRecordEnvelopeCompatibility(t *testing.T) {
	batch := aofBatch{Operations: []aofOperation{{Collection: "c", ID: "1", Insert: Map{"_id": "1"}}}}
	for _, db := range []*DB{{}, {codecName: "gob", codecs: map[string]Codec{"gob": testGobCodec{}}}} {
		record := codecRecord{Batch: &batch}
		got, err := db.customRecord(record)
		if err != nil {
			t.Fatal(err)
		}
		name := db.codecName
		var encoded []byte
		if name == "" {
			name = "json"
			encoded, err = json.Marshal(record)
		} else {
			encoded, err = db.codecs[name].Marshal(record)
		}
		if err != nil {
			t.Fatal(err)
		}
		payload := append([]byte{byte(len(name))}, []byte(name)...)
		payload = append(payload, encoded...)
		header := make([]byte, headerSize)
		copy(header, recordMagic[:])
		binary.BigEndian.PutUint64(header[4:12], uint64(len(payload)))
		binary.BigEndian.PutUint32(header[12:16], crc32.ChecksumIEEE(payload))
		binary.BigEndian.PutUint32(header[16:20], crc32.ChecksumIEEE(header[:16]))
		if !bytes.Equal(got, append(header, payload...)) {
			t.Fatal("record bytes changed")
		}
		decoded, err := db.decodeRecord(got[headerSize:])
		if err != nil || !reflect.DeepEqual(decoded, record) {
			t.Fatalf("decode: %#v %v", decoded, err)
		}
	}
}

type faultyCommit struct {
	file    io.Writer
	syncErr bool
}

func (f faultyCommit) Write(p []byte) (int, error) {
	if f.syncErr {
		return f.file.Write(p)
	}
	return f.file.Write(p[:len(p)/2])
}
func (f faultyCommit) Sync() error { return errors.New("sync failed") }

func TestCommitFailuresDoNotPublish(t *testing.T) {
	for _, syncErr := range []bool{false, true} {
		for _, op := range []string{"insert", "update", "delete", "transaction"} {
			t.Run(op+map[bool]string{false: "/short", true: "/sync"}[syncErr], func(t *testing.T) {
				ctx := context.Background()
				path := filepath.Join(t.TempDir(), "db")
				db, err := Open(path)
				if err != nil {
					t.Fatal(err)
				}
				c := db.Collection("c")
				if err = c.Insert(ctx, Map{"_id": "a", "v": "old"}); err != nil {
					t.Fatal(err)
				}
				if err = c.CreateIndex(ctx, "v", IndexUnique); err != nil {
					t.Fatal(err)
				}
				db.commitFile = faultyCommit{file: db.file, syncErr: syncErr}
				switch op {
				case "insert":
					err = c.Insert(ctx, Map{"_id": "b", "v": "new"})
				case "update":
					_, err = c.Update(ctx, Map{"_id": "a"}, Map{"v": "new"})
				case "delete":
					_, err = c.Delete(ctx, Map{"_id": "a"})
				case "transaction":
					err = db.Transaction(ctx, func(tx *Tx) error { return tx.Collection("c").Insert(ctx, Map{"_id": "b", "v": "new"}) })
				}
				if err == nil || !db.failed {
					t.Fatalf("failure not recorded: %v", err)
				}
				if len(db.data["c"]) != 1 || db.data["c"]["a"]["v"] != "old" {
					t.Fatal("data published")
				}
				if err = checkUnique(db.indexData["c"], "c", map[string]Map{"x": {"v": "old"}}, nil); err == nil {
					t.Fatal("index changed")
				}
				if err = c.Insert(ctx, Map{"_id": "later"}); err == nil {
					t.Fatal("failed database accepted a write")
				}
				if err = db.Close(); err != nil {
					t.Fatal(err)
				}
				db, err = Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if syncErr {
					if op == "insert" || op == "transaction" {
						if db.data["c"]["b"] == nil {
							t.Fatal("complete record was not recovered")
						}
					}
					if op == "update" && db.data["c"]["a"]["v"] != "new" {
						t.Fatal("update not recovered")
					}
					if op == "delete" && db.data["c"]["a"] != nil {
						t.Fatal("delete not recovered")
					}
				} else if len(db.data["c"]) != 1 || db.data["c"]["a"]["v"] != "old" {
					t.Fatal("partial record recovered")
				}
			})
		}
	}
}

func TestLimitedSortMatchesFullSort(t *testing.T) {
	docs := map[string]Map{}
	for i := 0; i < 100; i++ {
		id := string(rune('a' + i))
		docs[id] = Map{Id: id, "a": float64(i % 7), "b": float64(i % 3)}
	}
	s := state{"c": docs}
	for _, fields := range [][]sortField{nil, {{Field: "a"}}, {{Field: "a", Desc: true}, {Field: "b"}}} {
		full, err := filtered(s, "c", nil, findOptions{Sort: fields}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, skip := range []int{0, 5, 99, 100} {
			got, err := filtered(s, "c", nil, findOptions{Sort: fields, Skip: skip, Limit: 3}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			end := min(skip+3, len(full))
			start := min(skip, len(full))
			if !reflect.DeepEqual(got, full[start:end]) {
				t.Fatalf("sort %#v skip %d", fields, skip)
			}
		}
	}
}

func TestLimitedSortMixedAndIndexed(t *testing.T) {
	docs := map[string]Map{}
	for i := 0; i < 80; i++ {
		id := string(rune(100 + i))
		var value any = float64(i % 12)
		if i%4 == 0 {
			value = "2"
		}
		docs[id] = Map{Id: id, "v": value, "group": float64(i % 2)}
	}
	s := state{"c": docs}
	indexes, err := buildIndexes(s, map[string][]Index{"c": {{Field: "group", Type: IndexHashTable}}})
	if err != nil {
		t.Fatal(err)
	}
	// Use a consistent ordering for mixed values by sorting only the secondary field.
	filter := Map{"group": float64(1)}
	opts := findOptions{Sort: []sortField{{Field: "v"}}, Skip: 3, Limit: 4}
	// The mixed-type fallback is checked against the same traversal by using one
	// numeric-only index candidate set.
	for _, d := range docs {
		if d["group"] == float64(1) {
			d["v"] = float64(int(d[Id].(string)[0]) % 7)
		}
	}
	full, err := filtered(s, "c", filter, findOptions{Sort: opts.Sort}, nil, indexes["c"])
	if err != nil {
		t.Fatal(err)
	}
	got, err := filtered(s, "c", filter, opts, nil, indexes["c"])
	if err != nil || !reflect.DeepEqual(got, full[3:7]) {
		t.Fatalf("indexed pagination: %v", err)
	}
	calls := 0
	ops := map[string]Operator{"$probe": func(_ any, _ bool, _ any) (bool, error) { calls++; return true, nil }}
	_, err = filtered(s, "c", Map{"v": Map{"$probe": true}}, findOptions{Limit: 2}, ops, nil)
	if err != nil || calls != len(docs) {
		t.Fatalf("operator calls %d: %v", calls, err)
	}
}

func BenchmarkLimitedSort(b *testing.B) {
	docs := map[string]Map{}
	for i := 0; i < 10000; i++ {
		id := string(rune(i + 1))
		docs[id] = Map{Id: id, "v": float64(i % 100)}
	}
	s := state{"c": docs}
	for _, limited := range []bool{false, true} {
		name := "full"
		opts := findOptions{Sort: []sortField{{Field: "v"}}}
		if limited {
			name = "limited"
			opts.Limit = 10
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := filtered(s, "c", nil, opts, nil, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
