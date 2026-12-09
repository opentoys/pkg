package gopool

import (
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/opentoys/pkg/net/webx"
)

func TestRate(t *testing.T) {

}

// 示例，限流
func LimiterWait(prelimit Limit, flush int) webx.Middleware {
	limiter := NewLimiter(prelimit, flush) // 每秒 prelimit，突发 flush
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if e := limiter.Wait(r.Context()); e != nil {
				http.Error(w, "too many requests", http.StatusTooManyRequests)
				return
			}
			next(w, r)
		}
	}
}

func TestAll(t *testing.T) {
	var count atomic.Int32
	err := All(func() error { count.Add(1); return nil }, func() error { count.Add(1); return nil })
	if err != nil || count.Load() != 2 {
		t.Fatalf("All returned %v after %d tasks, want nil after 2", err, count.Load())
	}
}

func TestAllReturnsTaskError(t *testing.T) {
	want := errors.New("task failed")
	if err := All(func() error { return want }, func() error { return nil }); !errors.Is(err, want) {
		t.Fatalf("All returned %v, want %v", err, want)
	}
}

func TestAllReturnsPanic(t *testing.T) {
	err := All(func() error { panic("task panic") })
	if err == nil || !strings.Contains(err.Error(), "task panic") {
		t.Fatalf("All returned %v, want panic error", err)
	}
}

func TestPoolLimitAndWait(t *testing.T) {
	var p Group
	p.SetLimit(1)
	started := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	p.Go(func() error { close(started); <-release; return nil })
	<-started

	submitted := make(chan struct{})
	secondStarted := make(chan struct{})
	go func() {
		p.Go(func() error { close(secondStarted); return nil })
		close(submitted)
	}()
	select {
	case <-submitted:
		t.Fatal("submission completed while pool was full")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case <-submitted:
	case <-time.After(time.Second):
		t.Fatal("submission did not resume after task completed")
	}
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-secondStarted:
	default:
		t.Fatal("Wait returned before second task completed")
	}
}

func TestAllWithLimit(t *testing.T) {
	var active, peak atomic.Int32
	task := func() error {
		n := active.Add(1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		time.Sleep(time.Millisecond)
		active.Add(-1)
		return nil
	}
	fns := make([]func() error, 20)
	for i := range fns {
		fns[i] = task
	}
	if err := AllWithLimit(2, fns...); err != nil {
		t.Fatal(err)
	}
	if n := peak.Load(); n > 2 || n == 0 {
		t.Fatalf("peak concurrency = %d, want 1 or 2", n)
	}
}

func TestSetLimitBetweenRuns(t *testing.T) {
	var p Group
	p.SetLimit(1)
	p.Go(func() error { return nil })
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	p.SetLimit(2)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	submitted := make(chan struct{})
	go func() {
		for i := 0; i < 2; i++ {
			p.Go(func() error { started <- struct{}{}; <-release; return nil })
		}
		close(submitted)
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("new limit not applied")
		}
	}
	close(release)
	<-submitted
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
}
