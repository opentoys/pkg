// Copyright 2016 [errgroup.Group] The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.
package gopool

import (
	"fmt"
	"sync"
)

func All(fns ...func() (e error)) (e error) {
	return AllWithLimit(-1, fns...)
}

func AllWithLimit(max int, fns ...func() (e error)) (e error) {
	var g Pool
	g.SetLimit(max)
	for _, v := range fns {
		g.Go(v)
	}
	return g.Wait()
}

type token struct{}

// A Group is a collection of goroutines working on subtasks that are part of
// the same overall task.
//
// A zero Group is valid, has no limit on the number of active goroutines,
// and does not cancel on error.
type Pool struct {
	wg      sync.WaitGroup
	sem     chan token
	errOnce sync.Once
	err     error
}

func (s *Pool) done() {
	if i := recover(); i != nil {
		s.errOnce.Do(func() {
			s.err = fmt.Errorf("group error panic: %v", i)
		})
	}
	if s.sem != nil {
		<-s.sem
	}
	s.wg.Done()
}

// Wait blocks until all function calls from the Go method have returned, then
// returns the first non-nil error (if any) from them.
func (s *Pool) Wait() error {
	s.wg.Wait()
	return s.err
}

// Go calls the given function in a new goroutine.
// It blocks until the new goroutine can be added without the number of
// active goroutines in the group exceeding the configured limit.
func (s *Pool) Go(f func() error) {
	if s.sem != nil {
		s.sem <- token{}
	}

	s.wg.Add(1)
	go func() {
		defer s.done()
		if err := f(); err != nil {
			s.errOnce.Do(func() {
				s.err = err
			})
		}
	}()
}

// SetLimit limits the number of active goroutines in this group to at most n.
// A negative value indicates no limit.
//
// Any subsequent call to the Go method will block until it can add an active
// goroutine without exceeding the configured limit.
//
// The limit must not be modified while any goroutines in the group are active.
func (s *Pool) SetLimit(n int) {
	if n < 0 {
		s.sem = nil
		return
	}
	if len(s.sem) != 0 {
		return
	}
	s.sem = make(chan token, n)
}
