package rsa

import (
	"bytes"
	"crypto"
	"crypto/rand"
	stdrsa "crypto/rsa"
	_ "crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
)

func testKey(t *testing.T) *stdrsa.PrivateKey {
	t.Helper()
	key, err := stdrsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestKeyParsing(t *testing.T) {
	key := testKey(t)
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []bool{false, true} {
		t.Run(map[bool]string{true: "base64", false: "PEM"}[raw], func(t *testing.T) {
			publicText := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}))
			privateText := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}))
			if raw {
				publicText = base64.StdEncoding.EncodeToString(publicDER)
				privateText = base64.StdEncoding.EncodeToString(privateDER)
			}
			pub, err := Publickey(publicText)
			if err != nil || pub == nil || pub.N.Cmp(key.N) != 0 || pub.E != key.E {
				t.Fatalf("public=%v err=%v", pub, err)
			}
			priv, err := PrivateKey(privateText)
			if err != nil || priv == nil || priv.N.Cmp(key.N) != 0 || priv.D.Cmp(key.D) != 0 {
				t.Fatalf("private=%v err=%v", priv, err)
			}
		})
	}
	for _, parse := range []func(string) error{func(s string) error { _, err := Publickey(s); return err }, func(s string) error { _, err := PrivateKey(s); return err }} {
		invalid := string(pem.EncodeToMemory(&pem.Block{Type: "KEY", Bytes: []byte("invalid DER")}))
		if err := parse(invalid); err == nil {
			t.Fatal("invalid DER accepted")
		}
	}
}

func TestLongtext2RsaKey(t *testing.T) {
	raw := strings.Repeat("a", 130)
	got := Longtext2RsaKey("PUBLIC", raw)
	lines := strings.Split(got, "\n")
	if len(lines) != 5 || lines[0] != "-----BEGIN PUBLIC KEY-----" || len(lines[1]) != 64 || len(lines[2]) != 64 || lines[3] != "aa" || lines[4] != "-----END PUBLIC KEY-----" {
		t.Fatalf("formatted=%q", got)
	}
}

func TestEncryptDecrypt(t *testing.T) {
	key := testKey(t)
	msg := []byte("hello RSA")
	ciphertext, err := Encrypt(Pkcs1, &key.PublicKey, msg)
	if err != nil {
		t.Fatal(err)
	}
	plaintext, err := Decrypt(Pkcs1, key, ciphertext)
	if err != nil || !bytes.Equal(plaintext, msg) {
		t.Fatalf("plaintext=%q err=%v", plaintext, err)
	}
	if _, err := Encrypt(Pkcs1, &key.PublicKey, make([]byte, key.Size()-10)); err == nil {
		t.Fatal("oversized message accepted")
	}
	if _, err := Decrypt(Pkcs1, key, []byte("bad")); err == nil {
		t.Fatal("invalid ciphertext accepted")
	}
	raw := EncryptNone(None, &key.PublicKey, msg)
	if got := DecryptNone(None, key, raw); !bytes.Equal(got, msg) {
		t.Fatalf("raw plaintext=%q", got)
	}
}

func TestSignVerify(t *testing.T) {
	key := testKey(t)
	message := []byte("message")
	signature, err := Sign(key, crypto.SHA256, message)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(&key.PublicKey, crypto.SHA256, signature, message); err != nil {
		t.Fatal(err)
	}
	if err := Verify(&key.PublicKey, crypto.SHA256, signature, []byte("changed")); err == nil {
		t.Fatal("tampered message accepted")
	}
	signature[0] ^= 1
	if err := Verify(&key.PublicKey, crypto.SHA256, signature, message); err == nil {
		t.Fatal("tampered signature accepted")
	}
}

func TestPrivateEncryptPublicDecrypt(t *testing.T) {
	key := testKey(t)
	for _, message := range [][]byte{nil, []byte("message"), bytes.Repeat([]byte{'x'}, key.Size()-11)} {
		ciphertext, err := EncryptPrivate(key, message)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecryptPublic(&key.PublicKey, ciphertext)
		if err != nil || !bytes.Equal(got, message) {
			t.Fatalf("plaintext=%q err=%v", got, err)
		}
	}
	if _, err := EncryptPrivate(key, make([]byte, key.Size()-10)); err == nil {
		t.Fatal("oversized message accepted")
	}
	if _, err := DecryptPublic(&key.PublicKey, []byte("short")); err == nil {
		t.Fatal("short ciphertext accepted")
	}
}

func TestBigIntHelpers(t *testing.T) {
	if got := leftPad([]byte{1, 2}, 4); !bytes.Equal(got, []byte{0, 0, 1, 2}) {
		t.Fatalf("leftPad=%v", got)
	}
	out := make([]byte, 4)
	copyWithLeftPad(out, []byte{1, 2})
	if !bytes.Equal(out, []byte{0, 0, 1, 2}) {
		t.Fatalf("copyWithLeftPad=%v", out)
	}
	inverse, ok := modInverse(big.NewInt(3), big.NewInt(11))
	if !ok || inverse.Int64() != 4 {
		t.Fatalf("inverse=%v ok=%v", inverse, ok)
	}
	if _, ok := modInverse(big.NewInt(2), big.NewInt(4)); ok {
		t.Fatal("inverse does not exist")
	}
}
