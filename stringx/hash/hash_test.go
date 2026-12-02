package hash

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"testing"
)

func TestNewHash(t *testing.T) {
	fmt.Println(Sha1([]byte("123456")))
	fmt.Println(hex.EncodeToString(NewHash(md5.New(), []byte("123456"))))
}
