// google.golang.org/protobuf/proto's Marshal and Unmarshal for generated
// messages (see the patches of proto and internal/impl).
//
// package impl encodes and decodes each field through a function it finds
// for the field's type and a pointer computed from the field's offset. This
// reads and writes the properties of the message objects, by the plans of
// protoplan.ts. Messages without a plan, extension fields, groups, deep
// nesting and every error make the functions give up without a result, and
// the original does the work from the start.

// Like natives.ts, which imports it, this uses the runtime only through its
// public module, so that split builds share one runtime.
import { Cell, GoMap, Iface, Kind, Slice, bytesToString, makeMap, newBytes, ptrIface, sliceLit } from "./index.ts";
import type { S } from "./index.ts";
import { Abort, abort, utf8Len } from "./json.ts";
import { PK, Shape, isSet, keysOf, needed, planOf, planOfField } from "./protoplan.ts";
import type { Field, Plan } from "./protoplan.ts";

// The wire types.
const W = { Varint: 0, Fixed64: 1, Bytes: 2, Fixed32: 5 } as const;

function wireType(kind: number): number {
  switch (kind) {
    case PK.Double: case PK.Fixed64: case PK.Sfixed64: return W.Fixed64;
    case PK.Float: case PK.Fixed32: case PK.Sfixed32: return W.Fixed32;
    case PK.String: case PK.Bytes: case PK.Message: return W.Bytes;
    case PK.Group: return abort();
  }
  return W.Varint;
}

const scratch = /* @__PURE__ */ new DataView(/* @__PURE__ */ new ArrayBuffer(8));

// A protobuf message holds messages with their length before them. The
// encoder writes from the end of its buffer to the start, so that it knows
// the length when it gets there: the fields, the elements of the lists and
// the entries of the maps in reverse, and each value before its tag.
let buf = /* @__PURE__ */ new Uint8Array(1024);
let at = 0; // where what has been written starts

// reserve makes room for n more bytes.
function reserve(n: number): void {
  if (at >= n) return;
  const used = buf.length - at;
  const b = new Uint8Array(Math.max(buf.length * 2, used + n));
  b.set(buf.subarray(at), b.length - used);
  at = b.length - used;
  buf = b;
}

// put32 writes the varint of n, a uint32, for which there is room.
function put32(n: number): void {
  if (n < 0x80) {
    buf[--at] = n;
    return;
  }
  let i = at -= n < 0x4000 ? 2 : n < 0x200000 ? 3 : n < 0x10000000 ? 4 : 5;
  while (n >= 0x80) {
    buf[i++] = n | 0x80; // the array keeps the low 8 bits
    n >>>= 7;
  }
  buf[i] = n;
}

// put64 writes the varint of the uint64 with the halves lo and hi.
function put64(lo: number, hi: number): void {
  if (hi === 0) {
    put32(lo);
    return;
  }
  let size = 5;
  for (let h = hi >>> 3; h !== 0; h >>>= 7) size++;
  let i = at -= size;
  while (hi !== 0) {
    buf[i++] = lo | 0x80;
    lo = ((lo >>> 7) | (hi << 25)) >>> 0;
    hi >>>= 7;
  }
  while (lo >= 0x80) {
    buf[i++] = lo | 0x80;
    lo >>>= 7;
  }
  buf[i] = lo;
}

function putFixed32(n: number): void {
  at -= 4;
  buf[at] = n;
  buf[at + 1] = n >>> 8;
  buf[at + 2] = n >>> 16;
  buf[at + 3] = n >>> 24;
}

// The halves of the 64-bit integer that halve split or varint read.
let lo = 0, hi = 0;

function halve(v: bigint): void {
  const n = Number(v);
  if (n >= 0 && n <= Number.MAX_SAFE_INTEGER) {
    lo = n >>> 0;
    hi = (n - lo) / 4294967296;
  } else {
    scratch.setBigInt64(0, v);
    lo = scratch.getUint32(4);
    hi = scratch.getUint32(0);
  }
}

function putString(s: string, utf8: boolean): void {
  const n = s.length;
  reserve(n + 10);
  at -= n;
  let i = 0;
  for (; i < n; i++) {
    const c = s.charCodeAt(i);
    if (c >= 0x80 && utf8) break;
    buf[at + i] = c;
  }
  while (i < n) {
    let m = s.charCodeAt(i) < 0x80 ? 1 : utf8Len(s, i);
    if (m === 0) abort();
    for (; m > 0; m--) buf[at + i] = s.charCodeAt(i++);
  }
  put32(n);
}

function putBytes(b: S<number>): void {
  const n = b === null ? 0 : b.$length;
  reserve(n + 10);
  at -= n;
  if (n > 0) copyBytes(b!, buf, at);
  put32(n);
}

// copyBytes copies the bytes of b to dst from to on. A []byte is a Uint8Array
// or, from a literal, an Array.
function copyBytes(b: Slice<number>, dst: Uint8Array, to: number): void {
  const a = b.$array as unknown as Uint8Array, o = b.$offset, n = b.$length;
  if (n > 32 && a instanceof Uint8Array && dst instanceof Uint8Array) dst.set(a.subarray(o, o + n), to);
  else for (let i = 0; i < n; i++) dst[to + i] = a[o + i];
}

// putValue writes a value of the field f, without its tag.
function putValue(f: Field, v: any, deterministic: boolean, depth: number): void {
  switch (f.kind) {
    case PK.String:
      putString(v, f.utf8);
      return;
    case PK.Message: {
      const end = buf.length - at;
      putMessage(planOfField(f), v, deterministic, depth + 1);
      reserve(10);
      put32(buf.length - at - end);
      return;
    }
    case PK.Bytes:
      putBytes(v);
      return;
  }
  reserve(20); // with the tag
  putNumber(f.kind, v);
}

// putNumber writes a value that takes 10 bytes at most.
function putNumber(kind: number, v: any): void {
  switch (kind) {
    case PK.Int32: case PK.Enum:
      if (v >= 0) put32(v);
      else put64(v >>> 0, 0xffffffff);
      return;
    case PK.Uint32:
      put32(v);
      return;
    case PK.Sint32:
      put32(((v << 1) ^ (v >> 31)) >>> 0);
      return;
    case PK.Bool:
      buf[--at] = v ? 1 : 0;
      return;
    case PK.Int64: case PK.Uint64:
      halve(v);
      put64(lo, hi);
      return;
    case PK.Sint64: {
      halve(v);
      const sign = (hi | 0) >> 31;
      put64(((lo << 1) ^ sign) >>> 0, (((hi << 1) | (lo >>> 31)) ^ sign) >>> 0);
      return;
    }
    case PK.Fixed32: case PK.Sfixed32:
      putFixed32(v);
      return;
    case PK.Fixed64: case PK.Sfixed64:
      halve(v);
      putFixed32(hi);
      putFixed32(lo);
      return;
    case PK.Float:
      scratch.setFloat32(0, v);
      putFixed32(scratch.getUint32(0));
      return;
    case PK.Double:
      scratch.setFloat64(0, v);
      putFixed32(scratch.getUint32(0));
      putFixed32(scratch.getUint32(4));
      return;
  }
  abort();
}

function putList(f: Field, v: Slice<any>, deterministic: boolean, depth: number): void {
  const a = v.$array, off = v.$offset;
  if (f.packed) {
    const end = buf.length - at;
    for (let i = v.$length - 1; i >= 0; i--) {
      reserve(10);
      putNumber(f.kind, a[off + i]);
    }
    reserve(20);
    put32(buf.length - at - end);
    put32(f.tag);
    return;
  }
  for (let i = v.$length - 1; i >= 0; i--) {
    putValue(f, a[off + i], deterministic, depth);
    reserve(10);
    put32(f.tag);
  }
}

function putMap(f: Field, m: GoMap<any, any>, deterministic: boolean, depth: number): void {
  const ks = deterministic ? keysOf(f, m) : Array.from(m.entries.keys());
  for (let i = ks.length - 1; i >= 0; i--) {
    const end = buf.length - at;
    putValue(f, m.entries.get(ks[i]), deterministic, depth);
    reserve(20);
    put32((2 << 3) | wireType(f.kind));
    if (f.keyKind === PK.String) putString(ks[i], f.utf8);
    else putNumber(f.keyKind, ks[i]);
    reserve(20);
    put32((1 << 3) | wireType(f.keyKind));
    put32(buf.length - at - end);
    put32(f.tag);
  }
}

// wireOrder is the order that impl writes the fields in: by number, those of
// oneofs last.
function wireOrder(p: Plan): Field[] {
  const oneof = (f: Field) => (f.wrap === null ? -1 : f.oneof);
  for (const f of p.fields) f.tag = ((f.num << 3) | (f.packed || f.shape === Shape.Map ? W.Bytes : wireType(f.kind))) >>> 0;
  return (p.wire = p.fields.slice().sort((a, b) => oneof(a) - oneof(b) || a.num - b.num));
}

function putMessage(p: Plan, x: any, deterministic: boolean, depth: number): void {
  if (depth > 100) abort(); // possibly a cycle
  if (x === null) return; // the same as an empty one
  if (p.ext !== "" && x[p.ext] !== null && x[p.ext].entries.size > 0) abort();
  if (p.unknown === null) abort();
  if (p.unknown !== "") {
    const u: S<number> = x[p.unknown];
    if (u !== null && u.$length > 0) {
      reserve(u.$length);
      at -= u.$length;
      copyBytes(u, buf, at);
    }
  }
  const fs = p.wire ?? wireOrder(p);
  for (let i = fs.length - 1; i >= 0; i--) {
    const f = fs[i];
    let v = x[f.prop];
    if (f.shape === Shape.Single) {
      if (f.wrap !== null) {
        if (v === null || v.t !== f.wrapPtr || v.v === null) continue;
        v = v.v[f.wrapProp];
      } else if (f.presence || f.msg !== null) {
        if (v === null) continue;
        if (f.cell) v = v.v;
      } else if (!isSet(f, v)) continue;
      putValue(f, v, deterministic, depth);
      reserve(10);
      put32(f.tag);
    } else if (v !== null) {
      if (f.shape === Shape.List) {
        if (v.$length > 0) putList(f, v, deterministic, depth);
      } else if (v.entries.size > 0) putMap(f, v, deterministic, depth);
    }
  }
}

// protoMarshalWire appends m to b. It reports whether it has, and returns
// what to describe before another call.
export function protoMarshalWire(b: S<number>, m: Iface | null, deterministic: boolean): [S<number>, boolean, Iface | null] {
  needed.message = null;
  if (m === null || m.v === null || m.t.kind !== Kind.Pointer) return [b, false, null];
  at = buf.length;
  try {
    putMessage(planOf(m.t.elem!, m), m.v, deterministic, 0);
    const size = buf.length - at;
    if (size === 0) return [b, true, null];
    const n = b === null ? 0 : b.$length, cap = b === null ? 0 : b.$capacity;
    let r = b;
    if (n + size > cap) {
      const a = newBytes(cap === 0 ? size : growCap(cap, n + size));
      r = new Slice(a as any, 0, n + size, a.length);
      if (n > 0) copyBytes(b!, a, 0);
    } else r = new Slice(b!.$array, b!.$offset, n + size, cap);
    copyBytes(new Slice(buf as any, at, size, size), r.$array as any, r.$offset + n);
    return [r, true, null];
  } catch (e) {
    if (e !== Abort) throw e;
    return [b, false, needed.message];
  } finally {
    if (buf.length > 1 << 20) buf = new Uint8Array(1024); // not to keep much memory
  }
}

// growCap is growcap of proto/encode.go.
function growCap(cap: number, want: number): number {
  if (want > cap * 2) return want;
  if (cap < 1024) return cap * 2;
  let c = cap;
  while (c < want) c += Math.floor(c / 4);
  return c;
}

// ---- Unmarshal ----

// A reader reads past the end of a message without noticing: whoever knows
// the end checks it after each field.
class Reader {
  declare b: Uint8Array;
  declare i: number;
  constructor(b: Uint8Array, i: number) {
    this.b = b;
    this.i = i;
  }

  // varint reads a varint and returns its low 32 bits; lo and hi are its
  // halves.
  varint(): number {
    const b = this.b;
    let i = this.i, c = b[i++];
    hi = 0;
    if (c < 0x80) {
      this.i = i;
      return (lo = c);
    }
    let r = c & 0x7f;
    for (let shift = 7; shift < 28; shift += 7) {
      c = b[i++];
      r |= (c & 0x7f) << shift;
      if (c < 0x80) {
        this.i = i;
        return (lo = r);
      }
    }
    c = b[i++];
    lo = (r | (c << 28)) >>> 0;
    let h = (c & 0x7f) >>> 4;
    for (let shift = 3; c >= 0x80; shift += 7) {
      c = b[i++];
      if (shift === 31 && c > 1) abort(); // the 10th byte
      h |= (c & 0x7f) << shift;
    }
    if (c !== c || c === undefined) abort();
    this.i = i;
    hi = h >>> 0;
    return lo;
  }

  fixed32(): number {
    const b = this.b, i = this.i;
    this.i = i + 4;
    return (b[i] | (b[i + 1] << 8) | (b[i + 2] << 16) | (b[i + 3] << 24)) >>> 0;
  }

  // length reads the length of a value that ends at end at the latest.
  length(end: number): number {
    const n = this.varint();
    if (hi !== 0 || n > end - this.i) abort();
    return n;
  }
}

function unsigned64(): bigint {
  return hi < 0x200000 ? BigInt(hi * 4294967296 + lo) : (BigInt(hi) << 32n) | BigInt(lo);
}

function signed64(): bigint {
  const h = hi | 0;
  return h < 0x200000 && h >= -0x200000 ? BigInt(h * 4294967296 + lo) : (BigInt(h) << 32n) | BigInt(lo);
}

// takeNumber reads a value of a numeric kind.
function takeNumber(r: Reader, kind: number): any {
  switch (kind) {
    case PK.Int32: case PK.Enum: return r.varint() | 0;
    case PK.Uint32: return r.varint() >>> 0;
    case PK.Sint32: {
      const n = r.varint();
      return (n >>> 1) ^ -(n & 1);
    }
    case PK.Bool: return (r.varint() | hi) !== 0;
    case PK.Int64:
      r.varint();
      return signed64();
    case PK.Uint64:
      r.varint();
      return unsigned64();
    case PK.Sint64: {
      r.varint();
      const sign = -(lo & 1);
      lo = (((lo >>> 1) | (hi << 31)) ^ sign) >>> 0;
      hi = ((hi >>> 1) ^ sign) >>> 0;
      return signed64();
    }
    case PK.Fixed32: return r.fixed32();
    case PK.Sfixed32: return r.fixed32() | 0;
    case PK.Fixed64:
      lo = r.fixed32();
      hi = r.fixed32();
      return unsigned64();
    case PK.Sfixed64:
      lo = r.fixed32();
      hi = r.fixed32();
      return signed64();
    case PK.Float:
      scratch.setUint32(0, r.fixed32());
      return scratch.getFloat32(0);
    case PK.Double: {
      const l = r.fixed32();
      scratch.setUint32(0, r.fixed32());
      scratch.setUint32(4, l);
      return scratch.getFloat64(0);
    }
  }
  return abort();
}

function takeString(r: Reader, end: number, utf8: boolean): string {
  const n = r.length(end), b = r.b;
  let i = r.i;
  const stop = r.i = i + n;
  if (n >= 64) {
    const s = bytesToString(new Slice(b as any, i, n, n));
    if (utf8) for (let k = 0; k < n; ) k += b[i + k] < 0x80 ? 1 : utf8Len(s, k) || abort();
    return s;
  }
  let s = "", or = 0;
  for (; i + 4 <= stop; i += 4) {
    const c0 = b[i], c1 = b[i + 1], c2 = b[i + 2], c3 = b[i + 3];
    or |= c0 | c1 | c2 | c3;
    s += String.fromCharCode(c0, c1, c2, c3);
  }
  for (; i < stop; i++) {
    or |= b[i];
    s += String.fromCharCode(b[i]);
  }
  if (or >= 0x80 && utf8) for (let k = 0; k < n; ) k += s.charCodeAt(k) < 0x80 ? 1 : utf8Len(s, k) || abort();
  return s;
}

function takeBytes(r: Reader, end: number): Slice<number> {
  const n = r.length(end), i = r.i;
  r.i = i + n;
  return new Slice(r.b.slice(i, i + n) as any, 0, n, n);
}

// takeValue reads a value of the field f; a message is read into x, if
// it is not null.
function takeValue(r: Reader, f: Field, x: any, end: number, discard: boolean, depth: number): any {
  switch (f.kind) {
    case PK.String: return takeString(r, end, f.utf8);
    case PK.Bytes: return takeBytes(r, end);
    case PK.Message: {
      const n = r.length(end), p = planOfField(f);
      if (x === null) x = p.type.zero();
      takeMessage(r, p, x, r.i + n, discard, depth + 1);
      return x;
    }
  }
  return takeNumber(r, f.kind);
}

function zeroOf(kind: number): any {
  switch (kind) {
    case PK.String: return "";
    case PK.Bool: return false;
    case PK.Int64: case PK.Sint64: case PK.Sfixed64: case PK.Uint64: case PK.Fixed64: return 0n;
  }
  return 0;
}

function takeEntry(r: Reader, f: Field, m: GoMap<any, any>, end: number, discard: boolean, depth: number): void {
  const stop = r.length(end) + r.i;
  let k = zeroOf(f.keyKind), v: any = null, set = false;
  while (r.i < stop) {
    const tag = r.varint(), wire = tag & 7;
    if (hi !== 0) abort();
    if (tag >>> 3 === 1 && wire === wireType(f.keyKind)) {
      k = f.keyKind === PK.String ? takeString(r, stop, f.utf8) : takeNumber(r, f.keyKind);
    } else if (tag >>> 3 === 2 && wire === wireType(f.kind)) {
      v = takeValue(r, f, v, stop, discard, depth);
      set = true;
    } else skip(r, tag, stop);
  }
  if (r.i !== stop) abort();
  // An entry without a value.
  if (!set) v = f.msg !== null ? planOfField(f).type.zero() : f.kind === PK.Bytes ? abort() : zeroOf(f.kind);
  m.entries.set(k, v);
}

// skip reads past a value that no field takes.
function skip(r: Reader, tag: number, end: number): void {
  if (tag >>> 3 === 0 || tag >>> 3 > 536870911) abort();
  switch (tag & 7) {
    case W.Varint:
      r.varint();
      return;
    case W.Fixed64:
      r.i += 8;
      return;
    case W.Bytes: {
      const n = r.length(end);
      r.i += n;
      return;
    }
    case W.Fixed32:
      r.i += 4;
      return;
  }
  abort(); // a group, or invalid
}

// fieldsByNumber are the fields by their numbers, those to 255 in an array.
function fieldsByNumber(p: Plan): (Field | undefined)[] {
  if (p.dense === null) {
    p.dense = [];
    for (const f of p.fields) {
      if (f.num < 256) {
        while (p.dense.length <= f.num) p.dense.push(undefined);
        p.dense[f.num] = f;
      }
    }
  }
  return p.dense;
}

function takeMessage(r: Reader, p: Plan, x: any, end: number, discard: boolean, depth: number): void {
  if (depth > 100) abort();
  const dense = fieldsByNumber(p);
  while (r.i < end) {
    const start = r.i, tag = r.varint(), num = tag >>> 3, wire = tag & 7;
    if (hi !== 0) abort();
    const f = num < dense.length ? dense[num] : num < 256 ? undefined : p.fields.find((f) => f.num === num);
    if (f === undefined) {
      if (p.ext !== "") abort(); // possibly an extension
      takeUnknown(r, p, x, start, tag, end, discard);
      continue;
    }
    if (f.shape === Shape.List) {
      const packable = f.kind !== PK.String && f.kind !== PK.Bytes && f.msg === null;
      if (wire === W.Bytes && packable) {
        const stop = r.length(end) + r.i;
        let s: Slice<any> | null = x[f.prop];
        while (r.i < stop) {
          const v = takeNumber(r, f.kind);
          if (s === null) x[f.prop] = s = sliceLit([v]);
          else pushTo(s, v);
        }
        if (r.i !== stop) abort();
        continue;
      }
      if (wire !== wireType(f.kind)) {
        takeUnknown(r, p, x, start, tag, end, discard);
        continue;
      }
      const v = takeValue(r, f, null, end, discard, depth), s: Slice<any> | null = x[f.prop];
      if (s === null) x[f.prop] = sliceLit([v]);
      else pushTo(s, v);
      continue;
    }
    if (wire !== (f.shape === Shape.Map ? W.Bytes : wireType(f.kind))) {
      takeUnknown(r, p, x, start, tag, end, discard);
      continue;
    }
    if (f.shape === Shape.Map) {
      takeEntry(r, f, (x[f.prop] ??= makeMap(f.type.key!)), end, discard, depth + 1);
    } else if (f.wrap !== null) {
      const old = x[f.prop];
      if (old !== null && old.t === f.wrapPtr) old.v[f.wrapProp] = takeValue(r, f, old.v[f.wrapProp], end, discard, depth);
      else {
        const w = f.wrap.zero();
        w[f.wrapProp] = takeValue(r, f, null, end, discard, depth);
        x[f.prop] = ptrIface(f.wrapPtr!, w);
      }
    } else if (f.msg !== null) {
      x[f.prop] = takeValue(r, f, x[f.prop], end, discard, depth);
    } else {
      const v = takeValue(r, f, null, end, discard, depth);
      if (f.cell) x[f.prop] = new Cell(v);
      else x[f.prop] = f.kind === PK.Bytes && !f.presence && v.$length === 0 ? null : v;
    }
  }
  if (r.i !== end) abort();
}

// pushTo appends v to s, a slice that only the message being read has.
function pushTo(s: Slice<any>, v: any): void {
  s.$array.push(v);
  s.$capacity = ++s.$length;
}

// takeUnknown keeps a field that the message type does not have, or not with
// this wire type.
function takeUnknown(r: Reader, p: Plan, x: any, start: number, tag: number, end: number, discard: boolean): void {
  const value = r.i;
  skip(r, tag, end);
  if (r.i > end) abort();
  if (p.unknown === null) abort();
  if (discard || p.unknown === "") return;
  // impl writes the tag again, in its shortest form.
  if (r.b[value - 1] === 0 && value - start > 1) abort();
  const u: S<number> = x[p.unknown], n = u === null ? 0 : u.$length;
  const a = newBytes(n + r.i - start);
  if (n > 0) copyBytes(u!, a, 0);
  a.set(r.b.subarray(start, r.i), n);
  x[p.unknown] = new Slice(a as any, 0, a.length, a.length);
}

// protoUnmarshalWire reads b into m, which has been reset. It reports
// whether it has, and returns what to describe before another call; without
// the first, m is unchanged.
export function protoUnmarshalWire(b: S<number>, m: Iface | null, discard: boolean): [boolean, Iface | null] {
  needed.message = null;
  if (m === null || m.v === null || m.t.kind !== Kind.Pointer) return [false, null];
  try {
    const p = planOf(m.t.elem!, m), x = p.type.zero();
    if (b !== null) {
      let a = b.$array as unknown as Uint8Array, i = b.$offset;
      if (!(a instanceof Uint8Array)) {
        a = new Uint8Array(b.$length);
        copyBytes(b, a, 0);
        i = 0;
      }
      takeMessage(new Reader(a, i), p, x, i + b.$length, discard, 1);
    }
    for (const k of p.props) m.v[k] = x[k];
    return [true, null];
  } catch (e) {
    if (e !== Abort) throw e;
    return [false, needed.message];
  }
}
