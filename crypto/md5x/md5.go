package md5x

import (
	"crypto/md5"
	"fmt"
)

func New(src []byte) string {
	return fmt.Sprintf("%x", md5.Sum(nil))
}
