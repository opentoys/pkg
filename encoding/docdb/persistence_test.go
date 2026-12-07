package docdb

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type xorCodec struct{}

func (xorCodec) Encode(b []byte) ([]byte, error) {
	out := append([]byte(nil), b...)
	for i := range out {
		out[i] ^= 0xa5
	}
	return out, nil
}
func (c xorCodec) Decode(b []byte) ([]byte, error) { return c.Encode(b) }

type failCodec struct{ fail bool }

func (c *failCodec) Encode(b []byte) ([]byte, error) {
	if c.fail {
		return nil, errors.New("codec failed")
	}
	return b, nil
}
func (*failCodec) Decode(b []byte) ([]byte, error) { return b, nil }

type failingFile struct{ short, sync bool }

func (f failingFile) Write(b []byte) (int, error) {
	if f.short {
		return len(b) - 1, nil
	}
	if f.sync {
		return len(b), nil
	}
	return 0, io.ErrClosedPipe
}
func (f failingFile) Sync() error { return errors.New("sync failed") }
func TestPersistenceCodecs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		codec Codec
	}{{"json", nil}, {"zip", GzipCodec{}}, {"xor", xorCodec{}}} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db")
			var opts []Option
			if tc.codec != nil {
				opts = []Option{WithCodec(tc.name, tc.codec)}
			}
			db, err := Open(path, opts...)
			must(t, err)
			c := createTest(t, db, Field{Name: "n", Type: TypeUint64}, Field{Name: "s", Type: TypeString}, Field{Name: "b", Type: TypeBytes, Nullable: true})
			must(t, c.Insert(ctx, []any{Map{Id: "a", "n": uint64(math.MaxUint64), "s": string(make([]byte, 9000)), "b": []byte{0, 255}}, Map{Id: "b", "b": []byte{}}}))
			must(t, c.Alter(ctx, []Field{{Name: "extra", Type: TypeInt8}}))
			_, err = c.Update(ctx, Map{Id: "a"}, Map{"extra": 3})
			must(t, err)
			must(t, c.Index(ctx, Index{Field: "n", Type: IndexSkipTable}))
			must(t, c.Index(ctx, Index{Op: Mod, Field: "n", Type: IndexUnique}))
			must(t, c.Index(ctx, Index{Op: Del, Field: "n"}))
			must(t, c.Alter(ctx, []Field{{Op: Del, Name: "s"}}))
			want := find(t, c, nil)
			must(t, db.Close())
			db, err = Open(path, opts...)
			must(t, err)
			c = db.Collection("items")
			if !reflect.DeepEqual(want, find(t, c, nil)) {
				t.Fatal("log replay")
			}
			must(t, db.Compact())
			must(t, db.Close())
			db, err = Open(path, opts...)
			must(t, err)
			defer db.Close()
			if !reflect.DeepEqual(want, find(t, db.Collection("items"), nil)) {
				t.Fatal("snapshot replay")
			}
			raw, err := os.ReadFile(path)
			must(t, err)
			if !bytes.Equal(raw[:4], []byte{'D', 'D', 'B', 2}) {
				t.Fatal(raw[:4])
			}
			if tc.codec != nil {
				must(t, db.Close())
				_, err := Open(path)
				reject(t, err)
				if !strings.Contains(err.Error(), "not registered") {
					t.Fatal(err)
				}
			}
		})
	}
}
func TestFailureAtomicity(t *testing.T) {
	for _, failure := range []failingFile{{}, {short: true}, {sync: true}} {
		t.Run(fmtFailure(failure), func(t *testing.T) {
			for _, op := range []string{"insert", "update", "delete", "alter", "index", "transaction"} {
				t.Run(op, func(t *testing.T) {
					db := openTest(t)
					c := createTest(t, db, Field{Name: "n", Type: TypeInt})
					must(t, c.Insert(ctx, Map{Id: "a", "n": 1}))
					must(t, c.Index(ctx, Index{Field: "n", Type: IndexHashTable}))
					before := find(t, c, nil)
					db.commitFile = failure
					var err error
					switch op {
					case "insert":
						err = c.Insert(ctx, Map{"n": 2})
					case "update":
						_, err = c.Update(ctx, nil, Map{"n": 2})
					case "delete":
						_, err = c.Delete(ctx, nil)
					case "alter":
						err = c.Alter(ctx, []Field{{Name: "new", Type: TypeString}})
					case "index":
						err = c.Index(ctx, Index{Op: Mod, Field: "n", Type: IndexUnique})
					case "transaction":
						err = db.Transaction(ctx, func(tx *Tx) error { return tx.Collection("items").Insert(ctx, Map{"n": 2}) })
					}
					reject(t, err)
					if !db.failed {
						t.Fatal("write failure not recorded")
					}
					if !reflect.DeepEqual(before, find(t, c, nil)) {
						t.Fatal("failure published data")
					}
					if db.data[c.name].layout.positions["new"] != 0 {
						t.Fatal("failure published schema")
					}
					indexes, err := c.Indexes(ctx)
					must(t, err)
					if indexes[0].Type != IndexHashTable {
						t.Fatal("failure published index")
					}
				})
			}
		})
	}
}
func fmtFailure(f failingFile) string {
	if f.short {
		return "short"
	}
	if f.sync {
		return "sync"
	}
	return "write"
}
func TestCodecFailureAndSchemaRollback(t *testing.T) {
	codec := &failCodec{}
	db := openTest(t, WithCodec("test", codec))
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "a", "n": 1}))
	codec.fail = true
	reject(t, c.Alter(ctx, []Field{{Name: "new", Type: TypeInt}}))
	reject(t, c.Insert(ctx, Map{"n": 2}))
	if len(find(t, c, nil)) != 1 || db.data[c.name].layout.positions["new"] != 0 {
		t.Fatal("codec failure published")
	}
	codec.fail = false
	must(t, c.Insert(ctx, Map{"n": 2}))
}
func TestInvalidHeadersPreserveFile(t *testing.T) {
	for _, data := range [][]byte{[]byte("X"), []byte("DX"), []byte("DDX"), []byte("DDB\x01partial"), append([]byte("invalid"), make([]byte, 40)...)} {
		path := filepath.Join(t.TempDir(), "invalid")
		must(t, os.WriteFile(path, data, 0600))
		_, err := Open(path)
		reject(t, err)
		after, err := os.ReadFile(path)
		must(t, err)
		if !bytes.Equal(data, after) {
			t.Fatal("invalid file changed")
		}
	}
}
func TestTruncatedAndCorruptLogs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	must(t, err)
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "a", "n": 1}))
	must(t, db.Close())
	good, err := os.ReadFile(path)
	must(t, err)
	tail, err := (&DB{}).customRecord(codecRecord{Batch: &aofBatch{}})
	must(t, err)
	for _, n := range []int{1, 10, len(tail) - 1} {
		must(t, os.WriteFile(path, append(append([]byte{}, good...), tail[:n]...), 0600))
		db, err = Open(path)
		must(t, err)
		if len(find(t, db.Collection("items"), nil)) != 1 {
			t.Fatal("tail recovery lost data")
		}
		must(t, db.Close())
		after, err := os.ReadFile(path)
		must(t, err)
		if !bytes.Equal(good, after) {
			t.Fatal("tail not truncated")
		}
	}
	corrupt := append([]byte{}, good...)
	corrupt[len(corrupt)-1] ^= 1
	must(t, os.WriteFile(path, corrupt, 0600))
	_, err = Open(path)
	reject(t, err)
	after, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(after, corrupt) {
		t.Fatal("corruption truncated")
	}
}
func TestMalformedReplay(t *testing.T) {
	d, _ := createDefinition("items", Schema{Fields: []Field{{Name: "n", Type: TypeInt}}})
	s, err := makeCollection(d, nil)
	must(t, err)
	row, err := s.layout.encode(Map{Id: "a", "n": 1})
	must(t, err)
	for _, record := range []codecRecord{
		{Snapshot: &snapshot{Collections: []snapshotCollection{{Definition: d, Rows: map[string][]byte{"a": row[:1]}}}}},
		{Snapshot: &snapshot{Collections: []snapshotCollection{{Definition: d, Rows: map[string][]byte{"b": row}}}}},
		{Batch: &aofBatch{Operations: []aofOperation{{Collection: "missing", ID: "a", Row: row, Insert: true}}}},
		{Batch: &aofBatch{Schema: &schemaChange{Name: "missing", Fields: []fieldChange{{Op: Del, Name: "n"}}}}},
	} {
		b, err := (&DB{}).customRecord(record)
		must(t, err)
		path := filepath.Join(t.TempDir(), "bad")
		must(t, os.WriteFile(path, b, 0600))
		_, err = Open(path)
		reject(t, err)
	}
}
func TestCodecOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	for _, option := range []Option{nil, WithCompactionThreshold(0), WithCodec("x", nil), WithCodec("x", (*failCodec)(nil))} {
		_, err := Open(path, option)
		reject(t, err)
	}
	db := openTest(t, WithCodec("zip", GzipCodec{}))
	c := createTest(t, db)
	must(t, c.Insert(ctx, Map{}))
	must(t, db.Close())
	reopened, err := Open(db.path, WithCodec("zip", GzipCodec{}))
	must(t, err)
	defer reopened.Close()
	must(t, reopened.Collection("items").Insert(ctx, Map{}))
}

func TestAutomaticCompaction(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "n", Type: TypeInt})
	must(t, c.Insert(ctx, Map{Id: "x", "n": 1}))
	db.total = minCompactionSize + 1
	db.live = 1
	_, err := c.Update(ctx, nil, Map{"n": 2})
	must(t, err)
	if db.total != db.live || db.total >= minCompactionSize {
		t.Fatal("automatic compaction did not run")
	}
	must(t, db.Close())
	next, err := Open(db.path)
	must(t, err)
	defer next.Close()
	if find(t, next.Collection("items"), nil)[0]["n"] != 2 {
		t.Fatal("automatic snapshot")
	}
}
func TestCompactionFailurePreservesFile(t *testing.T) {
	codec := &failCodec{}
	db := openTest(t, WithCodec("test", codec))
	c := createTest(t, db)
	must(t, c.Insert(ctx, Map{}))
	before, err := os.ReadFile(db.path)
	must(t, err)
	codec.fail = true
	reject(t, db.Compact())
	after, err := os.ReadFile(db.path)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("failed compact modified file")
	}
	if len(find(t, c, nil)) != 1 {
		t.Fatal("failed compact modified data")
	}
}
func TestSchemaLogContainsOperationsOnlyInRequests(t *testing.T) {
	db := openTest(t)
	c := createTest(t, db, Field{Name: "a", Type: TypeInt})
	must(t, c.Alter(ctx, []Field{{Op: Mod, Name: "a", Type: TypeInt, Nullable: true}}))
	must(t, c.Index(ctx, Index{Field: "a", Type: IndexHashTable}))
	must(t, c.Index(ctx, Index{Op: Mod, Field: "a", Type: IndexUnique}))
	raw, err := os.ReadFile(db.path)
	must(t, err)
	off := 0
	var changes []schemaChange
	for off < len(raw) {
		n := int(binary.BigEndian.Uint64(raw[off+4 : off+12]))
		record, err := db.decodeRecord(raw[off+headerSize : off+headerSize+n])
		must(t, err)
		changes = append(changes, *record.Batch.Schema)
		off += headerSize + n
	}
	if changes[1].Fields[0].Op != Mod || changes[3].Index.Op != Mod {
		t.Fatal("change op missing from log")
	}
	b, err := json.Marshal(db.snapshot())
	must(t, err)
	if bytes.Contains(b, []byte(`"Op"`)) {
		t.Fatal("current definition stores operations")
	}
}

func TestBinaryRecordContainsRawRow(t *testing.T) {
	row := []byte("unique raw bytes \x00\xff\x01")
	record := codecRecord{Batch: &aofBatch{Operations: []aofOperation{{Collection: "c", ID: "id", Row: row, Insert: true}}}}
	b, err := (&DB{}).customRecord(record)
	must(t, err)
	if !bytes.Contains(b, row) {
		t.Fatal("row was transformed")
	}
	decoded, err := (&DB{}).decodeRecord(b[headerSize:])
	must(t, err)
	if !bytes.Equal(decoded.Batch.Operations[0].Row, row) {
		t.Fatal("row changed")
	}
}

func TestMalformedBinaryRecord(t *testing.T) {
	record := codecRecord{Batch: &aofBatch{Operations: []aofOperation{{Collection: "c", ID: "id", Row: []byte{1, 2, 3}, Insert: true}}}}
	b, err := recordEncode(record)
	must(t, err)
	for i := range b {
		if _, err := recordDecode(b[:i]); err == nil {
			t.Fatalf("accepted truncated record at %d", i)
		}
	}
	for _, b := range [][]byte{{2, 0xff}, {2, 1, 0, 0, 8}, {3, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 1}, append(b, 0)} {
		if _, err := recordDecode(b); err == nil {
			t.Fatalf("accepted malformed record %x", b)
		}
	}
}
