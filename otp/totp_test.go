package otp

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"
)

func TestGenerate(t *testing.T) {
	var totp = New("I65JURJVXUGLFU33UCCYJXBMIWFGKFFDIR6GBT7DPQ265LPIXBDSRED737TPJXDT")
	totp.SetAlgorithm("SHA256", func(key, buf []byte) (dst []byte, e error) {
		hash := hmac.New(sha256.New, key)
		hash.Write(buf)
		dst = hash.Sum(nil)
		return
	})
	fmt.Println(totp.Generate(time.Now().Unix()))
	fmt.Println(totp.Validate("650300", time.Now().Unix()))
	fmt.Println(totp.URL("测试平台", "12332"))
}

func TestBarcode(t *testing.T) {
	// 相当于 hotp
	var hotp = New("I65JURJVXUGLFU33UCCYJXBMIWFGKFFDIR6GBT7DPQ265LPIXBDSRED737TPJXDT").SetPeriod(1).SetDelay(1)
	fmt.Println(hotp.Generate(4))
	fmt.Println(hotp.Generate(5))
}
