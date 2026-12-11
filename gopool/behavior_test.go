package gopool

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type testTimer struct {
	delays  []time.Duration
	blocked bool
}

func (t *testTimer) After(d time.Duration) <-chan time.Time {
	t.delays = append(t.delays, d)
	c := make(chan time.Time, 1)
	if !t.blocked {
		c <- time.Time{}
	}
	return c
}

func TestRetryBehavior(t *testing.T) {
	failure := errors.New("failure")
	t.Run("success after retries", func(t *testing.T) {
		timer := &testTimer{}
		calls := 0
		var retries []uint
		value, err := RetryWithData(func() (int, error) {
			calls++
			if calls < 3 {
				return 0, failure
			}
			return 42, nil
		}, RetryAttempts(4), RetryDelay(time.Second), RetryMaxDelay(time.Millisecond), RetryDelayType(FixedDelay), WithRetryTimer(timer), OnRetry(func(n uint, err error) {
			if !errors.Is(err, failure) {
				t.Errorf("unexpected retry error: %v", err)
			}
			retries = append(retries, n)
		}))
		if err != nil || value != 42 || calls != 3 || !reflect.DeepEqual(retries, []uint{0, 1}) || !reflect.DeepEqual(timer.delays, []time.Duration{time.Millisecond, time.Millisecond}) {
			t.Fatalf("value=%d err=%v calls=%d retries=%v delays=%v", value, err, calls, retries, timer.delays)
		}
	})
	t.Run("exhausted and last error", func(t *testing.T) {
		for _, lastOnly := range []bool{false, true} {
			calls := 0
			timer := &testTimer{}
			err := Retry(func() error { calls++; return failure }, RetryAttempts(3), WithRetryTimer(timer), LastErrorOnly(lastOnly))
			if calls != 3 || !errors.Is(err, failure) || len(timer.delays) != 2 {
				t.Fatalf("lastOnly=%v calls=%d err=%v delays=%v", lastOnly, calls, err, timer.delays)
			}
			if lastOnly && err != failure {
				t.Fatalf("expected original error, got %v", err)
			}
			if !lastOnly {
				var errs RetryError
				if !errors.As(err, &errs) || len(errs) != 3 {
					t.Fatalf("expected three errors, got %v", err)
				}
			}
		}
	})
	t.Run("unrecoverable", func(t *testing.T) {
		calls := 0
		err := Retry(func() error { calls++; return UnrecoverableRetry(failure) }, RetryAttempts(3))
		if calls != 1 || !errors.Is(err, failure) {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	})
	t.Run("unlimited attempts", func(t *testing.T) {
		calls := 0
		err := Retry(func() error {
			calls++
			if calls < 3 {
				return failure
			}
			return nil
		}, RetryAttempts(0), WithRetryTimer(&testTimer{}))
		if err != nil || calls != 3 {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	})
	t.Run("cancelled before start", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		calls := 0
		err := Retry(func() error { calls++; return nil }, RetryContext(ctx))
		if !errors.Is(err, context.Canceled) || calls != 0 {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	})
	t.Run("cancelled during retry", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		err := Retry(func() error { return failure }, RetryAttempts(0), RetryContext(ctx), WithRetryTimer(&testTimer{blocked: true}), OnRetry(func(uint, error) { cancel() }), WrapContextRetryErrorWithLastError(true))
		if !errors.Is(err, context.Canceled) || !errors.Is(err, failure) {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestLimiterBehavior(t *testing.T) {
	now := time.Unix(100, 0)
	lim := NewLimiter(2, 2)
	if !lim.AllowN(now, 2) || lim.AllowN(now, 1) || !lim.AllowN(now.Add(500*time.Millisecond), 1) {
		t.Fatal("unexpected token refill behavior")
	}
	reservation := lim.ReserveN(now.Add(500*time.Millisecond), 1)
	if !reservation.OK() || reservation.DelayFrom(now.Add(500*time.Millisecond)) != 500*time.Millisecond {
		t.Fatalf("reservation=%v delay=%v", reservation.OK(), reservation.DelayFrom(now))
	}
	reservation.CancelAt(now.Add(500 * time.Millisecond))
	if !lim.AllowN(now.Add(time.Second), 1) {
		t.Fatal("cancel did not restore reservation")
	}
	invalid := lim.ReserveN(now, 3)
	if invalid.OK() || invalid.DelayFrom(now) != InfDuration {
		t.Fatal("oversized reservation accepted")
	}
	if err := lim.WaitN(context.Background(), 3); err == nil {
		t.Fatal("oversized wait accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := lim.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait: %v", err)
	}
	if Every(0) != Inf || Every(time.Second) != 1 {
		t.Fatal("unexpected interval conversion")
	}
	lim.SetLimitAt(now, 4)
	lim.SetBurstAt(now, 3)
	if lim.Limit() != 4 || lim.Burst() != 3 {
		t.Fatal("limit or burst not updated")
	}
}

func TestSingleflightBehavior(t *testing.T) {
	var g Singleflight
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	first := g.DoChan("key", func() (interface{}, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		close(started)
		<-release
		return "value", nil
	})
	<-started
	second := g.DoChan("key", func() (interface{}, error) { mu.Lock(); calls++; mu.Unlock(); return "other", nil })
	close(release)
	for _, ch := range []<-chan Result{first, second} {
		select {
		case r := <-ch:
			if r.Val != "value" || r.Err != nil || !r.Shared {
				t.Fatalf("result=%+v", r)
			}
		case <-time.After(time.Second):
			t.Fatal("singleflight timed out")
		}
	}
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("calls=%d", gotCalls)
	}
	v, err, shared := g.Do("key", func() (interface{}, error) { return "new", nil })
	if v != "new" || err != nil || shared {
		t.Fatalf("value=%v err=%v shared=%v", v, err, shared)
	}
	_, err, _ = g.Do("panic", func() (interface{}, error) { panic("boom") })
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("panic error=%v", err)
	}
}

func TestSingleflightForget(t *testing.T) {
	var g Singleflight
	started := make(chan struct{})
	release := make(chan struct{})
	first := g.DoChan("key", func() (interface{}, error) { close(started); <-release; return "first", nil })
	<-started
	g.Forget("key")
	second := g.DoChan("key", func() (interface{}, error) { return "second", nil })
	select {
	case r := <-second:
		if r.Val != "second" || r.Err != nil || r.Shared {
			t.Fatalf("result=%+v", r)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("forgotten call blocked")
	}
	close(release)
	if r := <-first; r.Val != "first" || r.Err != nil {
		t.Fatalf("result=%+v", r)
	}
}

func TestSometimesBehavior(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    *Sometimes
		want int
	}{{"zero", &Sometimes{}, 1}, {"first", &Sometimes{First: 3}, 3}, {"every", &Sometimes{Every: 2}, 3}, {"union", &Sometimes{First: 2, Every: 3}, 3}} {
		t.Run(tc.name, func(t *testing.T) {
			count := 0
			for i := 0; i < 5; i++ {
				tc.s.Do(func() { count++ })
			}
			if count != tc.want {
				t.Fatalf("got %d, want %d", count, tc.want)
			}
		})
	}
	s := Sometimes{Interval: time.Second}
	count := 0
	s.Do(func() { count++ })
	s.Do(func() { count++ })
	s.last = time.Now().Add(-2 * time.Second)
	s.Do(func() { count++ })
	if count != 2 {
		t.Fatalf("interval calls=%d", count)
	}
	var concurrent Sometimes
	var wg sync.WaitGroup
	count = 0
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); concurrent.Do(func() { count++ }) }()
	}
	wg.Wait()
	if count != 1 {
		t.Fatalf("concurrent calls=%d", count)
	}
}
