package docdb

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDatabaseLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data")
	db, err := Open(path)
	must(t, err)
	t.Cleanup(func() { must(t, db.Close()) })
	c := createTest(t, db)
	must(t, c.Insert(ctx, Map{Id: "before"}))
	blocked := func() {
		t.Helper()
		other, err := Open(path)
		if err == nil {
			other.Close()
			t.Fatal("second Open succeeded")
		}
		if !strings.Contains(err.Error(), "lock database") {
			t.Fatal(err)
		}
	}
	blocked()
	must(t, db.Compact())
	blocked()
	must(t, c.Insert(ctx, Map{Id: "after"}))
	must(t, db.Close())
	reopened, err := Open(path)
	must(t, err)
	defer reopened.Close()
	if len(find(t, reopened.Collection("items"), nil)) != 2 {
		t.Fatal("data lost while rejecting second Open")
	}
}

func TestDatabaseLockAliases(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks can require elevated privileges")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "data")
	alias := filepath.Join(dir, "alias")
	// The alias exists before its target, so resolution must also handle dangling links.
	must(t, os.Symlink(target, alias))
	db, err := Open(alias)
	must(t, err)
	defer db.Close()
	must(t, db.Collection("items").Create(ctx, Schema{}))
	must(t, db.Compact())
	other, err := Open(target)
	if err == nil {
		other.Close()
		t.Fatal("symlink bypassed lock")
	}
	if !strings.Contains(err.Error(), "lock database") {
		t.Fatal(err)
	}
}

func TestDatabaseLockProcess(t *testing.T) {
	if path := os.Getenv("DOCDB_LOCK_TEST_PATH"); path != "" {
		db, err := Open(path)
		if os.Getenv("DOCDB_LOCK_TEST_MODE") == "blocked" {
			if err == nil {
				db.Close()
				t.Fatal("another process opened locked database")
			}
			if !strings.Contains(err.Error(), "lock database") {
				t.Fatal(err)
			}
			return
		}
		must(t, err)
		must(t, db.Collection("items").Insert(ctx, Map{Id: "child"}))
		os.Exit(0) // The OS must release the lock even without DB.Close.
	}
	path := filepath.Join(t.TempDir(), "data")
	db, err := Open(path)
	must(t, err)
	t.Cleanup(func() { must(t, db.Close()) })
	createTest(t, db)
	child := func(mode string) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestDatabaseLockProcess$")
		cmd.Env = append(os.Environ(), "DOCDB_LOCK_TEST_PATH="+path, "DOCDB_LOCK_TEST_MODE="+mode)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child: %v\n%s", err, output)
		}
	}
	child("blocked")
	must(t, db.Compact())
	child("blocked")
	must(t, db.Close())
	child("abandon")
	reopened, err := Open(path)
	must(t, err)
	defer reopened.Close()
	if len(find(t, reopened.Collection("items"), Map{Id: "child"})) != 1 {
		t.Fatal("child write missing")
	}
}

func TestOpenFailureReleasesLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad")
	must(t, os.WriteFile(path, []byte("invalid"), 0600))
	for range 2 {
		_, err := Open(path)
		reject(t, err)
		if strings.Contains(err.Error(), "lock database") {
			t.Fatal("failed Open leaked its lock")
		}
	}
	must(t, os.WriteFile(path, nil, 0600))
	db, err := Open(path)
	must(t, err)
	defer db.Close()
	must(t, db.Collection("items").Create(ctx, Schema{}))
}

func TestDatabaseHardLinksRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data")
	db, err := Open(path)
	must(t, err)
	must(t, db.Close())
	alias := path + "-alias"
	if err := os.Link(path, alias); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	for _, name := range []string{path, alias} {
		other, err := Open(name)
		if err == nil {
			other.Close()
			t.Fatal("hard-linked database opened")
		}
		if !strings.Contains(err.Error(), "hard-linked") {
			t.Fatal(err)
		}
	}
	must(t, os.Remove(alias))
	db, err = Open(path)
	must(t, err)
	must(t, db.Close())
}
