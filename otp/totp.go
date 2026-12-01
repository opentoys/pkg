package otp

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
)

var (
	ErrNotSecret        error = errors.New("no secret key provided")
	ErrBadSecret        error = errors.New("bad secret key")
	ErrInvalidAlgorithm error = errors.New("invalid algorithm. Please use any one of SHA1/SHA256/SHA512")
	ErrUnableCompute    error = errors.New("unable to compute HMAC")
)

// See https://datatracker.ietf.org/doc/html/rfc6238
type OTP struct {
	Secret    string                                      // Secret key (required)
	Digits    int                                         // OTP digit count (default: 6)
	Algorithm string                                      // OTP Algorithm ("SHA1" or "SHA256" or "SHA512") (default: SHA1)
	Period    int64                                       // Period for which OTP is valid (seconds) (default: 30)
	Delay     int                                         // support before and after step, default: 3
	Hasher    func(key, buf []byte) (dst []byte, e error) // custom hamc hash
}

func New(k string) *OTP {
	return &OTP{Secret: k}
}

// URL https://github.com/google/google-authenticator/wiki/Key-Uri-Format
//
// otpauth://OTP/{label}?secret=%s&issuer={isuser}&algorithm=%s&digits=%d&period=%d
func (s *OTP) URL(label, issuer string) string {
	return fmt.Sprintf(`otpauth://OTP/%s?secret=%s&issuer=%s&algorithm=%s&digits=%d&period=%d`, label, s.Secret, issuer, s.Algorithm, s.Digits, s.Period)
}

func (s *OTP) Generate(now int64) (string, error) {
	if e := s._default(); e != nil {
		return "", e
	}
	return generateOTP(s.Secret, now/s.Period, s.Digits, s.Hasher)
}

func (s *OTP) _default() (e error) {
	if s.Secret == "" {
		return ErrNotSecret
	}
	s.Digits = cmp.Or(s.Digits, 6)
	s.Algorithm = cmp.Or(s.Algorithm, "SHA1")
	s.Period = cmp.Or(s.Period, 30)
	s.Delay = cmp.Or(s.Delay, 3)
	if s.Hasher == nil {
		s.Hasher = func(key, buf []byte) (dst []byte, e error) {
			hash := hmac.New(sha1.New, key)
			hash.Write(buf)
			dst = hash.Sum(nil)
			return
		}
	}
	return
}

func (s *OTP) Validate(token string, now int64) (ok bool, e error) {
	if e = s._default(); e != nil {
		return
	}

	var pad int64
	var expected string
	// Now go through all the possible valid tokens
	for step := 0; step <= s.Delay; step++ {
		pad = s.Period * int64(step)

		expected, e = generateOTP(s.Secret, (now-pad)/s.Period, s.Digits, s.Hasher)
		if e != nil {
			return
		}
		if expected == token {
			ok = true
			return
		}

		expected, e = generateOTP(s.Secret, (now+pad)/s.Period, s.Digits, s.Hasher)
		if e != nil {
			return
		}
		if expected == token {
			ok = true
			return
		}
	}
	return
}

func generateOTP(key string, cnt int64, digits int, hasher func(k, b []byte) ([]byte, error)) (token string, e error) {
	var counterbytes = make([]byte, 8)
	binary.BigEndian.PutUint64(counterbytes, uint64(cnt)) // convert counter to byte array
	hash, e := hasher([]byte(key), counterbytes)
	if e != nil {
		e = ErrUnableCompute
		return
	}
	offset := hash[len(hash)-1] & 0xF
	hash = hash[offset : offset+4]

	hash[0] = hash[0] & 0x7F
	decimal := binary.BigEndian.Uint32(hash)
	otp := decimal % uint32(math.Pow10(digits))
	token = strconv.Itoa(int(otp))
	for len(token) != digits {
		token = "0" + token
	}
	return
}
