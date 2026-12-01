package otp

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"testing"
	"time"
)

func TestGenerate(t *testing.T) {
	var totp = New("217612713276123761235127351237136123")
	fmt.Println(totp.Generate(time.Now().Unix()))
	fmt.Println(totp.Validate("650300", time.Now().Unix()))
}

func TestBarcode(t *testing.T) {
	var hotp = New("2176127132761237612351273512371361235")
	hotp.Period = 1 // 相当于 hotp
	hotp.Delay = 1

	code, _ := hotp.Generate(4)
	fmt.Println(code)

	c := code + "12361723" + strconv.FormatInt(rand.Int64N(10), 10)
	fmt.Println(c, c[:6], c[6:len(c)-1], c[len(c)-1:])
}
