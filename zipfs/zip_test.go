package zipfs

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"testing"
)

func TestXxx(t *testing.T) {
	http.DefaultServeMux.Handle("/", http.FileServerFS(New("a.zip")))
	http.DefaultServeMux.Handle("/", New("a.zip"))
}

func TestZip(t *testing.T) {
	f := New("../../../pkg.zip")
	fmt.Println(f.List("json"))
	fmt.Println(f.Open("pkg/variable.go"))
	fmt.Println(f.ReadDir("pkg/helper/"))
}

func TestRegressionInvalidArchiveReturnsErrors(t *testing.T) {
	f := NewBuffer([]byte("invalid"))
	for name, fn := range map[string]func() error{
		"List":    func() error { _, err := f.List(nil); return err },
		"ReadDir": func() error { _, err := f.ReadDir("."); return err },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if v := recover(); v != nil {
					t.Errorf("panicked: %v", v)
				}
			}()
			if err := fn(); err == nil {
				t.Error("expected invalid archive error")
			}
		})
	}
}

func TestRegressionReadDirRoot(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	if _, err := w.Create("file.txt"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := NewBuffer(buf.Bytes()).ReadDir(".")
	if err != nil || len(entries) != 1 || entries[0].Name() != "file.txt" {
		t.Fatalf("ReadDir = %v, %v; want file.txt", entries, err)
	}
}

func TestRegressionReadDirEmptyPathDoesNotPanic(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if v := recover(); v != nil {
			t.Errorf("panicked: %v", v)
		}
	}()
	if _, err := NewBuffer(buf.Bytes()).ReadDir(""); err == nil {
		t.Error("expected invalid path error")
	}
}
