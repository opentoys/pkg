package hashx

import "hash"

func NewHash(hash hash.Hash, src []byte) (dst []byte) {
	hash.Write(src)
	return hash.Sum(nil)
}
