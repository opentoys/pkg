package mathx

import (
	"crypto/rand"
	"encoding/binary"
	mrand "math/rand/v2"
	"strings"
)

func Random(base string, n int) string {
	srr := []rune(base)
	slen := len(srr)
	var buf strings.Builder
	for range n {
		buf.WriteRune(srr[mrand.Int()%slen])
	}
	return buf.String()
}

func Randoms(n int) []byte {
	var buf = make([]byte, n)
	rand.Read(buf)
	return buf
}

// crypro/rand [0, n)
func Intn(n int) int {
	var buf = make([]byte, 8)
	rand.Read(buf)
	return int(binary.BigEndian.Uint64(buf) % uint64(n))
}
