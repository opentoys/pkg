package mathx

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
)

const ConvertBase10 = "0123456789"

func Covert(input string, frombase string, tobase string) (output string, e error) {
	if frombase == tobase {
		output = input
		return
	}

	var fromBase = []rune(frombase)
	var toBase = []rune(tobase)
	var fromLen = big.NewInt(int64(len(fromBase)))
	var toLen = big.NewInt(int64(len(toBase)))
	var numberArr = []rune(input)
	var numberLen = len(numberArr)

	// 如果目标基数是十进制（'0123456789'）
	var base10 = input
	var base10int = big.NewInt(0)
	if frombase != ConvertBase10 {
		for i := 0; i < numberLen; i++ {
			var char = numberArr[i]
			var digitIndex = slices.Index(fromBase, char)
			if digitIndex == -1 {
				e = errors.New(`Invalid character '${char}' in numberInput for the given fromBase`)
				return
			}
			var digitValue = big.NewInt(int64(digitIndex))
			var exponent = big.NewInt(0).Sub(big.NewInt(int64(numberLen)), big.NewInt(int64(1+i))) // 指数从最高位到最低位递减
			var power = big.NewInt(0).Exp(fromLen, exponent, big.NewInt(0))
			base10int = base10int.Add(base10int, big.NewInt(0).Mul(digitValue, power))
		}
		base10 = base10int.String()
	} else {
		base10int.SetString(input, 10)
	}

	if tobase == ConvertBase10 {
		output = base10
		return
	}

	// 如果十进制值小于目标基数长度，直接返回对应字符
	if base10int.Cmp(toLen) == -1 { // base10int < toLen
		var index = int(base10int.Int64())
		if index < 0 || index >= len(toBase) {
			e = errors.New("Index out of range")
			return
		}
		output = string(toBase[index])
		return
	}

	fmt.Println(base10int.Cmp(big.NewInt(0)))
	// 将十进制值转换为目标基数：使用除基取余法
	for base10int.Cmp(big.NewInt(0)) != 0 { // base10int != 0
		var remainder = big.NewInt(0).Mod(base10int, toLen)
		var index = int(remainder.Int64())
		if index < 0 || index >= len(toBase) {
			e = errors.New("Index out of range during conversion")
			return
		}
		output = string(toBase[index]) + output     // 将余数对应的字符拼接到结果前方
		base10int = base10int.Div(base10int, toLen) // BigInt除法自动取整
	}
	return
}
