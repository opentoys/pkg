package aes

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"errors"
)

type Mode uint8
type Padding uint8

const (
	CBC Mode = iota
	CFB
	CTR
	OFB
	ECB
)

const (
	Pkcs7 Padding = iota
	Pkcs5
	Iso97971
	AnsiX923
	Zero
	Empty
	No
)

type Cryptor struct {
	mode    Mode
	padding Padding
}

func New(m Mode, pad Padding) *Cryptor {
	return &Cryptor{mode: m, padding: pad}
}

func (s *Cryptor) emptyPadding(src []byte, blockSize int) (buf []byte) {
	paddingSize := blockSize - len(src)%blockSize
	paddingText := bytes.Repeat([]byte(" "), paddingSize)
	return append(src, paddingText...)
}

func (s *Cryptor) emptyUnPadding(src []byte, _ int) (buf []byte) {
	return bytes.TrimRight(src, " ")
}

func (s *Cryptor) zeroPadding(src []byte, blockSize int) (buf []byte) {
	paddingSize := blockSize - len(append(src, 0x80))%blockSize
	paddingText := bytes.Repeat([]byte{byte(0)}, paddingSize)
	return append(src, paddingText...)
}

func (s *Cryptor) zeroUnPadding(src []byte, _ int) (buf []byte) {
	return bytes.TrimRight(src, string([]byte{0}))
}

func (s *Cryptor) ansiX923Padding(src []byte, blockSize int) (buf []byte) {
	paddingSize := blockSize - len(src)%blockSize
	paddingText := append(bytes.Repeat([]byte{byte(0)}, paddingSize-1), byte(paddingSize))
	return append(src, paddingText...)
}

func (s *Cryptor) ansiX923UnPadding(src []byte, _ int) (buf []byte) {
	if len(src) == 0 {
		return []byte("")
	}
	n := len(src) - int(src[len(src)-1])
	return src[0:n]
}

func (s *Cryptor) iso97971Padding(src []byte, blockSize int) (buf []byte) {
	return s.zeroPadding(append(src, 0x80), blockSize)
}

func (s *Cryptor) iso97971UnPadding(src []byte, blockSize int) (buf []byte) {
	dst := s.zeroUnPadding(src, blockSize)
	return dst[:len(dst)-1]
}

func (s *Cryptor) pkcs7Padding(src []byte, blockSize int) (buf []byte) {
	paddingSize := blockSize - len(src)%blockSize
	paddingText := bytes.Repeat([]byte{byte(paddingSize)}, paddingSize)
	return append(src, paddingText...)
}

func (s *Cryptor) pkcs7UnPadding(src []byte, _ int) (buf []byte) {
	if len(src) == 0 {
		return []byte("")
	}
	n := len(src) - int(src[len(src)-1])
	return src[0:n]
}

func (s *Cryptor) pkcs5Padding(src []byte, _ int) (buf []byte) {
	return s.pkcs7Padding(src, 16)
}

func (s *Cryptor) pkcs5UnPadding(src []byte, blockSize int) (buf []byte) {
	return s.pkcs7UnPadding(src, blockSize)
}

// NewCBCEncrypter encrypts with CBC mode.
func (s *Cryptor) newCBCEncrypter(iv, src []byte, block cipher.Block) (dst []byte) {
	dst = make([]byte, len(src))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(dst, src)
	return
}

// NewCBCDecrypter decrypts with CBC mode.
func (s *Cryptor) newCBCDecrypter(iv, src []byte, block cipher.Block) (dst []byte) {
	dst = make([]byte, len(src))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(dst, src)
	return
}

// NewCFBEncrypter encrypts with CFB mode.
func (s *Cryptor) newCFBEncrypter(iv, src []byte, block cipher.Block) (dst []byte) {
	dst = make([]byte, len(src))
	cipher.NewCFBEncrypter(block, iv).XORKeyStream(dst, src)
	return
}

// NewCFBDecrypter decrypts with CFB mode.
func (s *Cryptor) newCFBDecrypter(iv, src []byte, block cipher.Block) (dst []byte) {
	dst = make([]byte, len(src))
	cipher.NewCFBDecrypter(block, iv).XORKeyStream(dst, src)
	return
}

// NewCTREncrypter encrypts with CTR mode.
func (s *Cryptor) newCTREncrypter(iv, src []byte, block cipher.Block) (dst []byte) {
	dst = make([]byte, len(src))
	cipher.NewCTR(block, iv).XORKeyStream(dst, src)
	return
}

// NewCTRDecrypter decrypts with CTR mode.
func (s *Cryptor) newCTRDecrypter(iv, src []byte, block cipher.Block) (dst []byte) {
	dst = make([]byte, len(src))
	cipher.NewCTR(block, iv).XORKeyStream(dst, src)
	return
}

// NewECBEncrypter encrypts with ECB mode.
func (s *Cryptor) newECBEncrypter(src []byte, block cipher.Block) (dst []byte) {
	dst = make([]byte, len(src))
	encrypted, blockSize := dst, block.BlockSize()
	for len(src) > 0 {
		block.Encrypt(encrypted, src[:blockSize])
		src = src[blockSize:]
		encrypted = encrypted[blockSize:]
	}
	return
}

// NewECBDecrypter decrypts with ECB mode.
func (s *Cryptor) newECBDecrypter(src []byte, block cipher.Block) (dst []byte) {
	dst = make([]byte, len(src))
	decrypted, blockSize := dst, block.BlockSize()
	for len(src) > 0 {
		block.Decrypt(decrypted, src[:blockSize])
		src = src[blockSize:]
		decrypted = decrypted[blockSize:]
	}
	return
}

// NewOFBEncrypter encrypts with OFB mode.
func (s *Cryptor) newOFBEncrypter(iv, src []byte, block cipher.Block) (dst []byte) {
	dst = make([]byte, len(src))
	cipher.NewOFB(block, iv[:block.BlockSize()]).XORKeyStream(dst, src)
	return
}

// NewOFBDecrypter decrypts with OFB mode.
func (s *Cryptor) newOFBDecrypter(iv, src []byte, block cipher.Block) (dst []byte) {
	dst = make([]byte, len(src))
	cipher.NewOFB(block, iv[:block.BlockSize()]).XORKeyStream(dst, src)
	return
}

func (s *Cryptor) EncryptSlient(key, iv, src []byte) (dst []byte) {
	dst, _ = s.Encrypt(key, iv, src)
	return
}

// Encrypt encrypts with given mode and padding
func (s *Cryptor) Encrypt(key, iv, src []byte) (dst []byte, e error) {
	block, e := aes.NewCipher(key)
	if e != nil {
		return
	}

	size := block.BlockSize()
	if len(src) == 0 {
		return
	}

	switch s.padding {
	case No:
		if len(src)%size != 0 {
			e = errors.New("aes: invalid src, the src is not full blocks")
			return
		}
	case Empty:
		src = s.emptyPadding(src, size)
	case Pkcs5:
		src = s.pkcs5Padding(src, size)
	case Pkcs7:
		src = s.pkcs7Padding(src, size)
	case AnsiX923:
		src = s.ansiX923Padding(src, size)
	case Iso97971:
		src = s.iso97971Padding(src, size)
	case Zero:
		src = s.zeroPadding(src, size)
	}

	switch s.mode {
	case ECB:
		dst = s.newECBEncrypter(src, block)
	case CTR:
		dst = s.newCTREncrypter(iv, src, block)
	case CFB:
		dst = s.newCFBEncrypter(iv, src, block)
	case OFB:
		dst = s.newOFBEncrypter(iv, src, block)
	case CBC:
		dst = s.newCBCEncrypter(iv, src, block)
	}
	return
}

func (s *Cryptor) DecryptSlient(key, iv, src []byte) (dst []byte) {
	dst, _ = s.Decrypt(key, iv, src)
	return
}

// Decrypt decrypts with given mode and padding.
func (s *Cryptor) Decrypt(key, iv, src []byte) (dst []byte, e error) {
	block, e := aes.NewCipher(key)
	if e != nil {
		return
	}

	size := block.BlockSize()
	if len(src) == 0 {
		return
	}

	switch s.mode {
	case ECB:
		src = s.newECBDecrypter(src, block)
	case CTR:
		src = s.newCTRDecrypter(iv, src, block)
	case CFB:
		src = s.newCFBDecrypter(iv, src, block)
	case OFB:
		src = s.newOFBDecrypter(iv, src, block)
	case CBC:
		src = s.newCBCDecrypter(iv, src, block)
	}

	switch s.padding {
	case No:
		if len(src)%size != 0 {
			e = errors.New("aes: invalid src, the src is not full blocks")
			return
		}
		dst = src
	case Zero:
		dst = s.zeroUnPadding(src, size)
	case Empty:
		dst = s.emptyUnPadding(src, size)
	case Pkcs5:
		dst = s.pkcs5UnPadding(src, size)
	case AnsiX923:
		dst = s.ansiX923UnPadding(src, size)
	case Iso97971:
		dst = s.iso97971UnPadding(src, size)
	case Pkcs7:
		dst = s.pkcs7UnPadding(src, size)
	}
	return
}
