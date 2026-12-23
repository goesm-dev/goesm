// DEFLATE and its checksums for compress/flate, hash/crc32 and hash/adler32.

import { hostBytes } from "./hash.ts";
import type { S } from "./index.ts";
import { Slice, stringToBytes } from "./index.ts";

// A HuffmanDecoder is a *huffmanDecoder of compress/flate: chunks has for the
// next 9 bits the length of the code in the lowest 4 bits and the symbol
// above them, or for longer codes 10 and the index of a table in links for
// the bits after.
interface HuffmanDecoder {
  min: number; // the length of the shortest code
  chunks: number[];
  links: S<Slice<number>>;
  linkMask: number;
}

const counts = /* @__PURE__ */ new Int32Array(16);
const codes = /* @__PURE__ */ new Int32Array(16);

// reverse returns the lowest n of 16 bits of x in the opposite order.
export function reverse(x: number, n: number): number {
  x = ((x & 0x5555) << 1) | ((x >> 1) & 0x5555);
  x = ((x & 0x3333) << 2) | ((x >> 2) & 0x3333);
  x = ((x & 0x0f0f) << 4) | ((x >> 4) & 0x0f0f);
  return (((x & 0xff) << 8) | (x >> 8)) >> (16 - n);
}

// huffmanInit is huffmanDecoder.init of compress/flate: it makes the tables of
// h for the codes with the given lengths, and reports whether they are
// complete.
export function huffmanInit(h: HuffmanDecoder, lengths: Slice<number>): boolean {
  const a = lengths.$array, o = lengths.$offset, n = lengths.$length, { chunks } = h;
  if (h.min !== 0) {
    chunks.fill(0);
    h.min = h.linkMask = 0;
    h.links = null;
  }
  counts.fill(0);
  for (let i = 0; i < n; i++) counts[a[o + i]]++;
  let min = 1, max = 15;
  while (min < 16 && counts[min] === 0) min++;
  if (min === 16) return true;
  while (counts[max] === 0) max--;
  let code = 0;
  for (let i = min; i <= max; i++) {
    code <<= 1;
    codes[i] = code;
    code += counts[i];
  }
  // As zlib, this takes a single code of one bit too.
  if (code !== 1 << max && !(code === 1 && max === 1)) return false;
  h.min = min;
  const links: Slice<number>[] = [];
  if (max > 9) {
    const size = 1 << (max - 9);
    h.linkMask = size - 1;
    for (let j = codes[10] >> 1; j < 512; j++) {
      chunks[reverse(j, 9)] = (links.length << 4) | 10;
      links.push(new Slice(new Array(size).fill(0), 0, size, size));
    }
    h.links = new Slice(links as any, 0, links.length, links.length);
  }
  for (let i = 0; i < n; i++) {
    const l = a[o + i];
    if (l === 0) continue;
    const c = (i << 4) | l, r = reverse(codes[l]++, l);
    if (l <= 9) {
      for (let j = r; j < 512; j += 1 << l) chunks[j] = c;
    } else {
      const t = links[chunks[r & 511] >> 4].$array;
      for (let j = r >> 9; j < t.length; j += 1 << (l - 9)) t[j] = c;
    }
  }
  return true;
}

// long returns the chunk of the code of more than 9 bits that b starts with,
// if c is the chunk of the first 9.
function long(h: HuffmanDecoder, c: number, b: number): number {
  const l = h.links!, t = l.$array[l.$offset + (c >>> 4)] as any as Slice<number>;
  return t.$array[t.$offset + ((b >>> 9) & h.linkMask)];
}

// Of a symbol of 257 or more, less 257: the shortest length, with the
// number of extra bits in the bits above the lowest 9. Of a distance symbol:
// the shortest distance, with that number above the lowest 15.
const lengths = /* @__PURE__ */ new Uint16Array(29);
const distances = /* @__PURE__ */ new Int32Array(30);

function makeBases(): void {
  for (let i = 0; i < 28; i++) {
    const n = i < 8 ? 0 : (i >> 2) - 1;
    lengths[i] = (n << 9) | (n === 0 ? i + 3 : ((4 + (i & 3)) << n) + 3);
  }
  lengths[28] = 258;
  for (let i = 0; i < 30; i++) {
    const n = i < 4 ? 0 : (i >> 1) - 1;
    distances[i] = (n << 15) | (n === 0 ? i + 1 : ((2 + (i & 1)) << n) + 1);
  }
}

// inflate decodes symbols of a Huffman block for the decompressor f of
// compress/flate, from the bytes in, which come next in its input, and
// returns how many it took. It stops before the symbol, or length and
// distance, that ends the block or is wrong, or for which input or room in
// the window are missing, and leaves f as huffmanBlock does before that.
export function inflate(f: any, input: Slice<number>): number {
  const p = hostBytes(input), len = p.length;
  const { dict, hl, hd } = f as { dict: any; hl: HuffmanDecoder; hd: HuffmanDecoder | null };
  const hist = hostBytes(dict.hist), size = hist.length, full = dict.full;
  if (distances[0] === 0) makeBases();
  // The next nb bits of the input are in b. Before p[i] is after the end,
  // the bits are zeros.
  const lt = hl.chunks, dt = hd === null ? lt : hd.chunks;
  let b: number = f.b | 0, nb: number = f.nb, i = 0, o: number = dict.wrPos;
  // need is how many bits Go's code has read for the last symbol decoded,
  // which can be more than its length: before each symbol for which hl is, it
  // reads as many as the shortest code has, and the end of the block.
  const { min } = hl;
  let need = 0;
  while (o < size) {
    const b0 = b, nb0 = nb, i0 = i;
    for (; nb <= 24; nb += 8) b |= (i < len ? p[i] : 0) << nb, i++;
    let c = lt[b & 511];
    if ((c & 15) > 9) c = long(hl, c, b);
    const n = c & 15, v = c >>> 4;
    let count = 0, dist = 0;
    if (n !== 0 && v < 256) {
      b = (b >>> n) | 0;
      nb -= n;
    } else if (n !== 0 && v > 256 && v < 286) {
      const l = lengths[v - 257], ln = l >>> 9;
      b = (b >>> n) | 0;
      count = (l & 511) + (b & ((1 << ln) - 1));
      b = (b >>> ln) | 0;
      nb -= n + ln;
      for (; nb <= 24; nb += 8) b |= (i < len ? p[i] : 0) << nb, i++;
      let d: number;
      if (hd === null) {
        // Codes of 5 bits, the highest first.
        d = ((b & 1) << 4) | ((b & 2) << 2) | (b & 4) | ((b & 8) >> 2) | ((b & 16) >> 4);
        b = (b >>> 5) | 0;
        nb -= 5;
      } else {
        let c = dt[b & 511];
        if ((c & 15) > 9) c = long(hd, c, b);
        const n = c & 15;
        d = n === 0 ? 30 : c >>> 4;
        b = (b >>> n) | 0;
        nb -= n;
      }
      if (d < 30) {
        for (; nb <= 24; nb += 8) b |= (i < len ? p[i] : 0) << nb, i++;
        const e = distances[d], dn = e >>> 15;
        dist = (e & 0x7fff) + (b & ((1 << dn) - 1));
        b = (b >>> dn) | 0;
        nb -= dn;
      }
      if (dist === 0 || dist > (full ? size : o) || o + count >= size) count = -1;
    } else {
      count = -1;
    }
    if (count < 0 || (i > len && (i - (nb >> 3) > len || 8 * i0 - nb0 + min > 8 * len))) {
      b = b0;
      nb = nb0;
      i = i0;
      break;
    }
    need = 8 * i0 - nb0 + min;
    if (count === 0) {
      hist[o++] = v;
      continue;
    }
    let from = o - dist;
    const end = o + count;
    if (from < 0) {
      for (from += size; o < end && from < size; ) hist[o++] = hist[from++];
      from = 0;
    }
    if (o - from >= end - o && end - o > 24) {
      hist.copyWithin(o, from, from + end - o);
      o = end;
    }
    while (o < end) hist[o++] = hist[from++];
  }
  const pos = 8 * i - nb, read = Math.max((pos + 7) >> 3, (need + 7) >> 3, 0);
  f.nb = 8 * read - pos;
  f.b = b & ((1 << f.nb) - 1);
  dict.wrPos = o;
  return read;
}

// inflateBufio calls inflate with the bytes that the *bufio.Reader r has in
// memory, and takes those that inflate did from r, as ReadByte does.
export function inflateBufio(f: any, r: any): number {
  if (r.r === r.w) return 0;
  const { buf } = r, len = r.w - r.r, n = inflate(f, new Slice(buf.$array, buf.$offset + r.r, len, len));
  if (n > 0) {
    r.r += n;
    r.lastByte = buf.$array[buf.$offset + r.r - 1];
    r.lastRuneSize = -1;
  }
  return n;
}

// inflateRest returns the last n bytes of the *bytes.Reader r.
export function inflateRest(r: any, n: number): S<number> {
  const s: S<number> = r.s;
  return s && new Slice(s.$array, s.$offset + s.$length - n, n, n);
}

// inflateRestString returns some of the first of the last n bytes of the
// *strings.Reader r.
export function inflateRestString(r: any, n: number): S<number> {
  const s: string = r.s, i = s.length - n;
  return stringToBytes(s.slice(i, i + 4096));
}

// ---- CRC-32 and Adler-32 ----

// crcTables returns the tables of a polynomial to take 8 bytes at once.
function crcTables(poly: number): Int32Array {
  const t = new Int32Array(8 * 256);
  for (let i = 0; i < 256; i++) {
    let c = i;
    for (let j = 0; j < 8; j++) c = (c >>> 1) ^ (poly & -(c & 1));
    t[i] = c;
  }
  for (let i = 256; i < t.length; i++) t[i] = t[t[i - 256] & 255] ^ (t[i - 256] >>> 8);
  return t;
}

let ieee: Int32Array | null = null;
let castagnoli: Int32Array | null = null;

function crc32(t: Int32Array, crc: number, p: S<number>): number {
  const a = hostBytes(p), end = a.length;
  let c = ~crc, i = 0;
  for (; i + 8 <= end; i += 8) {
    c ^= a[i] | (a[i + 1] << 8) | (a[i + 2] << 16) | (a[i + 3] << 24);
    c = t[1792 + (c & 255)] ^ t[1536 + ((c >>> 8) & 255)] ^ t[1280 + ((c >>> 16) & 255)] ^ t[1024 + (c >>> 24)] ^
      t[768 + a[i + 4]] ^ t[512 + a[i + 5]] ^ t[256 + a[i + 6]] ^ t[a[i + 7]];
  }
  for (; i < end; i++) c = t[(c ^ a[i]) & 255] ^ (c >>> 8);
  return ~c >>> 0;
}

export const crc32IEEE = (crc: number, p: S<number>): number => crc32((ieee ??= crcTables(0xedb88320)), crc, p);
export const crc32Castagnoli = (crc: number, p: S<number>): number => crc32((castagnoli ??= crcTables(0x82f63b78)), crc, p);

// adler32 adds p to the checksum d.
export function adler32(d: number, p: S<number>): number {
  const a = hostBytes(p), end = a.length;
  let s1 = d & 0xffff, s2 = d >>> 16, i = 0;
  while (i < end) {
    // Below 3854 bytes the sums stay below 2^31.
    const stop = Math.min(i + 3800, end);
    for (; i + 4 <= stop; i += 4) {
      s1 += a[i];
      s2 += s1;
      s1 += a[i + 1];
      s2 += s1;
      s1 += a[i + 2];
      s2 += s1;
      s1 += a[i + 3];
      s2 += s1;
    }
    for (; i < stop; i++) {
      s1 += a[i];
      s2 += s1;
    }
    s1 %= 65521;
    s2 %= 65521;
  }
  return ((s2 << 16) | s1) >>> 0;
}
