package pkg

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
)

type ByteSize int

const (
	B ByteSize = 1 << (10 * iota)
	KB
	MB
	GB
	TB
	PB
	EB
)

var sizeUnits = []string{"B", "KB", "MB", "GB", "TB", "PB", "EB"}

func ParseSize(s string) (n ByteSize, e error) {
	e = n.UnmarshalText([]byte(s))
	return
}

func (n ByteSize) String() string {
	if n == 0 {
		return "0B"
	}

	var buf [32]byte
	b := buf[:0]

	if n < 0 {
		b = append(b, '-')
	}

	// 1. 小于 1KB（-1023 ~ 1023）直接输出整数
	if n > -1024 && n < 1024 {
		if n < 0 {
			n = -n // 在此范围内取反绝对安全
		}
		b = strconv.AppendInt(b, int64(n), 10)
		b = append(b, "B"...)
		return string(b)
	}

	// 2. 先做一次无符号/算术移位前的绝对值安全缩放，彻底规避 math.MinInt64 溢出
	var u int64
	var rem int64
	if n < 0 {
		// 对负数先除以 1024 再取反，例如 math.MinInt64 / 1024 = -9007199254740992，取反完全安全
		u = -(int64(n) / 1024)
		rem = -(int64(n) % 1024)
	} else {
		u = int64(n) >> 10
		rem = int64(n) & 1023
	}
	unitIdx := 1 // 已经除以了一次 1024，所以从 KB (索引 1) 开始

	// 3. 继续向上进位
	for u >= 1024 && unitIdx < len(sizeUnits)-1 {
		rem = u & 1023
		u >>= 10
		unitIdx++
	}

	// 4. 计算两位小数（四舍五入）
	frac := (rem*100 + 512) >> 10
	if frac == 100 {
		u++
		frac = 0
		if u == 1024 && unitIdx < len(sizeUnits)-1 {
			u = 1
			unitIdx++
		}
	}

	// 5. 拼接结果
	b = strconv.AppendInt(b, u, 10)
	b = append(b, '.')
	if frac < 10 {
		b = append(b, '0')
	}
	b = strconv.AppendInt(b, frac, 10)
	b = append(b, sizeUnits[unitIdx]...)
	return string(b)
}

// MarshalText 实现 encoding.TextMarshaler 接口（可选，使 JSON/YAML 序列化输出字符串而非纯数字）
func (n ByteSize) MarshalText() ([]byte, error) { return []byte(n.String()), nil }

// Set 实现 flag.Value 接口，用于解析命令行参数（如 --limit 100MB）
func (n *ByteSize) Set(s string) error { return n.UnmarshalText([]byte(s)) }

// Get 实现 flag.Getter 接口（可选，便于通过标准库提取底层原始值）
func (n ByteSize) Get() any { return n }

var (
	errEmptyString   = errors.New("bytesize: empty string")
	errMissingNumber = errors.New("bytesize: missing numeric value")
	errInvalidNumber = errors.New("bytesize: invalid number format")
	errOverflow      = errors.New("bytesize: value overflows int64")
)

// UnmarshalText 实现 encoding.TextUnmarshaler 接口（纯 int64 零分配实现）
// 支持格式如: "1024", "512B", "1.5 KB", "10mb", "-2.5GB", "1GiB"
func (n *ByteSize) UnmarshalText(text []byte) error {
	b := bytes.TrimSpace(text)
	if len(b) == 0 {
		return errEmptyString
	}

	// 1. 从后往前扫描，分离数字部分与单位部分
	splitIdx := 0
	for i := len(b) - 1; i >= 0; i-- {
		c := b[i]
		if (c >= '0' && c <= '9') || c == '.' {
			splitIdx = i + 1
			break
		}
	}

	numBytes := bytes.TrimSpace(b[:splitIdx])
	unitBytes := bytes.TrimSpace(b[splitIdx:])
	if len(numBytes) == 0 {
		return fmt.Errorf("%w in %q", errMissingNumber, text)
	}

	// 2. 匹配单位左移位数（0, 10, 20, 30, 40, 50, 60）
	shift, ok := parseUnitShift(unitBytes)
	if !ok {
		return fmt.Errorf("bytesize: unknown unit %q", unitBytes)
	}

	// 3. 纯 int64 解析并缩放
	val, err := parseScaledInt64(numBytes, shift)
	if err != nil {
		return err
	}

	*n = ByteSize(val)
	return nil
}

// parseUnitShift 通过 ASCII 位运算转大写，零分配匹配单位左移位数
func parseUnitShift(u []byte) (int64, bool) {
	switch len(u) {
	case 0:
		return 0, true
	case 1:
		if (u[0] &^ 0x20) == 'B' {
			return 0, true
		}
	case 2:
		if (u[1] &^ 0x20) != 'B' {
			return 0, false
		}
	case 3:
		if (u[1]&^0x20) != 'I' || (u[2]&^0x20) != 'B' {
			return 0, false
		}
	default:
		return 0, false
	}

	switch u[0] &^ 0x20 {
	case 'K':
		return 10, true
	case 'M':
		return 20, true
	case 'G':
		return 30, true
	case 'T':
		return 40, true
	case 'P':
		return 50, true
	case 'E':
		return 60, true
	default:
		return 0, false
	}
}

// parseScaledInt64 将形如 "-1.5" 的字节切片左移 shift 位并四舍五入为 int64
func parseScaledInt64(num []byte, shift int64) (int64, error) {
	neg := false
	if len(num) == 0 {
		return 0, errInvalidNumber
	}
	switch num[0] {
	case '-':
		neg = true
		num = num[1:]
	case '+':
		num = num[1:]
	}
	if len(num) == 0 {
		return 0, errInvalidNumber
	}

	dotIdx := bytes.IndexByte(num, '.')
	var intPart, fracPart []byte
	if dotIdx == -1 {
		intPart = num
	} else {
		intPart = num[:dotIdx]
		fracPart = num[dotIdx+1:]
		if bytes.IndexByte(fracPart, '.') != -1 || (len(intPart) == 0 && len(fracPart) == 0) {
			return 0, errInvalidNumber
		}
	}

	// 解析整数部分（负数直接按负值累加，天然支持 math.MinInt64）
	intVal, err := parseIntBytes(intPart, neg)
	if err != nil {
		return 0, err
	}

	// 整数部分左移 shift 位并校验溢出
	if shift > 0 {
		if neg {
			if intVal < (math.MinInt64 >> shift) {
				return 0, errOverflow
			}
		} else {
			if intVal > (math.MaxInt64 >> shift) {
				return 0, errOverflow
			}
		}
	}
	total := intVal << shift

	// 解析小数部分并累加
	if len(fracPart) > 0 {
		// 最多截取前 9 位小数（10^9），确保后续乘以 2^30 不会溢出 int64
		if len(fracPart) > 9 {
			fracPart = fracPart[:9]
		}
		fracNum, err := parseIntBytes(fracPart, false)
		if err != nil {
			return 0, err
		}
		var scale int64 = 1
		for i := 0; i < len(fracPart); i++ {
			scale *= 10
		}

		// 分步左移计算小数对应的字节数并四舍五入
		var fracBytes int64
		if shift >= 30 {
			lowShift := shift - 30
			fracBytes = ((fracNum<<lowShift)*(1<<30) + scale/2) / scale
		} else {
			fracBytes = ((fracNum << shift) + scale/2) / scale
		}

		if neg {
			if total < math.MinInt64+fracBytes {
				return 0, errOverflow
			}
			total -= fracBytes
		} else {
			if total > math.MaxInt64-fracBytes {
				return 0, errOverflow
			}
			total += fracBytes
		}
	}

	return total, nil
}

// parseIntBytes 全程使用 int64 累加解析纯数字字节切片
func parseIntBytes(b []byte, neg bool) (int64, error) {
	var v int64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("bytesize: invalid digit %q", c)
		}
		d := int64(c - '0')
		if neg {
			if v < (math.MinInt64+d)/10 {
				return 0, errOverflow
			}
			v = v*10 - d
		} else {
			if v > (math.MaxInt64-d)/10 {
				return 0, errOverflow
			}
			v = v*10 + d
		}
	}
	return v, nil
}
