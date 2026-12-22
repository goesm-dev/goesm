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
const HI = 1 - LO;

function lowIndex(): number {
  return new Uint8Array(new Uint16Array([1]).buffer)[0] === 1 ? 0 : 1;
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

function pair(hi: number, lo: number): number {
  $W[HI] = hi;
  return lo;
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

const two_32 = 1 / 4294967296;

// The remainder of the last division of divmod.
let rh = 0, rl = 0;

// divmod divides two uint64, returns the quotient and leaves the remainder
// in rh and rl.
function divmod(ah: number, al: number, bh: number, bl: number): number {
  if ((ah | bh) >>> 0 < 2097152) {
    // Below 2^53, float64 operations are exact, the quotient rounded down.
    const a = (ah >>> 0) * 4294967296 + (al >>> 0), b = (bh >>> 0) * 4294967296 + (bl >>> 0);
    if (b === 0) runtimePanic("integer divide by zero");
    const q = Math.floor(a / b), r = a - q * b;
    rh = (r * two_32) | 0;
    rl = r | 0;
    return pair((q * two_32) | 0, q | 0);
  }
  if (bh === 0) {
    const b = bl >>> 0;
    if (b === 0) runtimePanic("integer divide by zero");
    if (b < 2097152) {
      // Long division: a remainder below 2^21 and 32 more bits are exact.
      const a = ah >>> 0, q1 = Math.floor(a / b);
      const r = (a - q1 * b) * 4294967296 + (al >>> 0), q0 = Math.floor(r / b);
      rh = 0;
      rl = (r - q0 * b) | 0;
      return pair(q1 | 0, q0 | 0);
    }
  } else if (bh < 0) {
    // b >= 2^63: the quotient is 0 or 1.
    if (ah >>> 0 < bh >>> 0 || ah === bh && al >>> 0 < bl >>> 0) {
      rh = ah;
      rl = al;
      return pair(0, 0);
    }
    const l = (al >>> 0) - (bl >>> 0);
    rl = l | 0;
    rh = (ah - bh - (l < 0 ? 1 : 0)) | 0;
    return pair(0, 1);
  }
  // b >= 2^21, so the quotient is below 2^43 and the one of the operands
  // rounded to float64 is off by one at most.
  let q = Math.floor(((ah >>> 0) * 4294967296 + (al >>> 0)) / ((bh >>> 0) * 4294967296 + (bl >>> 0)));
  let qh = (q * two_32) | 0, ql = q | 0; // q / 2^32 is exact
  // r = a - q*b modulo 2^64
  const ph = (mulHi(ql, bl) + Math.imul(qh, bl) + Math.imul(ql, bh)) | 0, pl = Math.imul(ql, bl);
  let l = (al >>> 0) - (pl >>> 0);
  let h = (ah - ph - (l < 0 ? 1 : 0)) | 0;
  l |= 0;
  if (h === -1) {
    // The quotient is one too large: r is 2^64 less a few thousand, while
    // any other r is below b + 2^13 and b below 2^63.
    q--;
    qh = (q * two_32) | 0;
    ql = q | 0;
    const s = (l >>> 0) + (bl >>> 0);
    h = (h + bh + (s > 4294967295 ? 1 : 0)) | 0;
    l = s | 0;
  } else if (h >>> 0 > bh >>> 0 || h === bh && l >>> 0 >= bl >>> 0) {
    q++;
    qh = (q * two_32) | 0;
    ql = q | 0;
    const s = (l >>> 0) - (bl >>> 0);
    h = (h - bh - (s < 0 ? 1 : 0)) | 0;
    l = s | 0;
  }
  rh = h;
  rl = l;
  return pair(qh, ql);
}

// The quotients and remainders of operands below 2^31, which most are, take
// int32 operators. For a divisor of up to 2^30, the quotient computed in
// float64 is off by one at most as long as it is below 2^52, which the
// remainder, below 2^31 then, tells.

export function pairDivU(ah: number, al: number, bh: number, bl: number): number {
  if (bh === 0 && bl > 0 && bl <= 1073741824) {
    if (ah === 0 && al >= 0) return pair(0, (al / bl) | 0);
    let q = Math.floor(((ah >>> 0) * 4294967296 + (al >>> 0)) / bl);
    if (q < 4503599627370496) {
      const r = (al - Math.imul(q | 0, bl)) | 0;
      if (r < 0) q--;
      else if (r >= bl) q++;
      return pair((q * two_32) | 0, q | 0);
    }
  }
  return divmod(ah, al, bh, bl);
}

export function pairRemU(ah: number, al: number, bh: number, bl: number): number {
  if (bh === 0 && bl > 0 && bl <= 1073741824) {
    if (ah === 0 && al >= 0) return pair(0, al % bl);
    const q = ((ah >>> 0) * 4294967296 + (al >>> 0)) / bl;
    if (q < 4503599627370496) {
      const r = (al - Math.imul(q | 0, bl)) | 0;
      return pair(0, r < 0 ? (r + bl) | 0 : r >= bl ? (r - bl) | 0 : r);
    }
  }
  divmod(ah, al, bh, bl);
  return pair(rh, rl);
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
