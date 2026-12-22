// The hash functions of the standard library: MD5, SHA-1 and SHA-2. The host's
// own implementations hash where it has any (Node.js, Bun, Deno and workerd
// have node:crypto), and functions on int32 values here elsewhere, as in
// browsers, whose crypto.subtle answers only asynchronously.

import { hostBuiltin, hostHasBuiltins } from "./host.ts";
import type { S } from "./index.ts";
import { Slice, newBytes, stringToBytes, uncalled } from "./index.ts";

// A HashAlg is a hash function.
interface HashAlg {
  name: string; // OpenSSL's
  size: number; // the size of the hash in bytes
  block: number; // that of the blocks
  // iv is the initial state, as 32-bit words: SHA-512's words are two each,
  // the high one first.
  iv: Int32Array;
  // compress adds the blocks p[o:end] to the state h.
  compress: (h: Int32Array, p: Uint8Array, o: number, end: number) => void;
  little: boolean; // whether words are little-endian, as MD5's
  host: boolean | null; // whether the host has it, once asked
}

const hashAlg = (name: string, size: number, block: number, iv: Int32Array, compress: HashAlg["compress"], little = false): HashAlg =>
  ({ name, size, block, iv, compress, little, host: null });

// nodeCrypto is node:crypto, undefined until it is loaded, and null where the
// host has none.
let nodeCrypto: any = undefined;

// Hosts take 3 to 5 ms to load node:crypto, in which the functions here hash
// about loadWork bytes with SHA-256. They do so for the first loadWork bytes, so
// that a program that hashes little does not load it at all. work is how much
// they did.
const loadWork = 1 << 19;
let work = 0;

// hostCrypto returns node:crypto for work that would take the runtime as long
// as SHA-256 of n bytes, or null where the host does not have it, or while it
// is not worth loading.
export function hostCrypto(n: number): any {
  if (nodeCrypto === undefined) {
    if (!hostHasBuiltins()) nodeCrypto = null;
    else if ((work += n) >= loadWork) nodeCrypto = hostBuiltin("crypto");
  }
  return nodeCrypto ?? null;
}

// hostHash returns hostCrypto(n) if it has the hash function a, or null:
// builds of OpenSSL can lack MD5, or refuse it.
function hostHash(a: HashAlg, n: number): any {
  const c = hostCrypto(n);
  if (c === null) return null;
  if (a.host === null) {
    try {
      a.host = c.createHash(a.name).copy().digest().length > 0;
    } catch {
      a.host = false;
    }
  }
  return a.host ? c : null;
}

// hostBytes returns the bytes of p for a function of the host.
export function hostBytes(p: S<number>): Uint8Array {
  if (p === null) return new Uint8Array(0);
  const a: any = p.$array, o = p.$offset, end = o + p.$length;
  const all = o === 0 && end === a.length;
  if (a instanceof Uint8Array) return all ? a : a.subarray(o, end);
  return new Uint8Array(all ? a : a.slice(o, end));
}

// putString stores the bytes of s in out from o on.
function putString(out: Uint8Array | number[], o: number, s: string): void {
  for (let i = 0; i < s.length; i++) out[o + i] = s.charCodeAt(i);
}

// hash stores the hash of p in out from o on. The host's hash is a string of
// its bytes, which costs both engines less than a Buffer.
function hash(a: HashAlg, p: Uint8Array, out: Uint8Array | number[], o: number): void {
  const n = p.length, c = hostHash(a, n + 64);
  if (c !== null) {
    putString(out, o, c.hash ? c.hash(a.name, p, "latin1") : c.createHash(a.name).update(p).digest("latin1"));
    return;
  }
  const h = a.iv.slice(), end = n - (n % a.block);
  a.compress(h, p, 0, end);
  a.compress(h, pad, 0, padding(a, p, end, n, n >>> 0, Math.floor(n / 4294967296)));
  putHash(a, out, o, h);
}

// hashOnce stores the hash of p in out.
export function hashOnce(a: HashAlg, p: S<number>, out: number[]): void {
  hash(a, hostBytes(p), out, 0);
}

// hostMax is the most bytes a HashState keeps for the host to hash at once,
// and keepMax that before node:crypto is loaded: when these are too few, the
// message can be long enough to be worth loading it.
const hostMax = 1024;
const keepMax = 1 << 16;

// A HashState is the state of a hash.Hash. It is in one of three modes:
//
//   - kept: buf holds the n bytes written so far, at most hostMax or keepMax,
//     which sum hashes at once.
//   - host: the host's Hash object has taken the bytes.
//   - own: h is the state after the whole blocks, and buf holds the n bytes
//     after them.
//
// The host does not give away its state, which MarshalBinary returns, so a
// hash whose MarshalBinary or AppendBinary the program can call goes from
// kept to own, and any other from kept to host. Without the host's hash
// function it is own from the start.
export class HashState {
  a: HashAlg;
  marshals: boolean;
  h: Int32Array | null = null;
  buf: Uint8Array = empty;
  n = 0;
  lo = 0; // the number of bytes written, as two uint32s
  hi = 0;
  host: any = null;

  constructor(a: HashAlg, marshals: boolean) {
    this.a = a;
    this.marshals = marshals;
    this.reset();
  }

  reset(): void {
    this.n = this.lo = this.hi = 0;
    this.host = null;
    this.h = null;
    hostCrypto(0);
    if (nodeCrypto === null || this.a.host === false) this.own();
  }

  clone(): HashState {
    const s = new HashState(this.a, this.marshals);
    s.h = this.h && this.h.slice();
    s.reserve(this.n);
    s.buf.set(this.buf.subarray(0, this.n));
    s.n = this.n;
    s.lo = this.lo;
    s.hi = this.hi;
    s.host = this.host && this.host.copy();
    return s;
  }

  // reserve makes room for n bytes in buf, and for some more.
  reserve(n: number): void {
    if (n <= this.buf.length) return;
    let size = this.h !== null ? this.a.block : 256;
    while (size < n) size *= 4;
    const b = newBytes(size);
    if (this.n > 0) b.set(this.buf);
    this.buf = b;
  }

  write(p: S<number>): void {
    if (p === null) return;
    const len = p.$length, lo = this.lo + len;
    this.lo = lo >>> 0;
    this.hi = (this.hi + Math.floor(lo / 4294967296)) >>> 0;
    if (this.h === null && this.host === null) {
      if (this.n + len <= (this.marshals || nodeCrypto ? hostMax : keepMax)) {
        this.reserve(this.n + len);
        this.keep(p, 0, len);
        return;
      }
      const c = this.marshals ? null : hostHash(this.a, loadWork);
      if (c === null) {
        this.own();
      } else {
        this.host = c.createHash(this.a.name).update(this.buf.subarray(0, this.n));
        this.n = 0;
      }
    }
    if (this.host !== null) {
      this.host.update(hostBytes(p));
      return;
    }
    const { block, compress } = this.a;
    let i = 0;
    if (this.n > 0) {
      i = Math.min(len, block - this.n);
      this.keep(p, 0, i);
      if (this.n < block) return;
      compress(this.h!, this.buf, 0, block);
      this.n = 0;
    }
    const end = len - ((len - i) % block);
    if (end > i) compress(this.h!, hostBytes(p), i, end);
    if (end === len) return;
    this.reserve(block);
    this.keep(p, end, len);
  }

  // keep adds p[from:to] to buf.
  keep(p: Slice<number>, from: number, to: number): void {
    const a: any = p.$array, o = p.$offset, buf = this.buf;
    if (to - from >= 128 && a instanceof Uint8Array) {
      buf.set(a.subarray(o + from, o + to), this.n);
    } else {
      for (let i = o + from, j = this.n; i < o + to; ) buf[j++] = a[i++];
    }
    this.n += to - from;
  }

  // own changes from the mode kept to own.
  own(): void {
    const { iv, block, compress } = this.a, end = this.n - (this.n % block);
    this.h = iv.slice();
    compress(this.h, this.buf, 0, end);
    this.buf.copyWithin(0, end, this.n);
    this.n -= end;
  }

  // sum stores the hash of the bytes written so far in out from o on.
  sum(out: Uint8Array | number[], o = 0): void {
    const { a, n } = this;
    if (this.host !== null) {
      putString(out, o, this.host.copy().digest("latin1"));
    } else if (this.h === null) {
      hash(a, this.buf.subarray(0, n), out, o);
    } else {
      const h = this.h.slice();
      a.compress(h, pad, 0, padding(a, this.buf, 0, n, this.lo, this.hi));
      putHash(a, out, o, h);
    }
  }
}

const empty = /* @__PURE__ */ new Uint8Array(0);
const pad = /* @__PURE__ */ new Uint8Array(256);

// padding stores the end of a message in pad, the bytes p[from:to] and the
// padding, which ends in the message's length in bits, and returns its size,
// one block or two. The message has hi<<32 | lo bytes.
function padding(a: HashAlg, p: Uint8Array, from: number, to: number, lo: number, hi: number): number {
  const { block, little } = a, n = to - from;
  const end = n + 1 + block / 8 <= block ? block : 2 * block;
  for (let i = 0; i < n; i++) pad[i] = p[from + i];
  pad[n] = 0x80;
  pad.fill(0, n + 1, end);
  putWord(pad, end - (little ? 8 : 4), lo << 3, little);
  putWord(pad, end - (little ? 4 : 8), (hi << 3) | (lo >>> 29), little);
  return end;
}

// newHash returns the state of d, a pointer to a struct which is a
// hash.Hash, or with zero that of a struct whose fields are all zero.
export function newHash(a: HashAlg, zero: boolean, d: any): HashState {
  const s = new HashState(a, called(d, "MarshalBinary") || called(d, "AppendBinary"));
  if (zero) s.h = new Int32Array(a.iv.length);
  return s;
}

// called reports whether the program can call a method of d through an
// interface value (internal/lower/reach.go).
function called(d: any, method: string): boolean {
  const m = d.t?.methods.get(method);
  return m !== undefined && m.fn !== uncalled;
}

// hashSave stores the state of s in out as MarshalBinary gives it after its
// magic bytes: h, a block that starts with the bytes after the last whole
// one, and the length.
export function hashSave(s: HashState, out: number[]): void {
  if (s.host !== null) uncalled();
  if (s.h === null) (s = s.clone()).own();
  const h = s.h!, { block } = s.a;
  let o = 0;
  for (const x of h) putWord(out, o, x, false), (o += 4);
  for (let i = 0; i < block; i++) out[o++] = i < s.n ? s.buf[i] : 0;
  putWord(out, o, s.hi, false);
  putWord(out, o + 4, s.lo, false);
}

// hashLoad gives s the state that hashSave stored in p.
export function hashLoad(s: HashState, p: Slice<number>): void {
  const b = hostBytes(p), { iv, block } = s.a, o = 4 * iv.length;
  s.h = iv.map((_, i) => word(b, 4 * i));
  s.host = null;
  s.reserve(block);
  s.buf.set(b.subarray(o, o + block));
  s.hi = word(b, o + block) >>> 0;
  s.lo = word(b, o + block + 4) >>> 0;
  s.n = s.lo % block;
}

// hashConstantTimeSum is s.sum with as many blocks to compress whatever
// s.n is. After its first call s hashes in the mode own until it is reset,
// which leaves no whole block to sum.
export function hashConstantTimeSum(s: HashState, out: number[]): void {
  if (s.host !== null) return s.sum(out);
  if (s.h === null) s.own();
  const { a } = s, { block, compress } = a, h = s.h!.slice();
  const one = -(padding(a, s.buf, 0, s.n, s.lo, s.hi) === block);
  compress(h, pad, 0, block);
  const h2 = h.slice();
  compress(h2, pad, block, 2 * block);
  putHash(a, out, 0, h.map((x, i) => (x & one) | (h2[i] & ~one)));
}

let padded: Uint8Array = empty;

// hmacSum stores the hash of opad and the hash of s in out if s is in a mode
// from which this takes the fewest blocks, and reports whether it is.
export function hmacSum(inner: any, opad: Slice<number>, out: number[]): boolean {
  const s = inner?.st;
  if (!(s instanceof HashState) || s.h !== null) return false;
  const { block, size } = s.a;
  if (padded.length !== block + size) padded = new Uint8Array(block + size);
  s.sum(padded, block);
  const a: any = opad.$array, o = opad.$offset;
  for (let i = 0; i < block; i++) padded[i] = a[o + i];
  hash(s.a, padded, out, 0);
  return true;
}

// pbkdf2 stores the key PBKDF2 derives with the HMAC of the hash.Hash d in
// key, whose length is a multiple of the hash's, size, and reports whether d
// is one of the hash functions here.
export function pbkdf2(d: any, password: string, salt: S<number>, iter: number, size: number, key: Slice<number>): boolean {
  const s = d?.st;
  if (!(s instanceof HashState)) return false;
  const { a } = s, { block } = a, out = hostBytes(key);
  iter = Math.max(iter, 1);
  let pw = hostBytes(stringToBytes(password));
  const c = hostHash(a, 2 * block * iter * (out.length / size));
  if (c !== null) {
    try {
      out.set(c.pbkdf2Sync(pw, hostBytes(salt), iter, out.length, a.name));
      return true;
    } catch {
      // The host limits iter, workerd to 100,000.
    }
  }
  const { compress } = a;
  const start = (): HashState => {
    const s = new HashState(a, true);
    s.own();
    return s;
  };
  const write = (s: HashState, p: Uint8Array): HashState => (s.write(new Slice(p as any, 0, p.length, p.length)), s);
  const sum = (s: HashState): Uint8Array => (s.sum(u), u);
  const u = new Uint8Array(size);
  if (pw.length > block) pw = sum(write(start(), pw)).slice();
  const padded = (x: number): HashState => write(start(), new Uint8Array(block).map((_, i) => pw[i] ^ x));
  const inner = padded(0x36), outer = padded(0x5c);
  // The last block of the hash of a pad and a hash.
  const last = write(inner.clone(), u);
  padding(a, last.buf, 0, last.n, last.lo, last.hi);
  const b = pad.slice(0, block), h = new Int32Array(a.iv.length);
  for (let i = 1, o = 0; o < out.length; i++, o += size) {
    const first = inner.clone();
    first.write(salt);
    write(first, Uint8Array.of(i >>> 24, i >>> 16, i >>> 8, i));
    b.set(sum(write(outer.clone(), sum(first))));
    out.set(u, o);
    for (let n = 1; n < iter; n++) {
      for (const pad of [inner, outer]) {
        h.set(pad.h!);
        compress(h, b, 0, block);
        for (let i = 0; 4 * i < size; i++) putWord(b, 4 * i, h[i], a.little);
      }
      for (let i = 0; i < size; i++) out[o + i] ^= b[i];
    }
  }
  return true;
}

function word(p: Uint8Array, o: number): number {
  return (p[o] << 24) | (p[o + 1] << 16) | (p[o + 2] << 8) | p[o + 3];
}

function putWord(p: Uint8Array | number[], o: number, x: number, little: boolean): void {
  const s = little ? 0 : 24;
  p[o] = (x >>> s) & 0xff;
  p[o + 1] = (x >>> (s ^ 8)) & 0xff;
  p[o + 2] = (x >>> (s ^ 16)) & 0xff;
  p[o + 3] = (x >>> (s ^ 24)) & 0xff;
}

// putHash stores the hash whose words are h in out from o on.
function putHash(a: HashAlg, out: Uint8Array | number[], o: number, h: Int32Array): void {
  for (let i = 0; 4 * i < a.size; i++) putWord(out, o + 4 * i, h[i], a.little);
}

// ---- the compression functions ----

// The message schedule, SHA-512's low words apart.
const W = /* @__PURE__ */ new Int32Array(80);
const WL = /* @__PURE__ */ new Int32Array(80);

const md5T = /* @__PURE__ */ Int32Array.of(
  0xd76aa478, 0xe8c7b756, 0x242070db, 0xc1bdceee, 0xf57c0faf, 0x4787c62a, 0xa8304613, 0xfd469501,
  0x698098d8, 0x8b44f7af, 0xffff5bb1, 0x895cd7be, 0x6b901122, 0xfd987193, 0xa679438e, 0x49b40821,
  0xf61e2562, 0xc040b340, 0x265e5a51, 0xe9b6c7aa, 0xd62f105d, 0x02441453, 0xd8a1e681, 0xe7d3fbc8,
  0x21e1cde6, 0xc33707d6, 0xf4d50d87, 0x455a14ed, 0xa9e3e905, 0xfcefa3f8, 0x676f02d9, 0x8d2a4c8a,
  0xfffa3942, 0x8771f681, 0x6d9d6122, 0xfde5380c, 0xa4beea44, 0x4bdecfa9, 0xf6bb4b60, 0xbebfbc70,
  0x289b7ec6, 0xeaa127fa, 0xd4ef3085, 0x04881d05, 0xd9d4d039, 0xe6db99e5, 0x1fa27cf8, 0xc4ac5665,
  0xf4292244, 0x432aff97, 0xab9423a7, 0xfc93a039, 0x655b59c3, 0x8f0ccc92, 0xffeff47d, 0x85845dd1,
  0x6fa87e4f, 0xfe2ce6e0, 0xa3014314, 0x4e0811a1, 0xf7537e82, 0xbd3af235, 0x2ad7d2bb, 0xeb86d391,
);

// md5Blocks has Go's four rounds, four steps at a time, which leave the words in
// their places.
function md5Blocks(h: Int32Array, p: Uint8Array, o: number, end: number): void {
  const w = W, T = md5T;
  let h0 = h[0], h1 = h[1], h2 = h[2], h3 = h[3];
  for (; o < end; o += 64) {
    for (let i = 0, j = o; i < 16; i++, j += 4) w[i] = p[j] | (p[j + 1] << 8) | (p[j + 2] << 16) | (p[j + 3] << 24);
    let a = h0, b = h1, c = h2, d = h3, t = 0, i = 0;
    for (; i < 16; i += 4) {
      t = (a + (d ^ (b & (c ^ d))) + T[i] + w[i]) | 0;
      a = (b + ((t << 7) | (t >>> 25))) | 0;
      t = (d + (c ^ (a & (b ^ c))) + T[i + 1] + w[i + 1]) | 0;
      d = (a + ((t << 12) | (t >>> 20))) | 0;
      t = (c + (b ^ (d & (a ^ b))) + T[i + 2] + w[i + 2]) | 0;
      c = (d + ((t << 17) | (t >>> 15))) | 0;
      t = (b + (a ^ (c & (d ^ a))) + T[i + 3] + w[i + 3]) | 0;
      b = (c + ((t << 22) | (t >>> 10))) | 0;
    }
    for (let g = 1; i < 32; i += 4, g += 20) {
      t = (a + (c ^ (d & (b ^ c))) + T[i] + w[g & 15]) | 0;
      a = (b + ((t << 5) | (t >>> 27))) | 0;
      t = (d + (b ^ (c & (a ^ b))) + T[i + 1] + w[(g + 5) & 15]) | 0;
      d = (a + ((t << 9) | (t >>> 23))) | 0;
      t = (c + (a ^ (b & (d ^ a))) + T[i + 2] + w[(g + 10) & 15]) | 0;
      c = (d + ((t << 14) | (t >>> 18))) | 0;
      t = (b + (d ^ (a & (c ^ d))) + T[i + 3] + w[(g + 15) & 15]) | 0;
      b = (c + ((t << 20) | (t >>> 12))) | 0;
    }
    for (let g = 5; i < 48; i += 4, g += 12) {
      t = (a + (b ^ c ^ d) + T[i] + w[g & 15]) | 0;
      a = (b + ((t << 4) | (t >>> 28))) | 0;
      t = (d + (a ^ b ^ c) + T[i + 1] + w[(g + 3) & 15]) | 0;
      d = (a + ((t << 11) | (t >>> 21))) | 0;
      t = (c + (d ^ a ^ b) + T[i + 2] + w[(g + 6) & 15]) | 0;
      c = (d + ((t << 16) | (t >>> 16))) | 0;
      t = (b + (c ^ d ^ a) + T[i + 3] + w[(g + 9) & 15]) | 0;
      b = (c + ((t << 23) | (t >>> 9))) | 0;
    }
    for (let g = 0; i < 64; i += 4, g += 28) {
      t = (a + (c ^ (b | ~d)) + T[i] + w[g & 15]) | 0;
      a = (b + ((t << 6) | (t >>> 26))) | 0;
      t = (d + (b ^ (a | ~c)) + T[i + 1] + w[(g + 7) & 15]) | 0;
      d = (a + ((t << 10) | (t >>> 22))) | 0;
      t = (c + (a ^ (d | ~b)) + T[i + 2] + w[(g + 14) & 15]) | 0;
      c = (d + ((t << 15) | (t >>> 17))) | 0;
      t = (b + (d ^ (c | ~a)) + T[i + 3] + w[(g + 21) & 15]) | 0;
      b = (c + ((t << 21) | (t >>> 11))) | 0;
    }
    h0 = (h0 + a) | 0;
    h1 = (h1 + b) | 0;
    h2 = (h2 + c) | 0;
    h3 = (h3 + d) | 0;
  }
  h[0] = h0;
  h[1] = h1;
  h[2] = h2;
  h[3] = h3;
}

function sha1Blocks(h: Int32Array, p: Uint8Array, o: number, end: number): void {
  const w = W;
  let h0 = h[0], h1 = h[1], h2 = h[2], h3 = h[3], h4 = h[4];
  for (; o < end; o += 64) {
    for (let i = 0, j = o; i < 16; i++, j += 4) w[i] = (p[j] << 24) | (p[j + 1] << 16) | (p[j + 2] << 8) | p[j + 3];
    for (let i = 16; i < 80; i++) {
      const x = w[i - 3] ^ w[i - 8] ^ w[i - 14] ^ w[i - 16];
      w[i] = (x << 1) | (x >>> 31);
    }
    let a = h0, b = h1, c = h2, d = h3, e = h4, i = 0;
    for (; i < 20; i++) {
      const t = (((a << 5) | (a >>> 27)) + ((b & c) | (~b & d)) + e + w[i] + 0x5a827999) | 0;
      e = d;
      d = c;
      c = (b << 30) | (b >>> 2);
      b = a;
      a = t;
    }
    for (; i < 40; i++) {
      const t = (((a << 5) | (a >>> 27)) + (b ^ c ^ d) + e + w[i] + 0x6ed9eba1) | 0;
      e = d;
      d = c;
      c = (b << 30) | (b >>> 2);
      b = a;
      a = t;
    }
    for (; i < 60; i++) {
      const t = (((a << 5) | (a >>> 27)) + (((b | c) & d) | (b & c)) + e + w[i] - 0x70e44324) | 0;
      e = d;
      d = c;
      c = (b << 30) | (b >>> 2);
      b = a;
      a = t;
    }
    for (; i < 80; i++) {
      const t = (((a << 5) | (a >>> 27)) + (b ^ c ^ d) + e + w[i] - 0x359d3e2a) | 0;
      e = d;
      d = c;
      c = (b << 30) | (b >>> 2);
      b = a;
      a = t;
    }
    h0 = (h0 + a) | 0;
    h1 = (h1 + b) | 0;
    h2 = (h2 + c) | 0;
    h3 = (h3 + d) | 0;
    h4 = (h4 + e) | 0;
  }
  h[0] = h0;
  h[1] = h1;
  h[2] = h2;
  h[3] = h3;
  h[4] = h4;
}

// The round constants: the first 64 are SHA-256's, all of them the high
// words of SHA-512's.
const K = /* @__PURE__ */ Int32Array.of(
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
  0xca273ece, 0xd186b8c7, 0xeada7dd6, 0xf57d4f7f, 0x06f067aa, 0x0a637dc5, 0x113f9804, 0x1b710b35,
  0x28db77f5, 0x32caab7b, 0x3c9ebe0a, 0x431d67c4, 0x4cc5d4be, 0x597f299c, 0x5fcb6fab, 0x6c44198c,
);
const KL = /* @__PURE__ */ Int32Array.of(
  0xd728ae22, 0x23ef65cd, 0xec4d3b2f, 0x8189dbbc, 0xf348b538, 0xb605d019, 0xaf194f9b, 0xda6d8118,
  0xa3030242, 0x45706fbe, 0x4ee4b28c, 0xd5ffb4e2, 0xf27b896f, 0x3b1696b1, 0x25c71235, 0xcf692694,
  0x9ef14ad2, 0x384f25e3, 0x8b8cd5b5, 0x77ac9c65, 0x592b0275, 0x6ea6e483, 0xbd41fbd4, 0x831153b5,
  0xee66dfab, 0x2db43210, 0x98fb213f, 0xbeef0ee4, 0x3da88fc2, 0x930aa725, 0xe003826f, 0x0a0e6e70,
  0x46d22ffc, 0x5c26c926, 0x5ac42aed, 0x9d95b3df, 0x8baf63de, 0x3c77b2a8, 0x47edaee6, 0x1482353b,
  0x4cf10364, 0xbc423001, 0xd0f89791, 0x0654be30, 0xd6ef5218, 0x5565a910, 0x5771202a, 0x32bbd1b8,
  0xb8d2d0c8, 0x5141ab53, 0xdf8eeb99, 0xe19b48a8, 0xc5c95a63, 0xe3418acb, 0x7763e373, 0xd6b2b8a3,
  0x5defb2fc, 0x43172f60, 0xa1f0ab72, 0x1a6439ec, 0x23631e28, 0xde82bde9, 0xb2c67915, 0xe372532b,
  0xea26619c, 0x21c0c207, 0xcde0eb1e, 0xee6ed178, 0x72176fba, 0xa2c898a6, 0xbef90dae, 0x131c471b,
  0x23047d84, 0x40c72493, 0x15c9bebc, 0x9c100d4c, 0xcb3e42b6, 0xfc657e2a, 0x3ad6faec, 0x4a475817,
);

function sha256Blocks(dig: Int32Array, p: Uint8Array, o: number, end: number): void {
  const w = W, k = K;
  let h0 = dig[0], h1 = dig[1], h2 = dig[2], h3 = dig[3], h4 = dig[4], h5 = dig[5], h6 = dig[6], h7 = dig[7];
  for (; o < end; o += 64) {
    for (let i = 0, j = o; i < 16; i++, j += 4) w[i] = (p[j] << 24) | (p[j + 1] << 16) | (p[j + 2] << 8) | p[j + 3];
    for (let i = 16; i < 64; i++) {
      const x = w[i - 2], y = w[i - 15];
      w[i] = (((x << 15) | (x >>> 17)) ^ ((x << 13) | (x >>> 19)) ^ (x >>> 10)) + w[i - 7] +
        (((y << 25) | (y >>> 7)) ^ ((y << 14) | (y >>> 18)) ^ (y >>> 3)) + w[i - 16];
    }
    let a = h0, b = h1, c = h2, d = h3, e = h4, f = h5, g = h6, h = h7;
    for (let i = 0; i < 64; i++) {
      const t1 = (h + (((e << 26) | (e >>> 6)) ^ ((e << 21) | (e >>> 11)) ^ ((e << 7) | (e >>> 25))) + ((e & f) ^ (~e & g)) + k[i] + w[i]) | 0;
      const t2 = ((((a << 30) | (a >>> 2)) ^ ((a << 19) | (a >>> 13)) ^ ((a << 10) | (a >>> 22))) + ((a & b) ^ (a & c) ^ (b & c))) | 0;
      h = g;
      g = f;
      f = e;
      e = (d + t1) | 0;
      d = c;
      c = b;
      b = a;
      a = (t1 + t2) | 0;
    }
    h0 = (h0 + a) | 0;
    h1 = (h1 + b) | 0;
    h2 = (h2 + c) | 0;
    h3 = (h3 + d) | 0;
    h4 = (h4 + e) | 0;
    h5 = (h5 + f) | 0;
    h6 = (h6 + g) | 0;
    h7 = (h7 + h) | 0;
  }
  dig[0] = h0;
  dig[1] = h1;
  dig[2] = h2;
  dig[3] = h3;
  dig[4] = h4;
  dig[5] = h5;
  dig[6] = h6;
  dig[7] = h7;
}

// sha512Blocks works on the high and low words of SHA-512's: xh and xl are those
// of x. A sum of low words is exact in a double, and what it has above 2^32
// is carried into the high word.
function sha512Blocks(dig: Int32Array, p: Uint8Array, o: number, end: number): void {
  const wh = W, wl = WL, kh = K, kl = KL;
  let ah = dig[0], al = dig[1], bh = dig[2], bl = dig[3], ch = dig[4], cl = dig[5], dh = dig[6], dl = dig[7];
  let eh = dig[8], el = dig[9], fh = dig[10], fl = dig[11], gh = dig[12], gl = dig[13], hh = dig[14], hl = dig[15];
  for (; o < end; o += 128) {
    for (let i = 0, j = o; i < 16; i++, j += 8) {
      wh[i] = (p[j] << 24) | (p[j + 1] << 16) | (p[j + 2] << 8) | p[j + 3];
      wl[i] = (p[j + 4] << 24) | (p[j + 5] << 16) | (p[j + 6] << 8) | p[j + 7];
    }
    for (let i = 16; i < 80; i++) {
      const xh = wh[i - 15], xl = wl[i - 15], yh = wh[i - 2], yl = wl[i - 2];
      const s0h = ((xh >>> 1) | (xl << 31)) ^ ((xh >>> 8) | (xl << 24)) ^ (xh >>> 7);
      const s0l = ((xl >>> 1) | (xh << 31)) ^ ((xl >>> 8) | (xh << 24)) ^ ((xl >>> 7) | (xh << 25));
      const s1h = ((yh >>> 19) | (yl << 13)) ^ ((yl >>> 29) | (yh << 3)) ^ (yh >>> 6);
      const s1l = ((yl >>> 19) | (yh << 13)) ^ ((yh >>> 29) | (yl << 3)) ^ ((yl >>> 6) | (yh << 26));
      const l = (s0l >>> 0) + (s1l >>> 0) + (wl[i - 7] >>> 0) + (wl[i - 16] >>> 0);
      wl[i] = l;
      wh[i] = s0h + s1h + wh[i - 7] + wh[i - 16] + ((l / 4294967296) | 0);
    }
    const ah0 = ah, al0 = al, bh0 = bh, bl0 = bl, ch0 = ch, cl0 = cl, dh0 = dh, dl0 = dl;
    const eh0 = eh, el0 = el, fh0 = fh, fl0 = fl, gh0 = gh, gl0 = gl, hh0 = hh, hl0 = hl;
    for (let i = 0; i < 80; i++) {
      const s1h = ((eh >>> 14) | (el << 18)) ^ ((eh >>> 18) | (el << 14)) ^ ((el >>> 9) | (eh << 23));
      const s1l = ((el >>> 14) | (eh << 18)) ^ ((el >>> 18) | (eh << 14)) ^ ((eh >>> 9) | (el << 23));
      const t1l = (hl >>> 0) + (s1l >>> 0) + (((el & fl) ^ (~el & gl)) >>> 0) + (kl[i] >>> 0) + (wl[i] >>> 0);
      const t1h = (hh + s1h + ((eh & fh) ^ (~eh & gh)) + kh[i] + wh[i] + ((t1l / 4294967296) | 0)) | 0;
      const s0h = ((ah >>> 28) | (al << 4)) ^ ((al >>> 2) | (ah << 30)) ^ ((al >>> 7) | (ah << 25));
      const s0l = ((al >>> 28) | (ah << 4)) ^ ((ah >>> 2) | (al << 30)) ^ ((ah >>> 7) | (al << 25));
      const mh = (ah & bh) ^ (ah & ch) ^ (bh & ch), ml = (al & bl) ^ (al & cl) ^ (bl & cl);
      hh = gh;
      hl = gl;
      gh = fh;
      gl = fl;
      fh = eh;
      fl = el;
      const e = (dl >>> 0) + (t1l >>> 0);
      eh = (dh + t1h + ((e / 4294967296) | 0)) | 0;
      el = e | 0;
      dh = ch;
      dl = cl;
      ch = bh;
      cl = bl;
      bh = ah;
      bl = al;
      const a = (t1l >>> 0) + (s0l >>> 0) + (ml >>> 0);
      ah = (t1h + s0h + mh + ((a / 4294967296) | 0)) | 0;
      al = a | 0;
    }
    ah = (ah + ah0 + carry(al, al0)) | 0;
    al = (al + al0) | 0;
    bh = (bh + bh0 + carry(bl, bl0)) | 0;
    bl = (bl + bl0) | 0;
    ch = (ch + ch0 + carry(cl, cl0)) | 0;
    cl = (cl + cl0) | 0;
    dh = (dh + dh0 + carry(dl, dl0)) | 0;
    dl = (dl + dl0) | 0;
    eh = (eh + eh0 + carry(el, el0)) | 0;
    el = (el + el0) | 0;
    fh = (fh + fh0 + carry(fl, fl0)) | 0;
    fl = (fl + fl0) | 0;
    gh = (gh + gh0 + carry(gl, gl0)) | 0;
    gl = (gl + gl0) | 0;
    hh = (hh + hh0 + carry(hl, hl0)) | 0;
    hl = (hl + hl0) | 0;
  }
  dig[0] = ah;
  dig[1] = al;
  dig[2] = bh;
  dig[3] = bl;
  dig[4] = ch;
  dig[5] = cl;
  dig[6] = dh;
  dig[7] = dl;
  dig[8] = eh;
  dig[9] = el;
  dig[10] = fh;
  dig[11] = fl;
  dig[12] = gh;
  dig[13] = gl;
  dig[14] = hh;
  dig[15] = hl;
}

// carry returns the carry of a + b.
function carry(a: number, b: number): number {
  return (a >>> 0) + (b >>> 0) > 0xffffffff ? 1 : 0;
}

// ---- the hash functions ----

export const md5 = /* @__PURE__ */ hashAlg("md5", 16, 64, /* @__PURE__ */ Int32Array.of(0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476), md5Blocks, true);
export const sha1 = /* @__PURE__ */ hashAlg("sha1", 20, 64, /* @__PURE__ */ Int32Array.of(0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476, 0xc3d2e1f0), sha1Blocks);
export const sha256 = /* @__PURE__ */ hashAlg("sha256", 32, 64, /* @__PURE__ */ Int32Array.of(
  0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
), sha256Blocks);
export const sha224 = /* @__PURE__ */ hashAlg("sha224", 28, 64, /* @__PURE__ */ Int32Array.of(
  0xc1059ed8, 0x367cd507, 0x3070dd17, 0xf70e5939, 0xffc00b31, 0x68581511, 0x64f98fa7, 0xbefa4fa4,
), sha256Blocks);
export const sha512 = /* @__PURE__ */ hashAlg("sha512", 64, 128, /* @__PURE__ */ Int32Array.of(
  0x6a09e667, 0xf3bcc908, 0xbb67ae85, 0x84caa73b, 0x3c6ef372, 0xfe94f82b, 0xa54ff53a, 0x5f1d36f1,
  0x510e527f, 0xade682d1, 0x9b05688c, 0x2b3e6c1f, 0x1f83d9ab, 0xfb41bd6b, 0x5be0cd19, 0x137e2179,
), sha512Blocks);
export const sha384 = /* @__PURE__ */ hashAlg("sha384", 48, 128, /* @__PURE__ */ Int32Array.of(
  0xcbbb9d5d, 0xc1059ed8, 0x629a292a, 0x367cd507, 0x9159015a, 0x3070dd17, 0x152fecd8, 0xf70e5939,
  0x67332667, 0xffc00b31, 0x8eb44a87, 0x68581511, 0xdb0c2e0d, 0x64f98fa7, 0x47b5481d, 0xbefa4fa4,
), sha512Blocks);
export const sha512_224 = /* @__PURE__ */ hashAlg("sha512-224", 28, 128, /* @__PURE__ */ Int32Array.of(
  0x8c3d37c8, 0x19544da2, 0x73e19966, 0x89dcd4d6, 0x1dfab7ae, 0x32ff9c82, 0x679dd514, 0x582f9fcf,
  0x0f6d2b69, 0x7bd44da8, 0x77e36f73, 0x04c48942, 0x3f9d85a8, 0x6a1d36c8, 0x1112e6ad, 0x91d692a1,
), sha512Blocks);
export const sha512_256 = /* @__PURE__ */ hashAlg("sha512-256", 32, 128, /* @__PURE__ */ Int32Array.of(
  0x22312194, 0xfc2bf72c, 0x9f555fa3, 0xc84c64c2, 0x2393b86b, 0x6f53b151, 0x96387719, 0x5940eabd,
  0x96283ee2, 0xa88effe3, 0xbe5e1e25, 0x53863992, 0x2b0199fc, 0x2c85b8aa, 0x0eb72ddc, 0x81c52ca2,
), sha512Blocks);
