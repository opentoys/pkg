package cache

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBasicCRUD(t *testing.T) {
	c := New[string](100, Config{})
	defer c.Close()

	// 初始为空
	if c.Len() != 0 {
		t.Fatalf("expected Len 0, got %d", c.Len())
	}
	if _, ok := c.Get("missing"); ok {
		t.Fatal("expected missing key to return false")
	}
	if c.Has("missing") {
		t.Fatal("expected Has(missing) to be false")
	}

	// Set & Get
	c.Set("k1", "v1")
	if v, ok := c.Get("k1"); !ok || v != "v1" {
		t.Fatalf("expected (v1, true), got (%q, %v)", v, ok)
	}
	if !c.Has("k1") {
		t.Fatal("expected Has(k1) to be true")
	}
	if c.Len() != 1 {
		t.Fatalf("expected Len 1, got %d", c.Len())
	}

	// 覆盖写入
	c.Set("k1", "v2")
	if v, ok := c.Get("k1"); !ok || v != "v2" {
		t.Fatalf("expected (v2, true), got (%q, %v)", v, ok)
	}

	// Delete
	c.Delete("k1")
	if _, ok := c.Get("k1"); ok {
		t.Fatal("expected k1 to be deleted")
	}
	if c.Len() != 0 {
		t.Fatalf("expected Len 0 after delete, got %d", c.Len())
	}

	// Clear
	c.Set("a", "1")
	c.Set("b", "2")
	c.Clear()
	if c.Len() != 0 {
		t.Fatalf("expected Len 0 after Clear, got %d", c.Len())
	}
}

func TestConfigNormalization(t *testing.T) {
	// 传入负数和非法值不应 panic，且自动对齐 2 的幂
	c := New[int](-10, Config{
		Ticker:     -5 * time.Second,
		Exp:        -1 * time.Second,
		ShardCount: 10, // 非 2 的幂，应向上取整为 16
		MaxEntries: -100,
	})
	defer c.Close()

	if c.ShardCount != 16 {
		t.Fatalf("expected ShardCount 16, got %d", c.ShardCount)
	}
	if c.Ticker != defaultTicker {
		t.Fatalf("expected defaultTicker %v, got %v", defaultTicker, c.Ticker)
	}
	if c.Exp != 0 || c.MaxEntries != 0 {
		t.Fatalf("expected Exp and MaxEntries clamped to 0, got %v, %d", c.Exp, c.MaxEntries)
	}

	// 多次调用 Close 应幂等安全
	c.Close()
	c.Close()
}

func TestExpirationAndGetEx(t *testing.T) {
	c := New[string](16, Config{
		Ticker: time.Hour, // 调大后台周期，专门测试惰性删除逻辑
		Exp:    80 * time.Millisecond,
	})
	defer c.Close()

	// 1. 永不过期 (ex == 0)
	c.SetEx("forever", "ok", 0)
	v, ttl, ok := c.GetEx("forever")
	if !ok || v != "ok" || ttl != 0 {
		t.Fatalf("expected (ok, 0, true), got (%q, %v, %v)", v, ttl, ok)
	}

	// 2. 负数过期时间应立即删除
	c.SetEx("forever", "new", -1)
	if c.Has("forever") {
		t.Fatal("expected key with negative ttl to be deleted immediately")
	}

	// 3. 默认过期时间与剩余 TTL 检查
	c.Set("temp", "123")
	v, ttl, ok = c.GetEx("temp")
	if !ok || v != "123" || ttl <= 0 || ttl > 80*time.Millisecond {
		t.Fatalf("unexpected GetEx result: val=%q, ttl=%v, ok=%v", v, ttl, ok)
	}

	time.Sleep(100 * time.Millisecond)

	// 过期后读取应返回 false 并触发惰性删除
	if _, _, ok := c.GetEx("temp"); ok {
		t.Fatal("expected temp to be expired in GetEx")
	}
	if _, ok := c.Get("temp"); ok {
		t.Fatal("expected temp to be expired in Get")
	}
	if c.Len() != 0 {
		t.Fatalf("expected lazy deletion to remove expired key, Len=%d", c.Len())
	}
}

func TestJanitorBackgroundCleanup(t *testing.T) {
	c := New[int](100, Config{
		Ticker: 20 * time.Millisecond,
	})
	defer c.Close()

	for i := 0; i < 50; i++ {
		c.SetEx(fmt.Sprintf("k-%d", i), i, 30*time.Millisecond)
	}
	if c.Len() != 50 {
		t.Fatalf("expected Len 50, got %d", c.Len())
	}

	// 等待过期且后台 janitor 至少执行多轮采样清理
	time.Sleep(120 * time.Millisecond)

	if c.Len() != 0 {
		t.Fatalf("expected janitor to clean all expired keys, remaining Len=%d", c.Len())
	}
}

func TestMaxEntriesEviction(t *testing.T) {
	// 单分片，上限 5 条，方便精确验证驱逐行为
	c := New[int](10, Config{
		ShardCount: 1,
		MaxEntries: 5,
		Ticker:     time.Hour,
	})
	defer c.Close()

	// 先写入 2 条很快过期的，再写入 3 条永不过期的（共 5 条）
	c.SetEx("exp-1", 1, 20*time.Millisecond)
	c.SetEx("exp-2", 2, 20*time.Millisecond)
	c.Set("keep-1", 10)
	c.Set("keep-2", 20)
	c.Set("keep-3", 30)

	time.Sleep(30 * time.Millisecond)

	// 新增 2 条时，应优先驱逐已过期的 exp-1 和 exp-2，保留 keep-1..3
	c.Set("new-1", 100)
	c.Set("new-2", 200)

	if c.Len() != 5 {
		t.Fatalf("expected Len capped at 5, got %d", c.Len())
	}
	for _, k := range []string{"keep-1", "keep-2", "keep-3", "new-1", "new-2"} {
		if !c.Has(k) {
			t.Fatalf("expected key %q to remain in cache", k)
		}
	}

	// 再写入 1 条，此时所有条目均未过期，应触发兜底淘汰（总数仍不超过 5）
	c.Set("new-3", 300)
	if c.Len() != 5 {
		t.Fatalf("expected Len capped at 5 after fallback eviction, got %d", c.Len())
	}
	if !c.Has("new-3") {
		t.Fatal("expected new-3 to be present")
	}
}

func TestGetOrSet(t *testing.T) {
	c := New[string](16, Config{Ticker: time.Hour})
	defer c.Close()

	// 1. 不存在时写入并返回 loaded=false
	val, loaded := c.GetOrSet("k", "first", 50*time.Millisecond)
	if loaded || val != "first" {
		t.Fatalf("expected (first, false), got (%q, %v)", val, loaded)
	}

	// 2. 未过期时直接返回旧值，loaded=true
	val, loaded = c.GetOrSet("k", "second", 50*time.Millisecond)
	if !loaded || val != "first" {
		t.Fatalf("expected (first, true), got (%q, %v)", val, loaded)
	}

	// 3. 过期后再次调用应重新写入新值
	time.Sleep(70 * time.Millisecond)
	val, loaded = c.GetOrSet("k", "third", 0)
	if loaded || val != "third" {
		t.Fatalf("expected (third, false) after expiration, got (%q, %v)", val, loaded)
	}

	// 4. 负数 TTL 不应写入
	val, loaded = c.GetOrSet("neg", "x", -1)
	if loaded || val != "" || c.Has("neg") {
		t.Fatalf("expected negative ttl GetOrSet not to store key, got (%q, %v)", val, loaded)
	}
}

func TestConcurrencyRace(t *testing.T) {
	c := New[int](256, Config{
		Ticker:     10 * time.Millisecond,
		ShardCount: 16,
		MaxEntries: 500,
	})
	defer c.Close()

	const goroutines = 32
	const opsPerWorker = 1000

	var wg sync.WaitGroup
	var loadedCount atomic.Int64

	// 并发测试 GetOrSet 的原子性：同一个 key 只能有 1 个协程拿到 loaded=false
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, loaded := c.GetOrSet("shared-init-key", id, time.Minute); loaded {
				loadedCount.Add(1)
			}
		}(g)
	}
	wg.Wait()

	if loadedCount.Load() != goroutines-1 {
		t.Fatalf("expected %d goroutines to load existing value, got %d", goroutines-1, loadedCount.Load())
	}

	// 高并发混合读写删
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < opsPerWorker; i++ {
				key := fmt.Sprintf("key-%d", i%100)
				switch i % 5 {
				case 0:
					c.SetEx(key, id*1000+i, 15*time.Millisecond)
				case 1:
					c.Get(key)
				case 2:
					c.GetEx(key)
				case 3:
					c.GetOrSet(key, id, 20*time.Millisecond)
				case 4:
					if i%20 == 0 {
						c.Delete(key)
					} else {
						c.Has(key)
					}
				}
			}
		}(g)
	}
	wg.Wait()
}
