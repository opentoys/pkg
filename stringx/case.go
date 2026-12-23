package stringx

import (
	"strings"
	"unicode"
)

// UnderscoreName 将驼峰命名（CamelCase / PascalCase）转换为蛇形命名（snake_case）
// 支持智能识别连续大写缩写词，例如：
//   - "userName"        -> "user_name"
//   - "UserID"          -> "user_id"
//   - "HTTPServer"      -> "http_server"
//   - "user2FAStatus"   -> "user2_fa_status"
func UnderscoreName(in string) string {
	if in == "" {
		return ""
	}

	runes := []rune(in)
	length := len(runes)

	var b strings.Builder
	// 预分配容量，减少扩容带来的内存分配开销
	b.Grow(length + 4)

	for i := 0; i < length; i++ {
		r := runes[i]

		if unicode.IsUpper(r) {
			// 在以下两种情况下，需要在当前大写字母前插入下划线：
			// 1. 前一个字符是小写字母或数字（如 "userName" 的 N、"user2FA" 的 F）
			// 2. 前一个字符是大写字母，但下一个字符是小写字母（如 "HTTPServer" 的 S）
			if i > 0 {
				prev := runes[i-1]
				hasNextLower := i+1 < length && unicode.IsLower(runes[i+1])

				if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && hasNextLower) {
					b.WriteByte('_')
				}
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}

	return b.String()
}

// CamelName 将蛇形命名（snake_case）转换为驼峰命名（camelCase / PascalCase）
//   - pascal = false: 小驼峰，例如 "user_profile_info" -> "userProfileInfo"
//   - pascal = true:  大驼峰，例如 "user_profile_info" -> "UserProfileInfo"
func CamelName(in string, pascal bool) string {
	if in == "" {
		return ""
	}

	var b strings.Builder
	b.Grow(len(in))

	// 标记下一个遇到的有效字符是否需要大写
	// 如果是大驼峰模式，第一个有效字符默认需要大写
	needUpper := pascal
	// 标记是否已经写入过至少一个有效字符（用于正确处理前导下划线，如 "_user_name"）
	hasWritten := false

	for _, r := range in {
		if r == '_' {
			// 只有当已经输出过有效字符后，遇到下划线才触发下一个词首大写
			// 这样 "_user_name" 在 pascal=false 时会正确输出 "userName" 而非 "UserName"
			if hasWritten {
				needUpper = true
			}
			continue
		}

		if needUpper {
			b.WriteRune(unicode.ToUpper(r))
			needUpper = false
		} else {
			b.WriteRune(unicode.ToLower(r))
		}
		hasWritten = true
	}

	return b.String()
}
