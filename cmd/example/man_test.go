package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "project")
	module := "example.com/team/myapp"
	if err := generate(dest, module); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dest, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "module "+module+"\n") || strings.Contains(string(data), "replace ") {
		t.Fatalf("go.mod: %s", data)
	}
	data, err = os.ReadFile(filepath.Join(dest, "cmd", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"`+module+`/internal"`) || strings.Contains(string(data), `"appserver/`) {
		t.Fatalf("imports: %s", data)
	}
	if _, err := os.Stat(filepath.Join(dest, "cmd", "data.db")); !os.IsNotExist(err) {
		t.Fatalf("database copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "go.mod.tmpl")); !os.IsNotExist(err) {
		t.Fatalf("template module file copied: %v", err)
	}
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	edit := exec.Command("go", "mod", "edit", "-replace=github.com/opentoys/pkg="+repo)
	edit.Dir = dest
	edit.Env = append(os.Environ(), "GOWORK=off")
	if output, err := edit.CombinedOutput(); err != nil {
		t.Fatalf("configure local dependency: %v\n%s", err, output)
	}
	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = dest
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("generated project: %v\n%s", err, output)
	}
}
func TestGenerateRejectsExistingAndInvalid(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "keep")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := generate(dir, "example.com/app"); err == nil {
		t.Fatal("existing destination accepted")
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "original" {
		t.Fatalf("existing data=%q err=%v", data, err)
	}
	for _, module := range []string{"", "/bad", "a//b", "../bad", "a b", "a/.."} {
		dest := filepath.Join(t.TempDir(), "out")
		if err := generate(dest, module); err == nil {
			t.Errorf("module %q accepted", module)
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Errorf("destination created for %q", module)
		}
	}
}
