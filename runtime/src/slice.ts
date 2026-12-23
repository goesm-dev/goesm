// Go slices: (backing array, offset, length, capacity). Slicing and append
// share the backing array exactly as in Go, so aliasing is observable the
// same way. A nil slice is JS null.
//
// The backing store is a plain JS array in the PoC. The representation is
// private to this module, which leaves room for TypedArray/ArrayBuffer backed
// slices (needed for unsafe and efficient []byte) later.

import { Complex, complexZero } from "./complex.ts";
import { copy } from "./iface.ts";
import { indexError, runtimePanic, sliceError } from "./panic.ts";
import { arrayElemPtr, arrayViews as views, assign, noElemPtr } from "./ptr.ts";
import { $R } from "./results.ts";
import { isAggregate, Type, zeroByte, tUint8 } from "./types.ts";

// Fields of the runtime's classes are declare'd and set by the constructor:
// a class field without declare is first defined as undefined, which makes V8
// store every value of it tagged (each float64 boxed in a heap number).
export class Slice<T> {
  declare $array: T[];
  declare $offset: number;
  declare $length: number;
  declare $capacity: number;
  constructor($array: T[], $offset: number, $length: number, $capacity: number) {
    this.$array = $array;
    this.$offset = $offset;
    this.$length = $length;
    this.$capacity = $capacity;
  }
}

export type S<T> = Slice<T> | null;

export function sliceLit<T = any>(arr: T[]): Slice<T> {
  return new Slice(arr, 0, arr.length, arr.length);
}

// makeSlice implements make([]T, len, cap); cap is undefined for make([]T, len).
// A slice's backing array is a JS array, so maxSliceLen (the most elements a
// JS array can hold) plays the part of gc's maxAlloc/elemsize. A []byte
// made with zeroByte (tUint8's zero) is backed by a Uint8Array, which
// the engine zeroes and copies in bulk; byte slices of Go arrays and slice
// literals keep JS arrays, and everything indexes both alike.
const maxSliceLen = 2 ** 32 - 1;

export function makeSlice<T = any>(len: number, cap: number | undefined, zero: () => T): Slice<T> {
  if (!(len >= 0 && len <= maxSliceLen) || !Number.isInteger(len)) runtimePanic("makeslice: len out of range");
  cap = cap ?? len;
  if (!(cap >= len && cap <= maxSliceLen)) runtimePanic("makeslice: cap out of range");
  if (zero === (zeroByte as any)) return new Slice(newBytes(cap) as any, 0, len, cap);
  if (cap > len && isObject(zero())) {
    const arr: T[] = [];
    for (let i = 0; i < len; i++) arr.push(zero());
    spare(arr, zero, cap);
    return new Slice(arr, 0, len, cap);
  }
  const arr = new Array<T>(cap);
  fillZero(arr, 0, cap, zero);
  return new Slice(arr, 0, len, cap);
}

const isObject = (z: unknown) => typeof z === "object" && z !== null;

// The elements of a backing array of aggregates (struct and array objects)
// beyond the length of every slice of it are made when a slice first
// reaches them, by slice, append or unsafe.Slice: append(make([]T, 0, n),
// ...) and growing slices of structs then make each element once, where
// zero values for the spare capacity would be made and then overwritten.
// Such an array ends at the last element made, whatever its capacity: it
// grows as an array that is pushed to does. spare marks it with the function
// making its zero elements and with its capacity.
function spare<T>(arr: T[], zero: () => T, cap: number): void {
  (arr as any).$zero = zero;
  (arr as any).$cap = cap;
}

// arrayCap is the number of elements of the Go array arr, made or not.
export function arrayCap(arr: any[]): number {
  return (arr as any).$cap ?? arr.length;
}

// The array that append makes for elements of other types ends at the last
// element made too, but is not marked: its capacity is that of the slices of
// it, and the zero value follows from its first element, which it has. Where
// that would not do, for a slice with less than its capacity (s[i:j:max]) or a
// pointer to an element (made), it is filled to its capacity.

// reach makes the missing elements arr[from:to].
export function reach<T>(arr: T[], from: number, to: number): void {
  const zero = (arr as any).$zero as (() => T) | undefined;
  if (zero !== undefined) {
    for (let i = from; i < to; i++) if (arr[i] === undefined) arr[i] = zero();
  } else if (arr.length < to && Array.isArray(arr)) {
    const z = zeroLike(arr[0]);
    while (arr.length < to) arr.push(z);
  }
}

// zeroLike returns the zero value of the type of v, an element that is
// neither a struct nor an array.
function zeroLike(v: any): any {
  switch (typeof v) {
    case "number": return 0;
    case "string": return "";
    case "boolean": return false;
    case "bigint": return 0n;
  }
  return v instanceof Complex ? complexZero : null;
}

// made returns the backing array of s with the elements to its capacity.
export function made<T>(s: Slice<T>): T[] {
  const a = s.$array, end = s.$offset + s.$capacity;
  if (a.length < end && (a as any).$zero === undefined) reach(a, a.length, end);
  return a;
}

// newBytes returns n zero bytes. V8 keeps the store of a Uint8Array of at
// most 64 bytes on the JS heap but allocates a larger one outside it, which
// costs 1-3 µs however small; so, like Node's Buffer pool, mid-sized arrays
// are views into a shared slab (16 KiB, at least four arrays), each range
// handed out once and so still zero. A view keeps its whole slab alive.
const slabSize = 16384;
let slab: ArrayBuffer | undefined;
let slabOff = slabSize;

export function newBytes(n: number): Uint8Array {
  if (n <= 64 || n > slabSize >>> 2) return new Uint8Array(n);
  if (slabOff + n > slabSize) {
    slab = new ArrayBuffer(slabSize);
    slabOff = 0;
  }
  const a = new Uint8Array(slab!, slabOff, n);
  slabOff = (slabOff + n + 7) & ~7;
  return a;
}

// isBytes reports whether a is a Uint8Array backing a []byte.
const isBytes = (a: unknown): a is Uint8Array => a instanceof Uint8Array;

// fillZero sets arr[from:to] to zero values. A primitive zero value is
// shared (Array.prototype.fill); an aggregate one is a new object per slot.
function fillZero<T>(arr: T[], from: number, to: number, zero: () => T): void {
  if (from >= to) return;
  const z = zero();
  if (typeof z !== "object" || z === null) {
    arr.fill(z, from, to);
    return;
  }
  arr[from] = z;
  for (let i = from + 1; i < to; i++) arr[i] = zero();
}

export function len(s: S<any>): number {
  return s === null ? 0 : s.$length;
}

export function cap(s: S<any>): number {
  return s === null ? 0 : s.$capacity;
}

function indexPanic(i: number, n: number): never {
  indexError(i, n);
}

export function index<T = any>(s: S<T>, i: number): T {
  const n = s === null ? 0 : s.$length;
  if (i < 0 || i >= n) indexPanic(i, n);
  return s!.$array[s!.$offset + i];
}

export function setIndex<T = any>(s: S<T>, i: number, v: T): void {
  const n = s === null ? 0 : s.$length;
  if (i < 0 || i >= n) indexPanic(i, n);
  s!.$array[s!.$offset + i] = v;
}

export function arrayIndex(n: number, i: number): number {
  if (i < 0 || i >= n) indexPanic(i, n);
  return i;
}

// slice implements s[lo:hi:max] on a slice.
export function slice<T = any>(s: S<T>, lo?: number, hi?: number, max?: number): S<T> {
  const c = s === null ? 0 : s.$capacity;
  const l = lo ?? 0;
  const h = hi ?? (s === null ? 0 : s.$length);
  const m = max ?? c;
  if (l < 0 || h < l || m < h || m > c) sliceError(l, h, max, c);
  if (s === null) return null;
  if (h > s.$length) reach(s.$array, s.$offset + s.$length, s.$offset + h);
  if (m < c) made(s);
  return new Slice(s.$array, s.$offset + l, h - l, m - l);
}

// sliceArray implements a[lo:hi:max] on an (addressable) array.
export function sliceArray<T = any>(a: T[], lo?: number, hi?: number, max?: number): Slice<T> {
  const c = a.length;
  const l = lo ?? 0;
  const h = hi ?? c;
  const m = max ?? c;
  if (l < 0 || h < l || m < h || m > c) sliceError(l, h, max, c, "length");
  const v = views.get(a);
  if (v !== undefined) return new Slice(v.a, v.off + l, h - l, m - l);
  return new Slice(a, l, h - l, m - l);
}

// sliceToArrayPtr implements the conversion (*[n]T)(s). A pointer to an array
// is the JS array itself, so the result must be an array that aliases s's
// backing array: the backing array itself when s covers all of it (as for
// make([]T, n) or a[:]), otherwise a Proxy that views s's elements.
const viewCache = new WeakMap<object, Map<string, any[]>>();

export function sliceToArrayPtr<T = any>(s: S<T>, n: number): T[] | null {
  const l = s === null ? 0 : s.$length;
  if (l < n) runtimePanic(`cannot convert slice with length ${l} to array or pointer to array with length ${n}`);
  if (s === null) return null;
  const a = made(s), off = s.$offset;
  if (off === 0 && s.$capacity === n && arrayCap(a) === n && !isBytes(a)) return a; // a Go array is a JS array
  let m = viewCache.get(a);
  if (m === undefined) viewCache.set(a, (m = new Map()));
  const key = off + ":" + n;
  let p = m.get(key);
  if (p === undefined) {
    const index = (k: string | symbol): number => {
      if (typeof k !== "string") return -1;
      const i = +k;
      return Number.isInteger(i) && i >= 0 && i < n && String(i) === k ? i : -1;
    };
    p = new Proxy(new Array<T>(n), {
      get(t, k, r) {
        const i = index(k);
        return i >= 0 ? a[off + i] : Reflect.get(t, k, r);
      },
      set(t, k, x, r) {
        const i = index(k);
        if (i >= 0) {
          a[off + i] = x;
          return true;
        }
        return Reflect.set(t, k, x, r);
      },
      has(t, k) {
        return index(k) >= 0 || Reflect.has(t, k);
      },
      getOwnPropertyDescriptor(t, k) {
        const i = index(k);
        return i >= 0 ? { value: a[off + i], writable: true, enumerable: true, configurable: true } : Reflect.getOwnPropertyDescriptor(t, k);
      },
      ownKeys(t) {
        return [...Array.from({ length: n }, (_, i) => String(i)), ...Reflect.ownKeys(t)];
      },
    });
    views.set(p, { a, off });
    m.set(key, p);
  }
  return p;
}

function grow(oldCap: number, needed: number): number {
  // Approximates runtime.growslice (double small slices, 1.25x large ones);
  // the exact capacities differ from gc because size-class rounding is not
  // modelled.
  let c = oldCap;
  const doubled = c + c;
  if (needed > doubled) return needed;
  if (c < 256) return doubled;
  while (c < needed) c += (c + 3 * 256) >> 2;
  return c;
}

// append implements the append builtin. et, the element type, is passed
// when elements may be aggregates (structs / arrays are objects): they are
// then copied, since a slice element is a value.
export function append<T = any>(s: S<T>, vals: T[], zero: () => T, et?: Type): S<T> {
  if (vals.length === 0) return s;
  const agg = et !== undefined && isAggregate(et);
  // Copy aggregate inputs first: they may alias the destination slots
  // (append(a[:1], a[:2]...)).
  if (agg) vals = vals.map((v) => copy(et!, v));
  const n = s === null ? 0 : s.$length;
  const c = s === null ? 0 : s.$capacity;
  const newLen = n + vals.length;
  if (s !== null && newLen <= c) {
    for (let i = 0; i < vals.length; i++) {
      const j = s.$offset + n + i;
      const o = s.$array[j];
      // An element not made yet (see spare) takes the copy.
      if (agg && o !== undefined) assign(et!, o, vals[i]);
      else s.$array[j] = vals[i];
    }
    return new Slice(s.$array, s.$offset, newLen, c);
  }
  const r = grown(s, newLen, zero, et);
  for (let i = 0; i < vals.length; i++) r.$array[n + i] = vals[i];
  return r;
}

// grown returns the backing array of append(s, ...) for a length of newLen
// that exceeds s's capacity, holding s's elements; et as in append. Elements
// that are aggregates are copied, unless move is set: nothing else refers to
// them (own in appendIn1).
function grown<T>(s: S<T>, newLen: number, zero: () => T, et?: Type, move = false): Slice<T> {
  if (newLen > maxSliceLen) runtimePanic("growslice: len out of range");
  const n = s === null ? 0 : s.$length;
  const newCap = Math.min(grow(s === null ? 0 : s.$capacity, newLen), maxSliceLen);
  if (zero === (zeroByte as any)) {
    const b = newBytes(newCap);
    if (n > 0) copyInto(b, 0, s!.$array, s!.$offset, n);
    return new Slice(b as any, 0, newLen, newCap);
  }
  // The array holds only the elements (see spare).
  const agg = et !== undefined && isAggregate(et);
  const arr = n === 0 ? [] : s!.$array.slice(s!.$offset, s!.$offset + n);
  if (agg) {
    if (!move) for (let i = 0; i < n; i++) arr[i] = copy(et!, arr[i]);
    spare(arr, zero, newCap);
  }
  return new Slice(Array.isArray(arr) ? arr : Array.from(arr as T[]), 0, newLen, newCap);
}

// grownIn makes room for m more elements after those of s, whose variable
// owns the array (own is 3 in appendIn1), reporting whether it did: the array
// grows as it is, unless elements at its start are no longer in use.
function grownIn(s: Slice<any>, m: number): boolean {
  const a = s.$array, n = s.$length + m;
  if (s.$offset !== 0 || n > maxSliceLen || isBytes(a)) return false;
  s.$capacity = grow(s.$capacity, n);
  if ((a as any).$cap !== undefined) (a as any).$cap = s.$capacity;
  return true;
}

// append1 is append(s, v) for a non-aggregate v (the common case), without
// the array of values append takes.
export function append1<T = any>(s: S<T>, v: T, zero: () => T): Slice<T> {
  if (s !== null && s.$length < s.$capacity) {
    s.$array[s.$offset + s.$length] = v;
    return new Slice(s.$array, s.$offset, s.$length + 1, s.$capacity);
  }
  const r = grown(s, (s === null ? 0 : s.$length) + 1, zero);
  r.$array[r.$length - 1] = v;
  return r;
}

// sliceHeader returns a header of its own for s, the copy of a struct
// field whose header the struct may own (internal/lower/owned.go).
export function sliceHeader<T>(s: S<T>): S<T> {
  return s === null ? null : new Slice(s.$array, s.$offset, s.$length, s.$capacity);
}

// appendIn1 is x = append(x, v) for a local variable x that may own its
// header (internal/lower/owned.go). own is 1 if it does: no other variable
// holds the header, so the element is stored and the length increased in
// place if the capacity allows. own is 3 if it owns the array too, which then
// grows in place (grownIn). Otherwise it is append1, whose header the variable
// then owns. It returns s itself if own stays as it is, and leaves the new
// value of own in $R.r1 if not.
export function appendIn1<T = any>(s: S<T>, v: T, zero: () => T, own: number): Slice<T> {
  if (own !== 0 && s !== null && s.$length < s.$capacity) {
    const a = s.$array, j = s.$offset + s.$length++;
    if (j === a.length) a.push(v); // what engines do fastest
    else a[j] = v;
    return s;
  }
  if (own === 3 && grownIn(s!, 1)) {
    s!.$length = s!.$array.push(v);
    return s!;
  }
  if (s === null) return ($R.r1 = 3, new Slice([v], 0, 1, 1));
  $R.r1 = s.$length < s.$capacity ? 1 : 3;
  return append1(s, v, zero);
}

// appendByteIn is appendIn1 for a []byte. Its array, a Uint8Array, does not
// grow in place: own is a boolean, and set after every append.
export function appendByteIn(s: S<number>, v: number, own: boolean): Slice<number> {
  if (own && s !== null && s.$length < s.$capacity) {
    s.$array[s.$offset + s.$length++] = v;
    return s;
  }
  return append1(s, v, zeroByte);
}

// sliceIn is x = x[lo:hi] for a variable x that may own its header, as
// appendIn1 is x = append(x, v).
export function sliceIn<T = any>(s: S<T>, lo: number | undefined, hi: number | undefined, own: number | boolean): S<T> {
  if (own && s !== null) {
    const l = lo ?? 0, h = hi ?? s.$length;
    if (l >= 0 && l <= h && h <= s.$length) {
      s.$offset += l;
      s.$length = h - l;
      s.$capacity -= l;
      return s;
    }
  }
  return slice(s, lo, hi);
}

// appendNewIn1 is appendIn1 for a value v of element type et, an aggregate or
// a type parameter, made for the call alone, as appendNew1 is append1. With
// own 3 the variable owns the elements too, which are not copied then.
export function appendNewIn1<T = any>(s: S<T>, v: T, zero: () => T, own: number, et: Type): Slice<T> {
  if (own !== 0 && s !== null && s.$length < s.$capacity) {
    const a = s.$array, j = s.$offset + s.$length++;
    if (j === a.length) a.push(v);
    else if (a[j] !== undefined && isAggregate(et)) assign(et, a[j], v);
    else a[j] = v;
    return s;
  }
  if (own === 3 && grownIn(s!, 1)) {
    s!.$length = s!.$array.push(v);
    return s!;
  }
  $R.r1 = s !== null && s.$length < s.$capacity ? 1 : 3;
  return appendNew1(s, v, zero, et, own === 3);
}

// appendIn is appendIn1 for several elements, and for elements of an
// aggregate type or a type parameter et made for the call alone.
export function appendIn<T = any>(s: S<T>, vals: T[], zero: () => T, own: number | boolean, et?: Type): S<T> {
  const n = s === null ? 0 : s.$length, m = vals.length;
  if (s === null || n + m > s.$capacity) {
    if (m === 0) return null;
    if (own !== 3 || !grownIn(s!, m)) {
      $R.r1 = 3;
      s = grown(s, n + m, zero, et, own === 3);
    }
  } else if (!own) {
    $R.r1 = 1;
    s = sliceHeader(s);
  }
  const a = s!.$array, j = s!.$offset + n, agg = et !== undefined && isAggregate(et);
  for (let i = 0; i < m; i++) {
    const o = agg ? a[j + i] : undefined;
    if (o !== undefined) assign(et!, o, vals[i]);
    else a[j + i] = vals[i];
  }
  s!.$length = n + m;
  return s;
}

// copies returns the elements of a slice (or the bytes of a string) of
// element type et as values made for the call alone.
export function copies<T = any>(s: S<T> | string, et: Type): T[] {
  const a = toArray(s);
  return isAggregate(et) ? a.map((v) => copy(et, v)) : a;
}

// appendSliceIn is appendIn1 for append(x, src...).
export function appendSliceIn<T = any>(dst: S<T>, src: S<T>, zero: () => T, own: number | boolean): S<T> {
  const n = dst === null ? 0 : dst.$length, m = src === null ? 0 : src.$length; // src may be dst
  const fits = dst !== null && n + m <= dst.$capacity;
  if (own ? fits || own === 3 && grownIn(dst!, m) : m === 0 && dst === null) {
    if (m > 0) {
      dst!.$length = n + m;
      copyInto(dst!.$array, dst!.$offset + n, src!.$array, src!.$offset, m);
    }
    return dst;
  }
  $R.r1 = fits ? 1 : 3;
  return m === 0 ? sliceHeader(dst) : appendSlice(dst, src, zero);
}

// appendStringIn is appendIn1 for append(b, s...) of a string s.
export function appendStringIn(b: S<number>, s: string, own: boolean): S<number> {
  const m = s.length;
  if (own && b !== null && b.$length + m <= b.$capacity) {
    const a = b.$array, o = b.$offset + b.$length;
    for (let i = 0; i < m; i++) a[o + i] = s.charCodeAt(i);
    b.$length += m;
    return b;
  }
  return fresh(appendString(b, s), b);
}

// fresh returns r, the result of appending to s, or a copy of its header if
// it is s's: appending nothing returns s, whose header other variables may
// hold.
function fresh<T>(r: S<T>, s: S<T>): S<T> {
  return r !== null && r === s ? new Slice(r.$array, r.$offset, r.$length, r.$capacity) : r;
}

// appendNew1 is append(s, v) for a value v of element type et (an aggregate
// or a type parameter) made for the call alone: a literal, or a copy the
// caller made. It is not copied again. move is that of grown.
export function appendNew1<T = any>(s: S<T>, v: T, zero: () => T, et: Type, move = false): Slice<T> {
  if (s !== null && s.$length < s.$capacity) {
    const j = s.$offset + s.$length;
    const o = s.$array[j];
    if (o !== undefined && isAggregate(et)) assign(et, o, v);
    else s.$array[j] = v;
    return new Slice(s.$array, s.$offset, s.$length + 1, s.$capacity);
  }
  const r = grown(s, (s === null ? 0 : s.$length) + 1, zero, et, move);
  r.$array[r.$length - 1] = v;
  return r;
}

// appendSlice is append(dst, src...) for a slice src of non-aggregates. When
// src shares dst's backing array, copyInto moves the elements as memmove
// does (append(a[:1], a[:2]...), append(a[:i], a[i+1:]...)).
export function appendSlice<T = any>(dst: S<T>, src: S<T>, zero: () => T): S<T> {
  if (src === null || src.$length === 0) return dst;
  const n = dst === null ? 0 : dst.$length;
  const m = src.$length;
  let r: Slice<T>;
  if (dst !== null && n + m <= dst.$capacity) r = new Slice(dst.$array, dst.$offset, n + m, dst.$capacity);
  else r = grown(dst, n + m, zero);
  copyInto(r.$array, r.$offset + n, src.$array, src.$offset, m);
  return r;
}

// copyInto copies src[so:so+n] to dst[do:] for non-aggregate elements, in
// bulk between Uint8Arrays from 64 bytes (a shorter loop costs less than
// the subarray), and correctly for overlapping ranges.
function copyInto(dst: any, d: number, src: any, so: number, n: number): void {
  if (isBytes(dst) && isBytes(src)) {
    if (n >= 64) dst.set(so === 0 && n === src.length ? src : src.subarray(so, so + n), d);
    else copyBytes(dst, d, src, so, n);
    return;
  }
  if (dst === src && d > so) {
    // The elements after the last one made first: the array has no holes.
    for (let i = dst.length - d; i < n; i++) dst.push(src[so + i]);
    for (let i = n - 1; i >= 0; i--) dst[d + i] = src[so + i];
    return;
  }
  for (let i = 0; i < n; i++) dst[d + i] = src[so + i];
}

// copyBytes is copyInto for Uint8Arrays, apart so that its loops see only
// them.
function copyBytes(dst: Uint8Array, d: number, src: Uint8Array, so: number, n: number): void {
  if (dst === src && d > so) {
    for (let i = n - 1; i >= 0; i--) dst[d + i] = src[so + i];
    return;
  }
  for (let i = 0; i < n; i++) dst[d + i] = src[so + i];
}

// appendString is append(b, s...) for a []byte b and a string s.
export function appendString(b: S<number>, s: string): S<number> {
  const m = s.length;
  if (m === 0) return b;
  const n = b === null ? 0 : b.$length;
  let r: Slice<number>;
  if (b !== null && n + m <= b.$capacity) r = new Slice(b.$array, b.$offset, n + m, b.$capacity);
  else r = grown(b, n + m, zeroByte);
  const a = r.$array, o = r.$offset + n;
  for (let i = 0; i < m; i++) a[o + i] = s.charCodeAt(i);
  return r;
}

// sliceToArray implements the conversion [n]T(s), which needs len(s) >= n.
export function sliceToArray<T = any>(s: S<T>, n: number): T[] {
  const l = s === null ? 0 : s.$length;
  if (l < n) runtimePanic(`cannot convert slice with length ${l} to array or pointer to array with length ${n}`);
  return toArray(slice(s, 0, n));
}

export function toArray<T = any>(s: S<T> | string): T[] {
  if (s === null) return [];
  if (typeof s === "string") {
    // append(b, s...) with s of a type parameter like ~string | ~[]byte.
    const a = new Array<number>(s.length);
    for (let i = 0; i < s.length; i++) a[i] = s.charCodeAt(i);
    return a as T[];
  }
  if (isBytes(s.$array)) return Array.from(s.$array.subarray(s.$offset, s.$offset + s.$length)) as T[];
  return s.$array.slice(s.$offset, s.$offset + s.$length);
}

// copy implements the copy builtin. src may be a string (copy([]byte, string)).
export function sliceCopy<T = any>(dst: S<T>, src: S<T> | string, et?: Type): number {
  if (dst === null || src === null) return 0;
  if (typeof src === "string") {
    const n = Math.min(dst.$length, src.length);
    for (let i = 0; i < n; i++) (dst.$array as any)[dst.$offset + i] = src.charCodeAt(i);
    return n;
  }
  const n = Math.min(dst.$length, src.$length);
  const da = dst.$array as any, d = dst.$offset, sa = src.$array as any, so = src.$offset;
  if (et === undefined || !isAggregate(et)) {
    copyInto(da, d, sa, so, n);
    return n;
  }
  // Aggregates are assigned in place: &dst[i] stays valid.
  if (da === sa && d > so) {
    for (let i = n - 1; i >= 0; i--) assign(et, da[d + i], sa[so + i]);
  } else {
    for (let i = 0; i < n; i++) assign(et, da[d + i], sa[so + i]);
  }
  return n;
}

export function sliceClear<T = any>(s: S<T>, zero: () => T, et?: Type): void {
  if (s === null) return;
  const agg = et !== undefined && isAggregate(et);
  for (let i = 0; i < s.$length; i++) {
    // Aggregates are zeroed in place: &s[i] is the element object.
    if (agg) assign(et!, s.$array[s.$offset + i], zero());
    else s.$array[s.$offset + i] = zero();
  }
}

// Operations on values whose static type is a type parameter without a core
// type (e.g. ~string | ~[]byte): dispatch on the representation.
export function indexAny(x: any, i: number): any {
  if (typeof x === "string") {
    if (i < 0 || i >= x.length) indexPanic(i, x.length);
    return x.charCodeAt(i);
  }
  if (Array.isArray(x)) return x[arrayIndex(x.length, i)]; // an array or *array
  return index(x, i);
}

export function setIndexAny(x: any, i: number, v: any): void {
  if (Array.isArray(x)) x[arrayIndex(x.length, i)] = v;
  else setIndex(x, i, v);
}

export function lenAny(x: any): number {
  return typeof x === "string" || Array.isArray(x) ? x.length : len(x);
}

export function capAny(x: any): number {
  return Array.isArray(x) ? x.length : cap(x);
}

export function sliceAny(x: any, lo?: number, hi?: number): any {
  if (typeof x === "string") {
    const l = lo ?? 0, h = hi ?? x.length;
    if (l < 0 || h < l || h > x.length) sliceError(l, h, undefined, x.length, "length");
    return x.substring(l, h);
  }
  return slice(x, lo, hi);
}

// unsafeSlice implements unsafe.Slice(&x[i], n) (and, through bytesToString,
// unsafe.String) for x a slice or array: a slice of length and capacity n
// over x's backing array starting at element i. checked: the operand was
// &x[i], which panics like x[i] when i is out of range.
export function unsafeSlice<T = any>(x: S<T> | T[] | null, i: number, n: number, checked: boolean): S<T> {
  if (n < 0) runtimePanic("unsafe.Slice: len out of range");
  let arr: T[], off: number, len: number, c: number;
  if (x === null) {
    if (checked) indexPanic(i, 0);
    if (n !== 0) runtimePanic("unsafe.Slice: ptr is nil and len is not zero");
    return null;
  } else if (x instanceof Slice) {
    [arr, off, len, c] = [x.$array, x.$offset, x.$length, x.$capacity];
  } else {
    [arr, off, len, c] = [x, 0, x.length, x.length];
  }
  if (checked && (i < 0 || i >= len)) indexPanic(i, len);
  if (i + n > c) runtimePanic("unsafe.Slice: len out of range (beyond the underlying array)");
  if (x instanceof Slice) made(x);
  reach(arr, off + i, off + i + n);
  return new Slice(arr, off + i, n, n);
}

// sliceData implements unsafe.SliceData: a pointer to the first element of
// the backing array (the element object itself for aggregates).
export function sliceData<T = any>(s: S<T>, aggregate: boolean): any {
  if (s === null) return null;
  if (s.$capacity === 0) return aggregate ? null : noElemPtr();
  if (aggregate) {
    reach(s.$array, s.$offset, s.$offset + 1);
    const e: any = s.$array[s.$offset];
    elemOrigins.set(e, { a: s.$array, i: s.$offset });
    return e;
  }
  return arrayElemPtr(made(s), s.$offset);
}

// elemOrigins remembers where the aggregate elements that unsafe.SliceData
// returned live, so that unsafe.Slice can rebuild a slice from them.
export const elemOrigins = new WeakMap<object, { a: any[]; i: number }>();
