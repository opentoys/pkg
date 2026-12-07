package docdb

import (
	"encoding/binary"
	"os"
	"reflect"
	"testing"
)

func TestTransactionOverlayVisibilityAndAtomicity(t *testing.T) {
	for _, commit := range []bool{false, true} {
		name := "rollback"
		if commit {
			name = "commit"
		}
		t.Run(name, func(t *testing.T) {
			db := openTest(t)
			c := createTest(t, db, Field{Name: "n", Type: TypeInt8})
			must(t, c.Index(ctx, Index{Field: "n", Type: IndexUnique}))
			original := []Map{{Id: "a", "n": int8(1)}, {Id: "b", "n": int8(2)}, {Id: "c", "n": int8(3)}}
			must(t, c.Insert(ctx, []any{original[0], original[1], original[2]}))
			other := db.Collection("events")
			must(t, other.Create(ctx, Schema{}))
			tx, err := db.Begin(ctx)
			must(t, err)
			t.Cleanup(func() {
				if tx.active {
					must(t, tx.Rollback())
				}
			})
			tc := tx.Collection("items")
			_, err = tc.Update(ctx, Map{Id: "a"}, Map{"n": 10})
			must(t, err)
			_, err = tc.Delete(ctx, Map{Id: "b"})
			must(t, err)
			must(t, tc.Insert(ctx, Map{Id: "b", "n": 20}))
			must(t, tc.Insert(ctx, Map{Id: "new", "n": 30}))
			_, err = tc.Update(ctx, Map{Id: "new"}, Map{"n": Map{OpInc: 1}})
			must(t, err)
			must(t, tc.Insert(ctx, Map{Id: "gone", "n": 99}))
			_, err = tc.Delete(ctx, Map{Id: "gone"})
			must(t, err)
			_, err = tc.Delete(ctx, Map{Id: "c"})
			must(t, err)
			reject(t, tc.Insert(ctx, Map{Id: "a", "n": 40}))
			reject(t, tc.Insert(ctx, Map{Id: "new", "n": 40}))
			reject(t, tc.Insert(ctx, []any{Map{Id: "partial", "n": 40}, Map{Id: "new", "n": 50}}))
			_, err = tc.Update(ctx, nil, Map{"n": Map{OpInc: 100}})
			reject(t, err)
			want := []Map{{Id: "a", "n": int8(10)}, {Id: "b", "n": int8(20)}, {Id: "new", "n": int8(31)}}
			if got := find(t, tc, nil); !reflect.DeepEqual(got, want) {
				t.Fatalf("transaction rows: got %v want %v", got, want)
			}
			var typed []struct {
				ID string `docdb:"_id"`
				N  int8   `docdb:"n"`
			}
			must(t, tc.Filter(Map{"n": Map{OpGt: 10}}).Find(ctx, &typed))
			if len(typed) != 2 || typed[0].ID != "b" || typed[1].ID != "new" {
				t.Fatal(typed)
			}
			for _, filter := range []Map{
				{OpSelect: []SelectField{{Field: "*", Alias: "count", Op: OpCount}}},
				{"n": Map{OpGt: 0}, OpSelect: []SelectField{{Field: "*", Alias: "count", Op: OpCount}, {Field: "n", Alias: "sum", Op: OpSum}}},
			} {
				rows, err := queryForTest(tc, ctx, filter)
				must(t, err)
				if rows[0]["count"] != int64(3) {
					t.Fatal(rows)
				}
				if sum, has := rows[0]["sum"]; has && sum != int64(61) {
					t.Fatal(rows)
				}
			}
			must(t, tx.Collection("events").Insert(ctx, Map{Id: "event"}))
			if commit {
				must(t, tx.Commit())
			} else {
				must(t, tx.Rollback())
				want = original
			}
			if got := find(t, c, nil); !reflect.DeepEqual(got, want) {
				t.Fatalf("published rows: got %v want %v", got, want)
			}
			count := 0
			if commit {
				count = 1
			}
			if len(find(t, other, nil)) != count {
				t.Fatal("cross-collection visibility")
			}
		})
	}
}

type countedCommitFile struct {
	file          *os.File
	writes, syncs int
}

func (f *countedCommitFile) Write(b []byte) (int, error) { f.writes++; return f.file.Write(b) }
func (f *countedCommitFile) Sync() error                 { f.syncs++; return f.file.Sync() }

func TestTransactionLogsOnlyFinalRows(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, []any{Map{Id: "a", "n": 1}, Map{Id: "b", "n": 2}}))
	other := db.Collection("events")
	must(t, other.Create(ctx, Schema{}))
	info, err := db.file.Stat()
	must(t, err)
	offset := info.Size()
	file := &countedCommitFile{file: db.file}
	db.commitFile = file
	tx, err := db.Begin(ctx)
	must(t, err)
	t.Cleanup(func() {
		if tx.active {
			must(t, tx.Rollback())
		}
	})
	tc := tx.Collection("items")
	for i := 0; i < 10; i++ {
		_, err := tc.Update(ctx, Map{Id: "a"}, Map{"n": i + 10})
		must(t, err)
	}
	must(t, tc.Insert(ctx, Map{Id: "temp", "n": 99}))
	_, err = tc.Delete(ctx, Map{Id: "temp"})
	must(t, err)
	_, err = tc.Delete(ctx, Map{Id: "b"})
	must(t, err)
	must(t, tc.Insert(ctx, Map{Id: "new", "n": 3}))
	must(t, tx.Collection("events").Insert(ctx, Map{Id: "event"}))
	if file.writes != 0 || file.syncs != 0 {
		t.Fatal("transaction wrote before commit")
	}
	must(t, tx.Commit())
	if file.writes != 1 || file.syncs != 1 {
		t.Fatalf("writes=%d syncs=%d", file.writes, file.syncs)
	}
	raw, err := os.ReadFile(db.path)
	must(t, err)
	raw = raw[offset:]
	length := binary.BigEndian.Uint64(raw[4:12])
	if uint64(len(raw)) != uint64(headerSize)+length {
		t.Fatal("commit did not produce exactly one record")
	}
	record, err := db.decodeRecord(raw[headerSize:])
	must(t, err)
	if record.Batch == nil || record.Batch.Schema != nil || len(record.Batch.Operations) != 4 {
		t.Fatalf("unexpected record: %#v", record)
	}
	operations := map[string]aofOperation{}
	for _, op := range record.Batch.Operations {
		key := op.Collection + "/" + op.ID
		if _, has := operations[key]; has {
			t.Fatal("repeated row in commit")
		}
		operations[key] = op
	}
	if op, has := operations["items/a"]; !has || op.Insert || op.Delete {
		t.Fatal("missing final update")
	}
	if !operations["items/b"].Delete || !operations["items/new"].Insert || !operations["events/event"].Insert {
		t.Fatal(operations)
	}
	must(t, db.Close())
	reopened, err := Open(db.path)
	must(t, err)
	defer reopened.Close()
	want := []Map{{Id: "a", "n": 19}, {Id: "new", "n": 3}}
	if got := find(t, reopened.Collection("items"), nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("replayed %v", got)
	}
	if len(find(t, reopened.Collection("events"), nil)) != 1 {
		t.Fatal("cross-collection commit missing after replay")
	}
}
