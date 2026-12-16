package captcha

import (
	"time"

	"github.com/opentoys/pkg/cache"
)

var _ Store = (*store)(nil)

type store struct {
	data *cache.Data[[]byte]
}

func NewStore(ttl time.Duration) *store {
	return &store{data: cache.New[[]byte](16, cache.WithDefaultExpire(ttl))}
}

func (s *store) Set(key string, v []byte) (e error) {
	s.data.Set(key, v)
	return
}

func (s *store) Take(key string) (v []byte, ok bool, e error) {
	v, ok = s.data.Get(key)
	return
}
