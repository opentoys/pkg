package csv

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type person struct {
	Name    string `csv:"name"`
	Age     uint8  `csv:"age"`
	Active  bool
	Score   float32
	Note    *string
	Created time.Time `csv:"created"`
	Ignore  string    `csv:"-"`
	hidden  string
}

func TestRoundTrip(t *testing.T) {
	note := "hello,\nworld"
	date := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	want := []person{{Name: "Alice, \"A\"", Age: 18, Active: true, Score: 1.5, Note: &note, Created: date}, {Name: "Bob", Age: 255, Created: date}}
	data, err := Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got []person
	if err := Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%+v want=%+v data=%s", got, want, data)
	}
	var pointers []*person
	if err := Unmarshal(data, &pointers); err != nil || len(pointers) != 2 || !reflect.DeepEqual(*pointers[0], want[0]) {
		t.Fatalf("pointers=%+v err=%v", pointers, err)
	}
	var one person
	data, err = Marshal(want[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = Unmarshal(data, &one); err != nil || !reflect.DeepEqual(one, want[0]) {
		t.Fatalf("one=%+v err=%v", one, err)
	}
}
func TestDecodeHeadersAndEmpty(t *testing.T) {
	var rows []struct {
		Name string `csv:"name"`
		Age  int    `csv:"age"`
	}
	err := Unmarshal([]byte("extra,age,name\nx,5,A\n"), &rows)
	if err != nil || len(rows) != 1 || rows[0].Name != "A" || rows[0].Age != 5 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	rows = append(rows, rows[0])
	if err := Unmarshal([]byte("name,age\n"), &rows); err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("empty rows=%v err=%v", rows, err)
	}
	if err := Unmarshal(nil, &rows); !errors.Is(err, io.EOF) {
		t.Fatalf("empty input err=%v", err)
	}
}
func TestErrors(t *testing.T) {
	for _, v := range []any{nil, 1, []int{1}, (*person)(nil), []*person{nil}, struct{ X []int }{}} {
		if _, err := Marshal(v); err == nil {
			t.Errorf("Marshal(%T) should fail", v)
		}
	}
	for _, v := range []any{nil, person{}, (*person)(nil), new(int)} {
		if err := Unmarshal([]byte("name\nx\n"), v); err == nil {
			t.Errorf("Unmarshal to %T should fail", v)
		}
	}
	var rows []struct {
		Age uint8 `csv:"age"`
	}
	for _, input := range []string{"age,age\n1,2\n", "age\n256\n", "age\n-1\n", "age\n\"bad\n", "age\n1,2\n"} {
		if err := Unmarshal([]byte(input), &rows); err == nil {
			t.Errorf("input %q should fail", input)
		}
	}
	var duplicate []struct {
		A string `csv:"same"`
		B int    `csv:"same"`
	}
	if _, err := Marshal(duplicate); err == nil {
		t.Fatal("duplicate fields accepted")
	}
	if err := Unmarshal([]byte("same\nx\n"), &duplicate); err == nil {
		t.Fatal("duplicate fields accepted")
	}
	var one struct{ A string }
	if err := Unmarshal([]byte("A\nx\ny\n"), &one); err == nil {
		t.Fatal("multiple records accepted for struct")
	}
}

type errorWriter struct{}

func (errorWriter) Write([]byte) (int, error) { return 0, errors.New("write failure") }
func TestWriterError(t *testing.T) {
	err := NewEncoder(errorWriter{}).Encode(struct{ A string }{"x"})
	if err == nil || !strings.Contains(err.Error(), "write failure") {
		t.Fatalf("err=%v", err)
	}
}
func TestConcurrentCache(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, err := Marshal([]struct{ V int }{{1}})
			if err != nil {
				t.Error(err)
				return
			}
			var out []struct{ V int }
			if err := Unmarshal(data, &out); err != nil || len(out) != 1 || out[0].V != 1 {
				t.Errorf("out=%v err=%v", out, err)
			}
		}()
	}
	wg.Wait()
}
func TestEncoderDecoderStreams(t *testing.T) {
	var b bytes.Buffer
	if err := NewEncoder(&b).Encode([]struct{ X int }{{42}}); err != nil {
		t.Fatal(err)
	}
	var out []struct{ X int }
	if err := NewDecoder(&b).Decode(&out); err != nil || len(out) != 1 || out[0].X != 42 {
		t.Fatalf("out=%v err=%v", out, err)
	}
}

type customText struct{ value string }

func (c *customText) MarshalText() ([]byte, error) { return []byte(c.value), nil }
func (c *customText) UnmarshalText(b []byte) error { c.value = string(b); return nil }
func TestPointerTextMarshaler(t *testing.T) {
	input := struct{ Value customText }{customText{value: "abc"}}
	data, err := Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var output struct{ Value customText }
	if err := Unmarshal(data, &output); err != nil || output.Value.value != "abc" {
		t.Fatalf("output=%+v err=%v", output, err)
	}
}

func TestUTF8BOM(t *testing.T) {
	type row struct {
		Name string `csv:"name"`
	}
	input := []row{{"Alice"}}
	plain, err := Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(plain, []byte(utf8BOM)) {
		t.Fatal("default output contains BOM")
	}
	var b bytes.Buffer
	enc := NewEncoder(&b)
	enc.SetBOM(true)
	if err := enc.Encode(input); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b.Bytes(), append([]byte(utf8BOM), plain...)) {
		t.Fatalf("output=%q", b.Bytes())
	}
	for _, data := range [][]byte{b.Bytes(), plain, append([]byte(utf8BOM), []byte("\"name\"\nAlice\n")...)} {
		var got []row
		dec := NewDecoder(bytes.NewReader(data))
		dec.SetBOM(true)
		if err := dec.Decode(&got); err != nil || !reflect.DeepEqual(got, input) {
			t.Fatalf("data=%q got=%v err=%v", data, got, err)
		}
	}
	var withoutOption []row
	if err := Unmarshal(b.Bytes(), &withoutOption); err != nil || len(withoutOption) != 1 || withoutOption[0].Name != "" {
		t.Fatalf("default decode=%v err=%v", withoutOption, err)
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }
func TestBOMWriteError(t *testing.T) {
	e := NewEncoder(shortWriter{})
	e.SetBOM(true)
	if err := e.Encode(struct{ A string }{"x"}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("error=%v", err)
	}
}

func TestBOMOnlyAtStreamStart(t *testing.T) {
	var b bytes.Buffer
	e := NewEncoder(&b)
	e.SetBOM(true)
	for i := 0; i < 2; i++ {
		if err := e.Encode(struct{ A int }{i}); err != nil {
			t.Fatal(err)
		}
	}
	if bytes.Count(b.Bytes(), []byte(utf8BOM)) != 1 || !bytes.HasPrefix(b.Bytes(), []byte(utf8BOM)) {
		t.Fatalf("output=%q", b.String())
	}
	var later bytes.Buffer
	e = NewEncoder(&later)
	if err := e.Encode(struct{ A int }{1}); err != nil {
		t.Fatal(err)
	}
	e.SetBOM(true)
	if err := e.Encode(struct{ A int }{2}); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(later.Bytes(), []byte(utf8BOM)) {
		t.Fatalf("BOM in middle of stream: %q", later.String())
	}
}
