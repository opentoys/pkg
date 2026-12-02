package otp

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/opentoys/pkg/mathx"
)

var (
	ErrNotSecret        error = errors.New("no secret key provided")
	ErrBadSecret        error = errors.New("bad secret key")
	ErrInvalidAlgorithm error = errors.New("invalid algorithm. Please use any one of SHA1/SHA256/SHA512")
	ErrUnableCompute    error = errors.New("unable to compute HMAC")
)

// See https://datatracker.ietf.org/doc/html/rfc6238
type otp struct {
	secret    string                                      // Secret key (required)
	algorithm string                                      // OTP Algorithm (default: SHA1)
	period    int64                                       // Period for which OTP is valid (seconds) (default: 30) suport 1-180
	digits    int                                         // OTP digit count (default: 6, support 1-9)
	delay     int                                         // support before and after step, default: 3, suport 0-10
	hasher    func(key, buf []byte) (dst []byte, e error) // custom hamc hash, Keep Algorithm sync
}

func New(k string) (s *otp) {
	s = &otp{secret: k}
	s.init()
	return
}

func (s *otp) SetDelay(n int) *otp {
	s.delay = mathx.Min(mathx.Max(n, 0), 10)
	return s
}

func (s *otp) SetPeriod(n int64) *otp {
	s.period = mathx.Min(mathx.Max(n, 1), 180)
	return s
}

func (s *otp) SetDigits(n int) *otp {
	s.digits = mathx.Min(mathx.Max(n, 1), 9)
	return s
}

func (s *otp) SetAlgorithm(alg string, hasher func(key []byte, buf []byte) (dst []byte, e error)) *otp {
	s.algorithm = alg
	s.hasher = hasher
	return s
}

// URL https://github.com/google/google-authenticator/wiki/Key-Uri-Format
//
// otpauth://otop/{label}?secret=%s&issuer={isuser}&algorithm=%s&digits=%d&period=%d
func (s *otp) URL(issuer, label string) string {
	var qs = make(url.Values)
	qs.Add("secret", s.secret)
	qs.Add("algorithm", s.algorithm)
	qs.Add("digits", strconv.FormatInt(int64(s.digits), 10))
	qs.Add("period", strconv.FormatInt(s.period, 10))
	qs.Add("issuer", issuer)
	var u = url.URL{
		Scheme:   "otpauth",
		Host:     "totp",
		Path:     label,
		RawQuery: qs.Encode(),
	}
	return u.String()
}

func (s *otp) Generate(now int64) (string, error) {
	return s.generateOTP(now / s.period)
}

func (s *otp) init() {
	s.delay = 3
	s.digits = 6
	s.algorithm = "SHA1"
	s.period = 30
	s.hasher = func(key, buf []byte) (dst []byte, e error) {
		hash := hmac.New(sha1.New, key)
		_, e = hash.Write(buf)
		dst = hash.Sum(nil)
		return
	}
}

func (s *otp) Validate(token string, now int64) (ok bool, e error) {
	var pad int64
	var expected string
	// Now go through all the possible valid tokens
	for step := 0; step <= s.delay; step++ {
		pad = s.period * int64(step)

		expected, e = s.generateOTP((now - pad) / s.period)
		if e != nil {
			return
		}
		if expected == token {
			ok = true
			return
		}

		expected, e = s.generateOTP((now + pad) / s.period)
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

func (s *otp) generateOTP(cnt int64) (token string, e error) {
	if s.secret == "" {
		return "", ErrNotSecret
	}
	var counterbytes = make([]byte, 8)
	binary.BigEndian.PutUint64(counterbytes, uint64(cnt)) // convert counter to byte array
	keys, e := base32.StdEncoding.DecodeString(strings.ToUpper(s.secret))
	if e != nil {
		return "", ErrBadSecret
	}
	hash, e := s.hasher(keys, counterbytes)
	if e != nil {
		e = ErrUnableCompute
		return
	}
	offset := hash[len(hash)-1] & 0xF
	hash = hash[offset : offset+4]

	hash[0] = hash[0] & 0x7F
	decimal := binary.BigEndian.Uint32(hash)
	otp := decimal % uint32(math.Pow10(s.digits))
	token = strconv.Itoa(int(otp))
	for len(token) != s.digits {
		token = "0" + token
	}
	return
}
