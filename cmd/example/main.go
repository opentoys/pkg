package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed all:example
var root embed.FS

var modulePart = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]*$`)

func validModule(name string) bool {
	if name == "" {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if !modulePart.MatchString(part) || strings.HasSuffix(part, ".") {
			return false
		}
	}
	return true
}

func generate(dest, module string) error {
	if !validModule(module) {
		return fmt.Errorf("invalid module name %q", module)
	}
	if err := os.Mkdir(dest, 0755); err != nil {
		return fmt.Errorf("create destination: %w", err)
	}
	return fs.WalkDir(root, "example", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "example" {
			return nil
		}
		relative := strings.TrimPrefix(name, "example/")
		if relative == "go.mod.tmpl" {
			relative = "go.mod"
		}
		target := filepath.Join(dest, filepath.FromSlash(relative))
		if entry.IsDir() {
			return os.Mkdir(target, 0755)
		}
		data, err := root.ReadFile(name)
		if err != nil {
			return err
		}
		if path.Ext(name) == ".go" {
			data = []byte(strings.ReplaceAll(string(data), `"appserver/`, `"`+module+`/`))
		}
		if name == "example/go.mod.tmpl" {
			data = []byte(strings.Replace(string(data), "module appserver\n", "module "+module+"\n", 1))
		}
		if err = os.WriteFile(target, data, 0644); err != nil {
			return fmt.Errorf("write %s: %w", target, err)
		}
		return nil
	})
}

func run(args []string) error {
	flags := flag.NewFlagSet("example", flag.ContinueOnError)
	module := flags.String("module", "", "Go module 名称，例如 example.com/myapp")
	dir := flags.String("dir", "", "新项目目录（必须不存在）")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法: example -module example.com/myapp -dir ./myapp")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *module == "" || *dir == "" {
		flags.Usage()
		return errors.New("需要指定 -module 和 -dir")
	}
	if err := generate(*dir, *module); err != nil {
		return err
	}
	fmt.Printf("项目已生成到 %s\n", *dir)
	return nil
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
