package rsa

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"strings"
)

type Padding uint8

const (
	Pkcs1 Padding = iota
	None
)

type Cryptor struct{ pad Padding }

func Longtext2RsaKey(header, key string) string {
	var s strings.Builder
	s.WriteString("-----BEGIN ")
	s.WriteString(header)
	s.WriteString(" KEY-----\n")
	l := len(key)
	for i := 0; i < l; i += 64 {
		max := i + 64
		if max > l {
			max = l
		}
		s.WriteString(key[i:max])
		s.WriteByte('\n')
	}
	s.WriteString("-----END ")
	s.WriteString(header)
	s.WriteString(" KEY-----")
	return s.String()
}

// Publickey parse the public key from a string
//
// a string without the word BEGIN END
//
// a string with the word BEGIN END
func Publickey(key string) (pub *rsa.PublicKey, e error) {
	if !strings.Contains(key, "BEGIN") || !strings.Contains(key, "END") {
		key = Longtext2RsaKey("PUBLIC", key)
	}
	block, _ := pem.Decode([]byte(key))
	if block == nil {
		return
	}
	parseKey, e := x509.ParsePKIXPublicKey(block.Bytes)
	if e != nil {
		return
	}
	return parseKey.(*rsa.PublicKey), nil
}

// PrivateKey parse a private key from a string
//
// a string without the word BEGIN END
//
// a string with the word BEGIN END
func PrivateKey(key string) (priv *rsa.PrivateKey, e error) {
	if !strings.Contains(key, "BEGIN") || !strings.Contains(key, "END") {
		key = Longtext2RsaKey("PRIVATE", key)
	}
	block, _ := pem.Decode([]byte(key))
	if block == nil {
		return
	}
	parseKey, e := x509.ParsePKCS8PrivateKey(block.Bytes)
	if e != nil {
		return
	}
	return parseKey.(*rsa.PrivateKey), nil
}

// rsa.EncryptPKCS1v15(rand.Reader, pub, msg)
func Encrypt(pad Padding, pub *rsa.PublicKey, msg []byte) (dst []byte, e error) {
	return rsa.EncryptPKCS1v15(rand.Reader, pub, msg)
}

func Decrypt(pad Padding, priv *rsa.PrivateKey, msg []byte) (dst []byte, e error) {
	return rsa.DecryptPKCS1v15(rand.Reader, priv, msg)
}

func EncryptNone(pad Padding, pub *rsa.PublicKey, msg []byte) (dst []byte) {
	m := new(big.Int).SetBytes(msg)
	return new(big.Int).Exp(m, big.NewInt(int64(pub.E)), pub.N).Bytes()
}

func DecryptNone(pad Padding, priv *rsa.PrivateKey, msg []byte) (dst []byte) {
	c := new(big.Int).SetBytes(msg)
	dst = new(big.Int).Exp(c, priv.D, priv.N).Bytes()
	return
}

func Sign(priv *rsa.PrivateKey, hash crypto.Hash, msg []byte) (buf []byte, e error) {
	n := hash.New()
	n.Write(msg)
	return rsa.SignPKCS1v15(rand.Reader, priv, hash, n.Sum(nil))
}

func Verify(pub *rsa.PublicKey, hash crypto.Hash, signed, msg []byte) (e error) {
	n := hash.New()
	n.Write(msg)
	return rsa.VerifyPKCS1v15(pub, hash, n.Sum(nil), signed)
}
