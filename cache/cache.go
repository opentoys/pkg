package cache

import (
	"sync"
	"time"
)

type value[T any] struct {
	data T
	time time.Time
	exp  time.Duration
}

type Data[T any] struct {
	mu   sync.RWMutex
	data map[string]value[T]
	done chan struct{}
	once sync.Once
	config
}

type config struct {
	ticker time.Duration
	exp    time.Duration
}

type Option func(*config)

func WithTicker(t time.Duration) Option {
	return func(d *config) {
		d.ticker = t
	}
}

func WithDefaultExpire(exp time.Duration) Option {
	return func(d *config) {
		d.exp = exp
	}
}

func New[T any](size int, opts ...Option) *Data[T] {
	var s = &Data[T]{
		data:   make(map[string]value[T], size),
		done:   make(chan struct{}),
		config: config{ticker: time.Minute},
	}
	for _, v := range opts {
		v(&s.config)
	}
	go s.init()
	return s
}

func (s *Data[T]) init() {
	var timer = time.NewTicker(s.ticker)
	defer timer.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-timer.C:
		}
		func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			for k, v := range s.data {
				if v.exp == 0 {
					continue
				}
				if v.time.Add(v.exp).Before(time.Now()) {
					delete(s.data, k)
				}
			}
		}()
	}
}

func (s *Data[T]) Close() {
	s.once.Do(func() { close(s.done) })
}

func (s *Data[T]) Set(k string, v T) { s.SetEx(k, v, s.exp) }

func (s *Data[T]) SetEx(k string, v T, ex time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[k] = value[T]{
		data: v,
		time: time.Now(),
		exp:  ex,
	}
}

func (s *Data[T]) Get(k string) (v T, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	val, ok := s.data[k]
	if !ok {
		return
	}
	if val.exp != 0 && !time.Now().Before(val.time.Add(val.exp)) {
		return
	}
	return val.data, true
}

func (s *Data[T]) GetEx(k string) (v T, exp time.Duration, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	val, ok := s.data[k]
	if !ok {
		return
	}
	if val.exp != 0 {
		exp = time.Until(val.time.Add(val.exp))
		if exp <= 0 {
			return
		}
	}
	return val.data, exp, true
}
