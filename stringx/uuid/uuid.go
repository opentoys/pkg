package uuid

import (
	"crypto/rand"
	"sync"
	"time"

	"github.com/opentoys/pkg/encoding/base64"
)

type uuid []byte

const hexDigits = "0123456789abcdef"

// String 手工编码为 8-4-4-4-12 形式，不使用 fmt，避免 Stringer 递归。
func (b uuid) String() string {
	buf := make([]byte, 36)
	// 位置索引：前 4 字节 -> 8 个 hex 字符
	encodeHex(buf[0:8], b[0:4])
	buf[8] = '-'
	encodeHex(buf[9:13], b[4:6])
	buf[13] = '-'
	encodeHex(buf[14:18], b[6:8])
	buf[18] = '-'
	encodeHex(buf[19:23], b[8:10])
	buf[23] = '-'
	encodeHex(buf[24:36], b[10:16])
	return string(buf)
}

// encodeHex 把 src 的每个字节编码成两个十六进制字符写入 dst。
func encodeHex(dst, src []byte) {
	for i, c := range src {
		dst[i*2] = hexDigits[c>>4]
		dst[i*2+1] = hexDigits[c&0x0f]
	}
}

func NewString() string {
	return New().String()
}

func New() (b uuid) {
	b = make([]byte, 16)
	rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40 // 版本 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 变体
	return b
}

// v7 状态：用于保证同一毫秒内单调递增
var (
	v7Mu      sync.Mutex
	v7LastMs  int64
	v7RandSeq uint64 // 由 rand_a(12bit) + rand_b(62bit 里的部分) 组成的计数器
)

func Newv7String() string {
	return Newv7().String()
}

// base64.OrderEncoding.EncodeToString(Newv7())
func NewShortString() string {
	return base64.OrderEncoding.EncodeToString(Newv7())
}

func Newv7() (u uuid) {
	u = make([]byte, 16)

	ms := time.Now().UnixMilli()

	v7Mu.Lock()
	if ms == v7LastMs {
		// 同一毫秒：计数器递增，保证单调递增
		v7RandSeq++
	} else if ms > v7LastMs {
		// 时间前进：重新取随机种子
		var r [8]byte
		if _, err := rand.Read(r[:]); err != nil {
			v7Mu.Unlock()
			panic(err)
		}
		v7RandSeq = uint64(r[0])<<56 | uint64(r[1])<<48 | uint64(r[2])<<40 |
			uint64(r[3])<<32 | uint64(r[4])<<24 | uint64(r[5])<<16 |
			uint64(r[6])<<8 | uint64(r[7])
		v7LastMs = ms
	} else {
		// 时钟回拨：强制推进到上次时间戳，避免倒序
		ms = v7LastMs
		v7RandSeq++
	}
	seq := v7RandSeq
	v7Mu.Unlock()

	// 1. 前 48 位：毫秒级 Unix 时间戳（大端）
	m := uint64(ms)
	u[0] = byte(m >> 40)
	u[1] = byte(m >> 32)
	u[2] = byte(m >> 24)
	u[3] = byte(m >> 16)
	u[4] = byte(m >> 8)
	u[5] = byte(m)

	// 2. 用计数器填充字节 6..15（10 字节），取其高字节部分
	u[6] = byte(seq >> 56)
	u[7] = byte(seq >> 48)
	u[8] = byte(seq >> 40)
	u[9] = byte(seq >> 32)
	u[10] = byte(seq >> 24)
	u[11] = byte(seq >> 16)
	u[12] = byte(seq >> 8)
	u[13] = byte(seq)
	// 字节 14、15 用计数器的高位再补一点熵，避免全零
	u[14] = byte(seq >> 8)
	u[15] = byte(seq)

	// 3. 版本号 7：字节 6 高 4 位 = 0111
	u[6] = (u[6] & 0x0f) | 0x70
	// 4. 变体：字节 8 高 2 位 = 10
	u[8] = (u[8] & 0x3f) | 0x80

	return u
}
