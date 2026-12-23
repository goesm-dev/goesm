// Package int64s checks exact 64-bit integer semantics: int64 and uint64
// are BigInts in goesm.
package int64s

import (
	"math"
	"math/bits"
	"strconv"
	"strings"
	"sync/atomic"
)

func Wrap() []uint64 {
	var x uint64
	x--
	y := uint64(math.MaxUint64)
	y++
	z := uint64(1) << 63
	return []uint64{x, y, z * 2, z + z - 1, -z}
}

func SignedWrap() []int64 {
	a := int64(math.MaxInt64)
	a++
	b := int64(math.MinInt64)
	c := b / -1
	d := -b
	m := int64(3037000500)
	e := m * m
	return []int64{a, b, c, d, e, b % -1}
}

func Precision() []int64 {
	x := int64(1) << 62
	return []int64{x + 1, x - 1, x*2 - 1, 9007199254740993}
}

func DivRem() []int64 {
	var out []int64
	for _, p := range [][2]int64{{7, 2}, {-7, 2}, {7, -2}, {-7, -2}, {math.MaxInt64, 3}, {math.MinInt64, 7}} {
		out = append(out, p[0]/p[1], p[0]%p[1])
	}
	return out
}

func DivByZero() (r string) {
	defer func() { r = recover().(error).Error() }()
	var z int64
	_ = int64(1) / z
	return "no panic"
}

func Bitwise() []uint64 {
	a := uint64(0xF0F0F0F0F0F0F0F0)
	b := uint64(0x0FF00FF00FF00FF0)
	return []uint64{a & b, a | b, a ^ b, a &^ b, ^a, ^uint64(0)}
}

func SignedBitwise() []int64 {
	a, b := int64(-6), int64(0x7FFF00000000FFFF)
	return []int64{a & b, a | b, a ^ b, a &^ b, ^a, ^b}
}

func Shifts() []uint64 {
	x := uint64(0xDEADBEEFCAFEBABE)
	var out []uint64
	for _, n := range []uint{0, 1, 4, 31, 32, 33, 63, 64, 100} {
		out = append(out, x<<n, x>>n)
	}
	var k int64 = 8
	out = append(out, x<<k, x>>uint64(k))
	return out
}

func SignedShifts() []int64 {
	x := int64(-0x123456789)
	var out []int64
	for _, n := range []int{0, 1, 31, 32, 63, 64, 70} {
		out = append(out, x<<n, x>>n)
	}
	return out
}

func Conversions() []any {
	big := uint64(0xFFFFFFFF_FFFFFFFF)
	neg := int64(-1)
	f, g := 1e19, -2.9
	x1ff, m129, k70000 := uint64(0x1FF), int64(-129), int64(70000)
	one, five, seven, cjk := int64(1), int(-5), uint32(7), int64(0x4e16)
	return []any{
		int64(big), uint32(big), int32(neg), uint8(x1ff), int8(m129),
		uint64(neg), int(one << 40), int64(five), uint64(seven),
		float64(one<<62 + 1), float64(float32(one<<40 + 1)), uint64(f), int64(g), int64(f / 2),
		string(rune(cjk)), uint(one + 4), uint16(k70000),
	}
}

func Fnv64() uint64 {
	h := uint64(14695981039346656037)
	for _, c := range []byte("goesm compiles Go to ES modules") {
		h ^= uint64(c)
		h *= 1099511628211
	}
	return h
}

func XorShift() []uint64 {
	x := uint64(88172645463325252)
	var out []uint64
	for range 5 {
		x ^= x >> 12
		x ^= x << 25
		x ^= x >> 27
		out = append(out, x*2685821657736338717)
	}
	return out
}

type key struct {
	a int64
	b uint64
}

func MapKeys() []any {
	m := map[int64]string{math.MinInt64: "min", 1 << 60: "big", 1: "one"}
	n := map[key]int{{1 << 62, 5}: 1}
	n[key{1 << 62, 5}]++
	var i any = int64(7)
	var j any = 7
	return []any{m[math.MinInt64], m[1<<60], m[(1<<60)+1] == "", n[key{1 << 62, 5}], i == j, i == any(int64(7))}
}

func Sum[T ~int64 | ~uint64 | ~int](xs ...T) T {
	var s T
	for _, x := range xs {
		s += x
	}
	return s * 2 / 2
}

type Duration int64

func Generic() []any {
	return []any{
		Sum[int64](math.MaxInt64, 1),
		Sum[uint64](math.MaxUint64, 2),
		Sum[int](1, 2, 3),
		Sum(Duration(5), 6),
	}
}

func Strconv() []any {
	a, err1 := strconv.ParseInt("-9223372036854775808", 10, 64)
	b, err2 := strconv.ParseUint("18446744073709551615", 10, 64)
	_, err3 := strconv.ParseInt("9223372036854775808", 10, 64)
	return []any{
		a, err1 == nil, b, err2 == nil, err3.Error(),
		strconv.FormatInt(math.MinInt64, 16), strconv.FormatUint(math.MaxUint64, 2),
		strconv.FormatFloat(0.1, 'g', -1, 64), strconv.FormatFloat(1.0/3, 'e', -1, 32),
		strconv.Itoa(1 << 40),
	}
}

func MathBits() []any {
	hi, lo := bits.Mul64(math.MaxUint64, 3)
	q, r := bits.Div64(1, 5, 7)
	s, c := bits.Add64(math.MaxUint64, 1, 0)
	return []any{
		bits.LeadingZeros64(1), bits.TrailingZeros64(1 << 40), bits.OnesCount64(math.MaxUint64),
		bits.Len64(0), bits.RotateLeft64(1, -1), bits.Reverse64(1), bits.ReverseBytes64(0x0102030405060708),
		hi, lo, q, r, s, c, math.Float64bits(-0.0), math.Float64frombits(0x7FF0000000000000) > 0,
	}
}

func Atomics() []int64 {
	var n atomic.Int64
	n.Store(math.MaxInt64)
	n.Add(1)
	var u atomic.Uint64
	u.Add(^uint64(0))
	return []int64{n.Load(), int64(u.Load()), atomic.AddInt64(new(int64), -3)}
}

func RangeAndIndex() []int64 {
	var n int64 = 4
	s := make([]int64, n)
	for i := range n {
		s[i] = i * i
	}
	var j uint64 = 2
	s[j]++
	arr := [3]int64{}
	arr[int64(1)] = 9
	return append(s[int64(1):j+1], arr[1], int64(len(s)))
}

func IncDec() []int64 {
	x := int64(math.MaxInt64)
	x++
	y := int64(math.MinInt64)
	y--
	z := int64(10)
	z += 5
	z <<= 60
	z >>= 2
	z *= 3
	return []int64{x, y, z}
}

// Cases that were known gaps while int64 and uint64 were JS numbers.
func FormerGaps() []any {
	var wrap uint64
	wrap--
	n, err := strconv.ParseInt("-42", 10, 64)
	return []any{wrap, int64(1)<<62 + 1, n, err == nil, strconv.FormatFloat(0.1, 'g', -1, 64)}
}

// The functions below compute in loops, where goesm holds int64 and uint64
// locals as two int32 halves (internal/lower/split64.go).

func SplitHash() []uint64 {
	var out []uint64
	for _, s := range []string{"", "a", "goesm", "\xff\x00\x80"} {
		h := uint64(14695981039346656037)
		for i := 0; i < len(s); i++ {
			h ^= uint64(s[i])
			h *= 1099511628211
		}
		out = append(out, h)
	}
	return out
}

func SplitMix() []uint64 {
	var out []uint64
	x := uint64(0x123456789abcdef0)
	for range 8 {
		x += 0x9e3779b97f4a7c15
		z := x
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		out = append(out, z^(z>>31))
	}
	return out
}

func SplitXorShift() uint64 {
	x := uint64(88172645463325252)
	var sum uint64
	for range 1000 {
		x ^= x >> 12
		x ^= x << 25
		x ^= x >> 27
		sum += x * 2685821657736338717
	}
	return sum
}

func SplitSigned() []int64 {
	var out []int64
	s := int64(-1)
	t := int64(math.MaxInt64)
	for i := range 40 {
		s = s*-7919 + int64(i) - int64(int32(i*3))
		t -= int64(int8(i * 37))
		u := s >> 7
		u ^= t << 3
		out = append(out, s, t, u, s>>63, -s, ^t)
	}
	return out
}

func SplitShifts() []uint64 {
	var out []uint64
	for _, x := range []uint64{1, 0xDEADBEEFCAFEBABE, 1 << 63, math.MaxUint64} {
		a, b := x, x
		var acc uint64
		for range 2 {
			acc ^= a<<0 ^ a<<1 ^ a<<15 ^ a<<31 ^ a<<32 ^ a<<33 ^ a<<47 ^ a<<63 ^ a<<64
			acc += a>>1 + a>>16 + a>>31 + a>>32 + a>>33 + a>>48 + a>>63 + a>>64
			b <<= 1
			b >>= 3
			a = a*3 + 1
		}
		out = append(out, acc, a, b)
	}
	return out
}

func SplitSignedShifts() []int64 {
	var out []int64
	for _, x := range []int64{-1, -0x123456789, math.MinInt64, math.MaxInt64, 7} {
		a := x
		var acc int64
		for range 2 {
			acc ^= a>>1 ^ a>>16 ^ a>>31 ^ a>>32 ^ a>>33 ^ a>>48 ^ a>>63 ^ a>>64 ^ a>>70
			acc += a<<5 - a<<40
			a = a*-3 - 1
		}
		out = append(out, acc, a)
	}
	return out
}

func SplitMul() []uint64 {
	var out []uint64
	vals := []uint64{0, 1, 0xffff, 0x10000, 0xffffffff, 0x100000000, 0xdeadbeefcafebabe, math.MaxUint64}
	for _, x := range vals {
		for _, y := range vals {
			a, b := x, y
			p := a * b
			q := a*0x1b3 + a*0x10001 + a*0xffffffff + a*0x100000001b3 + 0x1234*a + a*0
			p += q
			out = append(out, p)
		}
	}
	return out
}

func SplitCarry() []uint64 {
	var out []uint64
	x := uint64(0xfffffffe)
	y := uint64(0x100000001)
	for range 4 {
		x++
		y--
		x += 0xffffffff
		y -= 0xffffffff
		out = append(out, x, y, x&^y, x|y, x&y)
	}
	return out
}

func SplitConversions() []any {
	var out []any
	vals := []uint64{0, 1, 0x7fffffff, 0x80000000, 0xffffffff, 1 << 52, 1<<53 + 1, 1 << 63, math.MaxUint64}
	for i := range len(vals) {
		v := vals[i]
		for range 1 {
			v ^= 0
		}
		s := int64(v)
		for range 1 {
			s += 0
		}
		out = append(out, int32(v), uint32(v), int16(v), uint16(v), int8(v), uint8(v), float64(v), int32(s), float64(s))
		if v < 1<<53 {
			// int and uint are exact below 2^53 (a documented gap).
			out = append(out, int(v), uint(v), int(s), uint(s), int(-s))
		}
	}
	for _, n := range []int{-1, -5, 1 << 40, -(1 << 40)} {
		var a uint64
		var b int64
		for range 1 {
			a = uint64(n) + uint64(int8(n)) + uint64(uint32(n))
			b = int64(n) - int64(int16(n)) + int64(uint8(n))
		}
		out = append(out, a, b)
	}
	return out
}

func SplitClosure() []uint64 {
	h := uint64(5381)
	add := func(c byte) { h = h*33 + uint64(c) }
	for _, c := range []byte("closure") {
		add(c)
		h ^= h >> 7
	}
	get := func() uint64 { return h }
	return []uint64{h, get()}
}

func splitPass(x uint64) uint64 { return x ^ 0xff }

func SplitMaterialize() []any {
	h := uint64(1)
	var hs []uint64
	for i := range 20 {
		h = h*0x5851f42d4c957f2d + 1442695040888963407
		if i%5 == 0 {
			hs = append(hs, splitPass(h))
		}
	}
	k := uint(3)
	g := h
	for range 3 {
		g <<= k
		g = g + splitPass(g)
	}
	n := int64(10)
	for i := 0; i < 5; i, n = i+1, n*3 {
	}
	m := int64(1)
	for j := 0; j < 5; j++ {
		m = m*7 - 3
	}
	return []any{h, hs, h == hs[3], h > 1<<62, strconv.FormatUint(h, 16), g, n, m}
}

func SplitPost() int64 {
	var x int64 = 3
	for i := 0; i < 10; i, x = i+1, x*x-1 {
	}
	y := int64(2)
	for i := 0; i < 10; y = y*y + int64(i) {
		i++
	}
	return x ^ y
}

var splitValues = []uint64{0, 1, 3, 10, 1<<31 - 1, 1 << 31, 1<<32 - 1, 1 << 32, 1<<32 + 5, 1<<53 + 1, 1<<63 - 1, 1 << 63, 1<<63 + 12345, 1<<64 - 2, 1<<64 - 1}

// SplitDivide divides in a loop, on halves.
func SplitDivide() []uint64 {
	var out []uint64
	for _, x := range splitValues {
		h, s := uint64(7), int64(7)
		for _, y := range splitValues[1:] {
			h = h*31 + x/y
			h = h*31 + x%y
			s = s*31 + int64(x)/int64(y)
			s = s*31 + int64(x)%int64(y)
			h ^= x/10 + x%1000000007 + x/(1<<40) + x%(1<<33) + x%6000000000
			s ^= int64(x)/10 - int64(x)%1000000007 + int64(x)/(-1<<40) + int64(x)%86400
		}
		out = append(out, h, uint64(s))
	}
	return out
}

func SplitDivideByZero() (out []string) {
	try := func(f func(n int64) int64) {
		defer func() { out = append(out, recover().(error).Error()) }()
		for i := int64(3); i >= -3; i-- {
			i += f(i) & 0
		}
	}
	try(func(n int64) int64 { return (n*n + 1) / n })
	try(func(n int64) int64 { return int64(uint64(n*3) % uint64(n)) })
	try(func(n int64) int64 { n %= n; return n })
	return out
}

// SplitCompare compares halves with halves and with constants.
func SplitCompare() []uint64 {
	var out []uint64
	for _, x := range splitValues {
		h := uint64(1)
		is := func(b bool) {
			h <<= 1
			if b {
				h ^= 0x1000193
			}
		}
		for _, y := range splitValues {
			u, v := x^h&0, y+h&0
			s, t := int64(u), int64(v)
			is(u == v)
			is(u != v)
			is(u < v)
			is(u >= v)
			is(s < t)
			is(s <= t)
			is(s > t)
			is(u*v == 0)
			is(s < 0)
			is(s >= 0)
			is(s > -1)
			is(u > 1<<32)
			is(u <= 1<<63)
			is(u&(1<<63) != 0)
			is(u>>40 == 0)
		}
		out = append(out, h)
	}
	return out
}

// SplitShortCircuit has operands that panic where a comparison of the high
// halves decides.
func SplitShortCircuit() (out []string) {
	bs := []byte{1, 2, 3}
	for i := range 5 {
		func() {
			defer func() {
				if e := recover(); e != nil {
					out = append(out, e.(error).Error())
				}
			}()
			small := uint64(bs[i]) < 1<<40+uint64(i)
			negative := int64(bs[i]) < -1<<40-int64(i)
			dropped := uint64(bs[i])>>8 | uint64(bs[i])<<63<<1
			out = append(out, strconv.FormatBool(small)+strconv.FormatBool(negative)+strconv.FormatUint(dropped, 10))
		}()
	}
	return out
}

// SplitVariableShifts shifts by counts of several types.
func SplitVariableShifts() []uint64 {
	var out []uint64
	for _, x := range splitValues {
		h, s := x, int64(x)
		for n := range 70 {
			h = h*31 + x<<n ^ x>>uint8(n)
			s = s*31 + int64(x)<<uint64(n) ^ int64(x)>>int64(n)
			h ^= 1 << (n & 63)
		}
		out = append(out, h, uint64(s))
	}
	return out
}

func SplitNegativeShift() (r string) {
	defer func() { r = recover().(error).Error() }()
	x := uint64(1)
	for n := 3; n > -3; n-- {
		x += x << n
	}
	return "no panic"
}

// SplitBits calls math/bits and math on halves.
func SplitBits() []uint64 {
	var out []uint64
	for _, x := range splitValues {
		h, c := x, uint64(0)
		for i, y := range splitValues {
			h = bits.RotateLeft64(h, 13)*5 + bits.RotateLeft64(y, i) + bits.RotateLeft64(x, -i)
			h ^= bits.ReverseBytes64(h + y)
			h += uint64(uint(bits.Len64(h>>i))+7) + uint64(bits.LeadingZeros64(y))<<8 + uint64(bits.TrailingZeros64(h<<i))<<16 + uint64(bits.OnesCount64(h))<<24
			var hi, lo uint64
			hi, lo = bits.Mul64(h, y^x)
			lo, c = bits.Add64(lo, h, c)
			hi, c = bits.Add64(hi, 0, c)
			h, c = bits.Sub64(lo, hi, c)
			f := math.Float64frombits(h &^ (1 << 62))
			h += math.Float64bits(f*1.5) + uint64(uint32(float32(math.Float64frombits(h>>12|1<<62))))
			h = max(min(h, y, 1<<63), x>>1)
		}
		out = append(out, h, c)
	}
	return out
}

// SplitNumbers converts between halves and numbers.
func SplitNumbers() []any {
	var out []any
	for _, x := range splitValues {
		h := x
		var f float64
		n, u := 0, uint32(0)
		for i := range 4 {
			h = h*3 + uint64(i)
			f += float64(h) - float64(int64(h))/3
			n += int(h>>16) - int(int64(h)>>15) + int(uint8(h))
			u = u*31 + uint32(h) + uint32(int32(h>>7))
			h += uint64(n) + uint64(int8(u)) + uint64(u)<<20 + uint64(int64(-i))
		}
		out = append(out, h, f, n, u, []int{5, 6, 7}[h%3], "abcdef"[h&3:h&3+2])
	}
	return out
}

type splitBox struct {
	u  uint64
	is [3]int64
	m  map[uint64]int64
}

// SplitMemory assigns through operators to fields, elements and pointers.
func SplitMemory() []any {
	b := splitBox{u: 1, m: map[uint64]int64{}}
	p := &b.is[1]
	w := make([]uint64, 3)
	for i := range 100 {
		w[i>>6] |= 1 << (i & 63) & 0x5555555555555555
		w[2] = w[2]<<7 ^ w[i%2]*uint64(i)>>3
		b.u = b.u*6364136223846793005 + w[2]>>5
		b.is[i%3] -= int64(b.u>>33) * int64(i)
		*p ^= b.is[2]<<9 | int64(i)
		b.m[b.u%5] += *p % 1000003
	}
	return []any{b.u, b.is, b.m[0], b.m[1], b.m[2], w}
}

// SplitDefer changes a result held as halves in a deferred function.
func SplitDefer() []uint64 {
	f := func(x uint64) (h uint64, n int64) {
		defer func() {
			h ^= h >> 32
			n = -n
		}()
		for range 5 {
			h = (h ^ x) * 0x9e3779b97f4a7c15
			n += int64(h >> 5)
			if h&7 == x {
				return h + 1, n
			}
		}
		return
	}
	var out []uint64
	for x := range uint64(8) {
		h, n := f(x)
		out = append(out, h, uint64(n))
	}
	return out
}

// SplitForInit initializes the variables of a loop in order.
func SplitForInit() []any {
	var calls []string
	next := func(name string, x uint64) uint64 {
		calls = append(calls, name)
		return x + uint64(len(calls))
	}
	var sum uint64
	for i, x, s, y := int(next("i", 1)), next("x", 2)*3, strconv.FormatUint(next("s", 3), 2), next("y", 4); i < 6; i, x = i+1, x*x+y {
		sum = sum*31 + x>>3 + y + uint64(len(s))
	}
	for x, _ := next("x2", 5), next("blank", 6); x < 1e6; x = x*x + 1 {
		sum = sum*31 + x
	}
	return []any{sum, calls}
}

// SplitEqual compares halves of which only the high one reads an element
// that may not exist.
func SplitEqual() []any {
	var out []any
	try := func(f func([]uint32, uint64) bool) {
		for _, xs := range [][]uint32{nil, {3}} {
			for _, y := range []uint64{0, 5, 3 << 32} {
				func() {
					defer func() {
						if e := recover(); e != nil {
							out = append(out, "panic")
						}
					}()
					out = append(out, f(xs, y))
				}()
			}
		}
	}
	try(func(xs []uint32, y uint64) bool { return uint64(xs[0])<<32 == y+0 })
	try(func(xs []uint32, y uint64) bool { return uint64(xs[0])<<32 != y+0 })
	try(func(xs []uint32, y uint64) bool { return y*1 == uint64(xs[0])<<32 })
	try(func(xs []uint32, y uint64) bool { return y*1 != uint64(xs[0])<<32|7 })
	try(func(xs []uint32, y uint64) bool { return uint64(xs[0])<<32|y&1 == y^2 })
	return out
}

// Functions that take and return 64-bit integers, called in every way.

type splitNum int64

func (n splitNum) add(x int64) splitNum { return n*31 + splitNum(x) }
func (n splitNum) parts() (splitNum, uint64) {
	return n >> 32, uint64(n) & 0xffffffff
}

type splitSource interface{ next(k uint64) uint64 }

type splitGen struct {
	state uint64
	calls int
}

func (g *splitGen) next(k uint64) uint64 {
	g.calls++
	g.state = g.state*6364136223846793005 + k
	return g.state ^ g.state>>33
}

type splitOuter struct {
	splitNum
	*splitGen
}

func splitSwap(a uint64, s string, b int64) (int64, string, uint64) { return b, s, a }

func splitPassOn(a uint64, s string, b int64) (int64, string, uint64) {
	return splitSwap(a+1, s+"!", b-1)
}

func splitPassAny(a uint64, b int64) (any, string, any) { return splitSwap(a, "any", b) }

func splitNamed(a uint64) (x uint64, n int, y int64) {
	x, y = a>>3, int64(a)
	n = int(a & 7)
	switch n {
	case 0:
		return
	case 1:
		return uint64(y), n + 1, int64(x)
	case 2:
		x, y = uint64(y), int64(x)
		return x, n, y
	}
	return 1 << 63, n, -1 << 63
}

func splitVariadic(seed uint64, xs ...uint64) uint64 {
	for _, x := range xs {
		seed = splitMix(seed ^ x)
	}
	return seed
}

func splitMix(z uint64) uint64 {
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	return z ^ z>>27
}

func splitDivide(a, b int64) (q, r int64) { return a / b, a % b }

func splitUnused(_ uint64, a uint64, _ int64) uint64 { return a * 3 }

func splitBoxed(a uint64) *uint64 {
	p := &a
	*p += 7
	return p
}

func splitDeferred(a uint64, n int64) (r uint64) {
	defer func() {
		if e := recover(); e != nil {
			r = a + 1
		}
	}()
	return a / uint64(n)
}

// SplitCalls calls them.
func SplitCalls() []any {
	var out []any
	var log []string
	at := func(name string) uint64 {
		log = append(log, name)
		return uint64(len(log)) << 33
	}
	g := &splitGen{state: 5}
	o := splitOuter{splitNum: 9, splitGen: g}
	var src splitSource = g
	f, h, m := splitMix, g.next, splitNum.add
	var box splitBox
	fields := make([]uint64, 3)
	for i := range 20 {
		x, y := splitMix(uint64(i)<<40|7), -int64(i)<<35+3
		a, s, b := splitPassOn(x, "s", y)
		c, t, d := splitPassAny(b, a)
		n := splitNum(a).add(y)
		p, q := n.parts()
		box.u, fields[i%3] = x, splitVariadic(x, b, 5, uint64(i))
		box.is[i%3], s, fields[(i+1)%3] = splitSwap(b, s+t, a)
		var u, k, v = splitNamed(x)
		quo, rem := splitDivide(a, int64(i+1))
		x ^= src.next(b) + g.next(x) + o.next(1) + f(b) + h(3) + uint64(m(2, y)) + uint64(o.add(4))
		x += splitUnused(at("a"), at("b"), int64(at("c"))) ^ *splitBoxed(x)
		x -= splitVariadic(at("d"), at("e"), at("f")) * splitDeferred(at("g"), int64(i%3))
		if x > splitMix(x) && splitMix(x+1) > x {
			x = max(x>>1, splitMix(3), 9)
		}
		out = append(out, x, a, b, c, d, s, n, p, q, u, k, v, quo, rem)
		_, _, x = splitSwap(x, "", 0)
		splitSwap(x, "", 0)
		splitMix(x)
	}
	var got []uint64
	func() {
		x := uint64(1) << 50
		for i := range 3 {
			defer func(v uint64) { got = append(got, v, x) }(splitMix(x))
			defer g.next(x)
			x += splitMix(uint64(i))
		}
	}()
	done := make(chan uint64)
	go func(v uint64) { done <- splitMix(v) }(at("go"))
	return append(out, box.u, box.is, fields, got, g.state, g.calls, <-done, strings.Join(log, ""))
}
