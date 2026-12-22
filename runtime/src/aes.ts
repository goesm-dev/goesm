// AES in the modes of crypto/cipher. The host's node:crypto encrypts where it
// is loaded (see hostCrypto), unless the message is so short that the call
// would take longer than the functions on int32 values here. Like Go's code
// for processors without AES instructions, these look up tables at indexes
// that depend on the key and the data.

import { hostBytes, hostCrypto } from "./hash.ts";
import type { S, Slice } from "./index.ts";
import { newBytes } from "./index.ts";

// hostMin is the length of the messages from which on the host is faster, in
// bytes that AES or the hash of GCM takes.
const hostMin = 160;

// An AESKey is the key of an aes.Block, with what its uses need of it.
export class AESKey {
  key: Uint8Array;
  enc: Int32Array | null = null; // the round keys
  dec: Int32Array | null = null;
  ghash: Int32Array | null = null; // the table of the hash key of GCM
  constructor(key: S<number>) {
    this.key = hostBytes(key).slice();
  }
}

// newWords returns n zero int32s.
function newWords(n: number): Int32Array {
  const b = newBytes(4 * n);
  return new Int32Array(b.buffer, b.byteOffset, n);
}

function word(p: ArrayLike<number>, o: number): number {
  return (p[o] << 24) | (p[o + 1] << 16) | (p[o + 2] << 8) | p[o + 3];
}

function putWord(p: any, o: number, x: number): void {
  p[o] = x >>> 24;
  p[o + 1] = (x >>> 16) & 0xff;
  p[o + 2] = (x >>> 8) & 0xff;
  p[o + 3] = x & 0xff;
}

// ---- the cipher ----

// The S-box and its inverse, and the tables of the rounds: 4 tables of 256
// words each, one for each byte of a word. They are computed at the first
// use.
const sbox = /* @__PURE__ */ new Uint8Array(256);
const sboxInv = /* @__PURE__ */ new Uint8Array(256);
const te = /* @__PURE__ */ new Int32Array(1024);
const td = /* @__PURE__ */ new Int32Array(1024);

// double is x times 2 in AES's field.
const double = (x: number): number => (x << 1) ^ ((x >> 7) * 0x11b);

function makeTables(): void {
  // x runs through the field but for 0, and inv is its inverse.
  for (let i = 0, x = 0, inv = 0; i < 256; i++) {
    let s = inv ^ (inv << 1) ^ (inv << 2) ^ (inv << 3) ^ (inv << 4);
    s = (s >>> 8) ^ (s & 0xff) ^ 0x63;
    sbox[x] = s;
    sboxInv[s] = x;
    const x2 = double(x), x4 = double(x2), x8 = double(x4), s2 = double(s);
    let e = (s2 << 24) | (s << 16) | (s << 8) | (s2 ^ s);
    let d = ((x8 ^ x4 ^ x2) << 24) | ((x8 ^ x) << 16) | ((x8 ^ x4 ^ x) << 8) | (x8 ^ x2 ^ x);
    for (let j = 0; j < 1024; j += 256) {
      te[j + x] = e;
      td[j + s] = d;
      e = (e << 24) | (e >>> 8);
      d = (d << 24) | (d >>> 8);
    }
    if (x === 0) {
      x = inv = 1;
    } else {
      x = x2 ^ double(double(double(x8 ^ x2)));
      inv ^= double(double(inv));
    }
  }
}

const subWord = (x: number): number =>
  (sbox[x >>> 24] << 24) | (sbox[(x >>> 16) & 0xff] << 16) | (sbox[(x >>> 8) & 0xff] << 8) | sbox[x & 0xff];

// encKeys returns the round keys to encrypt with k.
function encKeys(k: AESKey): Int32Array {
  if (k.enc !== null) return k.enc;
  if (sbox[0] === 0) makeTables();
  const nk = k.key.length / 4, n = 4 * (nk + 7), w = newWords(n);
  for (let i = 0; i < nk; i++) w[i] = word(k.key, 4 * i);
  for (let i = nk, rcon = 1; i < n; i++) {
    let t = w[i - 1];
    if (i % nk === 0) {
      t = subWord((t << 8) | (t >>> 24)) ^ (rcon << 24);
      rcon = double(rcon);
    } else if (nk > 6 && i % nk === 4) {
      t = subWord(t);
    }
    w[i] = w[i - nk] ^ t;
  }
  return (k.enc = w);
}

// decKeys returns the round keys to decrypt with k: those to encrypt from
// the last to the first, with the columns of all but the ends mixed.
function decKeys(k: AESKey): Int32Array {
  if (k.dec !== null) return k.dec;
  const e = encKeys(k), n = e.length, w = newWords(n);
  for (let i = 0; i < n; i++) {
    const x = e[n - 4 - (i & ~3) + (i & 3)];
    w[i] = i < 4 || i >= n - 4 ? x :
      td[sbox[x >>> 24]] ^ td[256 | sbox[(x >>> 16) & 0xff]] ^ td[512 | sbox[(x >>> 8) & 0xff]] ^ td[768 | sbox[x & 0xff]];
  }
  return (k.dec = w);
}

// encrypt encrypts the block in with the round keys k into out.
function encrypt(k: Int32Array, input: Int32Array, out: Int32Array): void {
  const T = te, S = sbox, last = k.length - 4;
  let s0 = input[0] ^ k[0], s1 = input[1] ^ k[1], s2 = input[2] ^ k[2], s3 = input[3] ^ k[3];
  for (let i = 4; i < last; i += 4) {
    const t0 = k[i] ^ T[s0 >>> 24] ^ T[256 | ((s1 >>> 16) & 0xff)] ^ T[512 | ((s2 >>> 8) & 0xff)] ^ T[768 | (s3 & 0xff)];
    const t1 = k[i + 1] ^ T[s1 >>> 24] ^ T[256 | ((s2 >>> 16) & 0xff)] ^ T[512 | ((s3 >>> 8) & 0xff)] ^ T[768 | (s0 & 0xff)];
    const t2 = k[i + 2] ^ T[s2 >>> 24] ^ T[256 | ((s3 >>> 16) & 0xff)] ^ T[512 | ((s0 >>> 8) & 0xff)] ^ T[768 | (s1 & 0xff)];
    const t3 = k[i + 3] ^ T[s3 >>> 24] ^ T[256 | ((s0 >>> 16) & 0xff)] ^ T[512 | ((s1 >>> 8) & 0xff)] ^ T[768 | (s2 & 0xff)];
    s0 = t0;
    s1 = t1;
    s2 = t2;
    s3 = t3;
  }
  out[0] = k[last] ^ ((S[s0 >>> 24] << 24) | (S[(s1 >>> 16) & 0xff] << 16) | (S[(s2 >>> 8) & 0xff] << 8) | S[s3 & 0xff]);
  out[1] = k[last + 1] ^ ((S[s1 >>> 24] << 24) | (S[(s2 >>> 16) & 0xff] << 16) | (S[(s3 >>> 8) & 0xff] << 8) | S[s0 & 0xff]);
  out[2] = k[last + 2] ^ ((S[s2 >>> 24] << 24) | (S[(s3 >>> 16) & 0xff] << 16) | (S[(s0 >>> 8) & 0xff] << 8) | S[s1 & 0xff]);
  out[3] = k[last + 3] ^ ((S[s3 >>> 24] << 24) | (S[(s0 >>> 16) & 0xff] << 16) | (S[(s1 >>> 8) & 0xff] << 8) | S[s2 & 0xff]);
}

// decrypt decrypts the block in with the round keys k into out.
function decrypt(k: Int32Array, input: Int32Array, out: Int32Array): void {
  const T = td, S = sboxInv, last = k.length - 4;
  let s0 = input[0] ^ k[0], s1 = input[1] ^ k[1], s2 = input[2] ^ k[2], s3 = input[3] ^ k[3];
  for (let i = 4; i < last; i += 4) {
    const t0 = k[i] ^ T[s0 >>> 24] ^ T[256 | ((s3 >>> 16) & 0xff)] ^ T[512 | ((s2 >>> 8) & 0xff)] ^ T[768 | (s1 & 0xff)];
    const t1 = k[i + 1] ^ T[s1 >>> 24] ^ T[256 | ((s0 >>> 16) & 0xff)] ^ T[512 | ((s3 >>> 8) & 0xff)] ^ T[768 | (s2 & 0xff)];
    const t2 = k[i + 2] ^ T[s2 >>> 24] ^ T[256 | ((s1 >>> 16) & 0xff)] ^ T[512 | ((s0 >>> 8) & 0xff)] ^ T[768 | (s3 & 0xff)];
    const t3 = k[i + 3] ^ T[s3 >>> 24] ^ T[256 | ((s2 >>> 16) & 0xff)] ^ T[512 | ((s1 >>> 8) & 0xff)] ^ T[768 | (s0 & 0xff)];
    s0 = t0;
    s1 = t1;
    s2 = t2;
    s3 = t3;
  }
  out[0] = k[last] ^ ((S[s0 >>> 24] << 24) | (S[(s3 >>> 16) & 0xff] << 16) | (S[(s2 >>> 8) & 0xff] << 8) | S[s1 & 0xff]);
  out[1] = k[last + 1] ^ ((S[s1 >>> 24] << 24) | (S[(s0 >>> 16) & 0xff] << 16) | (S[(s3 >>> 8) & 0xff] << 8) | S[s2 & 0xff]);
  out[2] = k[last + 2] ^ ((S[s2 >>> 24] << 24) | (S[(s1 >>> 16) & 0xff] << 16) | (S[(s0 >>> 8) & 0xff] << 8) | S[s3 & 0xff]);
  out[3] = k[last + 3] ^ ((S[s3 >>> 24] << 24) | (S[(s2 >>> 16) & 0xff] << 16) | (S[(s1 >>> 8) & 0xff] << 8) | S[s0 & 0xff]);
}

// Blocks for the functions below to work in.
const block = /* @__PURE__ */ new Int32Array(4);
const mask = /* @__PURE__ */ new Int32Array(4);

function loadBlock(b: Int32Array, p: ArrayLike<number>, o: number): void {
  b[0] = word(p, o);
  b[1] = word(p, o + 4);
  b[2] = word(p, o + 8);
  b[3] = word(p, o + 12);
}

function storeBlock(p: any, o: number, b: Int32Array): void {
  putWord(p, o, b[0]);
  putWord(p, o + 4, b[1]);
  putWord(p, o + 8, b[2]);
  putWord(p, o + 12, b[3]);
}

// aesEncrypt encrypts the first block of src into dst.
export function aesEncrypt(k: AESKey, dst: Slice<number>, src: Slice<number>): void {
  loadBlock(block, src.$array, src.$offset);
  encrypt(encKeys(k), block, block);
  storeBlock(dst.$array, dst.$offset, block);
}

// aesDecrypt decrypts the first block of src into dst.
export function aesDecrypt(k: AESKey, dst: Slice<number>, src: Slice<number>): void {
  loadBlock(block, src.$array, src.$offset);
  decrypt(decKeys(k), block, block);
  storeBlock(dst.$array, dst.$offset, block);
}

// ---- the host's ciphers ----

// missing has the ciphers that the host does not have.
const missing: Record<string, boolean> = /* @__PURE__ */ Object.create(null);

// hosted returns what f does with the host's crypto module and the name of
// the cipher, or null for a message that is too short (n is for hostMin) and
// for a cipher that the host does not have, for which f throws.
function hosted<T>(k: AESKey, mode: string, n: number, f: (c: any, name: string) => T): T | null {
  if (n < hostMin) return null;
  const c = hostCrypto(2 * n);
  if (c === null) return null;
  const name = "aes-" + 8 * k.key.length + "-" + mode;
  if (missing[name]) return null;
  try {
    return f(c, name);
  } catch {
    missing[name] = true;
    return null;
  }
}

// write stores b in p.
function write(p: Slice<number>, b: Uint8Array): void {
  const a: any = p.$array, o = p.$offset;
  if (a instanceof Uint8Array) a.set(b, o);
  else for (let i = 0; i < b.length; i++) a[o + i] = b[i];
}

// ---- CBC ----

// cbcEncrypt encrypts src into dst, blocks both, and leaves the last block
// in iv.
export function cbcEncrypt(k: AESKey, iv: number[], dst: Slice<number>, src: Slice<number>): void {
  const p = hostBytes(src), n = p.length;
  let out = hosted(k, "cbc", n, (c, name): Uint8Array => c.createCipheriv(name, k.key, Uint8Array.from(iv)).setAutoPadding(false).update(p));
  if (out === null) {
    const keys = encKeys(k), b = mask;
    out = newBytes(n);
    loadBlock(b, iv, 0);
    for (let i = 0; i < n; i += 16) {
      b[0] ^= word(p, i);
      b[1] ^= word(p, i + 4);
      b[2] ^= word(p, i + 8);
      b[3] ^= word(p, i + 12);
      encrypt(keys, b, b);
      storeBlock(out, i, b);
    }
  }
  write(dst, out);
  for (let i = 0; i < 16; i++) iv[i] = out[n - 16 + i];
}

// cbcDecrypt decrypts src into dst, blocks both, and leaves the last block
// of src in iv.
export function cbcDecrypt(k: AESKey, iv: number[], dst: Slice<number>, src: Slice<number>): void {
  const p = hostBytes(src), n = p.length, last = p.slice(n - 16);
  let out = hosted(k, "cbc", n, (c, name): Uint8Array => c.createDecipheriv(name, k.key, Uint8Array.from(iv)).setAutoPadding(false).update(p));
  if (out === null) {
    const keys = decKeys(k), b = block, x = mask;
    out = newBytes(n);
    loadBlock(x, iv, 0);
    for (let i = 0; i < n; i += 16) {
      loadBlock(b, p, i);
      decrypt(keys, b, b);
      for (let j = 0; j < 4; j++) b[j] ^= x[j];
      storeBlock(out, i, b);
      loadBlock(x, p, i);
    }
  }
  write(dst, out);
  for (let i = 0; i < 16; i++) iv[i] = last[i];
}

// ---- CTR ----

const counter = /* @__PURE__ */ new Int32Array(4);

// increment adds 1 to the last n words of the counter block c.
function increment(c: Int32Array, n: number): void {
  for (let i = 3; i > 3 - n; i--) if ((c[i] = c[i] + 1) !== 0) return;
}

// xorStream xors p with the key stream that starts at counter, skipping its
// first bytes, and increments the last n words of counter for each block.
function xorStream(k: AESKey, p: Uint8Array, skip: number, n: number): Uint8Array {
  const keys = encKeys(k), out = newBytes(p.length), len = p.length, b = block;
  let i = -skip;
  for (; i < len; i += 16) {
    encrypt(keys, counter, b);
    increment(counter, n);
    if (i >= 0 && i + 16 <= len) {
      putWord(out, i, word(p, i) ^ b[0]);
      putWord(out, i + 4, word(p, i + 4) ^ b[1]);
      putWord(out, i + 8, word(p, i + 8) ^ b[2]);
      putWord(out, i + 12, word(p, i + 12) ^ b[3]);
    } else {
      for (let j = Math.max(-i, 0); j < 16 && i + j < len; j++) out[i + j] = p[i + j] ^ (b[j >> 2] >>> (24 - 8 * (j & 3)));
    }
  }
  return out;
}

// ctrXOR xors src with the key stream of the counter hi<<64 | lo from byte
// offset on into dst.
export function ctrXOR(k: AESKey, dst: Slice<number>, src: S<number>, lo: bigint, hi: bigint, offset: bigint): void {
  const p = hostBytes(src), skip = Number(offset & 15n);
  if (p.length === 0) return;
  let c = ((hi << 64n) | lo) + (offset >> 4n);
  for (let i = 3; i >= 0; i--, c >>= 32n) counter[i] = Number(c & 0xffffffffn);
  const out = hosted(k, "ctr", p.length, (c, name): Uint8Array => {
    const iv = new Uint8Array(16);
    storeBlock(iv, 0, counter);
    const s = c.createCipheriv(name, k.key, iv);
    if (skip > 0) s.update(iv.subarray(0, skip));
    return s.update(p);
  });
  write(dst, out ?? xorStream(k, p, skip, 4));
}

// ---- GCM ----

// GCM's field has the coefficient of x^0 in the top bit of a block, so to
// multiply by x is to shift right. ghashTable returns the products of h with
// the 16 polynomials of 4 bits, and reduce4 has what to add for the 4 bits
// that a multiplication by x^4 shifts out.
function ghashTable(h: Int32Array): Int32Array {
  const t = newWords(64);
  let a = h[0], b = h[1], c = h[2], d = h[3];
  for (let i = 8; i > 0; i >>= 1) {
    t[4 * i] = a;
    t[4 * i + 1] = b;
    t[4 * i + 2] = c;
    t[4 * i + 3] = d;
    const carry = -(d & 1);
    d = (d >>> 1) | (c << 31);
    c = (c >>> 1) | (b << 31);
    b = (b >>> 1) | (a << 31);
    a = (a >>> 1) ^ (carry & 0xe1000000);
  }
  for (let i = 2; i < 16; i <<= 1) {
    for (let j = 4 * i + 4; j < 8 * i; j++) t[j] = t[4 * i + (j & 3)] ^ t[j - 4 * i];
  }
  return t;
}

const reduce4 = /* @__PURE__ */ Int32Array.of(
  0x00000000, 0x1c200000, 0x38400000, 0x24600000, 0x70800000, 0x6ca00000, 0x48c00000, 0x54e00000,
  0xe1000000, 0xfd200000, 0xd9400000, 0xc5600000, 0x91800000, 0x8da00000, 0xa9c00000, 0xb5e00000,
);

// multiply multiplies the block y by the polynomial of the table t.
function multiply(t: Int32Array, y: Int32Array): void {
  const r = reduce4;
  let a = 0, b = 0, c = 0, d = 0;
  for (let i = 3; i >= 0; i--) {
    const x = y[i];
    for (let s = 0; s < 32; s += 4) {
      const j = ((x >>> s) & 15) << 2, out = d & 15;
      d = ((d >>> 4) | (c << 28)) ^ t[j + 3];
      c = ((c >>> 4) | (b << 28)) ^ t[j + 2];
      b = ((b >>> 4) | (a << 28)) ^ t[j + 1];
      a = (a >>> 4) ^ r[out] ^ t[j];
    }
  }
  y[0] = a;
  y[1] = b;
  y[2] = c;
  y[3] = d;
}

// addBytes adds p, padded with zeros to whole blocks, to the hash y.
function addBytes(t: Int32Array, y: Int32Array, p: Uint8Array): void {
  let i = 0;
  for (; i + 16 <= p.length; i += 16) {
    y[0] ^= word(p, i);
    y[1] ^= word(p, i + 4);
    y[2] ^= word(p, i + 8);
    y[3] ^= word(p, i + 12);
    multiply(t, y);
  }
  if (i === p.length) return;
  for (let j = 0; i < p.length; i++, j++) y[j >> 2] ^= p[i] << (24 - 8 * (j & 3));
  multiply(t, y);
}

// addLengths adds the block of the lengths of the data and the text in
// bytes, which GCM takes in bits, to the hash y.
function addLengths(t: Int32Array, y: Int32Array, data: number, text: number): void {
  y[0] ^= data / 0x20000000;
  y[1] ^= data << 3;
  y[2] ^= text / 0x20000000;
  y[3] ^= text << 3;
  multiply(t, y);
}

// gcmStart sets counter to the block after the first one of a message with
// the nonce and returns the table of the hash key and, in mask, the first
// block encrypted, which hides the hash.
function gcmStart(k: AESKey, nonce: Uint8Array): Int32Array {
  const keys = encKeys(k);
  if (k.ghash === null) {
    encrypt(keys, block.fill(0), block);
    k.ghash = ghashTable(block);
  }
  if (nonce.length === 12) {
    for (let i = 0; i < 3; i++) counter[i] = word(nonce, 4 * i);
    counter[3] = 1;
  } else {
    counter.fill(0);
    addBytes(k.ghash, counter, nonce);
    addLengths(k.ghash, counter, 0, nonce.length);
  }
  encrypt(keys, counter, mask);
  increment(counter, 1);
  return k.ghash;
}

// gcmTag returns the tag of a message: the hash of data and text and their
// lengths, xored with mask.
function gcmTag(t: Int32Array, data: Uint8Array, text: Uint8Array): Uint8Array {
  const y = block.fill(0);
  addBytes(t, y, data);
  addBytes(t, y, text);
  addLengths(t, y, data.length, text.length);
  for (let i = 0; i < 4; i++) y[i] ^= mask[i];
  const tag = new Uint8Array(16);
  storeBlock(tag, 0, y);
  return tag;
}

// gcmWork is the number of bytes of a message for hosted. Not all hosts take
// nonces of other lengths than 12.
const gcmWork = (nonce: Uint8Array, text: Uint8Array, data: Uint8Array): number =>
  nonce.length === 12 ? 2 * text.length + data.length : 0;

// gcmSeal encrypts text into out and appends the tag, of tagSize bytes.
export function gcmSeal(k: AESKey, tagSize: number, out: Slice<number>, nonce: S<number>, text: S<number>, data: S<number>): void {
  const iv = hostBytes(nonce), p = hostBytes(text), aad = hostBytes(data);
  let tag: Uint8Array | null = null;
  let sealed = hosted(k, "gcm", gcmWork(iv, p, aad), (c, name): Uint8Array => {
    const s = c.createCipheriv(name, k.key, iv, { authTagLength: tagSize });
    if (aad.length > 0) s.setAAD(aad);
    const b = s.update(p);
    s.final();
    tag = s.getAuthTag();
    return b;
  });
  if (sealed === null) {
    const t = gcmStart(k, iv);
    sealed = xorStream(k, p, 0, 1);
    tag = gcmTag(t, aad, sealed);
  }
  write(out, sealed);
  const a = out.$array, o = out.$offset + p.length;
  for (let i = 0; i < tagSize; i++) a[o + i] = tag![i];
}

// gcmOpen decrypts text, but for the tag at its end, of tagSize bytes, into
// out, and reports whether the tag is right.
export function gcmOpen(k: AESKey, tagSize: number, out: S<number>, nonce: S<number>, text: S<number>, data: S<number>): boolean {
  const iv = hostBytes(nonce), all = hostBytes(text), aad = hostBytes(data), n = all.length - tagSize;
  const p = all.subarray(0, n), tag = all.subarray(n);
  let opened = hosted(k, "gcm", gcmWork(iv, p, aad), (c, name): Uint8Array | false => {
    const s = c.createDecipheriv(name, k.key, iv, { authTagLength: tagSize });
    s.setAuthTag(tag);
    if (aad.length > 0) s.setAAD(aad);
    const b = s.update(p);
    try {
      s.final();
      return b;
    } catch {
      return false;
    }
  });
  if (opened === null) {
    const want = gcmTag(gcmStart(k, iv), aad, p);
    let diff = 0;
    for (let i = 0; i < tagSize; i++) diff |= tag[i] ^ want[i];
    opened = diff === 0 && xorStream(k, p, 0, 1);
  }
  if (opened === false) return false;
  if (out !== null) write(out, opened);
  return true;
}
