package stringx

import (
	"crypto/subtle"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/opentoys/pkg/runtimex"
)

func Split(s, sep string) (srr []string) {
	if len(s) == 0 {
		return srr
	}
	return strings.Split(s, sep)
}

func Reverse(s string) string {
	var src = []rune(s)
	slices.Reverse(src)
	return string(src)
}

func Equal(x, y string) (ok bool) {
	return subtle.ConstantTimeCompare(runtimex.StringToBytes(x), runtimex.StringToBytes(y)) == 1
}

// Sub 模拟 JS 的 str.substring(start, end)
//
// 如果只传一个参数，等价于 str.substring(start)
func Sub(s string, start int, end ...int) string {
	runes := []rune(s)
	length := len(runes)

	if start < 0 { // 1. 修正 start 边界：[0, length]
		start = 0
	} else if start > length {
		start = length
	}

	e := length // 2. 处理可选的 end 参数，默认值为 length
	if len(end) > 0 {
		e = end[0]
		if e < 0 {
			e = 0
		} else if e > length {
			e = length
		}
	}

	if start > e { // 3. JS 特性：如果 start > end，自动交换两者
		start, e = e, start
	}
	return string(runes[start:e])
}

// Utf8Length utf8字节长度
func Utf8Length(s string) int {
	return len([]rune(s))
}

// ToFixed 模拟 JavaScript Number.toFixed
//
// 近似选择 strconv.FormatFloat(value, 'f', digits, 64)
func ToFixed(value float64, digits int) string {
	if digits < 0 || digits > 100 {
		digits = 2
	}

	if math.IsNaN(value) {
		return "NaN"
	}

	if math.IsInf(value, 1) {
		return "Infinity"
	}

	if math.IsInf(value, -1) {
		return "-Infinity"
	}

	// JS: 大于等于 1e21 时使用普通数字字符串
	if math.Abs(value) >= 1e21 {
		return strconv.FormatFloat(value, 'g', -1, 64)
	}

	negative := value < 0

	// 获取浮点数的精确有理数表示
	r := new(big.Rat).SetFloat64(math.Abs(value))

	// 计算 10^digits
	scale := new(big.Int).Exp(
		big.NewInt(10),
		big.NewInt(int64(digits)),
		nil,
	)

	// 计算 value * 10^digits
	numerator := new(big.Int).Mul(r.Num(), scale)

	// 商和余数
	quotient := new(big.Int)
	remainder := new(big.Int)

	quotient.QuoRem(numerator, r.Denom(), remainder)

	// 四舍五入：中间值向远离零的方向舍入
	twice := new(big.Int).Lsh(remainder, 1)

	if twice.Cmp(r.Denom()) >= 0 {
		quotient.Add(quotient, big.NewInt(1))
	}

	result := quotient.String()

	// 补齐小数位
	if digits > 0 {
		if len(result) <= digits {
			result = strings.Repeat("0", digits+1-len(result)) + result
		}

		index := len(result) - digits
		result = result[:index] + "." + result[index:]
	}

	if negative {
		result = "-" + result
	}

	return result
}
