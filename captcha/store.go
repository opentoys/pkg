package captcha

import (
	"os"
	"path/filepath"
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

func (s *store) Get(key string) (v []byte, e error) {
	v, _ = s.data.Get(key)
	return
}

type fstore struct {
	dir string
	ttl time.Duration
}

func NewFStore(dir string, ttl time.Duration) *fstore {
	s := &fstore{dir: dir, ttl: ttl}
	go s.clear()
	return s
}

func (s *fstore) clear() {
	defer func() {
		_ = recover()
	}()
	t := time.NewTicker(time.Hour)
	for {
		<-t.C
		lst, e := os.ReadDir(s.dir)
		if e != nil {
			continue
		}
		for _, v := range lst {
			f, e := v.Info()
			if e != nil {
				continue
			}
			if time.Since(f.ModTime()) > s.ttl {
				os.Remove(filepath.Join(s.dir, v.Name()))
			}
		}
	}
}

func (s *fstore) Set(key string, v []byte) (e error) {
	os.WriteFile(filepath.Join(s.dir, key), v, os.ModePerm)
	return
}

func (s *fstore) Get(key string) (v []byte, e error) {
	name := filepath.Join(s.dir, key)
	defer os.Remove(name)
	v, e = os.ReadFile(name)
	return
}
