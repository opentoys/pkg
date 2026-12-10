package env

import (
	"os"
	"strings"
)

// Load parses files in order and returns the first read error.
func Load(fn func(k, v string), files ...string) error {
	for _, file := range files {
		buf, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if len(buf) == 0 {
			continue
		}
		Parse(buf, fn)
	}
	return nil
}

// Parse reads env entries from content and calls fn for each entry.
func Parse(content []byte, fn func(k, v string)) {
	lines := strings.Split(string(content), "\n")

	for _, line := range lines {
		line = strings.TrimSpace(line)

		// 跳过空行和注释（# 开头）
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// 兼容 "export KEY=VALUE" 的写法
		line = strings.TrimPrefix(line, "export ")

		// 只按第一个 "=" 分割，防止 value 中包含 "="
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue // 忽略格式不正确的行
		}

		key := strings.TrimSpace(parts[0])
		value := removeInlineComment(parts[1])
		value = strings.TrimSpace(value)

		// 去除值两端可能存在的引号（单引号或双引号）
		if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		fn(key, value)
	}
}

// removeInlineComment 移除字符串中引号外的 # 注释
func removeInlineComment(s string) string {
	inSingleQuote := false
	inDoubleQuote := false

	for i, c := range s {
		if c == '\'' && !inDoubleQuote {
			inSingleQuote = !inSingleQuote
		} else if c == '"' && !inSingleQuote {
			inDoubleQuote = !inDoubleQuote
		} else if c == '#' && !inSingleQuote && !inDoubleQuote && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
			// 遇到 # 且不在任何引号内，截断注释部分
			return s[:i]
		}
	}
	return s
}
