package aes

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"testing"
)

func TestXxx(t *testing.T) {
	var key, iv = []byte("12345678901234561234567890123456"), []byte("1234567890123456")
	aescbc256p7 := New(CBC, Pkcs7)

	buf := base64.URLEncoding.EncodeToString(aescbc256p7.EncryptSlient(key, iv, []byte("1234567890123456")))
	fmt.Println(buf)
	ss, _ := base64.URLEncoding.DecodeString(buf)

	fmt.Println(string(aescbc256p7.DecryptSlient(key, iv, ss)))
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAESStandardVectors(t *testing.T) {
	key := mustHex(t, "2b7e151628aed2a6abf7158809cf4f3c")
	plain := mustHex(t, "6bc1bee22e409f96e93d7e117393172a")
	iv := mustHex(t, "000102030405060708090a0b0c0d0e0f")
	for _, tt := range []struct {
		name           string
		mode           Mode
		iv, ciphertext []byte
	}{
		{"CBC", CBC, iv, mustHex(t, "7649abac8119b246cee98e9b12e9197d")},
		{"CFB", CFB, iv, mustHex(t, "3b3fd92eb72dad20333449f8e83cfb4a")},
		{"OFB", OFB, iv, mustHex(t, "3b3fd92eb72dad20333449f8e83cfb4a")},
		{"CTR", CTR, mustHex(t, "f0f1f2f3f4f5f6f7f8f9fafbfcfdfeff"), mustHex(t, "874d6191b620e3261bef6864990db6ce")},
		{"ECB", ECB, nil, mustHex(t, "3ad77bb40d7a3660a89ecaf32466ef97")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := New(tt.mode, No)
			encrypted, err := c.Encrypt(key, tt.iv, bytes.Clone(plain))
			if err != nil || !bytes.Equal(encrypted, tt.ciphertext) {
				t.Fatalf("encrypted=%x err=%v", encrypted, err)
			}
			decrypted, err := c.Decrypt(key, tt.iv, encrypted)
			if err != nil || !bytes.Equal(decrypted, plain) {
				t.Fatalf("decrypted=%x err=%v", decrypted, err)
			}
		})
	}
}

func TestAESRoundTrip(t *testing.T) {
	iv := []byte("0123456789abcdef")
	for _, keySize := range []int{16, 24, 32} {
		for _, tt := range []struct {
			name string
			mode Mode
		}{{"CBC", CBC}, {"CFB", CFB}, {"CTR", CTR}, {"OFB", OFB}, {"ECB", ECB}} {
			for _, pt := range []struct {
				name string
				pad  Padding
			}{{"PKCS7", Pkcs7}, {"PKCS5", Pkcs5}, {"ANSI X923", AnsiX923}, {"space", Empty}, {"none", No}} {
				t.Run(tt.name+"/"+pt.name+"/"+string(rune('0'+keySize/8)), func(t *testing.T) {
					key := bytes.Repeat([]byte{'k'}, keySize)
					plain := []byte("1234567890abcdef")
					c := New(tt.mode, pt.pad)
					encrypted, err := c.Encrypt(key, iv, bytes.Clone(plain))
					if err != nil {
						t.Fatal(err)
					}
					decrypted, err := c.Decrypt(key, iv, encrypted)
					if err != nil || !bytes.Equal(decrypted, plain) {
						t.Fatalf("decrypted=%q err=%v", decrypted, err)
					}
				})
			}
		}
	}
}

func TestAESErrorsAndEmpty(t *testing.T) {
	c := New(CBC, No)
	iv := []byte("0123456789abcdef")
	key := []byte("0123456789abcdef")
	if _, err := c.Encrypt([]byte("short"), iv, []byte("x")); err == nil {
		t.Fatal("invalid key accepted")
	}
	if _, err := c.Decrypt([]byte("short"), iv, []byte("x")); err == nil {
		t.Fatal("invalid key accepted")
	}
	if _, err := c.Encrypt(key, iv, []byte("short")); err == nil {
		t.Fatal("unaligned plaintext accepted")
	}
	for _, f := range []func([]byte, []byte, []byte) ([]byte, error){c.Encrypt, c.Decrypt} {
		got, err := f(key, iv, nil)
		if err != nil || len(got) != 0 {
			t.Fatalf("empty input=%x err=%v", got, err)
		}
	}
	if got := c.EncryptSlient([]byte("bad"), iv, []byte("text")); got != nil {
		t.Fatalf("silent error=%x", got)
	}
	if got := c.DecryptSlient([]byte("bad"), iv, []byte("text")); got != nil {
		t.Fatalf("silent error=%x", got)
	}
}
