package sha1x

import (
	"crypto/sha1"
	"encoding/hex"
)

func New(src []byte) string {
	buf := sha1.Sum(src)
	return hex.EncodeToString(buf[:])
}
