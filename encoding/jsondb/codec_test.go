package jsondb

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type testGobCodec struct{}

func (testGobCodec) Marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	err := gob.NewEncoder(&b).Encode(v)
	return b.Bytes(), err
}
func (testGobCodec) Unmarshal(b []byte, v any) error {
	return gob.NewDecoder(bytes.NewReader(b)).Decode(v)
}

var gobOnce sync.Once

func TestJsonZipThreshold(t *testing.T) {
	codec := JsonZip{}
	for _, tc := range []struct {
		length int
		marker byte
	}{{8190, 0}, {8191, 1}} {
		want := strings.Repeat("x", tc.length)
		data, err := codec.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		if data[0] != tc.marker {
			t.Fatalf("JSON length %d: marker %d", tc.length+2, data[0])
		}
		var got string
		if err := codec.Unmarshal(data, &got); err != nil || got != want {
			t.Fatalf("round trip: %v", err)
		}
	}
	for _, data := range [][]byte{nil, {2}, {1}, {0}} {
		var out any
		if err := codec.Unmarshal(data, &out); err == nil {
			t.Fatalf("accepted malformed record %v", data)
		}
	}
}

func TestJsonZipRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path, WithCodec("jsonzip", JsonZip{}))
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("items")
	if err = c.Insert(ctx, Map{Id: "a", "value": 1}); err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("x", 9000)
	if _, err = c.Update(ctx, Map{Id: "a"}, Map{"value": want}); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path, WithCodec("jsonzip", JsonZip{}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.Collection("items").Find(ctx, Map{Id: "a"}, nil)
	if err != nil || len(got) != 1 || got[0]["value"] != want {
		t.Fatalf("reopen: %v %v", got, err)
	}
}

func TestCustomCodec(t *testing.T) {
	gobOnce.Do(func() { gob.Register(map[string]any{}); gob.Register([]any{}) })
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path, WithCodec("gob", testGobCodec{}))
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("items")
	doc := Map{Id: "a", "number": float64(3), "null": nil, "nested": Map{"array": []any{float64(2), "x"}}}
	if err = c.Insert(ctx, doc); err != nil {
		t.Fatal(err)
	}
	if err = c.CreateIndex(ctx, "number", IndexUnique); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = Open(path); err == nil {
		db.Close()
		t.Fatal("missing codec accepted")
	} else if !strings.Contains(err.Error(), "not registered") {
		t.Fatal(err)
	}
	db, err = Open(path, WithCodecDecoder("gob", testGobCodec{}))
	if err != nil {
		t.Fatal(err)
	}
	c = db.Collection("items")
	got, err := c.Find(ctx, Map{"number": 3}, nil)
	if err != nil || !reflect.DeepEqual(got, []Map{doc}) {
		t.Fatalf("reopen %v %v", got, err)
	}
	if _, err = c.Update(ctx, Map{Id: "a"}, Map{"number": 4}); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path, WithCodec("gob", testGobCodec{}))
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Compact(); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path, WithCodec("gob", testGobCodec{}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err = db.Collection("items").Find(ctx, Map{"number": 4}, nil)
	if err != nil || len(got) != 1 {
		t.Fatalf("compacted %v %v", got, err)
	}
	indexes, err := db.Collection("items").Indexes(ctx)
	if err != nil || len(indexes) != 1 {
		t.Fatalf("indexes %v %v", indexes, err)
	}
}

type failingCodec struct{}

func (failingCodec) Marshal(any) ([]byte, error) { return nil, errors.New("encode failed") }
func (failingCodec) Unmarshal([]byte, any) error { return errors.New("decode failed") }
func TestCodecErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	if _, err := Open(path, WithCodec("", testGobCodec{})); err == nil {
		t.Fatal("invalid codec accepted")
	}
	if _, err := Open(path, WithCodec("x", testGobCodec{}), WithCodecDecoder("x", testGobCodec{})); err == nil {
		t.Fatal("duplicate codec accepted")
	}
	db, err := Open(path, WithCodec("fail", failingCodec{}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Collection("x").Insert(context.Background(), Map{Id: "a"}); err == nil {
		t.Fatal("encoding failure accepted")
	}
	if db.total != 0 || len(db.data) != 0 {
		t.Fatal("failed encoding published changes")
	}
}
