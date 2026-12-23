package cache

import (
	"cmp"
	"hash/maphash"
	"sync"
	"time"
)

const (
	defaultShardCount = 32
	defaultTicker     = time.Minute
	sampleSize        = 20 // 每次采样检查的 key 数量（参考 Redis 过期策略）
)

type item[T any] struct {
	data T
	exp  time.Time // 零值表示永不过期
}

func (i item[T]) isExpired(now time.Time) bool {
	return !i.exp.IsZero() && !now.Before(i.exp)
}

// shard 单个分片，隔离锁竞争
type shard[T any] struct {
	mu   sync.RWMutex
	data map[string]item[T]
}

type Data[T any] struct {
	shards      []*shard[T]
	shardMask   uint64
	seed        maphash.Seed
	perShardMax int
	done        chan struct{}
	once        sync.Once
	Config
}

type Config struct {
	Ticker     time.Duration // 后台清理周期，默认 1 分钟
	Exp        time.Duration // 默认过期时间，0 表示永不过期
	ShardCount int           // 分片数量（自动向上取整为 2 的幂），默认 32
	MaxEntries int           // 全局最大条目数近似上限，0 表示不限制
}

// New 创建并发安全的泛型内存缓存实例
func New[T any](size int, cfg Config) *Data[T] {
	// 若传入负数或 0，使用默认值并保证下限安全，防止 NewTicker panic
	ticker := cmp.Or(cfg.Ticker, defaultTicker)
	if ticker <= 0 {
		ticker = defaultTicker
	}

	shardCount := cmp.Or(cfg.ShardCount, defaultShardCount)
	if shardCount <= 0 {
		shardCount = defaultShardCount
	}
	shardCount = nextPowerOfTwo(shardCount)

	exp := max(cfg.Exp, 0)
	maxEntries := max(cfg.MaxEntries, 0)

	var perShardMax int
	if maxEntries > 0 {
		perShardMax = max(maxEntries/shardCount, 1)
	}

	d := &Data[T]{
		shards:      make([]*shard[T], shardCount),
		shardMask:   uint64(shardCount - 1),
		seed:        maphash.MakeSeed(),
		perShardMax: perShardMax,
		done:        make(chan struct{}),
		Config: Config{
			Ticker:     ticker,
			Exp:        exp,
			ShardCount: shardCount,
			MaxEntries: maxEntries,
		},
	}

	perShardSize := max(size, 0) / shardCount
	for i := range d.shards {
		d.shards[i] = &shard[T]{
			data: make(map[string]item[T], perShardSize),
		}
	}

	go d.janitor()
	return d
}

// getShard 通过 maphash.String 零分配计算哈希并映射到对应分片
func (d *Data[T]) getShard(k string) *shard[T] {
	h := maphash.String(d.seed, k)
	return d.shards[h&d.shardMask]
}

// janitor 后台定时清理协程（分段加锁 + 采样淘汰，避免长时间阻塞读写）
func (d *Data[T]) janitor() {
	timer := time.NewTicker(d.Ticker)
	defer timer.Stop()

	for {
		select {
		case <-d.done:
			return
		case now := <-timer.C:
			for _, s := range d.shards {
				d.cleanShard(s, now)
			}
		}
	}
}

// cleanShard 对单个分片执行随机采样过期清理
func (d *Data[T]) cleanShard(s *shard[T], now time.Time) {
	for {
		s.mu.Lock()
		if len(s.data) == 0 {
			s.mu.Unlock()
			return
		}

		checked := 0
		expired := 0
		// 利用 Go map 随机遍历特性进行采样
		for k, v := range s.data {
			if v.isExpired(now) {
				delete(s.data, k)
				expired++
			}
			checked++
			if checked >= sampleSize {
				break
			}
		}
		s.mu.Unlock()

		// 如果过期比例低于 25%，停止本轮对该分片的清理，释放锁给业务请求
		if expired*4 < checked {
			return
		}
	}
}

// Close 关闭后台清理协程，释放资源
func (d *Data[T]) Close() {
	d.once.Do(func() {
		close(d.done)
	})
}

// Set 使用默认过期时间写入缓存
func (d *Data[T]) Set(k string, v T) {
	d.SetEx(k, v, d.Exp)
}

// SetEx 指定过期时间写入缓存（ex == 0 永不过期，ex < 0 立即删除）
func (d *Data[T]) SetEx(k string, v T, ex time.Duration) {
	s := d.getShard(k)
	s.mu.Lock()
	defer s.mu.Unlock()

	if ex < 0 {
		delete(s.data, k)
		return
	}

	now := time.Now()
	// 若设置了容量上限且当前为新增 key，先尝试驱逐一条（优先驱逐已过期条目）
	if d.perShardMax > 0 && len(s.data) >= d.perShardMax {
		if _, exists := s.data[k]; !exists {
			d.evictOneLocked(s, now)
		}
	}

	var expTime time.Time
	if ex > 0 {
		expTime = now.Add(ex)
	}

	s.data[k] = item[T]{
		data: v,
		exp:  expTime,
	}
}

// evictOneLocked 在已持有写锁的前提下驱逐一条数据
func (d *Data[T]) evictOneLocked(s *shard[T], now time.Time) {
	var fallbackKey string
	checked := 0
	for k, v := range s.data {
		if v.isExpired(now) {
			delete(s.data, k)
			return
		}
		if fallbackKey == "" {
			fallbackKey = k
		}
		checked++
		if checked >= sampleSize {
			break
		}
	}
	if fallbackKey != "" {
		delete(s.data, fallbackKey)
	}
}

// Get 获取缓存值
func (d *Data[T]) Get(k string) (T, bool) {
	s := d.getShard(k)
	s.mu.RLock()
	val, exists := s.data[k]
	s.mu.RUnlock()

	if !exists {
		var zero T
		return zero, false
	}

	now := time.Now()
	if val.isExpired(now) {
		// 惰性删除：使用 TryLock 避免高并发下大量协程同时争抢写锁
		if s.mu.TryLock() {
			if cur, ok := s.data[k]; ok && cur.isExpired(now) {
				delete(s.data, k)
			}
			s.mu.Unlock()
		}

		var zero T
		return zero, false
	}

	return val.data, true
}

// GetEx 获取缓存值及剩余有效时间（永不过期时 exp 返回 0）
func (d *Data[T]) GetEx(k string) (T, time.Duration, bool) {
	s := d.getShard(k)
	s.mu.RLock()
	val, exists := s.data[k]
	s.mu.RUnlock()

	if !exists {
		var zero T
		return zero, 0, false
	}

	if val.exp.IsZero() {
		return val.data, 0, true
	}

	now := time.Now()
	ttl := val.exp.Sub(now)
	if ttl <= 0 {
		if s.mu.TryLock() {
			if cur, ok := s.data[k]; ok && cur.isExpired(now) {
				delete(s.data, k)
			}
			s.mu.Unlock()
		}

		var zero T
		return zero, 0, false
	}

	return val.data, ttl, true
}

// GetOrSet 若 key 存在且未过期则直接返回，否则写入默认值并返回
func (d *Data[T]) GetOrSet(k string, v T, ex time.Duration) (actual T, loaded bool) {
	if existing, ok := d.Get(k); ok {
		return existing, true
	}

	s := d.getShard(k)
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	if cur, ok := s.data[k]; ok && !cur.isExpired(now) {
		return cur.data, true
	}

	if ex < 0 {
		var zero T
		return zero, false
	}

	if d.perShardMax > 0 && len(s.data) >= d.perShardMax {
		if _, exists := s.data[k]; !exists {
			d.evictOneLocked(s, now)
		}
	}

	var expTime time.Time
	if ex > 0 {
		expTime = now.Add(ex)
	}
	s.data[k] = item[T]{
		data: v,
		exp:  expTime,
	}
	return v, false
}

// Delete 删除指定 key
func (d *Data[T]) Delete(k string) {
	s := d.getShard(k)
	s.mu.Lock()
	delete(s.data, k)
	s.mu.Unlock()
}

// Has 判断 key 是否存在且未过期
func (d *Data[T]) Has(k string) bool {
	_, ok := d.Get(k)
	return ok
}

// Len 返回当前缓存中的近似条目总数（包含尚未被清理的惰性过期键）
func (d *Data[T]) Len() int {
	total := 0
	for _, s := range d.shards {
		s.mu.RLock()
		total += len(s.data)
		s.mu.RUnlock()
	}
	return total
}

// Clear 清空所有缓存数据
func (d *Data[T]) Clear() {
	for _, s := range d.shards {
		s.mu.Lock()
		clear(s.data)
		s.mu.Unlock()
	}
}

func nextPowerOfTwo(n int) int {
	if n <= 1 {
		return 1
	}
	n--
	n |= n >> 1
	n |= n >> 2
	n |= n >> 4
	n |= n >> 8
	n |= n >> 16
	n |= n >> 32
	return n + 1
}
