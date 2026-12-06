package jsondb

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// openTestDB is the common fixture; both production codec options are supplied explicitly.
func openTestDB(path string, opts ...Option) (*DB, error) {
	configured := []Option{WithMemCodec(JSONMemCodec{}), WithDiskCodec("json", JSONMemCodec{})}
	return Open(path, append(configured, opts...)...)
}
func testRecordDB() *DB {
	return &DB{codecName: "json", codecs: map[string]DiskCodec{"json": JSONMemCodec{}}}
}

func TestOpenRequiresBothCodecs(t *testing.T) {
	var typedNil *JSONMemCodec
	cases := []struct {
		name, want string
		opts       []Option
	}{
		{name: "neither", want: "memory codec is required"},
		{name: "memory only", want: "disk codec is required", opts: []Option{WithMemCodec(JSONMemCodec{})}},
		{name: "disk only", want: "memory codec is required", opts: []Option{WithDiskCodec("json", JSONMemCodec{})}},
		{name: "nil memory", want: "invalid memory codec", opts: []Option{WithMemCodec(nil), WithDiskCodec("json", JSONMemCodec{})}},
		{name: "typed nil memory", want: "invalid memory codec", opts: []Option{WithMemCodec(typedNil), WithDiskCodec("json", JSONMemCodec{})}},
		{name: "nil disk", want: "invalid codec", opts: []Option{WithMemCodec(JSONMemCodec{}), WithDiskCodec("json", nil)}},
		{name: "typed nil disk", want: "invalid codec", opts: []Option{WithMemCodec(JSONMemCodec{}), WithDiskCodec("json", typedNil)}},
		{name: "nil option", want: "nil option", opts: []Option{nil}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db")
			if db, err := Open(path, tc.opts...); err == nil {
				db.Close()
				t.Fatal("configuration accepted")
			} else if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("invalid configuration created file: %v", err)
			}
			original := []byte("existing database must not be touched")
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			if db, err := Open(path, tc.opts...); err == nil {
				db.Close()
				t.Fatal("configuration accepted")
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatalf("existing file changed: %q %v", got, err)
			}
		})
	}
}

func TestDiskCodecReadsRegisteredNamesAndWritesLastSelection(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path, WithMemCodec(&xorMem{}), WithDiskCodec("json", JSONMemCodec{}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if db != nil {
			db.Close()
		}
	}()
	if err = db.Collection("c").Insert(ctx, Map{Id: "a", "v": 1}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	db, err = Open(path, WithMemCodec(JSONMemCodec{}), WithDiskCodec("jsonzip", JsonZip{}))
	if err == nil {
		t.Fatal("JSON was decoded without registration")
	}
	if !strings.Contains(err.Error(), `codec "json" not registered`) {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatal("failed open changed file")
	}
	db, err = Open(path, WithMemCodec(JSONMemCodec{}), WithDiskCodec("json", JSONMemCodec{}), WithDiskCodec("jsonzip", JsonZip{}))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Collection("c").Find(ctx, nil)
	if err != nil || len(rows) != 1 || rows[0]["v"] != float64(1) {
		t.Fatalf("registered JSON codec: %v %v", rows, err)
	}
	if _, err = db.Collection("c").Update(ctx, Map{Id: "a"}, Map{"v": 2}); err != nil {
		t.Fatal(err)
	}
	if err = db.Compact(); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(path, WithMemCodec(&xorMem{}), WithDiskCodec("jsonzip", JsonZip{}))
	if err != nil {
		t.Fatal(err)
	}
	rows, err = db.Collection("c").Find(ctx, nil)
	if err != nil || len(rows) != 1 || rows[0]["v"] != float64(2) {
		t.Fatalf("selected disk codec: %v %v", rows, err)
	}
}
