package webx

import (
	"context"
	"sync"
)

type ctxstore struct{}

// WithStore 提供 context 挂载 sync.Map.
//
// Save[K,V](ctx, k, v) bool 存储数据.
//
// Load[K,V](ctx, k) (v, bool) 查询数据.
//
// Delete[K](ctx, k) 删除数据.
func WithStore(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Value(ctxstore{}).(*sync.Map); ok { // 避免重复嵌套覆盖已有的 store
		return ctx
	}
	return context.WithValue(ctx, ctxstore{}, &sync.Map{})
}

func Save[K comparable, T any](ctx context.Context, k K, v T) (ok bool) {
	if ctx == nil {
		return
	}
	m, ok := ctx.Value(ctxstore{}).(*sync.Map)
	if !ok {
		return
	}
	m.Store(k, v)
	return true
}

func Load[K comparable, T any](ctx context.Context, k K) (v T, ok bool) {
	if ctx == nil {
		return
	}
	m, ok := ctx.Value(ctxstore{}).(*sync.Map)
	if !ok {
		return
	}
	kv, ok := m.Load(k)
	if !ok {
		return
	}
	v, ok = kv.(T)
	return
}

func Delete[K comparable](ctx context.Context, k K) {
	if ctx == nil {
		return
	}
	if m, ok := ctx.Value(ctxstore{}).(*sync.Map); ok {
		m.Delete(k)
	}
}
