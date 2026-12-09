package structx

import (
	"encoding/binary"
	"hash"
	"hash/fnv"
	"math"
)

// BloomFilter 是一个概率型集合：判断“一定不存在”或“可能存在”。
// 不存在误判为存在（false positive），但不存在漏判（无 false negative）。
type BloomFilter[T any] struct {
	bits     []uint64
	m        uint64 // 位总数
	k        uint64 // 哈希函数个数
	count    uint64 // 已插入元素个数（估算）
	hashSeed hash.Hash64
	toBytes  func(T) []byte
}

// NewBloomFilter 创建一个布隆过滤器。
// n: 预期元素个数，fpRate: 期望的误判率（如 0.01 表示 1%）。
// 会根据这两个参数自动推导出最优的位数组大小 m 和哈希个数 k。
func NewBloomFilter[T any](n uint64, fpRate float64, toBytes func(T) []byte) *BloomFilter[T] {
	if n == 0 {
		n = 1
	}
	if fpRate <= 0 || fpRate >= 1 {
		fpRate = 0.01
	}

	// m = -n*ln(p) / (ln2)^2
	m := uint64(math.Ceil(-float64(n) * math.Log(fpRate) / (math.Ln2 * math.Ln2)))
	// k = m/n * ln2
	k := uint64(math.Ceil(float64(m) / float64(n) * math.Ln2))
	if k == 0 {
		k = 1
	}

	// 位数组按 64 位字对齐
	words := (m + 63) / 64

	return &BloomFilter[T]{
		bits:     make([]uint64, words),
		m:        m,
		k:        k,
		hashSeed: fnv.New64a(),
		toBytes:  toBytes,
	}
}

// Add 插入一个元素。
func (b *BloomFilter[T]) Add(v T) {
	data := b.toBytes(v)
	h1, h2 := b.baseHashes(data)
	for i := uint64(0); i < b.k; i++ {
		idx := (h1 + i*h2) % b.m
		b.setBit(idx)
	}
	b.count++
}

// Has 判断元素是否“可能存在”。
// 返回 false：一定不存在；返回 true：可能存在（有误判概率）。
func (b *BloomFilter[T]) Has(v T) bool {
	data := b.toBytes(v)
	h1, h2 := b.baseHashes(data)
	for i := uint64(0); i < b.k; i++ {
		idx := (h1 + i*h2) % b.m
		if !b.getBit(idx) {
			return false
		}
	}
	return true
}

// Count 返回已插入元素的个数（插入时累加的估算值，非去重计数）。
func (b *BloomFilter[T]) Count() uint64 { return b.count }

// K 返回哈希函数个数。
func (b *BloomFilter[T]) K() uint64 { return b.k }

// M 返回位数组总位数。
func (b *BloomFilter[T]) M() uint64 { return b.m }

// FalsePositiveRate 估算当前误判率： (1 - e^(-k*n/m))^k
func (b *BloomFilter[T]) FalsePositiveRate() float64 {
	n := float64(b.count)
	m := float64(b.m)
	k := float64(b.k)
	return math.Pow(1-math.Exp(-k*n/m), k)
}

// Clear 清空所有位和计数。
func (b *BloomFilter[T]) Clear() {
	for i := range b.bits {
		b.bits[i] = 0
	}
	b.count = 0
}

// Merge 将另一个同参数的布隆过滤器合并进来（按位 OR）。
// 要求两者 m、k 一致，否则直接返回 false 不做合并。
func (b *BloomFilter[T]) Merge(other *BloomFilter[T]) bool {
	if b.m != other.m || b.k != other.k {
		return false
	}
	for i := range b.bits {
		b.bits[i] |= other.bits[i]
	}
	// 合并后元素数只能粗估为相加
	b.count += other.count
	return true
}

// baseHashes 用 FNV-1a 生成两个基础哈希值，再通过双重哈希衍生出 k 个位置。
func (b *BloomFilter[T]) baseHashes(data []byte) (uint64, uint64) {
	h := b.hashSeed
	h.Reset()
	h.Write(data)
	h1 := h.Sum64()
	// 第二个哈希：对第一个结果再做一次扰动
	h.Reset()
	binary.Write(h, binary.LittleEndian, h1)
	h2 := h.Sum64()
	// 保证 h2 非 0，否则双重哈希退化为同一个位置
	if h2 == 0 {
		h2 = 0x9e3779b97f4a7c15
	}
	return h1, h2
}

func (b *BloomFilter[T]) setBit(idx uint64) {
	b.bits[idx/64] |= 1 << (idx % 64)
}

func (b *BloomFilter[T]) getBit(idx uint64) bool {
	return (b.bits[idx/64] & (1 << (idx % 64))) != 0
}
