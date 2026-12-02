package sha1x

import (
	"crypto/sha1"
	"fmt"
)

func New(src []byte) string {
	return fmt.Sprintf("%x", sha1.Sum(nil))
}
