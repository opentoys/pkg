package uuid

import (
	"crypto/rand"
	"fmt"
)

func New() (s string) {
	b := make([]byte, 16)
	rand.Read(b)
	// 设置版本号（第7字节的高4位 = 0100，即版本4）
	b[6] = (b[6] & 0x0f) | 0x40
	// 设置 RFC 4122 变体（第9字节的高2位 = 10）
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
