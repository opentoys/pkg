package structx

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
)

func mustPanic(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Error("expected panic")
		}
	}()
	fn()
}
func TestAutomatonMatchesAndReplacement(t *testing.T) {
	ac := NewAC[int]()
	mustPanic(t, func() { ac.Contains("x") })
	mustPanic(t, func() { ac.Add("", 0) })
	for i, p := range []string{"he", "she", "hers", "his"} {
		if !ac.Add(p, i) {
			t.Fatal(p)
		}
	}
	if ac.Add("he", 10) || ac.Len() != 4 {
		t.Fatal("duplicate")
	}
	ac.Build()
	ac.Build()
	mustPanic(t, func() { ac.Add("new", 5) })
	want := []AcMatch[int]{{Start: 1, End: 4, Pattern: "she", Value: 1}, {Start: 2, End: 4, Pattern: "he", Value: 10}, {Start: 2, End: 6, Pattern: "hers", Value: 2}}
	got := ac.FindAll("ushers")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
	first, ok := ac.FindFirst("ushers")
	if !ok || first != want[0] || ac.Contains("no match") {
		t.Fatal(first, ok)
	}
	calls := 0
	ac.Walk("ushers", func(AcMatch[int]) bool { calls++; return false })
	if calls != 1 {
		t.Fatal(calls)
	}
	if got := ac.Replace("ushers", "*"); got != "u*" {
		t.Fatal(got)
	}
	if got := ac.ReplaceFunc("ushers", func(m AcMatch[int]) string { return "[" + m.Pattern + "]" }); got != "u[she]rs" {
		t.Fatal(got)
	}
	if got := ac.Replace("xyz", "*"); got != "xyz" {
		t.Fatal(got)
	}
	mustPanic(t, func() { ac.ReplaceFunc("x", nil) })
}

type readResult struct {
	data string
	err  error
}

func (r *readResult) Read(p []byte) (int, error) {
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, r.err
}

type emptyReader struct{}

func (emptyReader) Read([]byte) (int, error) { return 0, nil }

func TestAutomatonStreamBoundaries(t *testing.T) {
	ac := NewAC[string]()
	ac.Add("中文", "v")
	ac.Add("文a", "w")
	ac.Build()
	scan := ac.NewScanner()
	var got []AcMatch[string]
	collect := func(m AcMatch[string]) { got = append(got, m) }
	text := "x中文a"
	for i := 0; i < len(text); i++ {
		scan.Feed(text[i:i+1], collect)
	}
	want := ac.FindAll(text)
	if !reflect.DeepEqual(got, want) || len(got) != 2 {
		t.Fatal(got, want)
	}
	scan.Reset()
	got = nil
	if err := scan.Scan(strings.NewReader(text), collect); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	scan.Reset()
	got = nil
	failure := errors.New("read failed")
	r := &readResult{data: text, err: failure}
	if err := scan.Scan(r, collect); !errors.Is(err, failure) || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	if err := scan.Scan(emptyReader{}, collect); !errors.Is(err, io.ErrNoProgress) {
		t.Fatal(err)
	}
}

func TestAutomatonEmptyAndOverlaps(t *testing.T) {
	empty := NewAC[int]()
	empty.Build()
	if empty.Contains("abc") || len(empty.FindAll("abc")) != 0 || empty.Replace("abc", "x") != "abc" {
		t.Fatal("empty automaton")
	}
	ac := NewAC[int]()
	ac.Add("a", 1)
	ac.Add("aa", 2)
	ac.Build()
	if got := ac.Replace("aaa", "X"); got != "X" {
		t.Fatal(got)
	}
	if got := ac.ReplaceFunc("aaa", func(m AcMatch[int]) string { return fmt.Sprint(m.Value) }); got != "21" {
		t.Fatal(got)
	}
}

type invalidReader struct{ n int }

func (r invalidReader) Read(p []byte) (int, error) {
	if r.n < 0 {
		return r.n, nil
	}
	return len(p) + 1, nil
}

func TestAutomatonInvalidReaderCounts(t *testing.T) {
	ac := NewAC[int]()
	ac.Add("x", 1)
	ac.Build()
	for _, r := range []invalidReader{{n: -1}, {n: 1}} {
		if err := ac.NewScanner().Scan(r, func(AcMatch[int]) {}); err == nil {
			t.Fatal("expected invalid Read count")
		}
	}
}
