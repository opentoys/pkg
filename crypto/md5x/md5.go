package md5x

import (
	"crypto/md5"
	"encoding/hex"
)

func New(src []byte) string {
	buf := md5.Sum(src)
	return hex.EncodeToString(buf[:])
}
