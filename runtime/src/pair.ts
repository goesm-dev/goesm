// int64 and uint64 as pairs of halves.
//
// The lowering computes on many int64 and uint64 values, which are BigInts,
// as two int32 halves, the high and the low 32 bits (see split64.go). The
// functions here convert between the two forms and do the operations that
// are too long to write inline.
//
// A function whose result is a pair returns the low half and leaves the high
// half in $W[HI], where the caller reads it with hi64 right after the call.
// The conversions go through the same memory: a typed array of 64-bit
// integers over an Int32Array, which engines read and write without
// computing on BigInts.

import { runtimePanic } from "./panic.ts";

const words = /* @__PURE__ */ new ArrayBuffer(8);
const $W = /* @__PURE__ */ new Int32Array(words);
const $I = /* @__PURE__ */ new BigInt64Array(words);
const $U = /* @__PURE__ */ new BigUint64Array(words);
const $F = /* @__PURE__ */ new Float64Array(words);
// The indices of the halves in the byte order of the machine.
const LO = /* @__PURE__ */ lowIndex();
const HI = /* @__PURE__ */ highIndex();

function lowIndex(): number {
  return new Uint8Array(new Uint16Array([1]).buffer)[0] === 1 ? 0 : 1;
}

function highIndex(): number {
  return 1 - LO;
}

// hi64 is the high half of the pair whose low half was returned last.
export function hi64(): number {
  return $W[HI];
}

// lo64 splits a BigInt.
export function lo64(x: bigint): number {
  $I[0] = x;
  return $W[LO];
}

export function pairU64(hi: number, lo: number): bigint {
  if (hi === 0) return BigInt(lo >>> 0);
  $W[LO] = lo;
  $W[HI] = hi;
  return $U[0];
}

export function pairI64(hi: number, lo: number): bigint {
  if (hi === 0) return BigInt(lo >>> 0);
  $W[LO] = lo;
  $W[HI] = hi;
  return $I[0];
}

// float64Lo returns the bits of f, and float64Of the float of the bits.
export function float64Lo(f: number): number {
  $F[0] = f;
  return $W[LO];
}
export function float64Of(hi: number, lo: number): number {
  $W[LO] = lo;
  $W[HI] = hi;
  return $F[0];
}

// intHi is the high half of an int, uint or uintptr, a number below 2^53.
export function intHi(x: number): number {
  return (x | 0) === x ? x >> 31 : Math.floor(x / 4294967296) | 0;
}

export function pair(hi: number, lo: number): number {
  $W[HI] = hi;
  return lo;
}

// bigU64 and bigI64 are the BigInts of the pair whose low half a function
// just returned.
export function bigU64(lo: number): bigint {
  return pairU64($W[HI], lo);
}
export function bigI64(lo: number): bigint {
  return pairI64($W[HI], lo);
}

// The results after the first of a Go function that returns some as halves:
// what $R is for its other results (results.ts).
const $H = /* @__PURE__ */ new Int32Array(16);
export function setR(i: number, hi: number, lo: number): void {
  $H[2 * i] = hi;
  $H[2 * i + 1] = lo;
}
export function hiR(i: number): number {
  return $H[2 * i];
}
export function loR(i: number): number {
  return $H[2 * i + 1];
}

// ---- shifts by a variable count, rotation, bits

function count(n: number): void {
  if (n < 0) runtimePanic("negative shift amount");
}

// l >>> 1 >>> (31 - n) is l >>> (32 - n), also for an n of 0, where JS
// would shift by 0. The operators take a count modulo 32.
export function pairShl(h: number, l: number, n: number): number {
  if (n >= 32 || n < 0) {
    count(n);
    return pair(n >= 64 ? 0 : l << n, 0);
  }
  return pair((h << n) | (l >>> 1 >>> (31 - n)), l << n);
}

// pairShr shifts a uint64 right, pairSar an int64.
export function pairShr(h: number, l: number, n: number): number {
  if (n >= 32 || n < 0) {
    count(n);
    return pair(0, n >= 64 ? 0 : (h >>> n) | 0);
  }
  return pair((h >>> n) | 0, (l >>> n) | (h << 1 << (31 - n)));
}
export function pairSar(h: number, l: number, n: number): number {
  if (n >= 32 || n < 0) {
    count(n);
    return pair(h >> 31, n >= 64 ? h >> 31 : h >> n);
  }
  return pair(h >> n, (l >>> n) | (h << 1 << (31 - n)));
}

export function pairRotl(h: number, l: number, n: number): number {
  if ((n & 32) !== 0) {
    const t = h;
    h = l;
    l = t;
  }
  n &= 31;
  return pair((h << n) | (l >>> 1 >>> (31 - n)), (l << n) | (h >>> 1 >>> (31 - n)));
}

export function pairCtz(h: number, l: number): number {
  return l !== 0 ? 31 - Math.clz32(l & -l) : h !== 0 ? 63 - Math.clz32(h & -h) : 64;
}

function ones(x: number): number {
  x -= (x >>> 1) & 0x55555555;
  x = (x & 0x33333333) + ((x >>> 2) & 0x33333333);
  return Math.imul((x + (x >>> 4)) & 0x0f0f0f0f, 0x01010101) >>> 24;
}
export function pairOnes(h: number, l: number): number {
  return ones(h | 0) + ones(l | 0);
}

export function bswap32(x: number): number {
  return (x << 24) | ((x << 8) & 0xff0000) | ((x >>> 8) & 0xff00) | (x >>> 24);
}

// ---- multiplication and division

// mulHi is the high half of the product of two uint32.
export function mulHi(a: number, b: number): number {
  const a0 = a & 65535, a1 = a >>> 16, b0 = b & 65535, b1 = b >>> 16;
  const t = (Math.imul(a1, b0) + (Math.imul(a0, b0) >>> 16)) | 0;
  const w = ((t & 65535) + Math.imul(a0, b1)) | 0;
  return (Math.imul(a1, b1) + (t >>> 16) + (w >>> 16)) | 0;
}

const two_32 = 2.3283064365386963e-10; // 2**-32

// float returns a uint64 as a float64, exact below 2^53.
function float(h: number, l: number): number {
  return (h >>> 0) * 4294967296 + (l >>> 0);
}

// Most divisors are at most 2^30, and most operands below 2^31, whose
// quotients and remainders take int32 operators. For such a divisor, the
// quotient computed in float64 is off by one at most as long as it is below
// 2^52, which the remainder, that is below 2^31 then, tells. From 2^52, the
// divisor is below 2^12 and long division exact. Operands below 2^53 are
// float64s, whose quotient rounds down; the others are left to BigInt.

export function pairDivU(ah: number, al: number, bh: number, bl: number): number {
  if (bh === 0 && bl > 0 && bl <= 1073741824) {
    if (ah === 0 && al >= 0) return pair(0, (al / bl) | 0);
    let q = Math.floor(float(ah, al) / bl);
    if (q < 4503599627370496) {
      const r = (al - Math.imul(q | 0, bl)) | 0;
      if (r < 0) q--;
      else if (r >= bl) q++;
      return pair((q * two_32) | 0, q | 0);
    }
    const h = Math.floor((ah >>> 0) / bl);
    return pair(h | 0, Math.floor((((ah >>> 0) - h * bl) * 4294967296 + (al >>> 0)) / bl) | 0);
  }
  if ((ah | bh) >>> 0 < 2097152 && (bh | bl) !== 0) {
    const q = Math.floor(float(ah, al) / float(bh, bl));
    return pair((q * two_32) | 0, q | 0);
  }
  return lo64(pairU64(ah, al) / divisor(bh, bl));
}

export function pairRemU(ah: number, al: number, bh: number, bl: number): number {
  if (bh === 0 && bl > 0 && bl <= 1073741824) {
    if (ah === 0 && al >= 0) return pair(0, al % bl);
    const q = float(ah, al) / bl;
    if (q < 4503599627370496) {
      const r = (al - Math.imul(q | 0, bl)) | 0;
      return pair(0, r < 0 ? (r + bl) | 0 : r >= bl ? (r - bl) | 0 : r);
    }
    return pair(0, (((ah >>> 0) % bl) * 4294967296 + (al >>> 0)) % bl);
  }
  if ((ah | bh) >>> 0 < 2097152 && (bh | bl) !== 0) {
    const a = float(ah, al), b = float(bh, bl), r = a - Math.floor(a / b) * b;
    return pair((r * two_32) | 0, r | 0);
  }
  return lo64(pairU64(ah, al) % divisor(bh, bl));
}

function divisor(h: number, l: number): bigint {
  if ((h | l) === 0) runtimePanic("integer divide by zero");
  return pairU64(h, l);
}

// negate returns the pair -x.
function negate(h: number, l: number): number {
  return pair((~h + (l === 0 ? 1 : 0)) | 0, -l | 0);
}

export function pairDivS(ah: number, al: number, bh: number, bl: number): number {
  if ((ah | bh) >= 0) return pairDivU(ah, al, bh, bl);
  const minus = (ah ^ bh) < 0;
  if (ah < 0) {
    al = negate(ah, al);
    ah = $W[HI];
  }
  if (bh < 0) {
    bl = negate(bh, bl);
    bh = $W[HI];
  }
  const q = pairDivU(ah, al, bh, bl);
  return minus ? negate($W[HI], q) : q;
}

export function pairRemS(ah: number, al: number, bh: number, bl: number): number {
  if ((ah | bh) >= 0) return pairRemU(ah, al, bh, bl);
  const minus = ah < 0;
  if (minus) {
    al = negate(ah, al);
    ah = $W[HI];
  }
  if (bh < 0) {
    bl = negate(bh, bl);
    bh = $W[HI];
  }
  const r = pairRemU(ah, al, bh, bl);
  return minus ? negate($W[HI], r) : r;
}

// ---- 128-bit results: bits.Mul64, Add64 and Sub64

// The second result of the last of these operations.
let h2 = 0, l2 = 0;
export function hi2(): number {
  return h2;
}
export function lo2(): number {
  return l2;
}

// pairMul returns the high 64 bits of a * b, and the low as the second pair.
export function pairMul(ah: number, al: number, bh: number, bl: number): number {
  const p0h = mulHi(al, bl) >>> 0, p1h = mulHi(ah, bl) >>> 0, p2h = mulHi(al, bh) >>> 0, p3h = mulHi(ah, bh) >>> 0;
  const m = p0h + (Math.imul(ah, bl) >>> 0) + (Math.imul(al, bh) >>> 0);
  h2 = m | 0;
  l2 = Math.imul(al, bl);
  const l = Math.floor(m / 4294967296) + p1h + p2h + (Math.imul(ah, bh) >>> 0);
  return pair((p3h + Math.floor(l / 4294967296)) | 0, l | 0);
}

// pairAdd returns a + b + the carry c, and the carry out as the second pair.
export function pairAdd(ah: number, al: number, bh: number, bl: number, c: number): number {
  const l = (al >>> 0) + (bl >>> 0) + c;
  const h = (ah >>> 0) + (bh >>> 0) + (l > 4294967295 ? 1 : 0);
  h2 = 0;
  l2 = h > 4294967295 ? 1 : 0;
  return pair(h | 0, l | 0);
}

// pairSub returns a - b - the borrow c, and the borrow out as the second pair.
export function pairSub(ah: number, al: number, bh: number, bl: number, c: number): number {
  const l = (al >>> 0) - (bl >>> 0) - c;
  const h = (ah >>> 0) - (bh >>> 0) - (l < 0 ? 1 : 0);
  h2 = 0;
  l2 = h < 0 ? 1 : 0;
  return pair(h | 0, l | 0);
}
