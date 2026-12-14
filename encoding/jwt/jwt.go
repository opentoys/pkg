package jwt

import (
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

var (
	ErrToken     = errors.New("jwt: invalid token")
	ErrAlgorithm = errors.New("jwt: invalid algorithm")
	ErrSignature = errors.New("jwt: invalid signature")
	ErrHMAC      = errors.New("jwt: invalid hmac function")
)

var b64 = base64.RawURLEncoding.Strict()

type Hmac func(src []byte) (dst []byte)

type JWT struct {
	alg    string
	header string
	hmac   Hmac
}

func New(alg string, hmac Hmac) *JWT {
	return &JWT{
		alg: alg, hmac: hmac,
		header: b64.EncodeToString([]byte(`{"alg":"` + alg + `","typ":"JWT"}`)),
	}
}

func (s *JWT) Sign(v any) (token string, e error) {
	if s.hmac == nil {
		e = ErrHMAC
		return
	}

	payload, e := json.Marshal(v)
	if e != nil {
		return
	}
	if len(payload) == 0 {
		e = ErrToken
		return
	}

	data := s.header + "." + b64.EncodeToString(payload)
	sig := s.hmac([]byte(data))
	return data + "." + b64.EncodeToString(sig), nil
}

func (s *JWT) Verify(token string, v any) (e error) {
	if s.hmac == nil {
		return ErrHMAC
	}

	header, sign, ok := strings.Cut(token, ".")
	if !ok || header == "" || header != s.header || sign == "" {
		return ErrToken
	}

	payload, sig, ok := strings.Cut(sign, ".")
	if !ok || payload == "" || sig == "" ||
		strings.ContainsAny(token, "\r\n") ||
		strings.Contains(sig, ".") {
		return ErrToken
	}

	actual, e := b64.DecodeString(sig)
	if e != nil {
		return ErrSignature
	}

	if !hmac.Equal(actual, s.hmac([]byte(token[:len(header)+1+len(payload)]))) {
		return ErrSignature
	}
	buf, e := b64.DecodeString(payload)
	if e != nil || len(payload) == 0 {
		return ErrToken
	}
	return json.Unmarshal(buf, v)
}
