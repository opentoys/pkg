package jsondb

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestJSONMemCodec(t *testing.T) {
	c := JSONMemCodec{}
	keys := []string{"plain", "a.b", "*", "?", "#", "@this", "a|b", ":key", "-1", "0", "a\\b", "", "引号\"键", "a\nb", "a.[*]?#|@\\:"}
	values := []any{nil, true, false, float64(2.5), "", strings.Repeat("x", 1000), []any{nil, "a", float64(3)}, Map{"x": float64(1)}}
	for _, key := range keys {
		for _, value := range values {
			t.Run(fmt.Sprintf("%q/%T", key, value), func(t *testing.T) {
				b, err := c.Encode(Map{"keep": true, key: value})
				if err != nil {
					t.Fatal(err)
				}
				got, ok, err := c.Get(b, key)
				if err != nil || !ok || !reflect.DeepEqual(got, value) {
					t.Fatalf("Get: %#v %v %v (%s)", got, ok, err, b)
				}
				for _, next := range values {
					b, err = c.Set(b, key, next)
					if err != nil {
						t.Fatal(err)
					}
					var d Map
					if err = c.Decode(b, &d); err != nil || !reflect.DeepEqual(d[key], next) || len(d) != 2 {
						t.Fatalf("Set: %s %v", b, err)
					}
				}
				b, err = c.Delete(b, key)
				if err != nil {
					t.Fatal(err)
				}
				if _, ok, err = c.Get(b, key); ok || err != nil {
					t.Fatalf("Delete: %s %v", b, err)
				}
				again, err := c.Delete(b, key)
				if err != nil || !bytes.Equal(b, again) {
					t.Fatalf("missing delete: %s %v", again, err)
				}
			})
		}
	}
	for _, bad := range [][]byte{nil, []byte("null"), []byte("[]"), []byte("{broken}")} {
		if _, _, err := c.Get(bad, "x"); err == nil {
			t.Fatal("Get accepted invalid input")
		}
		if _, err := c.Set(bad, "x", 1); err == nil {
			t.Fatal("Set accepted invalid input")
		}
		if _, err := c.Delete(bad, "x"); err == nil {
			t.Fatal("Delete accepted invalid input")
		}
	}
	for _, v := range []any{math.NaN(), math.Inf(1), make(chan int)} {
		if _, err := c.Encode(v); err == nil {
			t.Fatal("Encode accepted invalid value")
		}
		if _, err := c.Set([]byte(`{}`), "x", v); err == nil {
			t.Fatal("Set accepted invalid value")
		}
	}
	if err := c.Decode([]byte("{"), new(Map)); err == nil {
		t.Fatal("Decode accepted invalid input")
	}
}

// xorMem has a non-JSON representation and deliberately edits Set/Delete inputs.
type xorMem struct {
	fail      string
	at, calls int
}

var errMem = errors.New("memory codec failed")

func xorBytes(b []byte) []byte {
	out := bytes.Clone(b)
	for i := range out {
		out[i] ^= 0xa5
	}
	return out
}
func (c *xorMem) failure(method string) error {
	if c.fail == method {
		c.calls++
		if c.at == 0 || c.calls == c.at {
			return errMem
		}
	}
	return nil
}
func (c *xorMem) Encode(v any) ([]byte, error) {
	if err := c.failure("Encode"); err != nil {
		return nil, err
	}
	b, err := (JSONMemCodec{}).Encode(v)
	return xorBytes(b), err
}
func (c *xorMem) Decode(b []byte, v any) error {
	if err := c.failure("Decode"); err != nil {
		return err
	}
	return (JSONMemCodec{}).Decode(xorBytes(b), v)
}
func (c *xorMem) Get(b []byte, k string) (any, bool, error) {
	if err := c.failure("Get"); err != nil {
		return nil, false, err
	}
	return (JSONMemCodec{}).Get(xorBytes(b), k)
}
func (c *xorMem) edit(b []byte, k string, v any, del bool) ([]byte, error) {
	plain := xorBytes(b)
	var next []byte
	var err error
	method := "Set"
	if del {
		method = "Delete"
		next, err = (JSONMemCodec{}).Delete(plain, k)
	} else {
		next, err = (JSONMemCodec{}).Set(plain, k, v)
	}
	if err != nil {
		return nil, err
	}
	next = xorBytes(next)
	copy(b, next)
	if err = c.failure(method); err != nil {
		return nil, err
	}
	return next, nil
}
func (c *xorMem) Set(b []byte, k string, v any) ([]byte, error) { return c.edit(b, k, v, false) }
func (c *xorMem) Delete(b []byte, k string) ([]byte, error)     { return c.edit(b, k, nil, true) }

func TestMemoryAndDiskCodecIndependence(t *testing.T) {
	gobOnce.Do(func() { gob.Register(map[string]any{}); gob.Register([]any{}) })
	for _, disk := range []struct {
		name  string
		codec DiskCodec
	}{{"", nil}, {"zip", JsonZip{}}, {"gob", testGobCodec{}}} {
		t.Run(disk.name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "db")
			opts := []Option{WithMemCodec(&xorMem{})}
			if disk.codec != nil {
				opts = append(opts, WithDiskCodec(disk.name, disk.codec))
			}
			db, err := openTestDB(path, opts...)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { db.Close() }()
			c := db.Collection("c")
			if err = c.Insert(ctx, Map{Id: "a", "v": 1, "a.b": nil}, Map{Id: "b", "v": 2}); err != nil {
				t.Fatal(err)
			}
			if bytes.HasPrefix(db.data["c"]["a"], []byte("{")) {
				t.Fatal("JSON bytes stored")
			}
			for _, typ := range []string{IndexUnique, IndexHashTable, IndexSkipTable, IndexInvertedRoaring} {
				if err = c.CreateIndex(ctx, "v", typ); err != nil {
					t.Fatal(err)
				}
			}
			if n, e := c.Update(ctx, Map{"v": 1}, Map{"v": Map{OpInc: 2}, "long": strings.Repeat("x", 200), "a.b": Map{OpUnset: true}}); e != nil || n != 1 {
				t.Fatalf("update %d %v", n, e)
			}
			err = db.Transaction(ctx, func(tx *Tx) error {
				tc := tx.Collection("c")
				if _, e := tc.Update(ctx, Map{Id: "a"}, Map{"long": "s"}); e != nil {
					return e
				}
				if _, e := tc.Delete(ctx, Map{Id: "b"}); e != nil {
					return e
				}
				return tc.Insert(ctx, Map{Id: "c", "v": 4})
			})
			if err != nil {
				t.Fatal(err)
			}
			if err = db.Transaction(ctx, func(tx *Tx) error {
				_, e := tx.Collection("c").Update(ctx, nil, Map{"v": 100})
				if e != nil {
					return e
				}
				return errMem
			}); !errors.Is(err, errMem) {
				t.Fatal(err)
			}
			rows, err := c.Find(ctx, Map{OpSort: Map{"v": -1}})
			if err != nil || len(rows) != 2 || rows[0][Id] != "c" || rows[1]["long"] != "s" {
				t.Fatalf("find %v %v", rows, err)
			}
			grouped, err := c.Aggregate(ctx, []Map{{OpMatch: Map{"v": Map{OpGte: 3}}}, {OpGroup: Map{Id: nil, "sum": Map{OpSum: "$v"}}}})
			if err != nil || len(grouped) != 1 || grouped[0]["sum"] != float64(7) {
				t.Fatalf("aggregate %v %v", grouped, err)
			}
			db.Close()
			// Replay with explicitly configured JSON memory storage before compacting.
			readOpts := []Option{WithMemCodec(JSONMemCodec{})}
			if disk.codec != nil {
				readOpts = append(readOpts, WithDiskCodec(disk.name, disk.codec))
			}
			readOpts = append(readOpts, WithDiskCodec("json", JSONMemCodec{}))
			db, err = Open(path, readOpts...)
			if err != nil {
				t.Fatal(err)
			}
			got, e := db.Collection("c").Find(ctx, Map{OpSort: Map{"v": -1}})
			if e != nil || !reflect.DeepEqual(rows, got) {
				t.Fatalf("replay %v %v", got, e)
			}
			if err = db.Compact(); err != nil {
				t.Fatal(err)
			}
			db.Close()
			db, err = openTestDB(path, WithMemCodec(&xorMem{}))
			if err != nil {
				t.Fatal(err)
			}
			got, e = db.Collection("c").Find(ctx, Map{OpSort: Map{"v": -1}})
			if e != nil || !reflect.DeepEqual(rows, got) {
				t.Fatalf("snapshot %v %v", got, e)
			}
			if err = db.Compact(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMemoryCodecFailuresDoNotPublish(t *testing.T) {
	for _, method := range []string{"Encode", "Get", "Set", "Delete", "Decode"} {
		for _, transaction := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/tx=%v", method, transaction), func(t *testing.T) {
				ctx := context.Background()
				codec := &xorMem{}
				path := filepath.Join(t.TempDir(), "db")
				db, err := openTestDB(path, WithMemCodec(codec))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				c := db.Collection("c")
				if err = c.Insert(ctx, Map{Id: "a", "v": "old"}, Map{Id: "b", "v": "two"}); err != nil {
					t.Fatal(err)
				}
				if err = c.CreateIndex(ctx, "v", IndexUnique); err != nil {
					t.Fatal(err)
				}
				old := bytes.Clone(db.data["c"]["a"])
				oldFile, _ := os.ReadFile(path)
				codec.fail = method
				run := func(c *Collection) error {
					switch method {
					case "Encode":
						return c.Insert(ctx, Map{Id: "x", "v": "x"})
					case "Delete":
						_, err = c.Update(ctx, nil, Map{"v": Map{OpUnset: true}})
					default:
						_, err = c.Update(ctx, Map{Id: "a"}, Map{"v": Map{OpSet: "new"}})
					}
					return err
				}
				if transaction {
					err = db.Transaction(ctx, func(tx *Tx) error { return run(tx.Collection("c")) })
				} else {
					err = run(c)
				}
				if !errors.Is(err, errMem) {
					t.Fatalf("expected codec error, got %v", err)
				}
				codec.fail = ""
				codec.calls = 0
				if !bytes.Equal(old, db.data["c"]["a"]) || len(db.data["c"]) != 2 {
					t.Fatal("committed data changed")
				}
				now, _ := os.ReadFile(path)
				if !bytes.Equal(oldFile, now) {
					t.Fatal("file changed")
				}
				if err = checkUniqueMaps(db.indexData["c"], "c", map[string]Map{"x": {"v": "old"}}, nil); err == nil {
					t.Fatal("index changed")
				}
				rows, e := c.Find(ctx, Map{"v": "old"})
				if e != nil || len(rows) != 1 || rows[0][Id] != "a" {
					t.Fatalf("find %v %v", rows, e)
				}
			})
		}
	}
}

func TestMemCodecReadFailures(t *testing.T) {
	ctx := context.Background()
	codec := &xorMem{}
	path := filepath.Join(t.TempDir(), "db")
	db, err := openTestDB(path, WithMemCodec(codec))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("c")
	if err = c.Insert(ctx, Map{Id: "a", "v": 1}); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"Get", "Decode"} {
		codec.fail = method
		if _, err = c.Find(ctx, Map{"v": 1}); !errors.Is(err, errMem) {
			t.Fatalf("Find: %v", err)
		}
		if method == "Get" {
			if err = c.CreateIndex(ctx, "v", IndexUnique); !errors.Is(err, errMem) {
				t.Fatalf("index: %v", err)
			}
			if _, err = c.Aggregate(ctx, []Map{{OpGroup: Map{Id: "$v", "n": Map{OpSum: 1}}}}); !errors.Is(err, errMem) {
				t.Fatalf("aggregate: %v", err)
			}
		} else {
			if err = db.Compact(); !errors.Is(err, errMem) {
				t.Fatalf("compact: %v", err)
			}
		}
	}
	codec.fail = ""
	db.Close()
	codec.fail = "Encode"
	if reopened, e := openTestDB(path, WithMemCodec(codec)); !errors.Is(e, errMem) {
		if reopened != nil {
			reopened.Close()
		}
		t.Fatalf("replay: %v", e)
	}
}

func TestNilCodecs(t *testing.T) {
	var mem *xorMem
	var disk *JSONMemCodec
	for _, opt := range []Option{WithMemCodec(nil), WithMemCodec(mem), WithDiskCodec("x", nil), WithDiskCodec("x", disk)} {
		if db, err := openTestDB(filepath.Join(t.TempDir(), "db"), opt); err == nil {
			db.Close()
			t.Fatal("nil codec accepted")
		}
	}
}
func TestConcurrentMemoryReads(t *testing.T) {
	ctx := context.Background()
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("c")
	if err = c.Insert(ctx, Map{Id: "a", "v": 1}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if _, err := c.Find(ctx, Map{"v": 1}); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
}

func TestFailedBatchKeepsStagedBytes(t *testing.T) {
	for _, method := range []string{"Encode", "Set", "Delete"} {
		t.Run(method, func(t *testing.T) {
			ctx := context.Background()
			codec := &xorMem{}
			db, err := openTestDB(filepath.Join(t.TempDir(), "db"), WithMemCodec(codec))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			c := db.Collection("c")
			if err = c.Insert(ctx, Map{Id: "a", "v": 1}, Map{Id: "b", "v": 2}); err != nil {
				t.Fatal(err)
			}
			tx, err := db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if tx.active {
					tx.Rollback()
				}
			}()
			tc := tx.Collection("c")
			if _, err = tc.Update(ctx, Map{Id: "a"}, Map{"v": 10}); err != nil {
				t.Fatal(err)
			}
			staged := bytes.Clone(tx.staged["c"]["a"])
			codec.fail = method
			codec.at = 2
			switch method {
			case "Encode":
				err = tc.Insert(ctx, Map{Id: "x"}, Map{Id: "y"})
			case "Set":
				_, err = tc.Update(ctx, nil, Map{"v": 100})
			case "Delete":
				_, err = tc.Update(ctx, nil, Map{"v": Map{OpUnset: true}})
			}
			if !errors.Is(err, errMem) {
				t.Fatalf("error: %v", err)
			}
			if !bytes.Equal(staged, tx.staged["c"]["a"]) || len(tx.staged["c"]) != 1 {
				t.Fatal("failed batch changed staged data")
			}
			codec.fail = ""
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
			rows, err := c.Find(ctx, nil)
			if err != nil || len(rows) != 2 || rows[0]["v"] != float64(10) || rows[1]["v"] != float64(2) {
				t.Fatalf("committed: %v %v", rows, err)
			}
		})
	}
}

func TestInPlaceMemoryUpdateSyncFailure(t *testing.T) {
	ctx := context.Background()
	codec := &xorMem{}
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"), WithMemCodec(codec))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("c")
	if err = c.Insert(ctx, Map{Id: "a", "v": "old"}); err != nil {
		t.Fatal(err)
	}
	if err = c.CreateIndex(ctx, "v", IndexUnique); err != nil {
		t.Fatal(err)
	}
	old := bytes.Clone(db.data["c"]["a"])
	db.commitFile = faultyCommit{file: db.file, syncErr: true}
	if _, err = c.Update(ctx, nil, Map{"v": strings.Repeat("new", 100)}); err == nil {
		t.Fatal("sync failure ignored")
	}
	if !bytes.Equal(old, db.data["c"]["a"]) {
		t.Fatal("in-place codec changed committed data")
	}
	if err = checkUniqueMaps(db.indexData["c"], "c", map[string]Map{"x": {"v": "old"}}, nil); err == nil {
		t.Fatal("index changed")
	}
}

type sharedValueMem struct {
	JSONMemCodec
	value Map
}

func (c *sharedValueMem) Get(b []byte, key string) (any, bool, error) {
	if key == "object" {
		return c.value, true, nil
	}
	return c.JSONMemCodec.Get(b, key)
}
func TestMemoryFieldValueIsolation(t *testing.T) {
	ctx := context.Background()
	codec := &sharedValueMem{value: Map{"nested": []any{"original"}}}
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"), WithMemCodec(codec))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("c")
	if err = c.Insert(ctx, Map{Id: "a", "object": codec.value}); err != nil {
		t.Fatal(err)
	}
	if err = db.RegisterOperator("$mutate", func(v any, _ bool, _ any) (bool, error) { v.(Map)["nested"].([]any)[0] = "changed"; return true, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Find(ctx, Map{"object": Map{"$mutate": true}}); err != nil {
		t.Fatal(err)
	}
	if codec.value["nested"].([]any)[0] != "original" {
		t.Fatal("operator received shared codec value")
	}
	rows, err := c.Aggregate(ctx, []Map{{OpGroup: Map{Id: "$object", "count": Map{OpSum: 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	rows[0][Id].(Map)["nested"].([]any)[0] = "changed"
	if codec.value["nested"].([]any)[0] != "original" {
		t.Fatal("aggregate returned shared codec value")
	}
}

func TestJSONMemCodecNumberRange(t *testing.T) {
	c := JSONMemCodec{}
	for _, data := range []string{`{"v":1e309}`, `{"v":-1e309}`, `{"v":[1e309]}`, `{"v":{"nested":1e309}}`} {
		if _, _, err := c.Get([]byte(data), "v"); err == nil {
			t.Fatalf("accepted overflowing number: %s", data)
		}
	}
	for _, data := range []string{`{"v":1e308}`, `{"v":1e-300}`, `{"v":[1e308,null,true,"x",{}]}`} {
		var decoded Map
		if err := c.Decode([]byte(data), &decoded); err != nil {
			t.Fatal(err)
		}
		got, exists, err := c.Get([]byte(data), "v")
		if err != nil || !exists || !reflect.DeepEqual(got, decoded["v"]) {
			t.Fatalf("Get %s: %#v %v %v", data, got, exists, err)
		}
	}
}

func TestByteQueryPagination(t *testing.T) {
	db := &DB{memCodec: &xorMem{}}
	logical := state{"c": {}}
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("%03d", i)
		logical["c"][id] = Map{Id: id, "a": float64(i % 7), "b": fmt.Sprint(i % 3)}
	}
	stored, err := db.encodeState(logical)
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range [][]sortField{nil, {{Field: "a"}}, {{Field: "a", Desc: true}, {Field: "b"}}} {
		full, err := referenceQuery(logical, "c", nil, fields)
		if err != nil {
			t.Fatal(err)
		}
		for _, skip := range []int{0, 5, 99, 100} {
			ids, err := db.filteredBytes(stored, "c", nil, findOptions{Sort: fields, Skip: skip, Limit: 3}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := full[min(skip, len(full)):min(skip+3, len(full))]
			if !reflect.DeepEqual(ids, want) {
				t.Fatalf("sort=%v skip=%d: %v want %v", fields, skip, ids, want)
			}
		}
	}
}

type readProbeMem struct {
	JSONMemCodec
	forbidden  string
	decodes    int
	failDecode bool
}

func (c *readProbeMem) Get(b []byte, field string) (any, bool, error) {
	if field == c.forbidden {
		return nil, false, errMem
	}
	return c.JSONMemCodec.Get(b, field)
}
func (c *readProbeMem) Decode(b []byte, v any) error {
	c.decodes++
	if c.failDecode {
		return errMem
	}
	return c.JSONMemCodec.Decode(b, v)
}
func TestByteQueriesUseIDsAndReadGroupFieldsDirectly(t *testing.T) {
	ctx := context.Background()
	codec := &readProbeMem{forbidden: "not-a-field"}
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"), WithMemCodec(codec))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("c")
	docs := make([]Map, 30)
	for i := range docs {
		docs[i] = Map{Id: fmt.Sprintf("%02d", i), "v": i, "group": i % 2}
	}
	if err = c.Insert(ctx, docs...); err != nil {
		t.Fatal(err)
	}
	codec.forbidden = Id
	codec.decodes = 0
	rows, err := c.Find(ctx, Map{OpSort: Map{"v": -1}, OpSkip: 2, OpLimit: 3})
	if err != nil || len(rows) != 3 || rows[0]["v"] != float64(27) || codec.decodes != 3 {
		t.Fatalf("find: %v decodes=%d %v", rows, codec.decodes, err)
	}
	codec.failDecode = true
	groups, err := c.Aggregate(ctx, []Map{{OpGroup: Map{Id: "$group", "total": Map{OpSum: "$v"}}}})
	if err != nil || len(groups) != 2 || groups[0]["total"] != float64(210) || groups[1]["total"] != float64(225) {
		t.Fatalf("groups: %v %v", groups, err)
	}
	codec.forbidden = "v"
	if _, err = c.Find(ctx, Map{OpSort: Map{"v": 1}}); !errors.Is(err, errMem) {
		t.Fatalf("sort error: %v", err)
	}
	if _, err = c.Aggregate(ctx, []Map{{OpGroup: Map{Id: "$group", "total": Map{OpSum: "$v"}}}}); !errors.Is(err, errMem) {
		t.Fatalf("accumulator error: %v", err)
	}
}

// gobMemCodec uses a binary document representation, independently of disk records.
type gobMemCodec struct{ testGobCodec }

func (c gobMemCodec) Get(b []byte, key string) (any, bool, error) {
	var doc Map
	if err := c.Decode(b, &doc); err != nil {
		return nil, false, err
	}
	value, exists := doc[key]
	return value, exists, nil
}
func (c gobMemCodec) Set(b []byte, key string, value any) ([]byte, error) {
	var doc Map
	if err := c.Decode(b, &doc); err != nil {
		return nil, err
	}
	doc[key] = value
	return c.Encode(doc)
}
func (c gobMemCodec) Delete(b []byte, key string) ([]byte, error) {
	var doc Map
	if err := c.Decode(b, &doc); err != nil {
		return nil, err
	}
	if _, exists := doc[key]; !exists {
		return b, nil
	}
	delete(doc, key)
	return c.Encode(doc)
}

type denyDecodeMem struct {
	MemCodec
	denied bool
}

func (c *denyDecodeMem) Decode(b []byte, v any) error {
	if c.denied {
		return errMem
	}
	return c.MemCodec.Decode(b, v)
}

func TestBinaryMemoryCodecLifecycle(t *testing.T) {
	gobOnce.Do(func() { gob.Register(map[string]any{}); gob.Register([]any{}) })
	ctx := context.Background()
	codec := &denyDecodeMem{MemCodec: gobMemCodec{}}
	path := filepath.Join(t.TempDir(), "db")
	db, err := openTestDB(path, WithMemCodec(codec), WithDiskCodec("disk-json", JSONMemCodec{}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	c := db.Collection("c")
	if err = c.Insert(ctx, Map{Id: "a", "v": 1, "object": Map{"x": 1}, "a.b": nil}, Map{Id: "b", "v": 2, "object": Map{"x": 2}}); err != nil {
		t.Fatal(err)
	}
	if GJsonValidBytes(db.data["c"]["a"]) {
		t.Fatal("memory representation is JSON")
	}
	// Index management must only read logical fields, without decoding documents in the engine.
	codec.denied = true
	for _, typ := range []string{IndexHashTable, IndexSkipTable, IndexInvertedRoaring, IndexUnique} {
		if err = c.CreateIndex(ctx, "v", typ); err != nil {
			t.Fatal(err)
		}
	}
	if err = c.CreateIndex(ctx, "object", IndexUnique); err != nil {
		t.Fatal(err)
	}
	if err = c.DropIndex(ctx, "v", IndexHashTable); err != nil {
		t.Fatal(err)
	}
	if err = c.CreateIndex(ctx, "v", IndexHashTable); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Aggregate(ctx, []Map{{OpGroup: Map{Id: nil, "total": Map{OpSum: "$v"}}}}); err != nil {
		t.Fatal(err)
	}
	codec.denied = false
	if n, e := c.Update(ctx, Map{Id: "a"}, Map{"v": Map{OpInc: 2}, "object": Map{OpSet: Map{OpInc: 3}}, "a.b": Map{OpUnset: true}}); e != nil || n != 1 {
		t.Fatalf("update %d %v", n, e)
	}
	// A binary MemCodec must be used for replaying field mutations as well as inserts.
	db.Close()
	db, err = Open(path, WithMemCodec(gobMemCodec{}), WithDiskCodec("disk-json", JSONMemCodec{}), WithDiskCodec("json", JSONMemCodec{}))
	if err != nil {
		t.Fatal(err)
	}
	c = db.Collection("c")
	rows, err := c.Find(ctx, Map{Id: "a"})
	if err != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0]["object"], Map{OpInc: float64(3)}) {
		t.Fatalf("literal replay: %v %v", rows, err)
	}
	if _, exists := rows[0]["a.b"]; exists {
		t.Fatal("unset field replayed")
	}
	if err = db.Transaction(ctx, func(tx *Tx) error {
		tc := tx.Collection("c")
		if _, e := tc.Update(ctx, Map{Id: "a"}, Map{"v": Map{OpInc: 1}}); e != nil {
			return e
		}
		if _, e := tc.Delete(ctx, Map{Id: "b"}); e != nil {
			return e
		}
		return tc.Insert(ctx, Map{Id: "c", "v": 5})
	}); err != nil {
		t.Fatal(err)
	}
	if err = c.Insert(ctx, Map{Id: "d", "v": 7}, Map{Id: "e", "v": 7}); err == nil {
		t.Fatal("duplicate unique values accepted")
	}
	rows, err = c.Find(ctx, Map{OpSort: Map{"v": -1}, OpLimit: 1, OpSelect: Select{"v": true}})
	if err != nil || !reflect.DeepEqual(rows, []Map{{"v": float64(5)}}) {
		t.Fatalf("query: %v %v", rows, err)
	}
	want, err := c.Find(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Compact(); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = openTestDB(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.Collection("c").Find(ctx, nil)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("reopen JSON memory: %v %v", got, err)
	}
	db.Close()
	db, err = openTestDB(path, WithMemCodec(gobMemCodec{}))
	if err != nil {
		t.Fatal(err)
	}
	got, err = db.Collection("c").Find(ctx, nil)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("reopen binary memory: %v %v", got, err)
	}
}

type replayNoDecodeMem struct {
	xorMem
	sets, deletes int
}

func (c *replayNoDecodeMem) Decode([]byte, any) error { return errMem }
func (c *replayNoDecodeMem) Set(b []byte, k string, v any) ([]byte, error) {
	c.sets++
	return c.xorMem.Set(b, k, v)
}
func (c *replayNoDecodeMem) Delete(b []byte, k string) ([]byte, error) {
	c.deletes++
	return c.xorMem.Delete(b, k)
}
func TestReplayUsesCodecMutationsAndPreservesBytesOnError(t *testing.T) {
	codec := &replayNoDecodeMem{}
	db := &DB{memCodec: codec, data: byteState{}}
	if err := db.applyByteBatch(aofBatch{Operations: []aofOperation{{Collection: "c", ID: "a", Insert: Map{Id: "a", "v": "old", "remove": true}}}}); err != nil {
		t.Fatal(err)
	}
	batch := aofBatch{Operations: []aofOperation{{Collection: "c", ID: "a", Set: Map{"v": Map{OpInc: float64(3)}}, Unset: []string{"remove"}}}}
	if err := db.applyByteBatch(batch); err != nil {
		t.Fatal(err)
	}
	if codec.sets != 1 || codec.deletes != 1 {
		t.Fatalf("codec mutations: %d %d", codec.sets, codec.deletes)
	}
	var doc Map
	if err := codec.xorMem.Decode(db.data["c"]["a"], &doc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(doc, Map{Id: "a", "v": Map{OpInc: float64(3)}}) {
		t.Fatalf("replay: %v", doc)
	}
	for _, method := range []string{"Set", "Delete"} {
		before := bytes.Clone(db.data["c"]["a"])
		codec.fail = method
		op := aofOperation{Collection: "c", ID: "a"}
		if method == "Set" {
			op.Set = Map{"v": "new"}
		} else {
			op.Unset = []string{"v"}
		}
		if err := db.applyByteBatch(aofBatch{Operations: []aofOperation{op}}); !errors.Is(err, errMem) {
			t.Fatalf("%s: %v", method, err)
		}
		if !bytes.Equal(before, db.data["c"]["a"]) {
			t.Fatalf("%s changed committed bytes", method)
		}
		codec.fail = ""
	}
}

func TestBinaryAggregationKeepsSourceBytesAcrossStages(t *testing.T) {
	gobOnce.Do(func() { gob.Register(map[string]any{}); gob.Register([]any{}) })
	ctx := context.Background()
	codec := &denyDecodeMem{MemCodec: gobMemCodec{}}
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"), WithMemCodec(codec))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("c")
	docs := make([]Map, 5)
	for i := range docs {
		docs[i] = Map{Id: fmt.Sprint(i), "v": i, "group": i % 2, "tags": []any{"go", "db"}}
	}
	if err = c.Insert(ctx, docs...); err != nil {
		t.Fatal(err)
	}
	codec.denied = true
	rows, err := c.Aggregate(ctx, []Map{
		{OpSort: Map{"v": -1}}, {OpSkip: 1}, {OpLimit: 2},
		{OpMatch: Map{"v": Map{OpNot: Map{OpLt: 2}}, "tags": Map{OpSize: Map{OpGte: 2}, OpInclude: Map{OpRegex: "^go$"}}}},
		{OpGroup: Map{Id: nil, "sum": Map{OpSum: "$v"}, "n": Map{OpCount: Map{}}}},
		{OpMatch: Map{"sum": 5}},
	})
	if err != nil || !reflect.DeepEqual(rows, []Map{{Id: nil, "sum": float64(5), "n": float64(2)}}) {
		t.Fatalf("byte pipeline: %v %v", rows, err)
	}
	// A pipeline returning no source documents must not decode skipped documents.
	rows, err = c.Aggregate(ctx, []Map{{OpSkip: 5}, {OpSort: Map{"v": -1}}})
	if err != nil || len(rows) != 0 {
		t.Fatalf("empty byte pipeline: %v %v", rows, err)
	}
	codec.denied = false
	rows, err = c.Aggregate(ctx, []Map{{OpSort: Map{"v": -1}}, {OpSkip: 1}, {OpLimit: 1}})
	if err != nil || len(rows) != 1 || rows[0]["v"] != float64(3) {
		t.Fatalf("result decoding: %v %v", rows, err)
	}
}

func TestBinaryAggregateSnapshotSurvivesOperatorWrites(t *testing.T) {
	gobOnce.Do(func() { gob.Register(map[string]any{}); gob.Register([]any{}) })
	ctx := context.Background()
	db, err := openTestDB(filepath.Join(t.TempDir(), "db"), WithMemCodec(gobMemCodec{}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("c")
	if err = c.Insert(ctx, Map{Id: "a", "v": 1}, Map{Id: "b", "v": 2}); err != nil {
		t.Fatal(err)
	}
	changed := false
	if err = db.RegisterOperator("$change", func(any, bool, any) (bool, error) {
		if !changed {
			changed = true
			_, err := c.Update(ctx, Map{Id: "b"}, Map{"v": 100})
			return true, err
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := c.Aggregate(ctx, []Map{{OpMatch: Map{"v": Map{"$change": true}}}, {OpGroup: Map{Id: nil, "sum": Map{OpSum: "$v"}}}})
	if err != nil || !reflect.DeepEqual(rows, []Map{{Id: nil, "sum": float64(3)}}) {
		t.Fatalf("snapshot: %v %v", rows, err)
	}
	rows, err = c.Find(ctx, Map{Id: "b"})
	if err != nil || len(rows) != 1 || rows[0]["v"] != float64(100) {
		t.Fatalf("operator write: %v %v", rows, err)
	}
}

func TestReplayRejectsInvalidOperationsBeforeChangingBytes(t *testing.T) {
	for _, op := range []aofOperation{
		{Collection: "", ID: "a", Delete: true},
		{Collection: "c"},
		{Collection: "c", ID: "a", Insert: Map{Id: "a"}},
		{Collection: "c", ID: "b", Insert: Map{Id: "wrong"}},
		{Collection: "c", ID: "a", Delete: true, Set: Map{"v": "new"}},
		{Collection: "c", ID: "a"},
		{Collection: "c", ID: "a", Set: Map{Id: "b", "v": "new"}},
		{Collection: "c", ID: "a", Unset: []string{"v", Id}},
		{Collection: "c", ID: "missing", Delete: true},
	} {
		codec := &xorMem{}
		b, err := codec.Encode(Map{Id: "a", "v": "old"})
		if err != nil {
			t.Fatal(err)
		}
		db := &DB{memCodec: codec, data: byteState{"c": {"a": b}}}
		before := bytes.Clone(b)
		if err = db.applyByteBatch(aofBatch{Operations: []aofOperation{op}}); err == nil {
			t.Fatalf("accepted invalid operation: %+v", op)
		}
		if !bytes.Equal(before, db.data["c"]["a"]) || len(db.data["c"]) != 1 {
			t.Fatalf("invalid operation changed bytes: %+v", op)
		}
	}
}

// One logical document has an empty representation; nil bytes must not become a tombstone.
type emptyDocMem struct{ JSONMemCodec }

func (c emptyDocMem) Encode(v any) ([]byte, error) {
	if reflect.DeepEqual(v, Map{Id: "zero"}) {
		return nil, nil
	}
	return c.JSONMemCodec.Encode(v)
}
func (c emptyDocMem) Decode(b []byte, v any) error {
	if len(b) == 0 {
		b = []byte(`{"_id":"zero"}`)
	}
	return c.JSONMemCodec.Decode(b, v)
}
func (c emptyDocMem) Get(b []byte, key string) (any, bool, error) {
	var doc Map
	if err := c.Decode(b, &doc); err != nil {
		return nil, false, err
	}
	value, exists := doc[key]
	return value, exists, nil
}
func (c emptyDocMem) Set(b []byte, key string, value any) ([]byte, error) {
	var doc Map
	if err := c.Decode(b, &doc); err != nil {
		return nil, err
	}
	doc[key] = value
	return c.Encode(doc)
}
func (c emptyDocMem) Delete(b []byte, key string) ([]byte, error) {
	var doc Map
	if err := c.Decode(b, &doc); err != nil {
		return nil, err
	}
	delete(doc, key)
	return c.Encode(doc)
}
func TestEmptyMemoryRepresentationIsNotDeletion(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := openTestDB(path, WithMemCodec(emptyDocMem{}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if db != nil {
			db.Close()
		}
	}()
	c := db.Collection("c")
	if err = c.Insert(ctx, Map{Id: "zero"}); err != nil {
		t.Fatal(err)
	}
	if db.data["c"]["zero"] == nil || len(db.data["c"]["zero"]) != 0 {
		t.Fatal("empty representation was not stored")
	}
	if err = db.Transaction(ctx, func(tx *Tx) error {
		if e := tx.Collection("c").Insert(ctx, Map{Id: "zero"}); e == nil {
			return errors.New("duplicate accepted")
		}
		_, e := tx.Collection("c").Update(ctx, nil, Map{"v": 1})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if err = db.Transaction(ctx, func(tx *Tx) error {
		_, e := tx.Collection("c").Update(ctx, nil, Map{"v": Map{OpUnset: true}})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if db.data["c"]["zero"] == nil {
		t.Fatal("empty update became deletion")
	}
	db.Close()
	db, err = openTestDB(path, WithMemCodec(emptyDocMem{}))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Collection("c").Find(ctx, nil)
	if err != nil || !reflect.DeepEqual(rows, []Map{{Id: "zero"}}) {
		t.Fatalf("replayed empty document: %v %v", rows, err)
	}
}
