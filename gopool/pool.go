package gopool

import (
	"context"
	"fmt"
	"runtime"
	"time"
)

var Max = 1000
var TimeAfter = time.Second / 4

var Go = func(fn func()) {
	if runtime.NumGoroutine() > Max {
		<-time.After(TimeAfter)
	}
	defer func() {
		if i := recover(); i != nil {
			fmt.Printf("gopool.Go panic :%v\n", i)
		}
	}()
	fn()
}

func All(ctx context.Context, fns ...func(ctx context.Context) (e error)) (e error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for i, f := range fns {
		func(idx int) {
			Go(func() {
				if e = f(ctx); e != nil && ctx.Err() != nil {
					cancel()
				}
			})
		}(i)
	}
	return
}

func Run(fns ...func(ctx context.Context) (e error)) (e error) {
	return All(context.Background(), fns...)
}
