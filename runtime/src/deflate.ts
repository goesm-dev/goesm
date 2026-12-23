// The compressor of compress/flate. Its output is byte for byte that of Go's,
// whose functions these follow; what Go computes on uint64 is computed on
// int32 values here, and tables of structs are typed arrays.

import { hostBytes } from "./hash.ts";
import { reverse } from "./flate.ts";
import type { S } from "./index.ts";
import { Slice } from "./index.ts";

const maxStored = 65535; // the most bytes of a stored block
const windowSize = 32768;
const historySize = 5 * maxStored;
const bufferReset = 2 ** 31 - historySize - maxStored - 1;
const maxBlockTokens = 32768; // of levels 7 to 9
const maxInt32 = 2 ** 31 - 1;

// ---- symbols ----

const lengthCodes = /* @__PURE__ */ new Uint8Array(256);
// hashes5 is what the first byte adds to the hash of 5.
const hashes5 = /* @__PURE__ */ new Int32Array(256);

function makeTables(): void {
  for (let i = 0; i < 256; i++) {
    const k = 31 - Math.clz32(i);
    lengthCodes[i] = i < 4 ? i : i === 255 ? 28 : 4 * k - 4 + ((i >> (k - 2)) & 3);
    hashes5[i] = (Math.imul(i << 24, 0xcf) + ((i * 0x1bbcdcbb) / 256 | 0)) | 0;
  }
}

// The number of extra bits of a length code from 4 to 27 is (c >> 2) - 1, and
// that of a distance code from 2 is (c >> 1) - 1.
const lengthExtra = (c: number): number => (c < 4 || c === 28 ? 0 : (c >> 2) - 1);
const distanceExtra = (c: number): number => (c < 2 ? 0 : (c >> 1) - 1);

// Tokens are the symbols of a block: list has literals and matches, which are
// 1<<30 | (length-3)<<22 | code of the distance<<16 | distance-1.
class Tokens {
  n = 0;
  readonly list: Int32Array;
  // How often each literal, the end of the block (256) and each length code
  // (from 257) occur, and each distance code.
  readonly lits = new Int32Array(286);
  readonly dists = new Int32Array(30);

  constructor(size: number) {
    this.list = new Int32Array(size);
  }

  reset(): void {
    this.n = 0;
    this.lits.fill(0);
    this.dists.fill(0);
  }
}

// add adds the bytes of p from i to s and then a match.
function add(t: Tokens, p: Uint8Array, i: number, s: number, length: number, distance: number): void {
  const { list, lits } = t;
  let { n } = t;
  for (; i < s; i++) {
    const c = p[i];
    list[n++] = c;
    lits[c]++;
  }
  const d = distance - 1, k = 31 - Math.clz32(d), dc = d < 2 ? d : 2 * k + ((d >> (k - 1)) & 1);
  const x = (1 << 30) | (dc << 16) | d;
  while (length > 0) {
    const l = length <= 258 ? length : length > 261 ? 258 : 255;
    length -= l;
    lits[257 + lengthCodes[l - 3]]++;
    t.dists[dc]++;
    list[n++] = x | ((l - 3) << 22);
  }
  t.n = n;
}

// ---- Huffman codes ----

// A Huffman code is an Int32Array with, for each symbol, the reversed code
// << 8 | its length, or 0.

const keys = /* @__PURE__ */ new Int32Array(286);
const freqs = /* @__PURE__ */ new Int32Array(287);
const lastFreq = /* @__PURE__ */ new Int32Array(17);
const nextChar = /* @__PURE__ */ new Int32Array(17);
const nextPair = /* @__PURE__ */ new Int32Array(17);
const needed = /* @__PURE__ */ new Int32Array(17);
const leaves = /* @__PURE__ */ new Int32Array(17 * 17);
const nextCode = /* @__PURE__ */ new Int32Array(17);

// generate makes codes the code of at most max bits for the first n symbols
// with the frequencies freq.
function generate(codes: Int32Array, freq: Int32Array, n: number, max: number): void {
  let count = 0;
  for (let i = 0; i < n; i++) {
    codes[i] = 0;
    if (freq[i] !== 0) keys[count++] = (freq[i] << 10) | i;
  }
  if (count <= 2) {
    for (let i = 0; i < count; i++) codes[keys[i] & 1023] = (i << 8) | 1;
    return;
  }
  keys.subarray(0, count).sort();
  for (let i = 0; i < count; i++) freqs[i] = keys[i] >> 10;
  freqs[count] = maxInt32;
  if (max > count - 1) max = count - 1;

  // This is huffmanEncoder.bitCounts: leaves[17*i + j] is the number of
  // symbols left of the ancestor at level j of the last node at level i.
  for (let i = 1; i <= max; i++) {
    lastFreq[i] = freqs[1];
    nextChar[i] = freqs[2];
    nextPair[i] = i === 1 ? maxInt32 : freqs[0] + freqs[1];
    needed[i] = 0;
    leaves.fill(0, 17 * i, 18 * i);
    leaves[18 * i] = 2;
  }
  needed[max] = 2 * count - 4;
  for (let i = max; ;) {
    if (nextPair[i] === maxInt32 && nextChar[i] === maxInt32) {
      // Neither symbols nor pairs are left for this level.
      needed[i] = 0;
      nextPair[++i] = maxInt32;
      continue;
    }
    const prev = lastFreq[i];
    if (nextChar[i] < nextPair[i]) {
      lastFreq[i] = nextChar[i];
      nextChar[i] = freqs[++leaves[18 * i]];
    } else {
      lastFreq[i] = nextPair[i];
      for (let j = 1; j < i; j++) leaves[17 * i + j] = leaves[17 * i - 17 + j];
      needed[i - 1] = 2;
    }
    if (--needed[i] === 0) {
      if (i === max) break;
      nextPair[i + 1] = prev + lastFreq[i];
      i++;
    } else {
      while (needed[i - 1] > 0) i--;
    }
  }

  // The most frequent symbols get the shortest codes, and those of the same
  // length get them in the order of the symbols.
  let end = count;
  for (let l = 1, code = 0; l <= max; l++) {
    const c = leaves[17 * max + max - l + 1] - leaves[17 * max + max - l];
    code <<= 1;
    nextCode[l] = code;
    code += c;
    for (const from = end - c; end > from; ) codes[keys[--end] & 1023] = l;
  }
  for (let i = 0; i < n; i++) {
    const l = codes[i];
    if (l !== 0) codes[i] = (reverse(nextCode[l]++, l) << 8) | l;
  }
}

// bitLength returns how many bits the first n symbols take that occur as often
// as freq says.
function bitLength(codes: Int32Array, freq: Int32Array, n: number): number {
  let total = 0;
  for (let i = 0; i < n; i++) total += freq[i] * (codes[i] & 255);
  return total;
}

// covers reports whether codes has a code for all the first n symbols that
// occur.
function covers(codes: Int32Array, freq: Int32Array, n: number): boolean {
  for (let i = 0; i < n; i++) if (freq[i] !== 0 && codes[i] === 0) return false;
  return true;
}

let fixedLits: Int32Array | undefined, fixedDists: Int32Array;

function makeFixed(): Int32Array {
  fixedLits = new Int32Array(286);
  fixedDists = new Int32Array(30);
  for (let i = 0; i < 286; i++) {
    const l = i < 144 ? 8 : i < 256 ? 9 : i < 280 ? 7 : 8;
    fixedLits[i] = (reverse(i < 144 ? i + 48 : i < 256 ? i + 256 : i < 280 ? i - 256 : i - 88, l) << 8) | l;
  }
  for (let i = 0; i < 30; i++) fixedDists[i] = (reverse(i, 5) << 8) | 5;
  return fixedLits;
}

// oneDist is the code of the distances of a block that has none.
const oneDist = /* @__PURE__ */ Int32Array.of(1);

// ---- the compressor ----

// A Deflater is the compressor of a flate.Writer.
export class Deflater {
  // The output: whole bytes in out[:pos], and the next nbits bits in bits. The
  // calls of the writer that Go makes end at ends; what is after the last one,
  // at start, waits for more. next counts the calls that were made.
  out = new Uint8Array(512);
  pos = 0;
  bits = 0;
  nbits = 0;
  ends: number[] = [];
  next = 0;
  start = 0;
  // nbytes is how many bytes after start Go has in its buffer; the rest of the
  // bits it has in a word.
  nbytes = 0;

  // The code of the block before, which the next can use too if header is not
  // 0, but its size in bits: that block has no end yet. huffman says that it
  // has only literals.
  lits = new Int32Array(286);
  dists = new Int32Array(30);
  spare = new Int32Array(286);
  header = 0;
  huffman = false;

  readonly level: number;
  // The input: hist[from:to] is still to be compressed, and what is before it
  // is what matches can refer to.
  hist = new Uint8Array(0);
  view!: DataView;
  from = 0;
  to = 0;

  // Levels 1 to 6: the tables have positions in hist plus cur.
  cur = maxStored;
  table!: Int32Array;
  long!: Int32Array;

  lazy: Lazy | null = null;

  constructor(level: number) {
    this.level = level;
    if (lengthCodes[255] === 0) makeTables();
    if (level > 6) this.lazy = new Lazy(level);
    else if (level > 0) {
      this.table = new Int32Array(level === 2 ? 1 << 17 : level === 3 ? 1 << 17 : 1 << 15);
      this.long = new Int32Array(level < 4 ? 0 : level === 4 ? 1 << 15 : 1 << 16);
    }
  }
}

// room makes room for n more bytes of output.
function room(d: Deflater, n: number): void {
  if (d.pos + n > d.out.length) {
    const out = new Uint8Array(Math.max(d.pos + n, 2 * d.out.length));
    out.set(d.out.subarray(0, d.pos));
    d.out = out;
  }
}

// put adds the n lowest bits of b, at most 16, to the output, which has room.
function put(d: Deflater, b: number, n: number): void {
  d.bits |= b << d.nbits;
  d.nbits += n;
  if (d.nbits >= 16) {
    d.out[d.pos++] = d.bits;
    d.out[d.pos++] = d.bits >>> 8;
    d.bits >>>= 16;
    d.nbits -= 16;
  }
}

// mark finds the calls of the writer in the output added since it was last
// called. Go moves 6 bytes to its buffer once the word has 48 bits, and
// writes the buffer once it has 246 bytes.
function mark(d: Deflater): void {
  if (d.nbits >= 8) {
    d.out[d.pos++] = d.bits;
    d.bits >>>= 8;
    d.nbits -= 8;
  }
  for (;;) {
    const n = d.nbytes + 6 * Math.ceil((246 - d.nbytes) / 6);
    if (d.pos - d.start < n) break;
    d.ends.push((d.start += n));
    d.nbytes = 0;
  }
  d.nbytes += 6 * Math.trunc((d.pos - d.start - d.nbytes) / 6);
}

// flush ends the last byte and the call of the writer, if it has any bytes.
function flush(d: Deflater): void {
  mark(d);
  if (d.nbits > 0) {
    d.out[d.pos++] = d.bits;
    d.bits = d.nbits = 0;
  }
  if (d.pos > d.start) d.ends.push((d.start = d.pos));
  d.nbytes = 0;
}

// endBlock ends the last block, if it has no end yet.
function endBlock(d: Deflater): void {
  if (d.header > 0) {
    room(d, 4);
    put(d, d.lits[256] >>> 8, d.lits[256] & 255);
    d.header = 0;
  }
}

// writeStored writes a stored block with the bytes p[from:to].
function writeStored(d: Deflater, p: Uint8Array, from: number, to: number): void {
  const n = to - from;
  endBlock(d);
  room(d, n + 16);
  put(d, 0, 3);
  flush(d);
  put(d, n, 16);
  put(d, ~n & 0xffff, 16);
  flush(d);
  if (n > 0) {
    d.out.set(p.subarray(from, to), d.pos);
    d.ends.push((d.start = d.pos += n));
  }
}

// ---- the header of blocks with their own code ----

const codegenOrder = [16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15];
const codegen = /* @__PURE__ */ new Uint8Array(286 + 30 + 1);
const codegenFreq = /* @__PURE__ */ new Int32Array(19);
const codegenCodes = /* @__PURE__ */ new Int32Array(19);
let codegens = 0;

// makeHeader makes the header for the lengths of the first nl codes of lits
// and nd of dists, and returns its size in bits.
function makeHeader(lits: Int32Array, nl: number, dists: Int32Array, nd: number): number {
  codegenFreq.fill(0);
  const total = nl + nd;
  for (let i = 0; i < nl; i++) codegen[i] = lits[i];
  for (let i = 0; i < nd; i++) codegen[nl + i] = dists[i];
  // Runs of the same length become 16, 17 and 18 with a count. They are never
  // longer than what they replace.
  let o = 0;
  for (let i = 0; i < total; ) {
    const size = codegen[i];
    let count = 1;
    while (i + count < total && codegen[i + count] === size) count++;
    i += count;
    if (size !== 0) {
      codegen[o++] = size;
      codegenFreq[size]++;
      count--;
      while (count >= 3) {
        const n = Math.min(6, count);
        codegen[o++] = 16;
        codegen[o++] = n - 3;
        codegenFreq[16]++;
        count -= n;
      }
    } else {
      while (count >= 11) {
        const n = Math.min(138, count);
        codegen[o++] = 18;
        codegen[o++] = n - 11;
        codegenFreq[18]++;
        count -= n;
      }
      if (count >= 3) {
        codegen[o++] = 17;
        codegen[o++] = count - 3;
        codegenFreq[17]++;
        count = 0;
      }
    }
    for (; count > 0; count--) {
      codegen[o++] = size;
      codegenFreq[size]++;
    }
  }
  codegen[o] = 255;
  generate(codegenCodes, codegenFreq, 19, 7);
  codegens = 19;
  while (codegens > 4 && codegenFreq[codegenOrder[codegens - 1]] === 0) codegens--;
  return 17 + 3 * codegens + bitLength(codegenCodes, codegenFreq, 19) + codegenFreq[16] * 2 + codegenFreq[17] * 3 + codegenFreq[18] * 7;
}

// writeHeader writes the header that makeHeader made.
function writeHeader(d: Deflater, nl: number, nd: number): void {
  put(d, 4 | ((nl - 257) << 3) | ((nd - 1) << 8), 13);
  put(d, codegens - 4, 4);
  for (let i = 0; i < codegens; i++) put(d, codegenCodes[codegenOrder[i]] & 255, 3);
  for (let i = 0; codegen[i] !== 255; ) {
    const c = codegen[i++], h = codegenCodes[c];
    put(d, h >>> 8, h & 255);
    if (c > 15) put(d, codegen[i++], c === 16 ? 2 : c === 17 ? 3 : 7);
  }
}

// ---- blocks ----

// writeTokens writes the symbols of t, and the end of the block if end.
function writeTokens(d: Deflater, t: Tokens, lits: Int32Array, dists: Int32Array, end: boolean): void {
  const { list, n } = t, { out } = d;
  let { pos, bits, nbits } = d;
  for (let i = 0; i < n; i++) {
    const x = list[i];
    if (x < 256) {
      const c = lits[x];
      bits |= (c >>> 8) << nbits;
      nbits += c & 255;
      if (nbits >= 16) {
        out[pos] = bits;
        out[pos + 1] = bits >>> 8;
        pos += 2;
        bits >>>= 16;
        nbits -= 16;
      }
      continue;
    }
    const l = (x >>> 22) & 255, lc = lengthCodes[l], c = lits[257 + lc];
    bits |= (c >>> 8) << nbits;
    nbits += c & 255;
    if (nbits >= 16) {
      out[pos] = bits;
      out[pos + 1] = bits >>> 8;
      pos += 2;
      bits >>>= 16;
      nbits -= 16;
    }
    if (lc >= 8 && lc < 28) {
      const n = (lc >> 2) - 1;
      bits |= (l & ((1 << n) - 1)) << nbits;
      nbits += n;
      if (nbits >= 16) {
        out[pos] = bits;
        out[pos + 1] = bits >>> 8;
        pos += 2;
        bits >>>= 16;
        nbits -= 16;
      }
    }
    const dc = (x >>> 16) & 31, e = dists[dc];
    bits |= (e >>> 8) << nbits;
    nbits += e & 255;
    if (nbits >= 16) {
      out[pos] = bits;
      out[pos + 1] = bits >>> 8;
      pos += 2;
      bits >>>= 16;
      nbits -= 16;
    }
    if (dc >= 4) {
      const n = (dc >> 1) - 1;
      bits |= (x & ((1 << n) - 1)) << nbits;
      nbits += n;
      if (nbits >= 16) {
        out[pos] = bits;
        out[pos + 1] = bits >>> 8;
        pos += 2;
        bits >>>= 16;
        nbits -= 16;
      }
    }
  }
  d.pos = pos;
  d.bits = bits;
  d.nbits = nbits;
  if (end) put(d, lits[256] >>> 8, lits[256] & 255);
  mark(d);
}

const f32 = Math.fround;
const float = /* @__PURE__ */ new Float32Array(1);
const floatBits = /* @__PURE__ */ new Int32Array(float.buffer);

// cost returns the estimate of the bits that a symbol takes with a frequency
// of n among 1/inverse.
function cost(n: number, inverse: number): number {
  float[0] = n * inverse;
  let log = ((floatBits[0] >> 23) & 255) - 128;
  floatBits[0] = (floatBits[0] & 0x7fffff) | (127 << 23);
  const u = float[0];
  log = f32(log + f32(f32(f32(f32(f32(-0.34484843) * u) + f32(2.02466578)) * u) - f32(0.67487759)));
  return f32(Math.min(15, Math.max(1, -log)) * n);
}

// estimate is tokens.EstimatedBits for n tokens.
function estimate(t: Tokens, n: number, extra: number): number {
  let sum = 0, matches = 0, inverse = f32(1 / f32(n));
  for (let i = 0; i < 256; i++) if (t.lits[i] > 0) sum = f32(sum + cost(t.lits[i], inverse));
  sum = f32(sum + 15);
  for (let i = 257; i < 286; i++) {
    if (t.lits[i] > 0) {
      sum = f32(sum + cost(t.lits[i], inverse));
      matches += t.lits[i];
    }
  }
  if (matches > 0) {
    inverse = f32(1 / f32(matches));
    for (let i = 0; i < 30; i++) if (t.dists[i] > 0) sum = f32(sum + cost(t.dists[i], inverse));
  }
  return Math.trunc(sum) + extra;
}

// writeBlock writes t, which stands for the bytes hist[from:to], with the code
// of the last block, its own, or that of fixed blocks, or stores the bytes,
// whichever is the smallest. It ends the block if sync, and resets t. This is
// writeBlockDynamic. from is negative if the bytes are not in hist any more.
function writeBlock(d: Deflater, t: Tokens, from: number, to: number, sync: boolean): void {
  const { lits, dists } = t, n = t.n + (sync ? 1 : 0), penalty = d.level < 7 ? 7 : 8;
  lits[256] = 1;
  if (d.header > 0 && (d.huffman || !covers(d.dists, dists, 30) || !covers(d.lits, lits, 286))) endBlock(d);
  d.huffman = false;
  let nl = 286, nd = 30;
  while (lits[nl - 1] === 0) nl--;
  while (nd > 0 && dists[nd - 1] === 0) nd--;
  let extra = 0;
  for (let i = 0; i < 29; i++) extra += lits[257 + i] * lengthExtra(i);
  for (let i = 0; i < nd; i++) extra += dists[i] * distanceExtra(i);
  // A block with its own code has at least one distance code.
  if (nd === 0) nd = dists[0] = 1;
  const stored = from >= 0 && to - from <= maxStored ? 8 * (to - from + 5) : Infinity;
  // Go does not count the extra bits of its own code if it can't store.
  const counted = stored === Infinity && d.header === 0 ? 0 : extra;
  const fixed = (): number => {
    const l = fixedLits ?? makeFixed();
    return 3 + bitLength(l, lits, 286) + bitLength(fixedDists, dists, 30);
  };
  const small = n < 250;
  let size = 0, own = 0, way = 0; // 0: with the code in d, 1: fixed, 2: stored
  if (d.header > 0) {
    size = d.header + estimate(t, n, extra);
    size += (d.lits[256] & 255) + (size >> penalty);
    const reuse = bitLength(d.lits, lits, 286) + bitLength(d.dists, dists, 30) + extra;
    if (size < reuse) endBlock(d);
    else size = reuse;
    if (small) {
      const f = fixed() + extra + 7;
      if (f < size) way = stored <= size ? 2 : 1;
    }
    if (way === 0 && stored <= size) way = 2;
  }
  if (way === 0 && d.header === 0) {
    generate(d.lits, lits, 286, 15);
    generate(d.dists, dists, 30, 15);
    own = makeHeader(d.lits, nl, d.dists, nd);
    size = own + bitLength(d.lits, lits, 286) + bitLength(d.dists, dists, 30) + counted;
    if (small) {
      const f = fixed() + counted;
      if (f <= size) way = stored <= f ? 2 : 1;
    }
    if (way === 0 && stored <= size) way = 2;
  }
  if (way === 2) writeStored(d, d.hist, from, to);
  else {
    room(d, ((size + extra) >> 3) + 64);
    if (way === 1) {
      endBlock(d);
      room(d, (fixed() + extra) / 8 + 16);
      put(d, 2, 3);
      writeTokens(d, t, fixedLits!, fixedDists, true);
    } else {
      if (own > 0) {
        writeHeader(d, nl, nd);
        d.header = own;
      }
      writeTokens(d, t, d.lits, d.dists, sync);
      if (sync) d.header = 0;
    }
  }
  t.reset();
}

const counts = /* @__PURE__ */ new Int32Array(286);

// writeHuffman writes hist[from:to] as literals only, or stores it if that is
// not much larger. It ends the block if sync. This is writeBlockHuff.
function writeHuffman(d: Deflater, from: number, to: number, sync: boolean): void {
  const { hist } = d, n = to - from;
  counts.fill(0);
  for (let i = from; i < to; i++) counts[hist[i]]++;
  if (n > 1024) {
    // Don't try if all bytes occur about equally often.
    let sum = 0;
    for (let i = 0; i < 256 && sum < 2 * n; i++) sum += (counts[i] - n / 256) ** 2;
    if (sum < 2 * n) return writeStored(d, hist, from, to);
  }
  counts[256] = 1;
  generate(d.spare, counts, 257, 15);
  let size = bitLength(d.spare, counts, 257) + (d.header || 70 * 8);
  size += size >> (d.level < 0 ? 10 : 7);
  if (8 * (n + 5) <= size) return writeStored(d, hist, from, to);
  if (d.header > 0 && !(covers(d.lits, counts, 256) && bitLength(d.lits, counts, 256) <= size)) endBlock(d);
  room(d, 2 * n + 400);
  if (d.header === 0) {
    const lits = d.spare;
    d.spare = d.lits;
    d.lits = lits;
    d.header = makeHeader(lits, 257, oneDist, 1);
    d.huffman = true;
    writeHeader(d, 257, 1);
  }
  mark(d);
  // Go adds three literals at a time. Before, it moves all whole bytes of the
  // word to its buffer, and writes that once it has 246 bytes.
  const { out, lits } = d;
  let { pos, bits, nbits, start } = d, i = from;
  for (; i < to - 3; i += 3) {
    const whole = pos + (nbits >> 3);
    d.nbytes = whole - start;
    if (d.nbytes >= 246) {
      d.ends.push((start = whole));
      d.nbytes = 0;
    }
    for (let j = 0; j < 3; j++) {
      const c = lits[hist[i + j]];
      bits |= (c >>> 8) << nbits;
      nbits += c & 255;
      if (nbits >= 16) {
        out[pos] = bits;
        out[pos + 1] = bits >>> 8;
        pos += 2;
        bits >>>= 16;
        nbits -= 16;
      }
    }
  }
  d.pos = pos;
  d.bits = bits;
  d.nbits = nbits;
  d.start = start;
  for (; i < to; i++) put(d, lits[hist[i]] >>> 8, lits[hist[i]] & 255);
  if (sync) {
    endBlock(d);
    d.huffman = false;
  }
  mark(d);
}

// ---- levels 1 to 6 ----

// The hashes of the 4, 5 and 7 bytes of which lo has the first 4, less the
// shift: Go multiplies them, at the end of a uint64, by a prime.
const hash4 = (lo: number): number => Math.imul(lo, 0x9e3779b1);
const hash5 = (lo: number, b4: number): number => (Math.imul((lo >>> 8) | (b4 << 24), 0x1bbcdcbb) + hashes5[lo & 255]) | 0;

// The prime of hash7 is 0xcf1bbc<<32 | 0xdcbfa563, and the last term the high
// half of the product of the low halves, for which 0xdcbfa563 is taken as
// 1<<32 - 591420061: no sum or product here needs more than 53 bits.
function hash7(lo: number, hi: number): number {
  const m = lo & 0xffffff;
  const low = m === 0 ? 0 : ~((m * 591420061 * 2 ** -24) | 0);
  return (Math.imul(lo << 8, 0xcf1bbd) + Math.imul((hi << 8) | (lo >>> 24), 0xdcbfa563) + low) | 0;
}

// matchLen returns how many bytes from s to end are the same as those from t.
function matchLen(v: DataView, s: number, t: number, end: number): number {
  const from = s;
  for (; s + 4 <= end; s += 4, t += 4) {
    const x = v.getInt32(s, true) ^ v.getInt32(t, true);
    if (x !== 0) return s - from + ((31 - Math.clz32(x & -x)) >> 3);
  }
  while (s < end && v.getUint8(s) === v.getUint8(t)) s++, t++;
  return s - from;
}

// back returns how many bytes before s, but not before from, are the same as
// those before t.
function back(p: Uint8Array, s: number, t: number, from: number): number {
  let n = 0;
  while (t - n > 0 && s - n > from && p[t - n - 1] === p[s - n - 1]) n++;
  return n;
}

// tokens has the symbols of the block of levels 1 to 6 that is being made.
let tokens: Tokens | undefined;

// encode adds the symbols of hist[from:to] to t, and moves from to to.
function encode(d: Deflater, t: Tokens): void {
  if (d.cur >= bufferReset) rebase(d);
  const { from, to } = d;
  d.from = to;
  // Short input is hashed with the next.
  if (to - from < 13) t.n = to - from;
  else {
    const i = d.level === 1 ? encode1(d, t, from, to) : d.level === 2 ? encode2(d, t, from, to) :
      d.level === 3 ? encode3(d, t, from, to) : d.level === 4 ? encode4(d, t, from, to) : encode56(d, t, from, to, d.level === 6);
    // Without a match, no symbols are needed.
    if (t.n > 0) add(t, d.hist, i, to, 0, 1);
  }
}

// rebase makes the positions in the tables small again.
function rebase(d: Deflater): void {
  const { cur, from } = d, min = cur + from - windowSize;
  for (const t of [d.table, d.long]) {
    for (let i = 0; i < t.length; i++) t[i] = from === 0 || t[i] <= min ? 0 : t[i] - cur + windowSize;
  }
  d.cur = windowSize;
}

// The functions below add matches in p[s:end] and the literals before them, and
// return where the literals after the last match start.

function encode1(d: Deflater, tk: Tokens, s: number, end: number): number {
  const { hist: p, view: v, table, cur } = d, limit = end - 11;
  let emit = s;
  for (;;) {
    let next = s, t = 0;
    for (;;) {
      let lo = v.getInt32(s, true), h = hash5(lo, p[s + 4]) >>> 17;
      let c = table[h];
      next = s + 2 + ((s - emit) >> 5);
      if (next > limit) return emit;
      table[h] = s + cur;
      const now = v.getInt32(next, true);
      h = hash5(now, p[next + 4]) >>> 17;
      t = c - cur;
      if (s - t < windowSize && lo === v.getInt32(t, true)) {
        table[h] = next + cur;
        break;
      }
      lo = now;
      s = next++;
      c = table[h];
      table[h] = s + cur;
      t = c - cur;
      if (s - t < windowSize && lo === v.getInt32(t, true)) {
        // As in Go, this is the hash of s.
        table[h] = next + cur;
        break;
      }
      s = next;
    }
    for (;;) {
      let l = matchLen(v, s + 4, t + 4, end) + 4;
      const n = back(p, s, t, emit);
      s -= n;
      t -= n;
      l += n;
      add(tk, p, emit, s, l, s - t);
      emit = s += l;
      if (next >= s) s = next + 1;
      if (s >= limit) {
        if (s + l + 8 < end) table[hash5(v.getInt32(s, true), p[s + 4]) >>> 17] = s + cur;
        return emit;
      }
      table[hash5(v.getInt32(s - 2, true), p[s + 2]) >>> 17] = s - 2 + cur;
      const lo = v.getInt32(s, true), h = hash5(lo, p[s + 4]) >>> 17;
      t = table[h] - cur;
      table[h] = s + cur;
      if (s - t > windowSize || lo !== v.getInt32(t, true)) {
        s++;
        break;
      }
    }
  }
}

function encode2(d: Deflater, tk: Tokens, s: number, end: number): number {
  const { hist: p, view: v, table, cur } = d, limit = end - 11;
  let emit = s;
  for (;;) {
    let next = s, t = 0;
    for (;;) {
      s = next;
      let lo = v.getInt32(s, true), h = hash5(lo, p[s + 4]) >>> 15;
      next = s + 2 + ((s - emit) >> 5);
      if (next > limit) return emit;
      t = table[h] - cur;
      table[h] = s + cur;
      const now = v.getInt32(next, true);
      h = hash5(now, p[next + 4]) >>> 15;
      if (s - t < windowSize && lo === v.getInt32(t, true)) {
        table[h] = next + cur;
        break;
      }
      lo = now;
      s = next++;
      t = table[h] - cur;
      table[h] = s + cur;
      if (s - t < windowSize && lo === v.getInt32(t, true)) break;
    }
    for (;;) {
      let l = matchLen(v, s + 4, t + 4, end) + 4;
      const n = back(p, s, t, emit);
      s -= n;
      t -= n;
      l += n;
      add(tk, p, emit, s, l, s - t);
      emit = s += l;
      if (next >= s) s = next + 1;
      if (s >= limit) {
        if (s + l + 8 < end) table[hash5(v.getInt32(s, true), p[s + 4]) >>> 15] = s + cur;
        return emit;
      }
      for (let i = s - l + 2; i < s - 5; i += 7) {
        table[hash5(v.getInt32(i, true), p[i + 4]) >>> 15] = i + cur;
        table[hash5(v.getInt32(i + 2, true), p[i + 6]) >>> 15] = i + 2 + cur;
        // Go has only 4 bytes left for this one.
        table[hash5(v.getInt32(i + 4, true), 0) >>> 15] = i + 4 + cur;
      }
      for (let i = s - 2; i < s; i++) table[hash5(v.getInt32(i, true), p[i + 4]) >>> 15] = i + cur;
      const lo = v.getInt32(s, true), h = hash5(lo, p[s + 4]) >>> 15;
      t = table[h] - cur;
      table[h] = s + cur;
      if (s - t > windowSize || lo !== v.getInt32(t, true)) {
        s++;
        break;
      }
    }
  }
}

function encode3(d: Deflater, tk: Tokens, s: number, end: number): number {
  // table has two positions for each hash, the last one first.
  const { hist: p, view: v, table, cur } = d, limit = end - 11;
  let emit = s;
  for (;;) {
    let next = s, t = 0;
    for (;;) {
      s = next;
      const lo = v.getInt32(s, true), h = (hash5(lo, p[s + 4]) >>> 16) << 1;
      next = s + 1 + ((s - emit) >> 7);
      if (next > limit) return emit;
      const a = table[h] - cur, b = table[h + 1] - cur, min = s - (windowSize - 4);
      table[h + 1] = table[h];
      table[h] = s + cur;
      t = a;
      if (a < min) continue;
      if (lo === v.getInt32(a, true)) {
        if (b >= min && lo === v.getInt32(b, true) && matchLen(v, s + 4, b + 4, end) > matchLen(v, s + 4, a + 4, end)) t = b;
        break;
      }
      t = b;
      if (b > min && lo === v.getInt32(b, true)) break;
    }
    for (;;) {
      let l = matchLen(v, s + 4, t + 4, end) + 4;
      const n = back(p, s, t, emit);
      s -= n;
      t -= n;
      l += n;
      add(tk, p, emit, s, l, s - t);
      emit = s += l;
      if (next >= s) s = next + 1;
      if (s >= limit) {
        t += l;
        if (t + 8 < end && t > 0) put3(d, t);
        return emit;
      }
      for (let i = s - l + 2; i < s - 5; i += 6) put3(d, i);
      put3(d, s - 2);
      put3(d, s - 1);
      const lo = v.getInt32(s, true), h = (hash5(lo, p[s + 4]) >>> 16) << 1;
      const a = table[h] - cur, b = table[h + 1] - cur, min = s - (windowSize - 4);
      table[h + 1] = table[h];
      table[h] = s + cur;
      if (a > min) {
        t = a;
        if (lo === v.getInt32(a, true)) continue;
        t = b;
        if (b > min && lo === v.getInt32(b, true)) continue;
      }
      s++;
      break;
    }
  }
}

// put3 adds the position i to the table of level 3.
function put3(d: Deflater, i: number): void {
  const { table } = d, h = (hash5(d.view.getInt32(i, true), d.hist[i + 4]) >>> 16) << 1;
  table[h + 1] = table[h];
  table[h] = i + d.cur;
}

function encode4(d: Deflater, tk: Tokens, s: number, end: number): number {
  const { hist: p, view: v, table, long, cur } = d, limit = end - 11;
  let emit = s;
  for (;;) {
    let next = s, t = 0;
    for (;;) {
      s = next;
      const lo = v.getInt32(s, true), hs = hash4(lo) >>> 17, hl = hash7(lo, v.getInt32(s + 4, true)) >>> 17;
      next = s + 1 + ((s - emit) >> 6);
      if (next > limit) return emit;
      const c = table[hs] - cur;
      t = long[hl] - cur;
      table[hs] = long[hl] = s + cur;
      if (s - t < windowSize && lo === v.getInt32(t, true)) break;
      t = c;
      if (s - t < windowSize && lo === v.getInt32(t, true)) {
        // A long match at the next position can be better.
        const lo = v.getInt32(next, true), o = long[hash7(lo, v.getInt32(next + 4, true)) >>> 17] - cur;
        if (next - o < windowSize && lo === v.getInt32(o, true)) {
          // Go compares with next-o here, not with o.
          const l = matchLen(v, s + 4, t + 4, end), x = next - o + 4;
          if (matchLen(v, next + 4, x, end) > l) {
            s = next;
            t = o;
          }
        }
        break;
      }
    }
    let l = matchLen(v, s + 4, t + 4, end) + 4;
    const n = back(p, s, t, emit);
    s -= n;
    t -= n;
    l += n;
    add(tk, p, emit, s, l, s - t);
    emit = s += l;
    if (next >= s) s = next + 1;
    if (s >= limit) {
      if (s + 8 < end) {
        const lo = v.getInt32(s, true);
        table[hash4(lo) >>> 17] = long[hash7(lo, v.getInt32(s + 4, true)) >>> 17] = s + cur;
      }
      return emit;
    }
    for (let i = next; i < s - 1; i += 3) {
      long[hash7(v.getInt32(i, true), v.getInt32(i + 4, true)) >>> 17] = i + cur;
      const lo = v.getInt32(i + 1, true);
      table[hash4(lo) >>> 17] = long[hash7(lo, v.getInt32(i + 5, true)) >>> 17] = i + 1 + cur;
    }
    const lo = v.getInt32(s - 1, true);
    table[hash4(lo) >>> 17] = long[hash7(lo, v.getInt32(s + 3, true)) >>> 17] = s - 1 + cur;
  }
}

// encode56 is levels 5 and 6. Level 6 also tries the distance of the last
// match, tries both candidates at the end of a match, and hashes more.
function encode56(d: Deflater, tk: Tokens, s: number, end: number, six: boolean): number {
  // long has two positions for each hash, the last one first.
  const { hist: p, view: v, table, long, cur } = d, limit = end - 11, skip = six ? 7 : 6;
  let emit = s, repeat = 1;
  for (;;) {
    let next = s, l = 0, t = 0;
    for (;;) {
      s = next;
      const lo = v.getInt32(s, true), hs = hash4(lo) >>> 17, hl = (hash7(lo, v.getInt32(s + 4, true)) >>> 17) << 1;
      next = s + 1 + ((s - emit) >> skip);
      if (next > limit) return emit;
      const c = table[hs] - cur, a = long[hl] - cur, b = long[hl + 1] - cur;
      table[hs] = s + cur;
      long[hl + 1] = long[hl];
      long[hl] = s + cur;
      if (s - a < windowSize) {
        if (lo === v.getInt32(a, true)) {
          t = a;
          put56(d, next);
          if (s - b < windowSize && lo === v.getInt32(b, true)) {
            l = limited(v, s, a, end);
            const m = limited(v, s, b, end);
            if (m > l) {
              t = b;
              l = m;
            }
          }
          break;
        }
        if (s - b < windowSize && lo === v.getInt32(b, true)) {
          t = b;
          put56(d, next);
          break;
        }
      }
      if (s - c < windowSize && lo === v.getInt32(c, true)) {
        t = c;
        l = limited(v, s, c, end);
        const lo = v.getInt32(next, true), hl = (hash7(lo, v.getInt32(next + 4, true)) >>> 17) << 1;
        const a = long[hl] - cur, b = long[hl + 1] - cur;
        put56(d, next);
        if (six) {
          const r = s + 1 - repeat;
          if (v.getInt32(r, true) === v.getInt32(s + 1, true)) {
            const m = limited(v, s + 1, r, end);
            if (m > l) {
              t = r;
              l = m;
              s++;
              break;
            }
          }
        }
        // A long match at the next position can be better.
        if (next - a < windowSize) {
          let at = s;
          if (lo === v.getInt32(a, true)) {
            const m = limited(v, next, a, end);
            if (m > l) {
              t = a;
              l = m;
              at = next;
            }
          }
          if ((six || at === s) && next - b < windowSize && lo === v.getInt32(b, true)) {
            const m = limited(v, next, b, end);
            if (m > l) {
              t = b;
              l = m;
              at = next;
            }
          }
          s = at;
        }
        break;
      }
    }
    if (l === 0) l = matchLen(v, s + 4, t + 4, end) + 4;
    else if (l === 258) l += matchLen(v, s + l, t + l, end);

    // What matches at the end of the match can match before it too, for longer,
    // if up to 2 bytes at the start may differ.
    const e = s + l;
    if (e < limit && (six || l < 30)) {
      const h = (hash7(v.getInt32(e, true), v.getInt32(e + 4, true)) >>> 17) << 1, from = s + 2;
      for (let i = h; i < h + (six ? 2 : 1); i++) {
        const c = long[i] - cur - l + 2;
        if (from - c >= windowSize) break;
        if (c >= 0 && c < from) {
          const m = matchLen(v, from, c, end);
          if (m > l) {
            t = c;
            l = m;
            s = from;
          }
        }
      }
    }
    const n = back(p, s, t, emit);
    s -= n;
    t -= n;
    l += n;
    add(tk, p, emit, s, l, s - t);
    repeat = s - t;
    emit = s += l;
    if (next >= s) s = next + 1;
    if (six) {
      const last = s >= limit ? end - 8 : s - 1;
      for (let i = next + 1; i < last; i += 2) {
        put56(d, i);
        if (s < limit) putLong(d, i + 1);
      }
      if (s >= limit) return emit;
    } else {
      if (s >= limit) return emit;
      let i = s - l + 1;
      if (i < s - 1) {
        put56(d, i);
        putLong(d, i + 1);
        table[hash4(v.getInt32(i + 2, true)) >>> 17] = i + 2 + cur;
        for (i += 4; i < s - 1; i += 3) {
          putLong(d, i);
          table[hash4(v.getInt32(i + 1, true)) >>> 17] = i + 1 + cur;
        }
      }
      put56(d, s - 1);
    }
  }
}

// limited is matchLen for 4 bytes that match at s and t, and up to 254 more.
function limited(v: DataView, s: number, t: number, end: number): number {
  return matchLen(v, s + 4, t + 4, Math.min(s + 258, end)) + 4;
}

// put56 adds the position i to both tables of levels 5 and 6, and putLong only
// to the one for 7 bytes.
function put56(d: Deflater, i: number): void {
  d.table[hash4(d.view.getInt32(i, true)) >>> 17] = i + d.cur;
  putLong(d, i);
}

function putLong(d: Deflater, i: number): void {
  const { long, view } = d, h = (hash7(view.getInt32(i, true), view.getInt32(i + 4, true)) >>> 17) << 1;
  long[h + 1] = long[h];
  long[h] = i + d.cur;
}

// ---- levels 7 to 9 ----

// Lazy is the state of levels 7 to 9, which look at the next positions too
// before they take a match.
class Lazy {
  readonly lazy: number; // don't look for a better match than one of this length
  readonly nice: number; // stop at a match of this length
  readonly chain: number; // how many positions to try
  readonly tokens = new Tokens(maxBlockTokens);
  // head has for each hash the last position with it plus offset, and prev for
  // each position in the window the one before with the same hash.
  readonly head = new Int32Array(1 << 17);
  readonly prev = new Int32Array(windowSize);
  readonly lits = new Int32Array(256); // a code for the input, for level 9
  offset = 1;
  index = 0;
  last = -1; // the last position with the hash of index, plus offset
  limit = 0; // positions from here on are not hashed
  length = 3;
  distance = 0;
  literals = 0; // how many there were since the last match
  pending = false; // whether the byte before index is not in tokens yet
  block = 0; // where the block starts

  constructor(level: number) {
    this.lazy = level === 7 ? 12 : level === 8 ? 30 : 258;
    this.nice = level === 7 ? 16 : level === 8 ? 40 : 258;
    this.chain = level === 7 ? 24 : level === 8 ? 64 : 1024;
  }
}

// hash adds the position i of the window to the chain of its hash, and returns
// the last one with the same hash, plus offset.
function hash(d: Deflater, z: Lazy, i: number): number {
  const h = hash4(d.view.getInt32(i, true)) >>> 15, last = z.head[h];
  z.prev[i & (windowSize - 1)] = last;
  z.head[h] = i + z.offset;
  return last;
}

// literal adds the byte at i, and writes the block if it is full.
function literal(d: Deflater, z: Lazy, i: number, sync: boolean): void {
  const c = d.hist[i], t = z.tokens;
  t.list[t.n++] = c;
  t.lits[c]++;
  if (t.n === maxBlockTokens) endLazy(d, z, sync);
}

// endLazy writes the block up to index.
function endLazy(d: Deflater, z: Lazy, sync: boolean): void {
  writeBlock(d, z.tokens, z.block <= z.index ? z.block : -1, z.index, sync);
  z.block = z.index;
}

let found = 0; // the distance of the match that findMatch found

// findMatch returns the length of the longest match for the bytes from pos,
// of which there are ahead, in the chain that starts at i, or 3 for none.
function findMatch(d: Deflater, z: Lazy, pos: number, i: number, ahead: number): number {
  const { hist: p, view: v } = d, { prev, offset, lits, chain } = z;
  const look = Math.min(ahead, 258), nice = Math.min(z.nice, look), min = Math.max(pos - windowSize, 0);
  let length = 3, last = p[pos + 3], best = 4;
  for (let tries = chain; tries > 0; tries--) {
    if (last === p[i + length]) {
      const n = matchLen(v, pos, i, pos + look);
      if (n > length) {
        let gain = best + 1;
        if (chain >= 100) {
          // How many bits the match saves, for the code in lits. As in Go, the
          // code is that of a distance one longer.
          const x = pos - i, k = 31 - Math.clz32(x);
          gain = -3 - lengthExtra(lengthCodes[n - 3]) - (x < 4 ? 0 : x === windowSize ? 6 : k - 1);
          for (let j = pos; j < pos + n; j++) gain += Math.max(1, lits[p[j]] & 255);
        }
        if (gain > best) {
          best = gain;
          length = n;
          found = pos - i;
          if (n >= nice) break;
          last = p[pos + n];
        }
      }
    }
    if (i <= min) break;
    i = prev[i & (windowSize - 1)] - offset;
    if (i < min) break;
  }
  return length;
}

// deflateLazy adds what it can to the tokens, all if sync.
function deflateLazy(d: Deflater, z: Lazy, sync: boolean): void {
  const { hist: p, view: v } = d, { tokens: t } = z, { to } = d;
  if (to - z.index < 262 && !sync) return;
  if (to !== z.index && z.chain > 100) {
    counts.fill(0);
    for (let i = z.index, end = Math.min(to, i + maxBlockTokens); i < end; i++) counts[p[i]]++;
    generate(z.lits, counts, 256, 15);
  }
  z.limit = to - 3;
  for (;;) {
    const ahead = to - z.index;
    if (ahead < 262) {
      if (!sync) return;
      if (ahead === 0) {
        if (z.pending) {
          // The block can't get full here: it is written below.
          const c = p[z.index - 1];
          t.list[t.n++] = c;
          t.lits[c]++;
          z.pending = false;
        }
        if (t.n > 0) endLazy(d, z, sync);
        return;
      }
    }
    if (z.index < z.limit) z.last = hash(d, z, z.index);
    let length = z.length, distance = z.distance;
    z.length = 3;
    z.distance = 0;
    const i = z.last - z.offset;
    if (i >= Math.max(z.index - windowSize, 0) && ahead > length && length < z.lazy) {
      z.length = findMatch(d, z, z.index, i, ahead);
      if (z.length > 3) z.distance = found;
    }

    if (length >= 4 && z.length <= length) {
      // The match at the byte before is not worse: take it, or a longer one
      // that begins up to 2 bytes later and is found by its end.
      const at = z.index - 1;
      if (length < 256 && at + length < z.limit) {
        const h = hash4(v.getInt32(at + length, true)) >>> 15, c = z.head[h] - z.offset - length;
        if (at - c !== distance && c > Math.max(z.index - windowSize, 0) + 2) {
          const l = matchLen(v, at + 2, c + 2, at + Math.min(ahead, 260));
          if (l > length) {
            length = l;
            distance = at - c;
            for (let i = 1; i >= 0; i--) {
              if (length >= 258 || p[at + i] !== p[c + i]) {
                for (let j = 0; j <= i; j++) {
                  literal(d, z, at + j, sync);
                  z.index++;
                  if (z.index < z.limit) z.last = hash(d, z, z.index);
                }
                break;
              }
              length++;
            }
          }
        }
      }
      add(t, p, 0, 0, length, distance);
      const next = z.index + length - 1;
      for (let i = Math.min(z.index + 1, z.limit), end = Math.min(next, z.limit); i < end; i++) hash(d, z, i);
      z.index = next;
      z.pending = false;
      z.length = 3;
      if (t.n === maxBlockTokens) endLazy(d, z, sync);
      z.literals = 0;
      continue;
    }
    if (z.length >= 4) z.literals = 0;
    if (!z.pending) {
      z.index++;
      z.pending = true;
      continue;
    }
    z.literals = (z.literals + 1) & 0xffff;
    literal(d, z, z.index - 1, sync);
    z.index++;
    // After many literals, look only at some positions.
    let skip = z.literals - z.chain;
    if (skip > 0) {
      for (skip = 1 + (skip >> 6); skip > 0 && z.index < to - 1; skip--) {
        literal(d, z, z.index - 1, sync);
        if (z.index < z.limit) z.last = hash(d, z, z.index);
        z.index++;
      }
      literal(d, z, z.index - 1, sync);
      z.pending = false;
    }
  }
}

// ---- flate.Writer ----

// step compresses the input that d has, if it is as much as the level takes
// at once or if sync.
function step(d: Deflater, sync: boolean): void {
  const { level, from, to, hist } = d, n = to - from;
  if (d.lazy !== null) return deflateLazy(d, d.lazy, sync);
  if (n === 0 || (n < full(d) && !sync)) return;
  if (level === 0) writeStored(d, hist, from, to);
  else if (level < 0) writeHuffman(d, from, to, sync);
  else if (n < 128) {
    if (n <= 32) writeStored(d, hist, from, to);
    else writeHuffman(d, from, to, true);
    return forget(d);
  } else {
    const t = (tokens ??= new Tokens(maxStored + 1));
    encode(d, t);
    if (t.n === 0) writeStored(d, hist, from, to);
    else if (t.n > n - (n >> 4)) writeHuffman(d, from, to, sync);
    else return writeBlock(d, t, from, to, sync);
    if (t.n > 0) t.reset();
    return;
  }
  d.to = 0;
}

// full returns how much input d takes at once.
const full = (d: Deflater): number => (d.level < 0 ? windowSize : d.lazy === null ? maxStored : 2 * windowSize);

// forget makes levels 1 to 6 not refer to the input so far, by making all
// positions in the tables too far away.
function forget(d: Deflater): void {
  if (d.cur <= bufferReset) d.cur += windowSize + d.from;
  d.from = d.to = 0;
}

// take copies up to n bytes of a from i on to the input, and returns how many.
function take(d: Deflater, a: ArrayLike<number>, i: number, n: number): number {
  const z = d.lazy;
  if (z !== null) {
    if (z.index >= 2 * windowSize - 262) {
      d.hist.copyWithin(0, windowSize, 2 * windowSize);
      z.index -= windowSize;
      d.to -= windowSize;
      z.block = z.block >= windowSize ? z.block - windowSize : maxInt32;
      z.offset += windowSize;
      if (z.offset > 1 << 28) {
        const delta = z.offset - 1;
        z.offset = 1;
        z.last -= delta;
        for (const t of [z.prev, z.head]) for (let i = 0; i < t.length; i++) t[i] = Math.max(t[i] - delta, 0);
      }
    }
  } else if (d.from === d.to && d.from + maxStored > historySize) {
    d.hist.copyWithin(0, d.from - windowSize, d.from);
    d.cur += d.from - windowSize;
    d.from = d.to = windowSize;
  }
  const { to } = d;
  n = Math.min(n, full(d) - (z === null ? to - d.from : to));
  if (to + n > d.hist.length) {
    const max = z === null ? historySize : 2 * windowSize;
    const hist = new Uint8Array(Math.min(max, Math.max(to + n, 2 * d.hist.length, 1024)));
    hist.set(d.hist.subarray(0, to));
    d.hist = hist;
    d.view = new DataView(hist.buffer);
  }
  const { hist } = d;
  if (n < 32) for (let j = 0; j < n; j++) hist[to + j] = a[i + j];
  else hist.set(a instanceof Uint8Array ? a.subarray(i, i + n) : (a as number[]).slice(i, i + n), to);
  d.to += n;
  return n;
}

// deflate takes bytes of p, until there is output, and returns how many.
export function deflate(d: Deflater, p: Slice<number>): number {
  const { $array: a, $offset: o, $length: n } = p;
  let i = 0;
  while (i < n && d.ends.length === 0) {
    if (d.lazy === null ? d.to - d.from === full(d) : d.to === full(d)) step(d, false);
    i += take(d, a, o + i, n - i);
  }
  return i;
}

// deflateFlush compresses all input and ends the last byte, with a last block
// if end or an empty stored one.
export function deflateFlush(d: Deflater, end: boolean): void {
  step(d, true);
  if (end) {
    endBlock(d);
    room(d, 4);
    put(d, 3, 10);
    flush(d);
  } else writeStored(d, d.hist, 0, 0);
}

// deflateReset makes d as good as new, but for dict, which matches can refer
// to.
export function deflateReset(d: Deflater, dict: S<number>): void {
  d.pos = d.bits = d.nbits = d.next = d.start = d.nbytes = d.header = 0;
  d.ends = [];
  d.huffman = false;
  const z = d.lazy;
  if (z !== null) {
    z.head.fill(0);
    z.prev.fill(0);
    z.tokens.reset();
    z.offset = 1;
    z.last = -1;
    z.length = 3;
    z.index = z.limit = z.distance = z.literals = z.block = d.to = 0;
    z.pending = false;
  } else forget(d);
  deflateDict(d, dict);
}

export function deflateDict(d: Deflater, dict: S<number>): void {
  if (d.level <= 0 || dict === null || dict.$length === 0) return;
  const p = hostBytes(dict), n = Math.min(p.length, windowSize), z = d.lazy;
  take(d, p, p.length - n, n);
  if (z === null) {
    const t = (tokens ??= new Tokens(maxStored + 1));
    encode(d, t);
    t.reset();
  } else {
    for (let i = 0; i < n - 3; i++) hash(d, z, i);
    z.index = z.block = n;
  }
}

// deflateOutput returns the bytes of the next call of the writer, or null if
// there is none until the next call of the other functions.
export function deflateOutput(d: Deflater): S<number> {
  const { ends, next } = d;
  if (next === ends.length) {
    if (next > 0) {
      d.out.copyWithin(0, d.start, d.pos);
      d.pos -= d.start;
      d.start = d.next = 0;
      d.ends = [];
    }
    return null;
  }
  const from = next === 0 ? 0 : ends[next - 1], n = ends[next] - from;
  d.next++;
  return new Slice(d.out as any, from, n, n);
}
