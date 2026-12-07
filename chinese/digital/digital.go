package digital

import (
	"fmt"
	"math/big"
	"strings"
)

const (
	zero    = "零元整"
	maximum = "数位已超过最大值"
)

var numberMap = []string{"零", "壹", "贰", "叁", "肆", "伍", "陆", "柒", "捌", "玖"}
var unitMap = []string{"", "拾", "佰", "仟"}
var bigUnitMap = []string{"", "万", "亿", "兆", "京", "垓", "秭", "穰", "沟", "涧", "正", "载"}
var smallUnitMap = []string{"角", "分", "厘", "毫", "丝", "忽", "微", "纤", "沙", "尘", "埃", "渺", "漠"}

const maxIntegerLen = 48

// DigitalPrice 金额转中文大写（财务格式，带"元""整"）
func DigitalPrice(v interface{}) string {
	return convert(v, true)
}

// DigitalConvert 数字转中文读法（普通格式，不带"元"）
func DigitalConvert(v interface{}) string {
	return convert(v, false)
}

func convert(v interface{}, isPrice bool) string {
	s, err := toString(v)
	if err != nil {
		return maximum
	}
	switch v.(type) {
	case float32, float64, *big.Float:
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}

	negative := false
	if strings.HasPrefix(s, "-") {
		negative = true
		s = s[1:]
	}
	if s == "" || s == "0" {
		if isPrice {
			return zero
		}
		return "零"
	}

	parts := strings.SplitN(s, ".", 2)
	integer := parts[0]
	decimal := ""
	if len(parts) == 2 {
		decimal = parts[1]
	}

	if !isAllDigits(integer) || (decimal != "" && !isAllDigits(decimal)) {
		return maximum
	}

	integer = strings.TrimLeft(integer, "0")
	if integer == "" {
		integer = "0"
	}

	if len(integer) > maxIntegerLen {
		return maximum
	}

	if isPrice {
		decimal = strings.TrimRight(decimal, "0")
	}

	var sb strings.Builder
	if negative {
		sb.WriteString("负")
	}

	intStr := convertInteger(integer, isPrice)
	sb.WriteString(intStr)

	if decimal == "" {
		if isPrice {
			if integer == "0" {
				return zero
			}
			sb.WriteString("整")
		}
		return sb.String()
	}

	if isPrice {
		allowLeading := integer != "0"
		sb.WriteString(convertDecimalPrice(decimal, allowLeading))
	} else {
		sb.WriteString(convertDecimalRead(decimal))
	}

	return sb.String()
}

func convertInteger(integer string, isPrice bool) string {
	length := len(integer)
	if length == 1 && integer == "0" {
		if isPrice {
			return ""
		}
		return "零"
	}

	var sb strings.Builder
	var zeroCnt int

	for i := 0; i < length; i++ {
		num := integer[i] - '0'
		unit := length - i - 1
		bigIdx := unit / 4
		smallIdx := unit % 4

		if num == 0 {
			zeroCnt++
		} else {
			if zeroCnt > 0 {
				sb.WriteString(numberMap[0])
				zeroCnt = 0
			}
			sb.WriteString(numberMap[num])
			sb.WriteString(unitMap[smallIdx])
		}

		if smallIdx == 0 {
			groupAllZero := (zeroCnt == 4)
			if !groupAllZero && bigIdx < len(bigUnitMap) {
				sb.WriteString(bigUnitMap[bigIdx])
			}
			if groupAllZero {
				zeroCnt = 0
			}
		}
	}

	if isPrice {
		sb.WriteString("元")
	}
	return sb.String()
}

// convertDecimalPrice 金额小数（角分厘…），带单位
// allowLeadingZero: 整数部分非零时，小数开头的零需要读出（如 1.05 → 零伍分）
func convertDecimalPrice(decimal string, allowLeadingZero bool) string {
	var sb strings.Builder
	zeroPending := false
	emitted := false
	for i := 0; i < len(decimal); i++ {
		num := decimal[i] - '0'
		if num > 0 {
			if zeroPending {
				if emitted || allowLeadingZero {
					sb.WriteString(numberMap[0])
				}
			}
			sb.WriteString(numberMap[num])
			if i < len(smallUnitMap) {
				sb.WriteString(smallUnitMap[i])
			}
			emitted = true
			zeroPending = false
		} else {
			zeroPending = true
		}
	}
	return sb.String()
}

func convertDecimalRead(decimal string) string {
	var sb strings.Builder
	sb.WriteString("点")
	for i := 0; i < len(decimal); i++ {
		num := decimal[i] - '0'
		sb.WriteString(numberMap[num])
	}
	return sb.String()
}

func toString(v interface{}) (string, error) {
	switch vv := v.(type) {
	case float64:
		return new(big.Float).SetFloat64(vv).Text('f', 13), nil
	case float32:
		return new(big.Float).SetFloat64(float64(vv)).Text('f', 13), nil
	case string:
		return vv, nil
	case *big.Int:
		return vv.String(), nil
	case *big.Float:
		return vv.Text('f', 13), nil
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprintf("%d", v), nil
	default:
		return "", fmt.Errorf("unsupported type")
	}
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
