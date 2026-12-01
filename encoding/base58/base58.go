// Package base58 implements base58 encoding
// Remove confusing characters
// 0 O
// I l
package base58

import (
	"bytes"
	"math/big"
)

type Encoding string

const encodeStd = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

var StdEncoding = Encoding(encodeStd)

// Encode encodes by base58.
// 通过 base58 编码
func (enc *Encoding) Encode(src []byte) (dst []byte) {
	intBytes := big.NewInt(0).SetBytes(src)
	int0, int58 := big.NewInt(0), big.NewInt(58)
	for intBytes.Cmp(big.NewInt(0)) > 0 {
		intBytes.DivMod(intBytes, int58, int0)
		dst = append(dst, []byte(*enc)[int0.Int64()])
	}
	return reverseBytes(dst)
}

func (enc *Encoding) EncodeToString(src []byte) string {
	return string(enc.Encode(src))
}

// Decode decodes by base58.
// 通过 base58 解码
func (enc *Encoding) Decode(src []byte) []byte {
	bigInt := big.NewInt(0)
	for _, v := range src {
		index := bytes.IndexByte([]byte(*enc), v)
		bigInt.Mul(bigInt, big.NewInt(58))
		bigInt.Add(bigInt, big.NewInt(int64(index)))
	}
	return bigInt.Bytes()
}

// reverses byte slice.
// 反转字节切片
func reverseBytes(b []byte) []byte {
	for i := 0; i < len(b)/2; i++ {
		b[i], b[len(b)-1-i] = b[len(b)-1-i], b[i]
	}
	if b == nil {
		return []byte("")
	}
	return b
}
