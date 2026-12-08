package docdb_test

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"regexp/syntax"
	"testing"

	"github.com/opentoys/pkg/encoding/docdb"
)

func TestSharedErrors(t *testing.T) {
	db, err := docdb.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("items")
	if err := c.Create(context.Background(), docdb.Schema{Fields: []docdb.Field{{Name: "n", Type: docdb.TypeUint8}}}); err != nil {
		t.Fatal(err)
	}
	var nilContext context.Context
	if err := c.Insert(nilContext, docdb.Map{"n": 1}); !errors.Is(err, docdb.ErrNilContext) {
		t.Fatal(err)
	}
	if _, err := db.Begin(nilContext); !errors.Is(err, docdb.ErrNilContext) {
		t.Fatal(err)
	}
	if err := db.Buckup(nilContext, io.Discard); !errors.Is(err, docdb.ErrNilContext) {
		t.Fatal(err)
	}
	var docErr *docdb.DocdbError
	if !errors.As(docdb.ErrNilContext, &docErr) {
		t.Fatal("fixed error is not a DocdbError")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	var rows []docdb.Map
	for _, err := range []error{c.Filter(nil).Find(context.Background(), &rows), c.Insert(context.Background(), docdb.Map{"n": 1}), db.Compact(), db.Buckup(context.Background(), io.Discard)} {
		if !errors.Is(err, docdb.ErrClosed) {
			t.Fatal(err)
		}
	}
}

func TestDetailedErrors(t *testing.T) {
	db, err := docdb.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("items")
	if err = c.Create(context.Background(), docdb.Schema{Fields: []docdb.Field{{Name: "n", Type: docdb.TypeUint8}}}); err != nil {
		t.Fatal(err)
	}
	err = c.Insert(context.Background(), docdb.Map{"n": 256})
	var docErr *docdb.DocdbError
	if !errors.As(err, &docErr) {
		t.Fatal(err)
	}
	if !errors.Is(err, docdb.ErrFieldValue) || !errors.Is(err, docdb.ErrUnsignedOverflowOrInexactConversion) {
		t.Fatal(err)
	}
	if err.Error() != "docdb: field \"n\": docdb: unsigned overflow or inexact conversion" {
		t.Fatal(err)
	}
	var rows []docdb.Map
	err = c.Filter(docdb.Map{docdb.OpSelect: []docdb.SelectField{{Field: "unknown"}}}).Find(context.Background(), &rows)
	if !errors.Is(err, docdb.ErrUnknownField) || err.Error() != "docdb: unknown field \"unknown\"" {
		t.Fatal(err)
	}
	err = c.Filter(docdb.Map{"n": docdb.Map{docdb.OpRegex: "["}}).Find(context.Background(), &rows)
	var regexErr *syntax.Error
	if !errors.Is(err, docdb.ErrInvalidRegex) || !errors.As(err, &regexErr) {
		t.Fatal(err)
	}
}

type brokenCodec struct{ cause error }

func (c brokenCodec) Encode([]byte) ([]byte, error)      { return nil, c.cause }
func (c brokenCodec) Decode(data []byte) ([]byte, error) { return data, nil }

func TestCodecErrorRetainsCause(t *testing.T) {
	cause := errors.New("codec test failure")
	db, err := docdb.Open(filepath.Join(t.TempDir(), "db"), docdb.WithCodec("broken", brokenCodec{cause: cause}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.Collection("items").Create(context.Background(), docdb.Schema{})
	if !errors.Is(err, docdb.ErrCodecEncode) || !errors.Is(err, cause) {
		t.Fatal(err)
	}
}
