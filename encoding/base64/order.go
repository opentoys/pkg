package base64

import "fmt"

// ============================================================
// base64.OrderEncoding —— 参照 encoding/base64.Encoding 设计
// 特点：字母表按 ASCII 严格递增，保证「数值序 == 字典序」，
//       配合定长输出即可用于可排序的 ID / 游标。
// ============================================================

// orderAlphabet 是 64 个 URL 安全且 ASCII 递增的字符：
//
//	'0'-'9'(48-57) < 'A'-'Z'(65-90) < '_'(95) < 'a'-'z'(97-122) < '~'(126)
//
// 数值 0..63 逐一映射到更大 ASCII 的字符，因此字符串字典序与字节序一致。
const orderAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ_abcdefghijklmnopqrstuvwxyz~"

// orderEncoding 是一个使用「有序字母表」的 base64 编解码器。
// 设计上与标准库 base64.Encoding 对齐：持有字母表与解码表，
// 提供 Encode / EncodeToString / Decode / DecodeString / WithPadding。
type orderEncoding struct {
	alphabet  [64]byte  // 编码表：6 位值 -> 字符
	decodeMap [256]byte // 解码表：字符 -> 6 位值（0xFF 表示非法）
	padChar   byte      // 填充符，NoPadding 时为 0
}

// noPad 表示不使用填充。
const NoPadding = byte(0)

// orderEnc 是默认的有序、无填充编码器（22 字符定长，保序，URL 安全）。
var OrderEncoding = NewOrderEncoding(orderAlphabet, NoPadding)

// NewOrderEncoding 用给定字母表构造 OrderEncoding。
// 字母表必须是 64 个互不相同的字符；padChar 为 0 表示不填充。
func NewOrderEncoding(alphabet string, padChar byte) *orderEncoding {
	if len(alphabet) != 64 {
		panic("base64: alphabet must be 64 characters")
	}
	e := &orderEncoding{padChar: padChar}
	for i := 0; i < 64; i++ {
		e.alphabet[i] = alphabet[i]
	}
	// 初始化解码表为「非法」哨兵
	for i := range e.decodeMap {
		e.decodeMap[i] = 0xff
	}
	for i := 0; i < 64; i++ {
		e.decodeMap[alphabet[i]] = byte(i)
	}
	return e
}

// WithPadding 返回一个带填充符的新 OrderEncoding（模仿标准库 API）。
func (e *orderEncoding) WithPadding(pad byte) *orderEncoding {
	if pad == NoPadding {
		return e
	}
	return NewOrderEncoding(string(e.alphabet[:]), pad)
}

// EncodedLen 返回编码 n 字节输入所需的字符数（无填充口径）。
func (e *orderEncoding) EncodedLen(n int) int {
	// ceil(n * 8 / 6)
	return (n*8 + 5) / 6
}

// EncodeToString 将 src 编码为有序 base64 字符串。
func (e *orderEncoding) EncodeToString(src []byte) string {
	buf := make([]byte, e.EncodedLen(len(src)))
	e.Encode(buf, src)
	return string(buf)
}

// Encode 将 src 编码写入 dst。dst 长度须 >= EncodedLen(len(src))。
// 采用「6 位累加器」逐字节喂入，逻辑与字节序严格对齐，无跨字节边界 bug。
func (e *orderEncoding) Encode(dst, src []byte) {
	var acc uint16 // 位累加器
	var n uint8    // 累加器中的有效位数
	pos := 0

	for _, byt := range src {
		acc = (acc << 8) | uint16(byt)
		n += 8
		for n >= 6 {
			n -= 6
			dst[pos] = e.alphabet[(acc>>n)&0x3f]
			pos++
		}
	}
	if n > 0 {
		// 末尾不足 6 位，左移补 0
		dst[pos] = e.alphabet[(acc<<(6-n))&0x3f]
	}
}

// DecodeString 将有序 base64 字符串解码回字节切片。
func (e *orderEncoding) DecodeString(s string) ([]byte, error) {
	src := []byte(s)
	// 去掉尾部填充符
	if e.padChar != NoPadding {
		for len(src) > 0 && src[len(src)-1] == e.padChar {
			src = src[:len(src)-1]
		}
	}
	dst := make([]byte, (len(src)*6)/8)
	var acc uint16
	var n uint8
	pos := 0
	for _, c := range src {
		v := e.decodeMap[c]
		if v == 0xff {
			return nil, fmt.Errorf("base64: illegal character %q", c)
		}
		acc = (acc << 6) | uint16(v)
		n += 6
		if n >= 8 {
			n -= 8
			dst[pos] = byte(acc >> n)
			pos++
		}
	}
	return dst[:pos], nil
}
