package osx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SearchOptions 文件搜索配置
type SearchOptions struct {
	Flags   SearchFlag // 组合开关：OpRecursive | OpIgnoreCase
	Limit   int        // 最大返回数量，0 表示不限制
	Exclude []string   // 排除规则，支持 Glob
}

type SearchFlag uint8

const (
	OpRecursive    SearchFlag = 1
	OpIgnoreCase              = 1 << 1
	OpMatchPath               = 1 << 2
	OpIgnoreHidden            = 1 << 3
	OpIncludeDirs             = 1 << 4
	OpLimit                   = 1 << 5
)

var ErrSearchLimit = errors.New("search limit reached")

func (f SearchFlag) Has(flag SearchFlag) bool {
	return f&flag != 0
}

// SearchFile 高级文件搜索
//
// root:    搜索根目录
// pattern: Glob 匹配规则
// opts:    搜索配置
func SearchFile(root string, pattern string, opts SearchOptions) ([]string, error) {
	// 参数校验
	if root == "" {
		return nil, fmt.Errorf("root cannot be empty")
	}
	if pattern == "" {
		return nil, fmt.Errorf("pattern cannot be empty")
	}
	if opts.Limit < 0 {
		return nil, fmt.Errorf("limit cannot be negative")
	}

	root = filepath.Clean(root)
	pattern = filepath.FromSlash(pattern)

	if filepath.IsAbs(pattern) {
		return nil, fmt.Errorf("absolute pattern is not allowed")
	}

	// 检查根目录
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}

	if !info.IsDir() {
		return nil, fmt.Errorf("root is not a directory: %s", root)
	}

	// 校验 Glob 规则
	if _, err := filepath.Match(pattern, ""); err != nil {
		return nil, fmt.Errorf("invalid pattern: %w", err)
	}

	// 校验排除规则
	excludes := make([]string, 0, len(opts.Exclude))
	for _, p := range opts.Exclude {
		if p == "" {
			return nil, fmt.Errorf("exclude pattern cannot be empty")
		}
		p = filepath.FromSlash(p)
		if _, err := filepath.Match(p, ""); err != nil {
			return nil, fmt.Errorf("invalid exclude pattern %q: %w", p, err)
		}
		excludes = append(excludes, p)
	}

	// 大小写处理
	if opts.Flags.Has(OpIgnoreCase) {
		pattern = strings.ToLower(pattern)
		for i := range excludes {
			excludes[i] = strings.ToLower(excludes[i])
		}
	}

	var results []string
	// 获取匹配目标
	getTarget := func(path, name string) (string, error) {
		if !opts.Flags.Has(OpMatchPath) {
			return name, nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return "", err
		}
		return rel, nil
	}

	// 判断 Glob 是否匹配
	matches := func(path, name, p string) (bool, error) {
		target, err := getTarget(path, name)
		if err != nil {
			return false, err
		}
		if opts.Flags.Has(OpIgnoreCase) {
			target = strings.ToLower(target)
		}
		return filepath.Match(p, target)
	}

	// 判断是否排除
	isExcluded := func(path, name string) (bool, error) {
		for _, p := range excludes {
			matched, err := matches(path, name, p)
			if err != nil {
				return false, err
			}
			if matched {
				return true, nil
			}
		}
		return false, nil
	}

	// 添加搜索结果
	appendResult := func(path string) error {
		results = append(results, path)
		if opts.Limit > 0 && len(results) >= opts.Limit {
			return ErrSearchLimit
		}
		return nil
	}

	// 处理文件或目录
	process := func(path string, d os.DirEntry) error {
		name := d.Name()
		// 忽略隐藏文件
		if opts.Flags.Has(OpIgnoreHidden) && strings.HasPrefix(name, ".") {
			if d.IsDir() && opts.Flags.Has(OpRecursive) {
				return filepath.SkipDir
			}
			return nil
		}
		// 排除规则
		excluded, err := isExcluded(path, name)
		if err != nil {
			return err
		}
		if excluded {
			if d.IsDir() && opts.Flags.Has(OpRecursive) {
				return filepath.SkipDir
			}
			return nil
		}
		// 目录处理
		if d.IsDir() {
			if !opts.Flags.Has(OpIncludeDirs) {
				return nil
			}
		} else {
			// 只搜索普通文件，不跟随符号链接
			fileInfo, err := d.Info()
			if err != nil {
				return err
			}

			if !fileInfo.Mode().IsRegular() {
				return nil
			}
		}

		// Glob 匹配
		matched, err := matches(path, name, pattern)
		if err != nil {
			return err
		}

		if matched {
			return appendResult(path)
		}

		return nil
	}

	// 非递归搜索
	if !opts.Flags.Has(OpRecursive) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}

		for _, entry := range entries {
			path := filepath.Join(root, entry.Name())

			err := process(path, entry)
			if errors.Is(err, ErrSearchLimit) {
				break
			}

			if err != nil {
				return nil, err
			}
		}

		return results, nil
	}

	// 递归搜索
	err = filepath.WalkDir(root, func(
		path string,
		d os.DirEntry,
		walkErr error,
	) error {

		if walkErr != nil {
			return walkErr
		}

		// 不搜索根目录本身
		if path == root {
			return nil
		}

		return process(path, d)
	})

	if errors.Is(err, ErrSearchLimit) {
		return results, nil
	}

	return results, err
}
