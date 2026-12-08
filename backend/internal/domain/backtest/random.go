package backtest

// The control group is drawn with Python's random.Random(f"{seed}:{ticker}:{year}").sample, so the same Mersenne
// Twister, the same seeding of a str (version 2: the bytes plus their SHA-512) and the same sampling steps are needed.

import (
	"crypto/sha512"
	"math"
	"math/big"
	"math/bits"
)

const (
	mtSize   = 624
	mtPeriod = 397
)

type twister struct {
	state [mtSize]uint32
	index int
}

func newTwister(seed string) *twister {
	data := []byte(seed)
	sum := sha512.Sum512(data)
	n := new(big.Int).SetBytes(append(data, sum[:]...))
	var key []uint32
	for {
		key = append(key, uint32(n.Uint64()))
		if n.Rsh(n, 32).Sign() == 0 {
			break
		}
	}
	m := &twister{index: mtSize}
	m.seed(key)
	return m
}

// seed is init_by_array of the reference implementation.
func (m *twister) seed(key []uint32) {
	s := &m.state
	s[0] = 19650218
	for i := 1; i < mtSize; i++ {
		s[i] = 1812433253*(s[i-1]^(s[i-1]>>30)) + uint32(i)
	}
	i, j := 1, 0
	next := func() {
		i++
		if i >= mtSize {
			s[0], i = s[mtSize-1], 1
		}
	}
	for k := max(mtSize, len(key)); k > 0; k-- {
		s[i] = (s[i] ^ ((s[i-1] ^ (s[i-1] >> 30)) * 1664525)) + key[j] + uint32(j)
		next()
		j = (j + 1) % len(key)
	}
	for k := mtSize - 1; k > 0; k-- {
		s[i] = (s[i] ^ ((s[i-1] ^ (s[i-1] >> 30)) * 1566083941)) - uint32(i)
		next()
	}
	s[0] = 0x80000000
}

func (m *twister) uint32() uint32 {
	s := &m.state
	if m.index >= mtSize {
		for k := range mtSize {
			y := (s[k] & 0x80000000) | (s[(k+1)%mtSize] & 0x7fffffff)
			s[k] = s[(k+mtPeriod)%mtSize] ^ (y >> 1) ^ ((y & 1) * 0x9908b0df)
		}
		m.index = 0
	}
	y := s[m.index]
	m.index++
	y ^= y >> 11
	y ^= (y << 7) & 0x9d2c5680
	y ^= (y << 15) & 0xefc60000
	return y ^ (y >> 18)
}

// below is _randbelow_with_getrandbits for 0 < n < 2^32.
func (m *twister) below(n int) int {
	width := bits.Len(uint(n))
	for {
		if r := int(m.uint32() >> (32 - width)); r < n {
			return r
		}
	}
}

// sample is random.Random(seed).sample(range(n), k) with 0 <= k <= n.
func sample(seed string, n, k int) []int {
	m := newTwister(seed)
	out := make([]int, k)
	setSize := 21
	if k > 5 {
		setSize += int(math.Pow(4, math.Ceil(math.Log(float64(k*3))/math.Log(4))))
	}
	if n <= setSize {
		pool := make([]int, n)
		for i := range pool {
			pool[i] = i
		}
		for i := range k {
			j := m.below(n - i)
			out[i], pool[j] = pool[j], pool[n-i-1]
		}
		return out
	}
	selected := map[int]bool{}
	for i := range k {
		j := m.below(n)
		for selected[j] {
			j = m.below(n)
		}
		selected[j] = true
		out[i] = j
	}
	return out
}
