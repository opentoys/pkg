package cache

import (
	"sync"
	"time"
)

type value struct {
	data any
	time time.Time
	exp  time.Duration
}

type data struct {
	mu     sync.RWMutex
	data   map[string]value
	ticker time.Duration
	exp    time.Duration
	done   chan struct{}
	once   sync.Once
}

type Option func(*data)

func WithTicker(t time.Duration) Option {
	return func(d *data) {
		d.ticker = t
	}
}

func WithDefaultExpire(exp time.Duration) Option {
	return func(d *data) {
		d.exp = exp
	}
}

func New(size int, opts ...Option) *data {
	var s = &data{
		data:   make(map[string]value, size),
		ticker: time.Minute,
		done:   make(chan struct{}),
	}
	for _, v := range opts {
		v(s)
	}
	go s.init()
	return s
}

func (s *data) init() {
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

func (s *data) Close() {
	s.once.Do(func() { close(s.done) })
}

func (s *data) Set(k string, v any) {
	s.SetEx(k, v, s.exp)
}

func (s *data) SetEx(k string, v any, ex time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[k] = value{
		data: v,
		time: time.Now(),
		exp:  ex,
	}
}

func (s *data) Get(k string) (v any, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	val, ok := s.data[k]
	if !ok {
		return
	}
	if val.exp != 0 && !time.Now().Before(val.time.Add(val.exp)) {
		return nil, false
	}
	return val.data, true
}

func (s *data) GetEx(k string) (v any, exp time.Duration, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	val, ok := s.data[k]
	if !ok {
		return
	}
	if val.exp != 0 {
		exp = time.Until(val.time.Add(val.exp))
		if exp <= 0 {
			return nil, 0, false
		}
	}
	return val.data, exp, true
}
