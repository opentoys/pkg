package hash

import (
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
)

func Newmd5() string {
	buf := md5.Sum([]byte("123456"))
	return hex.EncodeToString(buf[:])
}

func Newsha1() string {
	buf := sha1.Sum([]byte("123456"))
	return hex.EncodeToString(buf[:])
}
