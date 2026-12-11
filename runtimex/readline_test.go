package runtimex

import (
	"bufio"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

type failingLineReader struct {
	data string
	err  error
}

func (r *failingLineReader) Read(p []byte) (int, error) {
	n := copy(p, r.data)
	r.data = r.data[n:]
	if len(r.data) > 0 {
		return n, nil
	}
	return n, r.err
}

func TestReadline(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{"empty", "", nil},
		{"newline", "\n", []string{""}},
		{"mixed endings", "first\r\n\nsecond\nlast", []string{"first", "", "second", "last"}},
		{"terminated", "first\nsecond\n", []string{"first", "second"}},
		{"carriage returns", "first\r\r\nlast\r", []string{"first\r", "last\r"}},
		{"long line", strings.Repeat("a", 8192) + "\nend", []string{strings.Repeat("a", 8192), "end"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			err := Readline(strings.NewReader(tt.input), func(line string) bool {
				got = append(got, line)
				return true
			})
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("lines = %q, error = %v; want %q, nil", got, err, tt.want)
			}
		})
	}
}

func TestReadlineStopsOnCallback(t *testing.T) {
	var got []string
	reader := bufio.NewReaderSize(strings.NewReader("first\nsecond\nthird"), 16)
	err := Readline(reader, func(line string) bool {
		got = append(got, line)
		return len(got) < 2
	})
	if err != nil || !reflect.DeepEqual(got, []string{"first", "second"}) {
		t.Fatalf("lines = %q, error = %v", got, err)
	}
	remaining, err := io.ReadAll(reader)
	if err != nil || string(remaining) != "third" {
		t.Fatalf("remaining = %q, error = %v", remaining, err)
	}
}

func TestReadlineReaderError(t *testing.T) {
	readErr := errors.New("read failed")
	for _, input := range []string{"", "partial", "first\npartial"} {
		t.Run(input, func(t *testing.T) {
			var got []string
			err := Readline(&failingLineReader{data: input, err: readErr}, func(line string) bool {
				got = append(got, line)
				return true
			})
			var want []string
			if input != "" {
				want = strings.Split(input, "\n")
			}
			if !errors.Is(err, readErr) || !reflect.DeepEqual(got, want) {
				t.Fatalf("lines = %q, error = %v; want %q, %v", got, err, want, readErr)
			}
		})
	}
}

func TestReadlineStopsOnUnterminatedLastLine(t *testing.T) {
	err := Readline(strings.NewReader("last"), func(line string) bool { return false })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
