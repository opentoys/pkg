package hamcx

import (
	"crypto/hmac"
	"hash"
)

func NewHmac(key, src []byte, hnew func() hash.Hash) (dst []byte) {
	hash := hmac.New(hnew, key)
	hash.Write(src)
	return hash.Sum(nil)
}
