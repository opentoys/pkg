package stringx

import (
	"strings"
	"unicode"
)

// UnderscoreName 驼峰式写法转为下划线写法
func UnderscoreName(name string) string {
	var b strings.Builder
	b.Grow(len(name) + 4)
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteByte(c - 'A' + 'a')
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// CamelName 下划线写法转为驼峰写法
//
// pascal=true  -> PascalCase: hello_world => HelloWorld
//
// pascal=false -> camelCase:  hello_world => helloWorld
func CamelName(name string, pascal bool) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if r == '_' {
			pascal = true
			continue
		}
		if pascal {
			pascal = false
			r = unicode.ToUpper(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}
