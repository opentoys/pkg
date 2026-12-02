package hash

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"hash"
)

func Sha1(src []byte) string {
	return hex.EncodeToString(NewHash(sha1.New(), src))
}

func NewHash(hash hash.Hash, src []byte) (dst []byte) {
	hash.Write(src)
	return hash.Sum(nil)
}

func NewHmac(key, src []byte, hnew func() hash.Hash) (dst []byte) {
	hash := hmac.New(hnew, key)
	hash.Write(src)
	return hash.Sum(nil)
}
