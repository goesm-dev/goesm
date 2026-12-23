// Natives: the implementations of standard library functions that have no Go
// body (assembly, linkname, or a goesm replacement in internal/natives that
// leaves the body to the runtime), and of the few whose Go body goesm does
// not lower (internal/natives overrides).
//
// Generated code imports this module as $natives. Each native is an export
// named after the function's types.Func.FullName,
// "native$" + the name with every character other than letters, digits and
// _ replaced by "$": internal/bytealg.IndexByte is
// native$internal$bytealg$IndexByte. goesm reads the export names from this
// file, so a missing native is reported at compile time, and esbuild drops
// the natives a program does not call. A native of a function with several
// results returns them as an array, which the function moves into the
// result registers (results.ts).
//
// The set is fixed and owned by goesm.

// natives.ts is a separate module (@goesm/runtime/natives) that uses the
// runtime only through its public module, so split builds share one runtime.
import {
  GoMap, addressOf, boxOf, go, GoPanic, Goexit, Iface, Kind, ProgramExit, Slice, Type, assign, chanLen, copy, exitProcess,
  fromJSString, hostNodeFS, ifaceKeyString, implementsIface, isAggregate, load, toJSString, writeConsole, writeStd, writeSyncAll,
  makeSlice, mapLen, numGoroutine, runtimePanic, sizeOf, store, panic, append,
  tBool, tFloat32, tFloat64, tInt, tInt16, tInt32, tInt8, tString, tUint, tUint16, tUint32, tUint8,
  alignOf, arrayElemRef, arrayOf, bytesToString, c64, chanCap, chanOf, close, encodeRune, equal, fieldRef, canonical,
  funcOf, icall, makeChan, makeMap, mapClear, mapDelete, mapLookup, mapOf, mapRange, mapSet, methodKey, methodType,
  newPtr, plainPanic, ptrTo, runesToString, select, slice, sliceArray, sliceClear, sliceData,
  arrayCap, sliceElemRef, sliceLit, sliceToArrayPtr, sliceOf, stringToBytes, stringToRunes, getG, setGLSPropagate, ptrAt, topString,
  goThrown, typeArgsName, $R, tuple, untuple, jsNull, toRef, fromRef, isASCII, noteASCII, setHTTPServer, hostListen, hostBuiltin, decodeRuneAt,
} from "./index.ts";
import type { S } from "./index.ts";
import { fmtFixed, fmtShortest, formatFloat64, mayTie, parseFloat64, roundToEven, sprintf, tieScale } from "./fmt.ts";
import { AESKey, aesDecrypt, aesEncrypt, cbcDecrypt, cbcEncrypt, ctrXOR, gcmOpen, gcmSeal } from "./aes.ts";
import { Deflater, deflate, deflateDict, deflateFlush, deflateOutput, deflateReset } from "./deflate.ts";
import { adler32, crc32Castagnoli, crc32IEEE, huffmanInit, inflate, inflateBufio, inflateRest, inflateRestString } from "./flate.ts";
import { type HashState, hashConstantTimeSum, hashLoad, hashOnce, hashSave, hmacSum, md5, newHash, pbkdf2, sha1, sha224, sha256, sha384, sha512, sha512_224, sha512_256 } from "./hash.ts";
import { jsonMarshal, jsonSyntax, jsonUnmarshal, registerJSONErrors, registerTypeOf } from "./json.ts";
import { addEnumValue, addField, endPlan, newEnum, newPlan, protoMarshal, protoUnmarshal } from "./protojson.ts";

// ---- runtime ----

export function native$runtime$Goexit(): never {
  throw new Goexit();
}

export const native$runtime$NumGoroutine = numGoroutine;

// hostYield runs f in a new goroutine from a host task, after the microtasks
// (the runnable goroutines) and the timers and I/O callbacks that are due:
// setImmediate under Node.js, Bun and Deno, a MessageChannel elsewhere (no
// clamping, unlike setTimeout), setTimeout as the last resort.
const hostTask: (cb: () => void) => void = (() => {
  const g = globalThis as any;
  if (typeof g.setImmediate === "function") return (cb: () => void) => g.setImmediate(cb);
  if (typeof g.MessageChannel === "function") {
    const queue: (() => void)[] = [];
    let ch: any = null;
    return (cb: () => void) => {
      if (ch === null) {
        ch = new g.MessageChannel();
        ch.port1.onmessage = () => queue.shift()!();
      }
      queue.push(cb);
      ch.port2.postMessage(null);
    };
  }
  return (cb: () => void) => setTimeout(cb, 0);
})();

export function native$runtime$hostYield(f: () => any): void {
  hostTask(() => go(f, []));
}

export function native$runtime$GetTraceContextFromGLS(): any { return getG().traceContext; }
export function native$runtime$GetBaggageContainerFromGLS(): any { return getG().baggage; }
export function native$runtime$SetTraceContextToGLS(v: any): void { getG().traceContext = v; }
export function native$runtime$SetBaggageContainerToGLS(v: any): void { getG().baggage = v; }
export const native$runtime$setGLSPropagate = setGLSPropagate;

// ---- iter ----

// The coroutines of iter.Pull (internal/natives/patch/iter). newcoro starts
// f on a goroutine of its own that waits for the first coroswitch, and
// coroswitch hands control to the other side by resolving the Promise it
// waits on, then waits on one of its own: two Promises per value pulled,
// instead of the channel operations and wait queues of goroutines.
interface Coro {
  inside: boolean; // the coroutine is running
  wakeIn: (() => void) | null; // switches into the coroutine
  wakeOut: (() => void) | null; // switches out of it
}

export function native$iter$newcoro(f: (c: Coro) => any): Coro {
  const c: Coro = { inside: false, wakeIn: null, wakeOut: null };
  const started = new Promise<void>((resolve) => { c.wakeIn = resolve; });
  go(async () => {
    await started;
    try {
      await f(c);
    } finally {
      // Also on runtime.Goexit: control returns to the last switcher when
      // the coroutine ends.
      c.inside = false;
      const wake = c.wakeOut!;
      c.wakeOut = null;
      wake();
    }
  });
  return c;
}

export function native$iter$coroswitch(c: Coro): Promise<void> {
  if (c.inside) {
    c.inside = false;
    const wake = c.wakeOut!;
    return new Promise<void>((resolve) => { c.wakeIn = resolve; wake(); });
  }
  c.inside = true;
  const wake = c.wakeIn!;
  return new Promise<void>((resolve) => { c.wakeOut = resolve; wake(); });
}

// A sequence that is a function literal calling yield only directly, and
// blocking on nothing else, carries a generator of its body as $gen (see the
// lowering's seqGenerator), and Pull steps that instead: yield is a
// generator yield, unless the state's d (stop) makes it return false.
interface GenSeq {
  it: Generator<any, void, boolean>;
  // s is the generator's state: d once stop was called, and k the key of a
  // Seq2's last yield, whose value it yields.
  s: { d: boolean; k: any };
  v: any;
  started: boolean;
}

export function native$iter$seqGen(seq: Iface): GenSeq | null {
  const gen = seq.v?.$gen;
  if (gen === undefined) return null;
  const s = { d: false, k: null };
  return { it: gen(s), s, v: null, started: false };
}

export function native$iter$genNext(g: GenSeq): boolean {
  g.started = true;
  const r = g.it.next(true);
  if (r.done) return false;
  g.v = r.value;
  return true;
}

export function native$iter$genValue(g: GenSeq): any {
  return g.v;
}

export function native$iter$genKey(g: GenSeq): any {
  return g.s.k;
}

export function native$iter$genStop(g: GenSeq): void {
  g.s.d = true;
  if (g.started) g.it.next(false); // runs to the end: yield no longer waits
}

// ---- math and internal/strconv: float bits ----

const scratch = /* @__PURE__ */ new DataView(new ArrayBuffer(8));

export function native$math$Float64bits(f: number): bigint {
  scratch.setFloat64(0, f);
  return scratch.getBigUint64(0);
}

export function native$math$Float64frombits(b: bigint): number {
  scratch.setBigUint64(0, b);
  return scratch.getFloat64(0);
}

export function native$math$Float32bits(f: number): number {
  scratch.setFloat32(0, f);
  return scratch.getUint32(0);
}

export function native$math$Float32frombits(b: number): number {
  scratch.setUint32(0, b);
  return scratch.getFloat32(0);
}

// ---- math: functions with exactly specified results ----
//
// IEEE 754 fixes these results (Sqrt is correctly rounded), so the JS
// builtins return what Go's code would, much faster than its bit
// manipulation on BigInt (natives.Override).

export const native$math$archFloor = Math.floor;
export const native$math$archCeil = Math.ceil;
export const native$math$archTrunc = Math.trunc;
export const native$math$Floor = Math.floor;
export const native$math$Ceil = Math.ceil;
export const native$math$Trunc = Math.trunc;
export const native$math$Sqrt = Math.sqrt;

// Round rounds half away from zero.
export function native$math$Round(x: number): number {
  const t = Math.trunc(x);
  return Math.abs(x - t) >= 0.5 ? t + Math.sign(x) : t;
}

// RoundToEven rounds half to even. (Go's body shifts by a uint difference
// that wraps around, which an int-sized number does not.)
export function native$math$RoundToEven(x: number): number {
  const t = Math.trunc(x);
  const d = Math.abs(x - t);
  return d > 0.5 || (d === 0.5 && t % 2 !== 0) ? t + Math.sign(x) : t;
}

// Abs, Signbit and Copysign go through the bits only for NaN, whose sign
// bit the JS operators do not keep.
export function native$math$Abs(x: number): number {
  if (x === x) return Math.abs(x);
  scratch.setFloat64(0, x);
  scratch.setUint8(0, scratch.getUint8(0) & 0x7f);
  return scratch.getFloat64(0);
}

export function native$math$Signbit(x: number): boolean {
  if (x === x) return x < 0 || (x === 0 && 1 / x < 0);
  scratch.setFloat64(0, x);
  return (scratch.getUint8(0) & 0x80) !== 0;
}

export function native$math$Copysign(f: number, sign: number): number {
  if (f === f && sign === sign) return sign < 0 || (sign === 0 && 1 / sign < 0) ? -Math.abs(f) : Math.abs(f);
  scratch.setFloat64(0, sign);
  const s = scratch.getUint8(0) & 0x80;
  scratch.setFloat64(0, f);
  scratch.setUint8(0, (scratch.getUint8(0) & 0x7f) | s);
  return scratch.getFloat64(0);
}

export function native$math$Inf(sign: number): number {
  return sign >= 0 ? Infinity : -Infinity;
}

// Mod is fmod: JS's % computes the remainder exactly, with the sign of x,
// and has Go's special cases (NaN for an infinite x or a zero y, x for an
// infinite y).
export function native$math$Mod(x: number, y: number): number {
  return x % y;
}

// Max and Min: an infinity of the right sign wins over NaN in Go, and
// Math.max and Math.min already order -0 below +0.
export function native$math$Max(x: number, y: number): number {
  return x === Infinity || y === Infinity ? Infinity : Math.max(x, y);
}

export function native$math$Min(x: number, y: number): number {
  return x === -Infinity || y === -Infinity ? -Infinity : Math.min(x, y);
}

const smallestNormal = 2.2250738585072014e-308;

// Frexp and Ldexp are Go's frexp and ldexp, with the exponent field set in
// the high 32 bits of the float (DataView is big-endian by default).
export function native$math$Frexp(f: number): [number, number] {
  if (f === 0 || f !== f || f === Infinity || f === -Infinity) return [f, 0];
  let exp = 0;
  if (Math.abs(f) < smallestNormal) {
    f *= 4503599627370496; // 2^52
    exp = -52;
  }
  scratch.setFloat64(0, f);
  const hi = scratch.getUint32(0);
  exp += ((hi >>> 20) & 0x7ff) - 1022;
  scratch.setUint32(0, ((hi & 0x800fffff) | (1022 << 20)) >>> 0);
  return [scratch.getFloat64(0), exp];
}

export function native$math$Ldexp(frac: number, exp: number): number {
  if (frac === 0 || frac !== frac || frac === Infinity || frac === -Infinity) return frac;
  if (Math.abs(frac) < smallestNormal) {
    frac *= 4503599627370496;
    exp -= 52;
  }
  scratch.setFloat64(0, frac);
  const hi = scratch.getUint32(0);
  exp += ((hi >>> 20) & 0x7ff) - 1023;
  if (exp < -1075) return frac < 0 ? -0 : 0; // underflow
  if (exp > 1023) return frac < 0 ? -Infinity : Infinity; // overflow
  let m = 1;
  if (exp < -1022) {
    // a denormal: one rounding, by the multiplication
    exp += 53;
    m = 1.1102230246251565e-16; // 2^-53
  }
  scratch.setUint32(0, ((hi & 0x800fffff) | ((exp + 1023) << 20)) >>> 0);
  return m * scratch.getFloat64(0);
}

// Modf: the integer part is the truncation, and both parts keep the sign of
// f (Modf(-2) = -2, -0).
export function native$math$Modf(f: number): [number, number] {
  if (f === 0) return [f, f];
  const i = Math.trunc(f);
  const frac = f - i;
  return [i, frac === 0 && f < 0 ? -0 : frac];
}

export const native$internal$strconv$float64bits = native$math$Float64bits;
export const native$internal$strconv$float64frombits = native$math$Float64frombits;
export const native$internal$strconv$float32bits = native$math$Float32bits;

// formatBits formats u (negated first if neg) in base, the strconv way:
// appended to dst, or as a string.
export function native$internal$strconv$formatBits(
  dst: S<number>, u: bigint, base: number, neg: boolean, append_: boolean,
): [S<number>, string] {
  if (base < 2 || base === 10 || base > 36) {
    panic(new Iface(tString, "strconv: illegal AppendInt/FormatInt base"));
  }
  const s = (neg ? "-" + BigInt.asUintN(64, -u).toString(base) : u.toString(base));
  if (!append_) return [null, s];
  const b: number[] = new Array(s.length);
  for (let i = 0; i < s.length; i++) b[i] = s.charCodeAt(i);
  return [append(dst, b, () => 0), ""];
}
export const native$internal$strconv$float32frombits = native$math$Float32frombits;

// formatDecimal and itoa are strconv's base 10 (patch
// internal/strconv/itoa.go), through String below 2^53 (beyond, it writes
// the shortest digits that read back, not all of them).
export function native$internal$strconv$formatDecimal(u: bigint, neg: boolean): string {
  const s = u < 9007199254740992n ? String(Number(u)) : u.toString();
  return neg ? "-" + s : s;
}

// The general categories of runes, from the engine's Unicode tables instead of
// Go's. A page of 256 runes is classified when one of its runes is first asked
// for, with one scan per category, and kept: a byte per rune with the flags of
// the constants in the unicode patch (graphic.go).
const runeCategories = [/\p{Lu}+/gu, /\p{Ll}+/gu, /[\p{Lt}\p{Lm}\p{Lo}]+/gu, /\p{M}+/gu, /\p{N}+/gu, /\p{P}+/gu, /\p{S}+/gu, /\p{Zs}+/gu];
function pageRunes(page: number): string {
  let runes = "";
  for (let i = 0; i < 256; i++) runes += String.fromCodePoint((page << 8) | i);
  return runes;
}
let runePages: (Uint8Array | undefined)[] | null = null;
function runePage(page: number): Uint8Array {
  const flags = new Uint8Array(256), runes = pageRunes(page);
  const width = page > 0xff ? 2 : 1; // code units per rune
  runeCategories.forEach((category, k) => {
    for (const m of runes.matchAll(category)) flags.fill(1 << k, m.index / width, (m.index + m[0].length) / width);
  });
  return flags;
}
export function native$unicode$runeClass(r: number): number {
  if (r < 0 || r > 0x10ffff) return 0;
  const page = (runePages ??= new Array(0x1100))[r >> 8] ??= runePage(r >> 8);
  return page[r & 0xff];
}

// strconv.IsPrint beyond Latin-1, and the graphic runes it leaves out
// (patch strconv/quote.go). Quoting is in nearly every bundle, for an error's
// message, and seldom of a rune beyond Latin-1: a pattern each is smaller than
// runeClass.
const printRune = /^[\p{L}\p{M}\p{N}\p{P}\p{S}]$/u;
const spaceRune = /^\p{Zs}$/u;
export function native$strconv$isPrint(r: number): boolean {
  return r >= 0 && r <= 0x10ffff && printRune.test(String.fromCodePoint(r));
}
export function native$strconv$isSpace(r: number): boolean {
  return r >= 0 && r <= 0x10ffff && spaceRune.test(String.fromCodePoint(r));
}

// strings.ToUpper and ToLower of ASCII strings (see the strings patch). A Go
// string holds bytes as UTF-16 code units below 256.
export const native$strings$isASCII = isASCII;
// utf8.ValidString of an ASCII string (see the unicode/utf8 patch).
export const native$unicode$utf8$isASCII = isASCII;
// strings.Replacer (patch strings/replace.go) as one RegExp, a character
// class when the olds are single bytes. Alternation tries the olds in
// argument order, as Go does. An empty old matches where no earlier old does; Go then
// still tries the olds after it at the same place, which the optional group
// does here.
export function native$strings$replacerOf(oldnew: S<string>): any {
  const n = oldnew === null ? 0 : oldnew.$length;
  const news = new Map<string, string>();
  const olds: string[] = [];
  let empty = -1;
  let bytes = true;
  for (let i = 0; i + 1 < n; i += 2) {
    const o = oldnew!.$array[oldnew!.$offset + i];
    if (news.has(o)) continue;
    news.set(o, oldnew!.$array[oldnew!.$offset + i + 1]);
    if (o === "") {
      empty = olds.length;
      continue;
    }
    olds.push(o.replace(/[.*+?^${}()|[\]\\/-]/g, "\\$&"));
    bytes &&= o.length === 1;
  }
  let src: string;
  if (empty >= 0) {
    const after = olds.slice(empty).join("|");
    src = olds.slice(0, empty).concat(after ? "(" + after + ")?" : "").join("|");
  } else if (olds.length === 0) {
    return null;
  } else {
    src = bytes ? "[" + olds.join("") + "]" : olds.join("|");
  }
  return { re: new RegExp(src, "g"), news, empty: empty >= 0 ? news.get("")! : null };
}

export function native$strings$replaceAll(r: any, s: string): string {
  if (r === null) return s;
  if (r.empty === null) return s.replace(r.re, (m: string) => r.news.get(m));
  return s.replace(r.re, (m: string, after: unknown) =>
    typeof after === "string" ? r.empty + r.news.get(after) : m === "" ? r.empty : r.news.get(m),
  );
}

export function native$strings$upperASCII(s: string): string {
  const u = s.toUpperCase();
  noteASCII(u);
  return u;
}
export function native$strings$lowerASCII(s: string): string {
  const l = s.toLowerCase();
  noteASCII(l);
  return l;
}

// unicode.ToUpper and ToLower beyond ASCII (see the unicode patch). The
// engine's mapping is the full one: where it gives several runes, Go's simple
// mapping is the rune itself, except for U+0130 (to i) and the Greek letters
// with ypogegrammeni (to the ones with prosgegrammeni).
export function native$unicode$lowerRune(r: number): number {
  if (!hasCase(r)) return r;
  const l = String.fromCodePoint(r).toLowerCase();
  const c = l.codePointAt(0)!;
  if (l.length === (c > 0xffff ? 2 : 1)) return c;
  return r === 0x130 ? 0x69 : r;
}
export function native$unicode$upperRune(r: number): number {
  if (!hasCase(r)) return r;
  const u = String.fromCodePoint(r).toUpperCase();
  const c = u.codePointAt(0)!;
  if (u.length === (c > 0xffff ? 2 : 1)) return c;
  if (r >= 0x1f80 && r <= 0x1faf && (r & 15) < 8) return r + 8;
  return r === 0x1fb3 || r === 0x1fc3 || r === 0x1ff3 ? r + 9 : r;
}
// hasCase reports whether the engine maps the case of a rune in the page of
// 256 runes that has r. Few pages do, and a loop over the runes of a script or
// a character class asks for thousands of runes that have none.
let casePages: Uint8Array | null = null; // per page: 0 not known, 1 without case, 2 with
function hasCase(r: number): boolean {
  if (r < 0 || r > 0x10ffff) return false;
  const page = r >> 8;
  let c = (casePages ??= new Uint8Array(0x1100))[page];
  if (c === 0) {
    const runes = pageRunes(page);
    casePages[page] = c = runes.toLowerCase() === runes && runes.toUpperCase() === runes ? 1 : 2;
  }
  return c === 2;
}

// slices.Sort of integers and strings (see the slices patch). A Go string's
// code units are its bytes, so the default sort's order is Go's; integers
// are sorted as numbers in a typed array, an Int32Array when they fit, which
// the engines sort faster than a Float64Array.
export function native$slices$sortBuiltin(i: Iface): boolean {
  const t = i.t.elem!, x: S<any> = i.v;
  let tmp: { sort(): unknown; [i: number]: any };
  const n = x === null ? 0 : x.$length;
  switch (t.kind) {
    case Kind.String:
      if (n < 2) return true;
      if (x!.$offset === 0 && n === x!.$array.length) {
        (x!.$array as string[]).sort(); // the whole backing array, in place
        return true;
      }
      tmp = (x!.$array as any[]).slice(x!.$offset, x!.$offset + n);
      break;
    case Kind.Int: case Kind.Int8: case Kind.Int16: case Kind.Int32:
    case Kind.Uint: case Kind.Uint8: case Kind.Uint16: case Kind.Uint32: case Kind.Uintptr:
      if (n < 2) return true;
      if (x!.$array instanceof Uint8Array) {
        x!.$array.subarray(x!.$offset, x!.$offset + n).sort();
        return true;
      }
      tmp = int32Copy(x!.$array, x!.$offset, n) ?? new Float64Array(n);
      break;
    case Kind.Int64:
      if (n < 2) return true;
      tmp = new BigInt64Array(n);
      break;
    case Kind.Uint64:
      if (n < 2) return true;
      tmp = new BigUint64Array(n);
      break;
    default:
      return false;
  }
  const a = x!.$array, off = x!.$offset;
  if (t.kind !== Kind.String && !(tmp instanceof Int32Array)) for (let i = 0; i < n; i++) tmp[i] = a[off + i];
  tmp.sort();
  for (let i = 0; i < n; i++) a[off + i] = tmp[i];
  return true;
}

// int32Copy is a[off:off+n] in an Int32Array, or null if a value does not
// fit.
function int32Copy(a: number[], off: number, n: number): Int32Array | null {
  const r = new Int32Array(n);
  for (let i = 0; i < n; i++) {
    const v = a[off + i];
    if ((v | 0) !== v) return null;
    r[i] = v;
  }
  return r;
}

// encoding/json's Marshal and Unmarshal of plain values (see the
// encoding/json patch and json.ts).
export function native$encoding$json$fastMarshal(v: Iface | null): S<number> {
  return jsonMarshal(v);
}
// Encoder.Encode of plain values (see the patch of v2_stream.go): Marshal's
// text, with <, > and & as they are unless escapeHTML is set.
export function native$encoding$json$fastEncode(v: Iface | null, escapeHTML: boolean): S<number> {
  return jsonMarshal(v, escapeHTML);
}
export function native$encoding$json$fastUnmarshal(data: S<number>, v: Iface | null): boolean {
  return jsonUnmarshal(data, v);
}
// encoding/json's checkValid (see the patch of v2_scanner.go): the message
// and offset of json v2's syntax error, or "" if there is none.
export function native$encoding$json$syntaxError(data: S<number>): [string, number] {
  return jsonSyntax(bytesToString(data)) ?? ["", 0];
}
// protojson's Marshal and Unmarshal (see the patches of
// google.golang.org/protobuf/encoding/protojson and protojson.ts).
export const native$google$golang$org$protobuf$encoding$protojson$goesmMarshal = protoMarshal;
export const native$google$golang$org$protobuf$encoding$protojson$goesmUnmarshal = protoUnmarshal;
export const native$google$golang$org$protobuf$encoding$protojson$goesmNewPlan = newPlan;
export const native$google$golang$org$protobuf$encoding$protojson$goesmAddField = addField;
export const native$google$golang$org$protobuf$encoding$protojson$goesmEndPlan = endPlan;
export const native$google$golang$org$protobuf$encoding$protojson$goesmNewEnum = newEnum;
export const native$google$golang$org$protobuf$encoding$protojson$goesmAddEnumValue = addEnumValue;
export function native$encoding$json$registerErrors(
  syntax: (msg: string, off: bigint) => Iface,
  type: (value: string, ptr: Iface, off: bigint, struct: string, field: string) => Iface,
  invalid: (ptr: Iface) => Iface,
): boolean {
  registerJSONErrors({ syntax, type, invalid });
  return true;
}
export function native$reflect$registerTypeOf(f: (ptr: Iface) => Iface, typePtr: Iface): boolean {
  registerTypeOf(f, typePtr);
  return true;
}

// fmt.Sprintf's fast path (see the fmt patch).
export function native$fmt$indexPercent(s: string, from: number): number {
  return s.indexOf("%", from);
}
// fmtInt and fmtUint format an int or a uint (JS numbers) for the verb
// %d or %v (base 10), %x or %X (base 16), or return "" for other verbs and
// with a precision.
export function native$fmt$fmtInt(v: number, verb: number, prec: number): string {
  const base = prec >= 0 ? 0 : verb === 100 || verb === 118 ? 10 : verb === 120 || verb === 88 ? 16 : 0; // d v x X
  if (base === 0) return "";
  const s = Number.isSafeInteger(v) ? v.toString(base) : BigInt.asIntN(64, BigInt(v)).toString(base);
  return verb === 88 ? s.toUpperCase() : s;
}
export function native$fmt$fmtUint(v: number, verb: number, prec: number): string {
  const base = prec >= 0 ? 0 : verb === 100 || verb === 118 ? 10 : verb === 120 || verb === 88 ? 16 : 0;
  if (base === 0) return "";
  const s = Number.isSafeInteger(v) && v >= 0 ? v.toString(base) : BigInt.asUintN(64, BigInt(v)).toString(base);
  return verb === 88 ? s.toUpperCase() : s;
}
// fmt's fast paths (see the fmt patch and fmt.ts).
export const native$fmt$fmtFixed = fmtFixed;
export const native$fmt$fmtShortest = fmtShortest;

// strconv's FormatFloat, AppendFloat and ParseFloat of a float64, where
// the lowering calls them (strconvcall.go).
export const native$strconv$formatFloat64JS = formatFloat64;
export const native$strconv$parseFloat64JS = parseFloat64;
export function native$fmt$jsSprintf(format: string, a: S<Iface | null>): [string, boolean] {
  const s = sprintf(format, a);
  return s === null ? ["", false] : [s, true];
}

// regexp's matching with a RegExp (see the regexp patch and
// internal/lower/regexpjs.go). The RegExp, over UTF-16 code units with
// the runes above U+FFFF spelled as surrogate pairs, matches an ASCII
// string as it is and another string decoded as Go decodes it, each
// invalid byte becoming U+FFFD, and positions are mapped back to bytes. The
// latest string decoded is kept for the searches that follow on it.
interface Rx {
  src: string;
  // 0, rxEmpty or rxBytes.
  kind: number;
  // The number of capture groups, and their names, separated by commas.
  nsub: number;
  names: string;
  // The RegExp with the flag g, and with d too, made when first needed.
  g: RegExp | null;
  d: RegExp | null;
  // The latest template of ReplaceAllString and its translation, which
  // String.replace takes unless several is set.
  repl: string;
  tmpl: string;
  several: boolean;
}
// The pattern can match the empty string.
const rxEmpty = 1;
// The pattern matches only ASCII characters, and not the empty string: it
// matches the same bytes in the Go string itself, whatever else is in it.
const rxBytes = 2;

export function native$regexp$newJS(src: string, kind: number, nsub: number, names: string): Rx {
  return { src, kind, nsub, names, g: null, d: null, repl: "", tmpl: "", several: false };
}

let rxLast = "", rxText = "", rxOffs: Uint32Array = new Uint32Array(1);
// The byte offsets of the code units of the string rxInput returned last,
// and of its end, or null if it returned the Go string itself.
let rxAt: Uint32Array | null = null;

function rxInput(rx: Rx, s: string): string {
  rxAt = null;
  if (rx.kind === rxBytes || isASCII(s)) return s;
  if (s !== rxLast) {
    const units: number[] = [], offs: number[] = [];
    for (let i = 0; i < s.length;) {
      const r = decodeRuneAt(s, i), w = $R.r1;
      if (r > 0xffff) {
        units.push(0xd800 + ((r - 0x10000) >> 10), 0xdc00 + ((r - 0x10000) & 0x3ff));
        offs.push(i, i);
      } else {
        units.push(r);
        offs.push(i);
      }
      i += w;
    }
    offs.push(s.length);
    let t = "";
    for (let i = 0; i < units.length; i += 8192) t += String.fromCharCode(...units.slice(i, i + 8192));
    rxLast = s;
    rxText = t;
    rxOffs = Uint32Array.from(offs);
  }
  rxAt = rxOffs;
  return rxText;
}

const rxRe = (rx: Rx) => (rx.g ??= new RegExp(rx.src, "g"));
const rxReD = (rx: Rx) => (rx.d ??= new RegExp(rx.src, "dg"));

export function native$regexp$execJS(rx: Rx, s: string, pos: number, ncap: number): S<number> | null {
  const t = rxInput(rx, s), offs = rxAt;
  let start = pos;
  if (offs !== null) {
    // The code unit at byte offset pos, the start of a rune.
    let lo = 0, hi = offs.length - 1;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (offs[mid] < pos) lo = mid + 1;
      else hi = mid;
    }
    start = lo;
  }
  const re = ncap > 2 ? rxReD(rx) : rxRe(rx);
  re.lastIndex = start;
  let m = re.exec(t);
  // An empty match can fall between the halves of a surrogate pair, where
  // no rune boundary is.
  while (m !== null && offs !== null && m.index > 0 && offs[m.index] === offs[m.index - 1]) {
    re.lastIndex = m.index + 1;
    m = re.exec(t);
  }
  return m === null ? null : sliceLit(rxBounds(m, ncap, offs));
}

// rxBounds returns the byte offsets of the bounds of the first ncap/2
// groups of m, -1 for a group that did not match.
function rxBounds(m: RegExpExecArray, ncap: number, offs: Uint32Array | null): number[] {
  const at = (i: number) => (offs === null ? i : offs[i]);
  if (ncap === 2) return [at(m.index), at(m.index + m[0].length)];
  const out: number[] = [];
  for (let i = 0; i < ncap >> 1; i++) {
    const g = m.indices![i];
    if (g === undefined) out.push(-1, -1);
    else out.push(at(g[0]), at(g[1]));
  }
  return out;
}

export function native$regexp$matchJS(rx: Rx, s: string): boolean {
  const t = rxInput(rx, s);
  if (rxAt !== null && rx.kind === rxEmpty) {
    // rxEach leaves out an empty match between the halves of a surrogate
    // pair.
    let found = false;
    rxEach(rx, s, 1, false, () => { found = true; });
    return found;
  }
  const re = rxRe(rx);
  re.lastIndex = 0;
  return re.test(t);
}

// rxEach calls f with the first n matches of rx in s, all if n is negative,
// that Go's regexp finds, and their bounds in bytes: a RegExp also finds an
// empty match right after another match. With d, the matches of a decoded
// string have indices.
function rxEach(rx: Rx, s: string, n: number, d: boolean, f: (m: RegExpExecArray, a: number, b: number, offs: Uint32Array | null) => void): void {
  const t = rxInput(rx, s), offs = rxAt;
  const re = d ? rxReD(rx) : rxRe(rx);
  re.lastIndex = 0;
  for (let end = -1; n !== 0;) {
    const m = re.exec(t);
    if (m === null) break;
    const i = m.index, j = i + m[0].length;
    if (i === j) {
      re.lastIndex = j + 1;
      if (i === end || (offs !== null && i > 0 && offs[i] === offs[i - 1])) continue;
    }
    end = j;
    n--;
    if (offs === null) f(m, i, j, offs);
    else f(m, offs[i], offs[j], offs);
  }
}

// rxGroups returns the groups of the match m of rx in s, "" for one that did
// not match.
function rxGroups(m: RegExpExecArray, s: string, offs: Uint32Array | null): S<string> {
  const out: string[] = [];
  for (let i = 0; i < m.length; i++) {
    const g = m[i];
    if (g === undefined) out.push("");
    else if (offs === null) out.push(g);
    else out.push(s.slice(offs[m.indices![i]![0]], offs[m.indices![i]![1]]));
  }
  return sliceLit(out);
}

export function native$regexp$findJS(rx: Rx, s: string): S<string> | null {
  let r: S<string> | null = null;
  const t = rxInput(rx, s);
  if (rxAt !== null) {
    rxEach(rx, s, 1, true, (m, _a, _b, offs) => { r = rxGroups(m, s, offs); });
    return r;
  }
  const re = rxRe(rx);
  re.lastIndex = 0;
  const m = re.exec(t);
  return m === null ? null : rxGroups(m, s, null);
}

export function native$regexp$findAllJS(rx: Rx, s: string, n: number): S<string> | null {
  const t = rxInput(rx, s);
  if (n < 0 && rxAt === null && rx.kind !== rxEmpty) {
    const m = t.match(rxRe(rx));
    return m === null ? null : sliceLit(m);
  }
  const out: string[] = [];
  rxEach(rx, s, n, false, (_m, a, b) => out.push(s.slice(a, b)));
  return out.length === 0 ? null : sliceLit(out);
}

export function native$regexp$findAllSubJS(rx: Rx, s: string, n: number): S<S<string>> | null {
  rxInput(rx, s);
  const out: S<string>[] = [];
  rxEach(rx, s, n, rxAt !== null, (m, _a, _b, offs) => out.push(rxGroups(m, s, offs)));
  return out.length === 0 ? null : sliceLit(out);
}

export function native$regexp$findAllIndexJS(rx: Rx, s: string, n: number, ncap: number): S<S<number>> | null {
  const out: S<number>[] = [];
  rxEach(rx, s, n, ncap > 2, (m, _a, _b, offs) => out.push(sliceLit(rxBounds(m, ncap, offs))));
  return out.length === 0 ? null : sliceLit(out);
}

export function native$regexp$boundsJS(rx: Rx, s: string): S<number> {
  const out: number[] = [];
  rxEach(rx, s, -1, false, (_m, a, b) => out.push(a, b));
  return sliceLit(out);
}

export function native$regexp$splitJS(rx: Rx, s: string): S<string> | null {
  if (rx.kind === rxEmpty || rx.nsub > 0) return null;
  const t = rxInput(rx, s);
  return rxAt === null ? sliceLit(t.split(rxRe(rx))) : null;
}

// ReplaceAllString and, with literal, ReplaceAllLiteralString.
export function native$regexp$replaceJS(rx: Rx, s: string, repl: string, literal: boolean): string {
  if (literal) repl = repl.replaceAll("$", "$$$$");
  else {
    if (repl !== rx.repl) {
      rx.tmpl = rxTemplate(rx, repl);
      rx.repl = repl;
    }
    repl = rx.tmpl;
  }
  const t = rxInput(rx, s);
  if (rxAt === null && rx.kind !== rxEmpty && (literal || !rx.several)) return t.replace(rxRe(rx), repl);
  // Strings, and what to put between them: "$", or the first of the groups
  // that matched.
  const parts = repl.split(/\$(\$|&|\d\d|<[\d,]*>)/);
  const groups = parts.map((p, i) => (i & 1 && p !== "$" ? (p === "&" ? [0] : p.match(/\d+/g)!.map(Number)) : null));
  let out = "", end = 0;
  rxEach(rx, s, -1, rxAt !== null && parts.length > 1, (m, a, b, offs) => {
    out += s.slice(end, a) + parts[0];
    for (let i = 1; i < parts.length; i += 2) {
      const g = groups[i] === null ? undefined : groups[i]!.find((g) => m[g] !== undefined);
      if (groups[i] === null) out += "$";
      else if (g === 0) out += s.slice(a, b);
      else if (g !== undefined) out += offs === null ? m[g] : s.slice(offs[m.indices![g]![0]], offs[m.indices![g]![1]]);
      out += parts[i + 1];
    }
    end = b;
  });
  return out + s.slice(end);
}

// rxTemplate translates the template repl of Regexp.Expand to one of
// String.replace: $& for $0, $01 for the first group. A template refers to a
// group by number or name; one that is not there is "". A name that several
// groups have is the first of them that matched, $<1,2>, which String.replace
// does not have.
function rxTemplate(rx: Rx, repl: string): string {
  let out = "";
  rx.several = false;
  for (;;) {
    const i = repl.indexOf("$");
    if (i < 0) return out + repl;
    out += repl.slice(0, i);
    repl = repl.slice(i + 1);
    if (repl.startsWith("$")) {
      out += "$$";
      repl = repl.slice(1);
      continue;
    }
    const brace = repl.startsWith("{") ? 1 : 0;
    let j = brace;
    while (j < repl.length) {
      const r = decodeRuneAt(repl, j);
      if (!/^[\p{L}\p{Nd}_]$/u.test(String.fromCodePoint(r))) break;
      j += $R.r1;
    }
    const name = repl.slice(brace, j);
    if (name === "" || (brace > 0 && repl[j] !== "}")) {
      out += "$$";
      continue;
    }
    repl = repl.slice(j + brace);
    // A number with a leading zero is a name.
    const num = /^(0|[1-9]\d{0,8})$/.test(name);
    const g = num ? [+name] : rx.names.split(",").flatMap((n, i) => (n === name ? [i + 1] : []));
    if (g.length > 1) {
      out += "$<" + g + ">";
      rx.several = true;
    } else if (g[0] === 0) out += "$&";
    else if (g[0] <= rx.nsub) out += "$" + (g[0] < 10 ? "0" : "") + g[0];
  }
}

// strings.Split with a separator and strings.Join (see the strings patch).
export function native$strings$splitAll(s: string, sep: string): S<string> {
  return sliceLit(s.split(sep));
}
export function native$strings$joinAll(elems: S<string>, sep: string): string {
  if (elems === null || elems.$length === 0) return "";
  const a = elems.$array as string[];
  if (elems.$offset === 0 && elems.$length === a.length) return a.join(sep);
  return a.slice(elems.$offset, elems.$offset + elems.$length).join(sep);
}

// strings.HasPrefix, HasSuffix, Index and LastIndex, and Count of a
// substring that is not empty (see the patches of internal/stringslite and
// strings).
export function native$internal$stringslite$hasPrefix(s: string, prefix: string): boolean {
  return s.startsWith(prefix);
}
export function native$internal$stringslite$hasSuffix(s: string, suffix: string): boolean {
  return s.endsWith(suffix);
}
export function native$internal$stringslite$indexString(s: string, substr: string): number {
  return s.indexOf(substr);
}
export function native$strings$lastIndexString(s: string, substr: string): number {
  return s.lastIndexOf(substr);
}
export function native$strings$countString(s: string, substr: string): number {
  let n = 0;
  for (let i = s.indexOf(substr); i >= 0; i = s.indexOf(substr, i + substr.length)) n++;
  return n;
}

// strings.Replace of old, not empty, by new_, everywhere (see the strings
// patch). A "$" in the replacement is a pattern for replaceAll, "$$" is "$".
export function native$strings$replaceString(s: string, old: string, new_: string): string {
  return s.replaceAll(old, new_.indexOf("$") < 0 ? new_ : new_.replaceAll("$", "$$$$"));
}

// strings.Replace of the first n instances of old, not empty (see the
// strings patch).
export function native$strings$replaceFirst(s: string, old: string, new_: string, n: number): string {
  let r = "", start = 0;
  for (let i; n > 0 && (i = s.indexOf(old, start)) >= 0; n--) {
    r += s.substring(start, i) + new_;
    start = i + old.length;
  }
  return start === 0 ? s : r + s.substring(start);
}

// strings.TrimSpace's ASCII part (see the strings patch): the engine's
// trim, whose white space below 256 is Go's ASCII white space and the byte
// 0xA0, which a Go string can hold alone and the loop leaves alone.
export function native$strings$trimASCIISpace(s: string): string {
  if (s.indexOf("\xa0") < 0) return s.trim();
  let lo = 0, hi = s.length;
  for (let c = s.charCodeAt(lo); lo < hi && (c === 0x20 || (c >= 0x09 && c <= 0x0d)); c = s.charCodeAt(++lo));
  for (let c = s.charCodeAt(hi - 1); hi > lo && (c === 0x20 || (c >= 0x09 && c <= 0x0d)); c = s.charCodeAt(--hi - 1));
  return s.substring(lo, hi);
}

// strings.TrimSpace's Unicode part (see the strings patch): the white space
// of Go's unicode.IsSpace, as UTF-8, at either end. A rune's encoding at
// the start or the end of a string is what DecodeRuneInString and
// DecodeLastRuneInString read there.
const unicodeSpace = [
  "\t", "\n", "\v", "\f", "\r", " ", "\xc2\x85", "\xc2\xa0", "\xe1\x9a\x80", "\xe2\x80\x80", "\xe2\x80\x81", "\xe2\x80\x82",
  "\xe2\x80\x83", "\xe2\x80\x84", "\xe2\x80\x85", "\xe2\x80\x86", "\xe2\x80\x87", "\xe2\x80\x88", "\xe2\x80\x89",
  "\xe2\x80\x8a", "\xe2\x80\xa8", "\xe2\x80\xa9", "\xe2\x80\xaf", "\xe2\x81\x9f", "\xe3\x80\x80",
];
export function native$strings$trimUnicodeSpace(s: string): string {
  let lo = 0, hi = s.length;
  outer: while (lo < hi) {
    for (const w of unicodeSpace) {
      if (hi - lo >= w.length && s.startsWith(w, lo)) {
        lo += w.length;
        continue outer;
      }
    }
    break;
  }
  outer: while (hi > lo) {
    for (const w of unicodeSpace) {
      if (hi - lo >= w.length && s.endsWith(w, hi)) {
        hi -= w.length;
        continue outer;
      }
    }
    break;
  }
  return s.substring(lo, hi);
}

// strings.IndexAny, LastIndexAny, Trim, TrimLeft and TrimRight (see the
// strings patch). A valid UTF-8 sequence in a string is the rune the Go
// functions decode there, so it is looked for in the set as a substring.
// inSet reports whether set has the rune r, of width w, at s[i]: a rune
// U+FFFD, also an invalid byte, is in it if set has any of these.
function inSet(set: string, s: string, i: number, r: number, w: number): boolean {
  if (r !== 0xfffd) return set.indexOf(w === 1 ? s[i] : s.substring(i, i + w)) >= 0;
  for (let j = 0; j < set.length; j += $R.r1) if (decodeRuneAt(set, j) === r) return true;
  return false;
}

// lastRuneAt is decodeRuneAt for the rune that ends at s[hi].
function lastRuneAt(s: string, hi: number): number {
  const c = s.charCodeAt(hi - 1);
  if (c >= 0x80) {
    let k = 2;
    while (k < 4 && (s.charCodeAt(hi - k) & 0xc0) === 0x80) k++;
    const r = k <= hi ? decodeRuneAt(s, hi - k) : 0;
    if ($R.r1 === k && k <= hi) return r;
  }
  $R.r1 = 1;
  return c < 0x80 ? c : 0xfffd;
}

// anyREs are the RegExps of the sets IndexAny searched for lately, most of
// which are constants of the program: a character class of the ASCII bytes
// and the other runes' bytes, null if the set has U+FFFD or an invalid
// byte.
const anyREs = new Map<string, RegExp | null>();
function anyRE(set: string): RegExp | null {
  let re = anyREs.get(set);
  if (re !== undefined) return re;
  let bytes = "", runes = "";
  re = null;
  for (let i = 0; i < set.length; i += $R.r1) {
    const r = decodeRuneAt(set, i);
    if (r === 0xfffd) break;
    if (r < 0x80) bytes += "\\x" + (r < 16 ? "0" : "") + r.toString(16);
    else runes += "|" + set.substring(i, i + $R.r1);
    if (i + $R.r1 === set.length) re = new RegExp(bytes === "" ? runes.substring(1) : "[" + bytes + "]" + runes);
  }
  if (anyREs.size >= 100) anyREs.clear();
  anyREs.set(set, re);
  return re;
}

export function native$strings$indexAny(s: string, chars: string): number {
  if (chars === "" || s === "") return -1;
  const re = anyRE(chars);
  if (re !== null) return s.search(re);
  for (let i = 0, w; i < s.length; i += w) {
    const r = decodeRuneAt(s, i);
    w = $R.r1;
    if (inSet(chars, s, i, r, w)) return i;
  }
  return -1;
}
export function native$strings$lastIndexAny(s: string, chars: string): number {
  for (let i = s.length; i > 0;) {
    const r = lastRuneAt(s, i), w = $R.r1;
    i -= w;
    if (inSet(chars, s, i, r, w)) return i;
  }
  return -1;
}
export function native$strings$trimAny(s: string, cutset: string, left: boolean, right: boolean): string {
  let lo = 0, hi = s.length;
  // The right end first, as Go does, which matters for a rune cut off by
  // the removal of an invalid byte.
  while (right && hi > 0) {
    const r = lastRuneAt(s, hi), w = $R.r1;
    if (!inSet(cutset, s, hi - w, r, w)) break;
    hi -= w;
  }
  while (left && lo < hi) {
    let r = decodeRuneAt(s, lo), w = $R.r1;
    if (lo + w > hi) (r = 0xfffd), (w = 1);
    if (!inSet(cutset, s, lo, r, w)) break;
    lo += w;
  }
  return s.substring(lo, hi);
}

// strings.Fields of an ASCII string, Repeat, and EqualFold up to the first
// byte that is not ASCII (see the strings patch).
export function native$strings$fieldsASCII(s: string): S<string> {
  return sliceLit((s.match(/[^\t-\r ]+/g) as string[] | null) ?? []);
}
export function native$strings$repeatString(s: string, n: number): string {
  return s.repeat(n);
}
export function native$strings$equalFoldASCII(s: string, t: string): number {
  const n = Math.min(s.length, t.length);
  for (let i = 0; i < n; i++) {
    const a = s.charCodeAt(i), b = t.charCodeAt(i);
    if ((a | b) >= 0x80) return i;
    if (a !== b) {
      const l = a | 0x20;
      if (l !== (b | 0x20) || l < 0x61 || l > 0x7a) return -2;
    }
  }
  return s.length === t.length ? -1 : -2;
}

// strings.Split with an empty separator (see the strings patch): the
// string's runes as DecodeRuneInString reads them, an invalid byte alone.
export function native$strings$explodeAll(s: string): S<string> {
  const a: string[] = [];
  for (let i = 0; i < s.length;) {
    decodeRuneAt(s, i);
    const w = $R.r1;
    a.push(s.substring(i, i + w));
    i += w;
  }
  return sliceLit(a);
}

// strings.Builder's WriteByte (see the strings patch).
export function native$strings$byteString(c: number): string {
  return String.fromCharCode(c);
}

// pow10 is internal/strconv's pow10Tab[p-pow10Min] (see the patch of
// uscale.go), computed as pow10gen.go does: the 128-bit mantissa of 10**p,
// scaled so that its high bit is set and rounded up, as hi and the
// negated lo.
const pow10s = new Map<number, [bigint, bigint]>();
export function native$internal$strconv$pow10(p: number): [bigint, bigint] {
  let r = pow10s.get(p);
  if (r !== undefined) return r;
  const n = 10n ** BigInt(Math.abs(p));
  const bits = n.toString(2).length;
  let d: bigint, exact: boolean;
  if (p >= 0) {
    const be = 128 - bits;
    d = be >= 0 ? n << BigInt(be) : n >> BigInt(-be);
    exact = be >= 0 || d << BigInt(-be) === n;
  } else {
    // 2**be / 10**-p in [2**127, 2**128): 10**-p is not a power of 2.
    const num = 1n << BigInt(127 + bits);
    d = num / n;
    exact = d * n === num;
  }
  const mask = (1n << 64n) - 1n;
  let hi = d >> 64n, lo = d & mask;
  if (!exact) {
    lo = (lo + 1n) & mask;
    if (lo === 0n) hi++;
  }
  if (lo !== 0n) {
    hi++;
    lo = (1n << 64n) - lo;
  }
  r = [hi & mask, lo];
  pow10s.set(p, r);
  return r;
}

export function native$internal$strconv$itoa(i: number): string {
  return Number.isSafeInteger(i) ? String(i) : BigInt.asIntN(64, BigInt(i)).toString();
}

// ftoaDigits writes the decimal digits of the float64 val to buf for
// strconv's fmtEFG (patch internal/strconv/ftoa.go): the shortest digits
// that read back as val if prec < 0, else val correctly rounded to prec
// digits for fmt ('e': prec+1 significant digits, 'g': prec, 'f': prec
// after the point). It returns the decimal point position and the number of
// digits without trailing zeros, or ok == false (zero, NaN, ±Inf, or beyond
// toFixed's and toExponential's range), where the Go code formats val.
//
// The engine's Number formatting gives the same digits as Go's ftoa64 (on
// uint64, BigInts under goesm), except on exact ties: it rounds them up,
// Go to even.
export function native$internal$strconv$ftoaDigits(
  buf: S<number>, val: number, fmt: number, prec: number,
): [number, number, boolean] {
  if (val === 0 || !Number.isFinite(val)) return [0, 0, false];
  const x = Math.abs(val);
  let t: string, dp: number;
  if (prec < 0) {
    t = x.toExponential();
    const e = t.indexOf("e");
    dp = +t.slice(e + 1) + 1;
    t = t.slice(0, e);
  } else if (fmt === 102) { // 'f'
    if (prec > 100 || x >= 1e21) return [0, 0, false];
    t = x.toFixed(prec);
    if (mayTie(x, prec) && tieScale(x) === prec) t = roundToEven(t);
    const p = t.indexOf(".");
    dp = p < 0 ? t.length : p;
  } else {
    const n = fmt === 101 || fmt === 69 ? prec + 1 : Math.max(prec, 1); // 'e', 'E'
    if (n > 101) return [0, 0, false];
    t = x.toExponential(n - 1);
    const e = t.indexOf("e");
    const exp = +t.slice(e + 1);
    t = t.slice(0, e);
    if (tieScale(x) === n - 1 - exp) t = roundToEven(t);
    dp = exp + 1;
  }
  const a = buf!.$array, o = buf!.$offset;
  let nd = 0;
  for (let i = 0; i < t.length; i++) {
    const c = t.charCodeAt(i);
    if (c === 46) continue; // '.'
    if (nd === 0 && c === 48) { dp--; continue; } // leading '0'
    a[o + nd++] = c;
  }
  while (nd > 0 && a[o + nd - 1] === 48) nd--;
  return nd === 0 ? [0, 0, true] : [dp, nd, true];
}

// ---- math/bits (64-bit) ----
//
// The Go code is exact on BigInts too, but works bit by bit or in 32-bit
// halves; these use the two 32-bit halves and the engine's clz32 or BigInt
// multiplication and division directly.

const M64 = (1n << 64n) - 1n;
const lo32 = (x: bigint) => Number(x & 0xffffffffn);
const hi32 = (x: bigint) => Number(x >> 32n);
const ctz32 = (x: number) => 31 - Math.clz32(x & -x);
const pop32 = (x: number) => {
  x -= (x >>> 1) & 0x55555555;
  x = (x & 0x33333333) + ((x >>> 2) & 0x33333333);
  return (Math.imul((x + (x >>> 4)) & 0x0f0f0f0f, 0x01010101) >>> 24);
};
const rev32 = (x: number) => {
  x = ((x >>> 1) & 0x55555555) | ((x & 0x55555555) << 1);
  x = ((x >>> 2) & 0x33333333) | ((x & 0x33333333) << 2);
  x = ((x >>> 4) & 0x0f0f0f0f) | ((x & 0x0f0f0f0f) << 4);
  return revBytes32(x);
};
const revBytes32 = (x: number) => ((x << 24) | ((x & 0xff00) << 8) | ((x >>> 8) & 0xff00) | (x >>> 24)) >>> 0;
const join = (hi: number, lo: number) => (BigInt(hi >>> 0) << 32n) | BigInt(lo >>> 0);

export function native$math$bits$Len64(x: bigint): number {
  const h = hi32(x);
  return h !== 0 ? 64 - Math.clz32(h) : 32 - Math.clz32(lo32(x));
}

export function native$math$bits$LeadingZeros64(x: bigint): number {
  return 64 - native$math$bits$Len64(x);
}

export function native$math$bits$TrailingZeros64(x: bigint): number {
  const l = lo32(x);
  if (l !== 0) return ctz32(l);
  const h = hi32(x);
  return h !== 0 ? 32 + ctz32(h) : 64;
}

export function native$math$bits$OnesCount64(x: bigint): number {
  return pop32(lo32(x)) + pop32(hi32(x));
}

export function native$math$bits$RotateLeft64(x: bigint, k: number): bigint {
  const s = BigInt(k & 63);
  return s === 0n ? x : ((x << s) & M64) | (x >> (64n - s));
}

export function native$math$bits$Reverse64(x: bigint): bigint {
  return join(rev32(lo32(x)), rev32(hi32(x)));
}

export function native$math$bits$ReverseBytes64(x: bigint): bigint {
  return join(revBytes32(lo32(x)), revBytes32(hi32(x)));
}

export function native$math$bits$Add64(x: bigint, y: bigint, carry: bigint): [bigint, bigint] {
  const s = x + y + carry;
  return [s & M64, s >> 64n];
}

export function native$math$bits$Sub64(x: bigint, y: bigint, borrow: bigint): [bigint, bigint] {
  const d = x - y - borrow;
  return [d & M64, d < 0n ? 1n : 0n];
}

export function native$math$bits$Mul64(x: bigint, y: bigint): [bigint, bigint] {
  const p = x * y;
  return [p >> 64n, p & M64];
}

export function native$math$bits$Div64(hi: bigint, lo: bigint, y: bigint): [bigint, bigint] {
  if (y === 0n) runtimePanic("integer divide by zero");
  if (y <= hi) runtimePanic("integer overflow");
  const n = (hi << 64n) | lo;
  return [n / y, n % y];
}

export function native$math$bits$Rem64(hi: bigint, lo: bigint, y: bigint): bigint {
  if (y === 0n) runtimePanic("integer divide by zero");
  return ((hi << 64n) | lo) % y;
}

// ---- math/bits (32-bit) ----
//
// Exact on numbers: sums stay below 2^34, and products and dividends are
// taken in 16-bit halves (Hacker's Delight mulhu, divlu).

export function native$math$bits$Add32(x: number, y: number, carry: number): [number, number] {
  const s = x + y + carry;
  return [s >>> 0, s > 0xffffffff ? 1 : 0];
}

export function native$math$bits$Sub32(x: number, y: number, borrow: number): [number, number] {
  const d = x - y - borrow;
  return [d >>> 0, d < 0 ? 1 : 0];
}

export function native$math$bits$Mul32(x: number, y: number): [number, number] {
  const xl = x & 0xffff, xh = x >>> 16, yl = y & 0xffff, yh = y >>> 16;
  const t = xh * yl + ((xl * yl) >>> 16);
  const w = (t & 0xffff) + xl * yh;
  return [xh * yh + (t >>> 16) + (w >>> 16), Math.imul(x, y) >>> 0];
}

function div32(hi: number, lo: number, y: number): [number, number] {
  // hi < y, so each 16-bit step's dividend is below 2^48 and its quotient
  // digit below 2^16.
  const n1 = hi * 0x10000 + (lo >>> 16);
  const q1 = Math.floor(n1 / y);
  const n0 = (n1 - q1 * y) * 0x10000 + (lo & 0xffff);
  const q0 = Math.floor(n0 / y);
  return [q1 * 0x10000 + q0, n0 - q0 * y];
}

export function native$math$bits$Div32(hi: number, lo: number, y: number): [number, number] {
  if (y === 0) runtimePanic("integer divide by zero");
  if (y <= hi) runtimePanic("integer overflow");
  return div32(hi, lo, y);
}

export function native$math$bits$Rem32(hi: number, lo: number, y: number): number {
  if (y === 0) runtimePanic("integer divide by zero");
  return div32(hi % y, lo, y)[1];
}

// ---- multi-precision arithmetic ----
//
// The inner loops of math/big's and crypto/internal/fips140/bigmod's
// multiplications, on 32-bit words (both use 32-bit words under goesm).
// Their Go bodies go through bits.Mul32 and bits.Add32, whose results are
// tuples; here each word product is taken as two exact float products.

const B32 = 4294967296, INV32 = 1 / B32, INV16 = 1 / 65536;

// mulAdd32 sets z[i] = x[i]*y + a[i] + carry for i < n (a may be null for
// zeros) and returns the final carry. a[i] and x[i] are read before z[i] is
// written, so z may alias them.
//
// The words are split with Math.floor and multiplications by powers of
// two, all exact: truncating a number past 2^31 to an integer (b & 0xffff,
// s >>> 0) and dividing are slower, and the carry from one word to the next
// waits on them.
function mulAdd32(
  za: number[], zo: number, n: number, xa: number[], xo: number, y: number,
  aa: number[] | null, ao: number, c: number,
): number {
  const yl = y & 0xffff, yh = y >>> 16;
  for (let i = 0; i < n; i++) {
    const xi = xa[xo + i];
    // x*y = (bh*2^16 + bl)*2^16 + a with a, b < 2^48; c < 2^33, so s < 2^49.
    const a = xi * yl, b = xi * yh;
    const bh = Math.floor(b * INV16), bl = b - bh * 65536;
    const s = a + bl * 65536 + (aa === null ? 0 : aa[ao + i]) + c;
    const hi = Math.floor(s * INV32);
    za[zo + i] = s - hi * B32;
    c = bh + hi;
  }
  return c;
}

const sliceLen = (s: S<number>) => (s === null ? 0 : s.$length);

// math/big.mulAddVWW_g(z, x []Word, y, r Word) (c Word): z = x*y + r.
export function native$math$big$mulAddVWW_g(z: S<number>, x: S<number>, y: number, r: number): number {
  const n = sliceLen(z);
  if (sliceLen(x) !== n) panic(new Iface(tString, "mulAddVWW len"));
  if (n === 0) return r;
  return mulAdd32(z!.$array, z!.$offset, n, x!.$array, x!.$offset, y, null, 0, r);
}

// math/big.addMulVVWW_g(z, x, y []Word, m, a Word) (c Word): z = x + y*m + a.
export function native$math$big$addMulVVWW_g(z: S<number>, x: S<number>, y: S<number>, m: number, a: number): number {
  const n = sliceLen(z);
  if (sliceLen(x) !== n || sliceLen(y) !== n) panic(new Iface(tString, "addMulVVWW len"));
  if (n === 0) return a;
  return mulAdd32(z!.$array, z!.$offset, n, y!.$array, y!.$offset, m, x!.$array, x!.$offset, a);
}

// hexByte[b] is the byte b in two hexadecimal digits.
const hexByte = /* @__PURE__ */ Array.from({ length: 256 }, (_, b) => (b < 16 ? "0" : "") + b.toString(16));

// limbsBig returns the number whose little-endian uint32 limbs are s.
function limbsBig(s: S<number>): bigint {
  const n = sliceLen(s);
  if (n === 0) return 0n;
  const a = s!.$array, o = s!.$offset;
  let hex = "0x";
  for (let i = n - 1; i >= 0; i--) {
    const l = a[o + i];
    hex += hexByte[l >>> 24] + hexByte[(l >>> 16) & 0xff] + hexByte[(l >>> 8) & 0xff] + hexByte[l & 0xff];
  }
  return BigInt(hex);
}

// setLimbs writes v, which is below 2^(32 * len(s)), to the limbs of s.
function setLimbs(s: S<number>, v: bigint): void {
  const n = sliceLen(s);
  if (n === 0) return;
  const a = s!.$array, o = s!.$offset;
  const hex = v.toString(16).padStart(n * 8, "0");
  for (let i = 0, end = hex.length; i < n; i++, end -= 8) a[o + i] = parseInt(hex.slice(end - 8, end), 16);
}

// crypto/internal/fips140/bigmod.rrVarTime(rr, m []uint32): rr = 2^(64 *
// len(m)) mod m, the Montgomery constant of a public modulus
// (NewPublicModulus).
export function native$crypto$internal$fips140$bigmod$rrVarTime(rr: S<number>, m: S<number>): void {
  setLimbs(rr, (1n << BigInt(64 * sliceLen(m))) % limbsBig(m));
}

// crypto/internal/fips140/bigmod.expVarTime(out, x []uint32, e uint, m
// []uint32): out = x^e mod m, for public values (ExpPublicVarTime). Like
// ExpShortVarTime, it squares and multiplies from the exponent's top bit,
// here on BigInts, and gives x for e = 0.
export function native$crypto$internal$fips140$bigmod$expVarTime(out: S<number>, x: S<number>, e: number, m: S<number>): void {
  const mod = limbsBig(m);
  const base = limbsBig(x) % mod;
  let r = base;
  const bits = e.toString(2);
  for (let i = 1; i < bits.length; i++) {
    r = (r * r) % mod;
    if (bits.charCodeAt(i) === 49) r = (r * base) % mod;
  }
  setLimbs(out, r);
}

// crypto/internal/fips140/bigmod.addMulVVW(z, x []uint32, y uint32)
// (carry uint32): z += x*y.
export function native$crypto$internal$fips140$bigmod$addMulVVW(z: S<number>, x: S<number>, y: number): number {
  const n = sliceLen(z);
  if (n - 1 < 0 || n - 1 >= sliceLen(x)) runtimePanic(n - 1 < 0 ? `index out of range [${n - 1}]` : `index out of range [${n - 1}] with length ${sliceLen(x)}`);
  return mulAdd32(z!.$array, z!.$offset, n, x!.$array, x!.$offset, y, z!.$array, z!.$offset, 0);
}

// ---- crypto/md5, crypto/sha1, crypto/sha256, crypto/sha512 ----

const hashWrite = (s: HashState, p: S<number>): void => s.write(p);
const hashReset = (s: HashState): void => s.reset();
const hashClone = (s: HashState): HashState => s.clone();
const hashSum = (s: HashState, out: number[]): void => s.sum(out);

export const native$crypto$md5$newState = (zero: boolean, d: any): HashState => newHash(md5, zero, d);
export const native$crypto$sha1$newState = (zero: boolean, d: any): HashState => newHash(sha1, zero, d);
export const native$crypto$internal$fips140$sha256$newState = (zero: boolean, d: any, is224: boolean): HashState =>
  newHash(is224 ? sha224 : sha256, zero, d);
export const native$crypto$internal$fips140$sha512$newState = (zero: boolean, d: any, size: number): HashState =>
  newHash(size === 64 ? sha512 : size === 48 ? sha384 : size === 32 ? sha512_256 : sha512_224, zero, d);

export const native$crypto$md5$write = hashWrite;
export const native$crypto$md5$reset = hashReset;
export const native$crypto$md5$clone = hashClone;
export const native$crypto$md5$sum = hashSum;
export const native$crypto$md5$save = hashSave;
export const native$crypto$md5$load = hashLoad;
export const native$crypto$sha1$write = hashWrite;
export const native$crypto$sha1$reset = hashReset;
export const native$crypto$sha1$clone = hashClone;
export const native$crypto$sha1$sum = hashSum;
export const native$crypto$sha1$save = hashSave;
export const native$crypto$sha1$load = hashLoad;
export const native$crypto$internal$fips140$sha256$write = hashWrite;
export const native$crypto$internal$fips140$sha256$reset = hashReset;
export const native$crypto$internal$fips140$sha256$clone = hashClone;
export const native$crypto$internal$fips140$sha256$sum = hashSum;
export const native$crypto$internal$fips140$sha256$save = hashSave;
export const native$crypto$internal$fips140$sha256$load = hashLoad;
export const native$crypto$internal$fips140$sha512$write = hashWrite;
export const native$crypto$internal$fips140$sha512$reset = hashReset;
export const native$crypto$internal$fips140$sha512$clone = hashClone;
export const native$crypto$internal$fips140$sha512$sum = hashSum;
export const native$crypto$internal$fips140$sha512$save = hashSave;
export const native$crypto$internal$fips140$sha512$load = hashLoad;
export const native$crypto$sha1$constantTimeSum = hashConstantTimeSum;

export const native$crypto$internal$fips140$hmac$sum = hmacSum;
export const native$crypto$internal$fips140$pbkdf2$derive = pbkdf2;

export const native$crypto$md5$once = (p: S<number>, out: number[]): void => hashOnce(md5, p, out);
export const native$crypto$sha1$once = (p: S<number>, out: number[]): void => hashOnce(sha1, p, out);
export const native$crypto$sha256$once256 = (p: S<number>, out: number[]): void => hashOnce(sha256, p, out);
export const native$crypto$sha256$once224 = (p: S<number>, out: number[]): void => hashOnce(sha224, p, out);
export const native$crypto$sha512$once512 = (p: S<number>, out: number[]): void => hashOnce(sha512, p, out);
export const native$crypto$sha512$once384 = (p: S<number>, out: number[]): void => hashOnce(sha384, p, out);
export const native$crypto$sha512$once512_224 = (p: S<number>, out: number[]): void => hashOnce(sha512_224, p, out);
export const native$crypto$sha512$once512_256 = (p: S<number>, out: number[]): void => hashOnce(sha512_256, p, out);

// ---- compress/flate and its checksums ----

export const native$compress$flate$inflate = inflate;
export const native$compress$flate$inflateBufio = inflateBufio;
export const native$compress$flate$rest = inflateRest;
export const native$compress$flate$restString = inflateRestString;
export const native$compress$flate$huffmanInit = huffmanInit;
export const native$compress$flate$newDeflater = (level: number): Deflater => new Deflater(level);
export const native$compress$flate$deflate = deflate;
export const native$compress$flate$deflateFlush = deflateFlush;
export const native$compress$flate$deflateOutput = deflateOutput;
export const native$compress$flate$deflateReset = deflateReset;
export const native$compress$flate$deflateDict = deflateDict;
export const native$hash$crc32$archUpdateIEEE = crc32IEEE;
export const native$hash$crc32$archUpdateCastagnoli = crc32Castagnoli;
export const native$hash$adler32$update = adler32;

// ---- crypto/internal/fips140/aes ----

export const native$crypto$internal$fips140$aes$newKey = (key: S<number>): AESKey => new AESKey(key);
export const native$crypto$internal$fips140$aes$encrypt = aesEncrypt;
export const native$crypto$internal$fips140$aes$decrypt = aesDecrypt;
export const native$crypto$internal$fips140$aes$cbcEncrypt = cbcEncrypt;
export const native$crypto$internal$fips140$aes$cbcDecrypt = cbcDecrypt;
export const native$crypto$internal$fips140$aes$ctrXOR = ctrXOR;
export const native$crypto$internal$fips140$aes$gcm$sealAES = gcmSeal;
export const native$crypto$internal$fips140$aes$gcm$openAES = gcmOpen;

// ---- crypto/internal/fips140/sha3 ----

// keccakF1600Generic(da *[200]byte) permutes the Keccak state, the 25
// little-endian 64-bit lanes of da. Go's body works on uint64 lanes, which
// are BigInts here; this does the same permutation on each lane's low and
// high 32 bits, so SHA-3 and SHAKE (and ML-KEM and ML-DSA, which use them)
// never touch a BigInt.
const keccakLo = /* @__PURE__ */ new Int32Array(25);
const keccakHi = /* @__PURE__ */ new Int32Array(25);
const keccakBLo = /* @__PURE__ */ new Int32Array(25);
const keccakBHi = /* @__PURE__ */ new Int32Array(25);
// The round constants' high and low halves.
const keccakRCHi = /* @__PURE__ */ Int32Array.of(
  0, 0, 0x80000000, 0x80000000, 0, 0, 0x80000000, 0x80000000, 0, 0, 0, 0,
  0, 0x80000000, 0x80000000, 0x80000000, 0x80000000, 0x80000000, 0, 0x80000000, 0x80000000, 0x80000000, 0, 0x80000000,
);
const keccakRCLo = /* @__PURE__ */ Int32Array.of(
  0x00000001, 0x00008082, 0x0000808a, 0x80008000, 0x0000808b, 0x80000001, 0x80008081, 0x00008009,
  0x0000008a, 0x00000088, 0x80008009, 0x8000000a, 0x8000808b, 0x0000008b, 0x00008089, 0x00008003,
  0x00008002, 0x00000080, 0x0000800a, 0x8000000a, 0x80008081, 0x00008080, 0x80000001, 0x80008008,
);
// The rotation of each lane (index x + 5y) and where ρ and π move it.
const keccakRot = /* @__PURE__ */ Int32Array.of(0, 1, 62, 28, 27, 36, 44, 6, 55, 20, 3, 10, 43, 25, 39, 41, 45, 15, 21, 8, 18, 2, 61, 56, 14);
const keccakPi = /* @__PURE__ */ (() => {
  const p = new Int32Array(25);
  for (let x = 0; x < 5; x++) for (let y = 0; y < 5; y++) p[x + 5 * y] = y + 5 * ((2 * x + 3 * y) % 5);
  return p;
})();

export function native$crypto$internal$fips140$sha3$keccakF1600Generic(da: number[]): void {
  const lo = keccakLo, hi = keccakHi, bLo = keccakBLo, bHi = keccakBHi;
  for (let i = 0, o = 0; i < 25; i++, o += 8) {
    lo[i] = da[o] | (da[o + 1] << 8) | (da[o + 2] << 16) | (da[o + 3] << 24);
    hi[i] = da[o + 4] | (da[o + 5] << 8) | (da[o + 6] << 16) | (da[o + 7] << 24);
  }
  for (let round = 0; round < 24; round++) {
    // θ: each lane takes the parity of two columns, one of them rotated by 1.
    for (let x = 0; x < 5; x++) {
      bLo[x] = lo[x] ^ lo[x + 5] ^ lo[x + 10] ^ lo[x + 15] ^ lo[x + 20];
      bHi[x] = hi[x] ^ hi[x + 5] ^ hi[x + 10] ^ hi[x + 15] ^ hi[x + 20];
    }
    for (let x = 0; x < 5; x++) {
      const pl = bLo[(x + 4) % 5], ph = bHi[(x + 4) % 5];
      const nl = bLo[(x + 1) % 5], nh = bHi[(x + 1) % 5];
      const dl = pl ^ ((nl << 1) | (nh >>> 31));
      const dh = ph ^ ((nh << 1) | (nl >>> 31));
      for (let y = 0; y < 25; y += 5) {
        lo[x + y] ^= dl;
        hi[x + y] ^= dh;
      }
    }
    // ρ and π: rotate each lane and move it.
    for (let i = 0; i < 25; i++) {
      const r = keccakRot[i], l = lo[i], h = hi[i], j = keccakPi[i];
      if (r === 0) {
        bLo[j] = l;
        bHi[j] = h;
      } else if (r < 32) {
        bLo[j] = (l << r) | (h >>> (32 - r));
        bHi[j] = (h << r) | (l >>> (32 - r));
      } else if (r === 32) {
        bLo[j] = h;
        bHi[j] = l;
      } else {
        const q = r - 32;
        bLo[j] = (h << q) | (l >>> (32 - q));
        bHi[j] = (l << q) | (h >>> (32 - q));
      }
    }
    // χ
    for (let y = 0; y < 25; y += 5) {
      for (let x = 0; x < 5; x++) {
        const a = x + y, b = ((x + 1) % 5) + y, c = ((x + 2) % 5) + y;
        lo[a] = bLo[a] ^ (~bLo[b] & bLo[c]);
        hi[a] = bHi[a] ^ (~bHi[b] & bHi[c]);
      }
    }
    // ι
    lo[0] ^= keccakRCLo[round];
    hi[0] ^= keccakRCHi[round];
  }
  for (let i = 0, o = 0; i < 25; i++, o += 8) {
    const l = lo[i], h = hi[i];
    da[o] = l & 0xff;
    da[o + 1] = (l >>> 8) & 0xff;
    da[o + 2] = (l >>> 16) & 0xff;
    da[o + 3] = l >>> 24;
    da[o + 4] = h & 0xff;
    da[o + 5] = (h >>> 8) & 0xff;
    da[o + 6] = (h >>> 16) & 0xff;
    da[o + 7] = h >>> 24;
  }
}

// ---- crypto/internal/fips140/mldsa ----

// The field arithmetic of ML-DSA (mod q = 8380417, Montgomery form with
// R = 2^32) forms uint64 products of uint32s, BigInts here. These are Go's
// functions with the products on 32-bit halves, exact for every uint32
// input, and without data-dependent branches, like Go's.
const mldsaQ = 8380417;
const mldsaQNegInv = 4236238847;
let mulHi = 0;
let mulLo = 0;

// mul32 sets mulHi and mulLo to the high and low 32 bits of a * b.
function mul32(a: number, b: number): void {
  const al = a & 0xffff, ah = a >>> 16, bl = b & 0xffff, bh = b >>> 16;
  const ll = al * bl, lh = al * bh, hl = ah * bl;
  const mid = (ll >>> 16) + (lh & 0xffff) + (hl & 0xffff);
  mulLo = ((mid << 16) | (ll & 0xffff)) >>> 0;
  mulHi = (ah * bh + (lh >>> 16) + (hl >>> 16) + (mid >>> 16)) >>> 0;
}

// fieldReduceOnce(a uint32) fieldElement: a - q if a >= q, else a.
export function native$crypto$internal$fips140$mldsa$fieldReduceOnce(a: number): number {
  const d = a - mldsaQ;
  return (d - Math.floor(d * 2.3283064365386963e-10) * mldsaQ) >>> 0;
}

// montgomeryReduce is fieldMontgomeryReduce(hi<<32 | lo).
function mldsaMontgomeryReduce(hi: number, lo: number): number {
  const t = Math.imul(lo, mldsaQNegInv) >>> 0;
  mul32(t, mldsaQ);
  const carry = Math.floor((lo + mulLo) * 2.3283064365386963e-10);
  return native$crypto$internal$fips140$mldsa$fieldReduceOnce((hi + mulHi + carry) >>> 0);
}

export function native$crypto$internal$fips140$mldsa$fieldFromMontgomery(a: number): number {
  return mldsaMontgomeryReduce(0, a);
}

export function native$crypto$internal$fips140$mldsa$fieldMontgomeryMul(a: number, b: number): number {
  mul32(a, b);
  return mldsaMontgomeryReduce(mulHi, mulLo);
}

export function native$crypto$internal$fips140$mldsa$fieldMontgomeryMulSub(a: number, b: number, c: number): number {
  mul32(a, (b - c + mldsaQ) >>> 0);
  return mldsaMontgomeryReduce(mulHi, mulLo);
}

export function native$crypto$internal$fips140$mldsa$fieldMontgomeryAddMul(a: number, b: number, c: number, d: number): number {
  mul32(a, b);
  const h = mulHi, l = mulLo;
  mul32(c, d);
  const lo = l + mulLo;
  const carry = Math.floor(lo * 2.3283064365386963e-10);
  return mldsaMontgomeryReduce((h + mulHi + carry) >>> 0, lo >>> 0);
}

// ---- maps, slices ----

// maps.clone(m any) any: a shallow copy (keys and values are assigned, so
// aggregates are copied).
export function native$maps$clone(m: Iface | null): Iface | null {
  if (m === null || m.v === null) return m;
  const src = m.v as GoMap<any, any>, t = m.t;
  const dst = new GoMap<any, any>(src.keyType);
  for (const [k, v] of mapRange(src)) mapSet(dst, copy(t.key!, k), copy(t.elem!, v));
  return boxOf(t, dst);
}

// slices.overlaps compares element addresses in Go: here, backing arrays and
// index ranges.
export function native$slices$overlaps(_e: Type, a: S<any>, b: S<any>): boolean {
  return a !== null && b !== null && a.$length > 0 && b.$length > 0 && a.$array === b.$array &&
    a.$offset < b.$offset + b.$length && b.$offset < a.$offset + a.$length;
}

// ---- internal/abi ----

export function native$internal$abi$NoEscape(p: any): any {
  return p;
}

export function native$internal$abi$Escape(_t: Type, x: any): any {
  return x;
}

// ---- internal/bytealg ----

export function native$internal$bytealg$IndexByte(b: S<number>, c: number): number {
  if (b === null) return -1;
  const a = b.$array, o = b.$offset;
  for (let i = 0; i < b.$length; i++) if (a[o + i] === c) return i;
  return -1;
}

export function native$internal$bytealg$IndexByteString(s: string, c: number): number {
  return s.indexOf(String.fromCharCode(c));
}

export function native$internal$bytealg$Compare(x: S<number>, y: S<number>): number {
  const lx = x === null ? 0 : x.$length, ly = y === null ? 0 : y.$length;
  for (let i = 0; i < Math.min(lx, ly); i++) {
    const a = x!.$array[x!.$offset + i], b = y!.$array[y!.$offset + i];
    if (a !== b) return a < b ? -1 : 1;
  }
  return lx === ly ? 0 : lx < ly ? -1 : 1;
}

// Strings hold one byte per UTF-16 code unit, so JS order is byte order.
export function native$internal$bytealg$abigen_runtime_cmpstring(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

export function native$internal$bytealg$MakeNoZero(n: number): Slice<number> {
  return makeSlice(n, n, tUint8.zero); // a Uint8Array, as make([]byte, n) is
}

// ---- sync/atomic ----
//
// Goroutines share one thread and never preempt each other, so the atomic
// operations are plain loads and stores through the pointer (a Cell or a
// field pointer: p.v).

const ld = (p: any) => p.v;
const st = (p: any, v: any) => { p.v = v; };
const swap = (p: any, v: any) => { const old = p.v; p.v = v; return old; };
const cas = (p: any, old: any, v: any) => {
  if (p.v !== old) return false;
  p.v = v;
  return true;
};
const add = (w: (x: any) => any) => (p: any, d: any) => (p.v = w(p.v + d));
const and = (w: (x: any) => any) => (p: any, m: any) => { const old = p.v; p.v = w(typeof old === "bigint" ? old & m : Number(BigInt(old) & BigInt(m))); return old; };
const or = (w: (x: any) => any) => (p: any, m: any) => { const old = p.v; p.v = w(typeof old === "bigint" ? old | m : Number(BigInt(old) | BigInt(m))); return old; };
const i32 = (x: number) => x | 0, u32 = (x: number) => x >>> 0, n64 = (x: number) => x;
const i64 = (x: bigint) => BigInt.asIntN(64, x), u64 = (x: bigint) => BigInt.asUintN(64, x);

export function native$sync$atomic$sameType(x: Iface, y: Iface): boolean {
  return x.t === y.t;
}
export const native$sync$atomic$LoadInt32 = ld, native$sync$atomic$LoadInt64 = ld, native$sync$atomic$LoadUint32 = ld,
  native$sync$atomic$LoadUint64 = ld, native$sync$atomic$LoadUintptr = ld, native$sync$atomic$LoadPointer = ld;
export const native$sync$atomic$StoreInt32 = st, native$sync$atomic$StoreInt64 = st, native$sync$atomic$StoreUint32 = st,
  native$sync$atomic$StoreUint64 = st, native$sync$atomic$StoreUintptr = st, native$sync$atomic$StorePointer = st;
export const native$sync$atomic$SwapInt32 = swap, native$sync$atomic$SwapInt64 = swap, native$sync$atomic$SwapUint32 = swap,
  native$sync$atomic$SwapUint64 = swap, native$sync$atomic$SwapUintptr = swap, native$sync$atomic$SwapPointer = swap;
export const native$sync$atomic$CompareAndSwapInt32 = cas, native$sync$atomic$CompareAndSwapInt64 = cas,
  native$sync$atomic$CompareAndSwapUint32 = cas, native$sync$atomic$CompareAndSwapUint64 = cas,
  native$sync$atomic$CompareAndSwapUintptr = cas, native$sync$atomic$CompareAndSwapPointer = cas;
export const native$sync$atomic$AddInt32 = /* @__PURE__ */ add(i32), native$sync$atomic$AddUint32 = /* @__PURE__ */ add(u32),
  native$sync$atomic$AddInt64 = /* @__PURE__ */ add(i64), native$sync$atomic$AddUint64 = /* @__PURE__ */ add(u64), native$sync$atomic$AddUintptr = /* @__PURE__ */ add(n64);
export const native$sync$atomic$AndInt32 = /* @__PURE__ */ and(i32), native$sync$atomic$AndUint32 = /* @__PURE__ */ and(u32),
  native$sync$atomic$AndInt64 = /* @__PURE__ */ and(i64), native$sync$atomic$AndUint64 = /* @__PURE__ */ and(u64), native$sync$atomic$AndUintptr = /* @__PURE__ */ and(n64);
export const native$sync$atomic$OrInt32 = /* @__PURE__ */ or(i32), native$sync$atomic$OrUint32 = /* @__PURE__ */ or(u32),
  native$sync$atomic$OrInt64 = /* @__PURE__ */ or(i64), native$sync$atomic$OrUint64 = /* @__PURE__ */ or(u64), native$sync$atomic$OrUintptr = /* @__PURE__ */ or(n64);

// ---- internal/reflectlite ----
//
// A reflectlite *rtype is a runtime type descriptor; a Value's ptr is the JS
// value itself, or (flagAddr) a pointer to it.

export function native$internal$reflectlite$ifaceType(i: Iface | null): Type | null {
  return i === null ? null : i.t;
}

export function native$internal$reflectlite$ifaceValue(i: Iface | null): any {
  return i === null ? null : i.v;
}

export function native$internal$reflectlite$asIface(x: any): Iface | null {
  return x;
}

export function native$internal$reflectlite$typeName(t: Type): string {
  if (t.named) return typeArgsName(t);
  if (t.kind === Kind.UnsafePointer) return "Pointer";
  // Predeclared types are named; composite literal types are not.
  return t.kind <= Kind.Complex128 || t.kind === Kind.String ? t.str : "";
}

export function native$internal$reflectlite$typePkgPath(t: Type): string {
  if (t.kind === Kind.UnsafePointer) return "unsafe";
  return t.named ? t.pkgPath : "";
}

export const native$internal$reflectlite$typeSize = sizeOf;

export function native$internal$reflectlite$typeKind(t: Type): number {
  return t.kind;
}

export function native$internal$reflectlite$typeString(t: Type): string {
  return topString(t);
}

export function native$internal$reflectlite$typeComparable(t: Type): boolean {
  switch (t.kind) {
    case Kind.Slice: case Kind.Map: case Kind.Func:
      return false;
    case Kind.Array:
      return native$internal$reflectlite$typeComparable(t.elem!);
    case Kind.Struct:
      return t.fields.every((f) => native$internal$reflectlite$typeComparable(f.type));
  }
  return true;
}

export function native$internal$reflectlite$typeElem(t: Type): Type | null {
  return t.elem;
}

export function native$internal$reflectlite$implements(iface: Type, t: Type): boolean {
  if (iface.kind !== Kind.Interface) return false;
  if (t.kind === Kind.Interface) {
    return iface.imethods.every((m) => t.imethods.some((n) => n.name === m.name && n.pkgPath === m.pkgPath && n.type === m.type));
  }
  return implementsIface(t, iface);
}

export function native$internal$reflectlite$directlyAssignable(dst: Type, src: Type): boolean {
  if (dst === src) return true;
  if ((dst.named && src.named) || dst.kind !== src.kind) return false;
  if (dst.kind === Kind.Chan && src.dir === 3 && dst.elem === src.elem) return true;
  return dst.underlying === src.underlying;
}

export function native$internal$reflectlite$load(t: Type, p: any): any {
  return load(t, p);
}

export function native$internal$reflectlite$store(t: Type, p: any, x: any): void {
  store(t, p, x);
}

// convert returns x (of type src) as a value of type dst for assignment:
// boxed into an interface, and a copy for aggregates.
export function native$internal$reflectlite$convert(dst: Type, src: Type, x: any): any {
  return dst.kind === Kind.Interface && src.kind !== Kind.Interface ? boxOf(src, copy(src, x)) : copy(src, x);
}

export function native$internal$reflectlite$length(t: Type, x: any): number {
  switch (t.kind) {
    case Kind.Array: return t.len;
    case Kind.Slice: return x === null ? 0 : x.$length;
    case Kind.String: return x.length;
    case Kind.Map: return mapLen(x);
    case Kind.Chan: return chanLen(x);
  }
  return 0;
}

// swapper swaps slice elements by value: aggregates are copied in place, so
// pointers to elements keep pointing at their slots.
export function native$internal$reflectlite$swapper(t: Type, s: Slice<any> | null): (i: number, j: number) => void {
  const e = t.elem!;
  return (i: number, j: number) => {
    const n = s === null ? 0 : s.$length;
    if (i < 0 || i >= n) runtimePanic(`index out of range [${i}] with length ${n}`);
    if (j < 0 || j >= n) runtimePanic(`index out of range [${j}] with length ${n}`);
    const a = s!.$array, o = s!.$offset;
    if (isAggregate(e)) {
      const tmp = copy(e, a[o + i]);
      assign(e, a[o + i], a[o + j]);
      assign(e, a[o + j], tmp);
    } else {
      const tmp = a[o + i];
      a[o + i] = a[o + j];
      a[o + j] = tmp;
    }
  };
}

// ---- reflect ----
//
// Like reflectlite: a reflect *rtype is a runtime type descriptor and a
// Value's ptr is the JS value itself, or (flagAddr) a goesm pointer to it.
// int64 and uint64 cross as bigint, the other integers as numbers.

export const native$reflect$ifaceType = native$internal$reflectlite$ifaceType;
export const native$reflect$ifaceValue = native$internal$reflectlite$ifaceValue;
export const native$reflect$asIface = native$internal$reflectlite$asIface;
export const native$reflect$typeName = native$internal$reflectlite$typeName;
export const native$reflect$typePkgPath = native$internal$reflectlite$typePkgPath;
export const native$reflect$typeSize = sizeOf;
export const native$reflect$typeAlign = alignOf;
export const native$reflect$typeKind = native$internal$reflectlite$typeKind;
export const native$reflect$typeString = native$internal$reflectlite$typeString;
export const native$reflect$typeComparable = native$internal$reflectlite$typeComparable;
export const native$reflect$typeElem = native$internal$reflectlite$typeElem;
export const native$reflect$implements = native$internal$reflectlite$implements;
export const native$reflect$directlyAssignable = native$internal$reflectlite$directlyAssignable;
export const native$reflect$load = native$internal$reflectlite$load;
export const native$reflect$store = native$internal$reflectlite$store;
export const native$reflect$assignConvert = native$internal$reflectlite$convert;
export const native$reflect$length = native$internal$reflectlite$length;
export const native$reflect$swapper = native$internal$reflectlite$swapper;
export const native$reflect$copyValue = copy;
export const native$reflect$equal = equal;
export const native$reflect$newPtr = newPtr;

export function native$reflect$box(t: Type, x: any): Iface | null {
  return t.kind === Kind.Interface ? x : boxOf(t, copy(t, x));
}

export function native$reflect$typeKey(t: Type): Type | null { return t.key; }
export function native$reflect$typeLen(t: Type): number { return t.len; }
export function native$reflect$typeNumField(t: Type): number { return t.fields.length; }
export function native$reflect$typeNumIn(t: Type): number { return t.params.length; }
export function native$reflect$typeIn(t: Type, i: number): Type { return t.params[i]; }
export function native$reflect$typeNumOut(t: Type): number { return t.results.length; }
export function native$reflect$typeOut(t: Type, i: number): Type { return t.results[i]; }
export function native$reflect$typeVariadic(t: Type): boolean { return t.variadic; }

// goesm numbers channel directions send 1, receive 2; reflect the reverse.
function chanDir(d: number): number {
  return d === 1 ? 2 : d === 2 ? 1 : d;
}

export function native$reflect$typeChanDir(t: Type): number { return chanDir(t.dir); }

export function native$reflect$typeField(t: Type, i: number): [string, string, Type, string, boolean, number] {
  let off = 0;
  for (let j = 0; j < i; j++) {
    const ft = t.fields[j].type;
    const a = alignOf(ft);
    off = Math.ceil(off / a) * a + sizeOf(ft);
  }
  const f = t.fields[i];
  const a = alignOf(f.type);
  off = Math.ceil(off / a) * a;
  return [f.name, f.pkgPath, f.type, f.tag, f.embedded, off];
}

interface ReflectMethod { name: string; pkgPath: string; type: Type; key: string }

const methodLists = new WeakMap<Type, ReflectMethod[]>();

// methodList is t's methods in reflect's order (by name): an interface's
// methods, or the exported methods of t's method set.
function methodList(t: Type): ReflectMethod[] {
  let ms = methodLists.get(t);
  if (ms === undefined) {
    ms = [];
    if (t.kind === Kind.Interface) {
      for (const m of t.imethods) ms.push({ name: m.name, pkgPath: m.pkgPath, type: m.type, key: methodKey(m.name, m.pkgPath) });
    } else {
      for (const [key, impl] of t.methods) {
        if (!key.includes(".")) ms.push({ name: key, pkgPath: "", type: methodType(impl), key });
      }
    }
    ms.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    methodLists.set(t, ms);
  }
  return ms;
}

export function native$reflect$typeNumMethod(t: Type): number { return methodList(t).length; }

export function native$reflect$typeMethod(t: Type, i: number): [string, string, Type] {
  const m = methodList(t)[i];
  return [m.name, m.pkgPath, m.type];
}

export function native$reflect$methodValue(t: Type, x: any, i: number): (...a: any[]) => any {
  const m = methodList(t)[i];
  if (t.kind === Kind.Interface) return (...a: any[]) => icall(x, m.key, ...a);
  const fn = t.methods.get(m.key)!.fn;
  const recv = copy(t, x);
  return (...a: any[]) => fn(recv, ...a);
}

export function native$reflect$methodExpr(t: Type, i: number): (r: any, ...a: any[]) => any {
  const fn = t.methods.get(methodList(t)[i].key)!.fn;
  return (r: any, ...a: any[]) => fn(r, ...a);
}

const isIntKind = (k: number) => k >= Kind.Int && k <= Kind.Uintptr;
const isFloatKind = (k: number) => k === Kind.Float32 || k === Kind.Float64;
const isComplexKind = (k: number) => k === Kind.Complex64 || k === Kind.Complex128;

export function native$reflect$convertible(dst: Type, src: Type): boolean {
  if (native$internal$reflectlite$directlyAssignable(dst, src) || native$internal$reflectlite$implements(dst, src)) return true;
  const dk = dst.kind, sk = src.kind;
  if ((isIntKind(dk) || isFloatKind(dk)) && (isIntKind(sk) || isFloatKind(sk))) return true;
  if (isComplexKind(dk) && isComplexKind(sk)) return true;
  const plainElem = (t: Type) => !t.elem!.named || t.elem!.pkgPath === "";
  if (dk === Kind.String) {
    if (isIntKind(sk)) return true;
    if (sk === Kind.Slice && plainElem(src) && (src.elem!.kind === Kind.Uint8 || src.elem!.kind === Kind.Int32)) return true;
  }
  if (sk === Kind.String && dk === Kind.Slice && plainElem(dst) && (dst.elem!.kind === Kind.Uint8 || dst.elem!.kind === Kind.Int32)) return true;
  if (sk === Kind.Slice && dk === Kind.Array && dst.elem === src.elem) return true;
  if (sk === Kind.Slice && dk === Kind.Pointer && dst.elem!.kind === Kind.Array && dst.elem!.elem === src.elem) return true;
  if (dst.underlying === src.underlying) return true;
  if (dk === Kind.Pointer && sk === Kind.Pointer && !dst.named && !src.named && dst.elem!.underlying === src.elem!.underlying) return true;
  return false;
}

export function native$reflect$convertValue(dst: Type, src: Type, x: any): any {
  const dk = dst.kind, sk = src.kind;
  if (dk === Kind.Interface) return sk === Kind.Interface ? x : boxOf(src, copy(src, x));
  if (isIntKind(dk) && isIntKind(sk)) return intOf(dst, BigInt(x));
  if (isIntKind(dk) && isFloatKind(sk)) return intOf(dst, floatToBigInt(x));
  if (isFloatKind(dk) && (isIntKind(sk) || isFloatKind(sk))) {
    const f = Number(x);
    return dk === Kind.Float32 ? Math.fround(f) : f;
  }
  if (isComplexKind(dk) && isComplexKind(sk)) return dk === Kind.Complex64 ? c64(x) : x;
  if (dk === Kind.String) {
    if (isIntKind(sk)) {
      const r = BigInt(x);
      return encodeRune(r < 0n || r > 0x10ffffn ? 0xfffd : Number(r));
    }
    if (sk === Kind.Slice) return src.elem!.kind === Kind.Int32 ? runesToString(x) : bytesToString(x);
    return x;
  }
  if (dk === Kind.Slice && sk === Kind.String) return dst.elem!.kind === Kind.Int32 ? stringToRunes(x) : stringToBytes(x);
  if (dk === Kind.Array && sk === Kind.Slice) {
    const a = new Array(dst.len);
    for (let i = 0; i < dst.len; i++) a[i] = copy(dst.elem!, x.$array[x.$offset + i]);
    return a;
  }
  if (dk === Kind.Pointer && sk === Kind.Slice) {
    if (x === null) return null;
    if (x.$array instanceof Uint8Array && x.$length >= dst.elem!.len) return sliceToArrayPtr(x, dst.elem!.len);
    if (x.$offset === 0 && x.$capacity === dst.elem!.len && arrayCap(x.$array) === dst.elem!.len) return x.$array;
    plainPanic("reflect: converting a slice to an array pointer that does not share its whole backing array is not supported by goesm");
  }
  return copy(src, x);
}

// intOf wraps the integer x to the width of integer type t.
function intOf(t: Type, x: bigint): any {
  switch (t.kind) {
    case Kind.Int64: return BigInt.asIntN(64, x);
    case Kind.Uint64: return BigInt.asUintN(64, x);
    case Kind.Int: return Number(BigInt.asIntN(64, x));
    case Kind.Uint: case Kind.Uintptr: return Number(BigInt.asUintN(64, x));
    case Kind.Int32: return Number(BigInt.asIntN(32, x));
    case Kind.Int16: return Number(BigInt.asIntN(16, x));
    case Kind.Int8: return Number(BigInt.asIntN(8, x));
    case Kind.Uint32: return Number(BigInt.asUintN(32, x));
    case Kind.Uint16: return Number(BigInt.asUintN(16, x));
    case Kind.Uint8: return Number(BigInt.asUintN(8, x));
  }
  return Number(x);
}

function floatToBigInt(f: number): bigint {
  return Number.isFinite(f) ? BigInt(Math.trunc(f)) : 0n;
}

export function native$reflect$valueInt(_t: Type, x: any): bigint { return BigInt(x); }
export function native$reflect$valueUint(_t: Type, x: any): bigint { return BigInt(x); }
export function native$reflect$makeInt(t: Type, x: bigint): any { return intOf(t, x); }
export function native$reflect$makeUint(t: Type, x: bigint): any { return intOf(t, x); }

function identity<T>(x: T): T { return x; }
export const native$reflect$asBool = identity;
export const native$reflect$asFloat = identity;
export const native$reflect$asComplex = identity;
export const native$reflect$asString = identity;
export const native$reflect$asBytes = identity;
export const native$reflect$fromBool = identity;
export const native$reflect$fromFloat = identity;
export const native$reflect$fromComplex = identity;
export const native$reflect$fromString = identity;
export const native$reflect$fromBytes = identity;
export const native$reflect$fromUint8 = identity;

export function native$reflect$zero(t: Type): any { return t.zero(); }

export function native$reflect$isNil(x: any): boolean { return x === null || x === undefined; }

export function native$reflect$capacity(t: Type, x: any): number {
  if (t.kind === Kind.Chan) return chanCap(x);
  return x === null ? 0 : x.$capacity;
}

export function native$reflect$fieldAddr(t: Type, p: any, i: number): any {
  const f = t.fields[i];
  if (p === null) runtimePanic("invalid memory address or nil pointer dereference");
  return isAggregate(f.type) ? p[f.prop] : fieldRef(p, f.prop);
}

export function native$reflect$fieldValue(t: Type, x: any, i: number): any {
  return x[t.fields[i].prop];
}

export function native$reflect$elemAddr(t: Type, x: any, i: number): any {
  const agg = isAggregate(t.elem!);
  if (t.kind === Kind.Array) return agg ? x[i] : arrayElemRef(x, i);
  return agg ? x.$array[x.$offset + i] : sliceElemRef(x, i);
}

// canonPtr makes an addressable Value's pointer (fieldAddr, elemAddr) a Go
// pointer value with the identity &x has.
export const native$reflect$canonPtr = canonical;

export function native$reflect$elemValue(_t: Type, x: any, i: number): any { return x[i]; }

export function native$reflect$sliceValue(t: Type, x: any, i: number, j: number, k: number): any {
  return t.kind === Kind.Array ? sliceArray(x, i, j, k) : slice(x, i, j, k);
}

export function native$reflect$sameSlice(x: any, y: any): boolean {
  return x === y || (x !== null && y !== null && x.$array === y.$array && x.$offset === y.$offset);
}

export function native$reflect$makeSlice(t: Type, n: number, c: number): any {
  return makeSlice(n, c, t.elem!.zero);
}

export function native$reflect$appendValue(t: Type, s: any, x: any): any {
  return append(s, [x], t.elem!.zero, t.elem!);
}

export function native$reflect$grow(t: Type, s: any, n: number): any {
  const len = s === null ? 0 : s.$length;
  const zeros = new Array(n);
  for (let i = 0; i < n; i++) zeros[i] = t.elem!.zero();
  const r = append(s, zeros, t.elem!.zero, t.elem!);
  return slice(r, 0, len, r!.$capacity);
}

export function native$reflect$clearValue(t: Type, x: any): void {
  if (t.kind === Kind.Map) mapClear(x);
  else sliceClear(x, t.elem!.zero, t.elem!);
}

export function native$reflect$makeMap(t: Type): any { return makeMap(t.key!); }

export function native$reflect$mapIndex(m: any, k: any): [any, boolean] {
  const v = mapLookup(m, k, () => undefined);
  return [v, $R.r1];
}

export function native$reflect$mapSet(m: any, k: any, x: any): void { mapSet(m, k, x); }
export function native$reflect$mapDelete(m: any, k: any): void { mapDelete(m, k); }

export function native$reflect$mapKeys(m: any): S<any> {
  const keys: any[] = [];
  for (const [k] of mapRange(m)) keys.push(k);
  return keys.length === 0 ? null : sliceLit(keys);
}

export function native$reflect$mapIter(m: any): any { return mapRange(m); }

export function native$reflect$mapNext(it: Generator<[any, any]>): [any, any, boolean] {
  const r = it.next();
  return r.done ? [null, null, false] : [r.value[0], r.value[1], true];
}

export function native$reflect$makeChan(t: Type, n: number): any { return makeChan(n, t.elem!.zero); }

export function native$reflect$trySend(ch: any, x: any): boolean {
  return select([[ch, true, x]], true)[0] === 0;
}

export function native$reflect$tryRecv(ch: any): [any, boolean, boolean] {
  const [i, v, ok] = select([[ch, false, undefined]], true);
  return i === 0 ? [v, ok, true] : [undefined, false, false];
}

export function native$reflect$chanClose(ch: any): void { close(ch); }

export function native$reflect$callFunc(t: Type, fn: (...a: any[]) => any, args: S<any>): S<any> {
  const a = args === null ? [] : args.$array.slice(args.$offset, args.$offset + args.$length);
  const r = fn(...a);
  if (r instanceof Promise) {
    plainPanic("reflect: Call of a function that blocks is not supported by goesm");
  }
  const n = t.results.length;
  return n === 0 ? null : sliceLit(n === 1 ? [r] : tuple(r, n));
}

export function native$reflect$makeFunc(t: Type, impl: (args: S<any>) => S<any>): (...a: any[]) => any {
  const n = t.results.length;
  return (...a: any[]) => {
    const r = impl(sliceLit(a));
    if ((r as unknown) instanceof Promise) {
      plainPanic("reflect: MakeFunc of a function that blocks is not supported by goesm");
    }
    if (n === 0) return undefined;
    const out = r!.$array.slice(r!.$offset, r!.$offset + r!.$length);
    return n === 1 ? out[0] : untuple(out);
  };
}

// pointerID stands in for an address: a stable number per object.
export function native$reflect$pointerID(t: Type, x: any): number {
  if (t.kind === Kind.Slice) {
    if (x === null) return 0;
    return addressOf(x.$array) + x.$offset * sizeOf(t.elem!);
  }
  return addressOf(x);
}

export function native$reflect$unsafePointer(t: Type, x: any): any {
  if (t.kind === Kind.Slice) return sliceData(x, isAggregate(t.elem!));
  return x;
}

export const native$reflect$pointerAt = ptrAt;
export function native$reflect$ptrTo(t: Type): Type { return ptrTo(t); }
export function native$reflect$sliceOf(t: Type): Type { return sliceOf(t); }
export function native$reflect$mapOf(k: Type, e: Type): Type { return mapOf(k, e); }
export function native$reflect$arrayOf(n: number, e: Type): Type { return arrayOf(e, n); }
export function native$reflect$chanOf(dir: number, e: Type): Type { return chanOf(e, chanDir(dir)); }

export function native$reflect$funcOf(ins: S<Type>, outs: S<Type>, variadic: boolean): Type {
  const arr = (s: S<Type>) => (s === null ? [] : s.$array.slice(s.$offset, s.$offset + s.$length));
  return funcOf(arr(ins), arr(outs), variadic);
}

// ---- syscall/js ----
//
// goesm's syscall/js (internal/natives/goroot/syscall/js) holds JavaScript
// values as they are. Go's nil (the zero Value) is undefined, so JavaScript
// null needs a sentinel (jsNull, toRef and fromRef in interop.ts).


// jsArgs converts the arguments of Value.Call, Invoke and New as js.ValueOf
// does: the common ones here, the others through valueOf (Go's ValueOf).
// ValueOf matches the predeclared types only, not types defined from them.
function jsArgs(args: S<Iface | null>, valueOf: (x: Iface | null) => any): any[] {
  const n = args === null ? 0 : args.$length;
  const out: any[] = new Array(n);
  for (let i = 0; i < n; i++) {
    const x = args!.$array[args!.$offset + i];
    if (x === null) {
      out[i] = null;
      continue;
    }
    const t = x.t;
    if (t === tInt || t === tFloat64 || t === tBool || t === tInt32 || t === tUint8 || t === tUint || t === tFloat32 ||
      t === tInt8 || t === tInt16 || t === tUint16 || t === tUint32) {
      out[i] = x.v;
    } else if (t === tString) {
      out[i] = toJSString(x.v);
    } else if (t.name === "Value" && t.pkgPath === "syscall/js") {
      out[i] = fromRef(x.v.ref);
    } else {
      out[i] = fromRef(valueOf(x));
    }
  }
  return out;
}

// A JavaScript exception becomes a js.Error; a Go panic or Goexit raised by
// Go code called back from JavaScript keeps unwinding.
function jsThrown(e: unknown): [any, boolean] {
  if (e instanceof GoPanic || e instanceof Goexit || e instanceof ProgramExit) throw e;
  return [toRef(e), false];
}

export function native$syscall$js$nullRef(): any {
  return jsNull;
}

export function native$syscall$js$globalRef(): any {
  return globalThis;
}

export function native$syscall$js$boolVal(b: boolean): any {
  return b;
}

export function native$syscall$js$floatVal(f: number): any {
  return f;
}

export function native$syscall$js$stringVal(s: string): any {
  return toJSString(s);
}

export function native$syscall$js$valueEqual(v: any, w: any): boolean {
  return fromRef(v) === fromRef(w);
}

export function native$syscall$js$valueIsNaN(v: any): boolean {
  return typeof v === "number" && v !== v;
}

export function native$syscall$js$valueType(v: any): number {
  const x = fromRef(v);
  if (x === undefined) return 0;
  if (x === null) return 1;
  switch (typeof x) {
    case "boolean": return 2;
    case "number": return 3;
    case "string": return 4;
    case "symbol": return 5;
    case "function": return 7;
  }
  return 6; // objects and bigints, as in wasm_exec.js
}

export function native$syscall$js$valueGet(v: any, p: string): any {
  return native$syscall$js$valueGetJS(v, toJSString(p));
}

export function native$syscall$js$valueGetJS(v: any, name: string): any {
  return toRef(fromRef(v)[name]);
}

export function native$syscall$js$valueSet(v: any, p: string, x: any): void {
  Reflect.set(fromRef(v), toJSString(p), fromRef(x));
}

export function native$syscall$js$valueDelete(v: any, p: string): void {
  Reflect.deleteProperty(fromRef(v), toJSString(p));
}

export function native$syscall$js$valueIndex(v: any, i: number): any {
  return toRef(fromRef(v)[i]);
}

export function native$syscall$js$valueSetIndex(v: any, i: number, x: any): void {
  Reflect.set(fromRef(v), i, fromRef(x));
}

// x is a JavaScript value (Value.setJS, setIndexJS).
export function native$syscall$js$valueSetJS(v: any, name: string, x: any): void {
  setProperty(fromRef(v), name, x);
}

export function native$syscall$js$valueSetIndexJS(v: any, i: number, x: any): void {
  const o = fromRef(v);
  try {
    o[i] = x;
  } catch (e) {
    if (!(e instanceof TypeError)) throw e;
    Reflect.set(o, i, x);
  }
}

// setProperty sets o[k] = x as Value.Set does (valueSetIndexJS is the same
// for indices, kept apart so that each stays monomorphic), which ignores an assignment
// that fails (a read-only property, a frozen object, a Proxy whose set trap
// returns false) as Reflect.set does. An assignment is several times faster
// than Reflect.set, but in strict code it throws a TypeError for those, so
// Reflect.set makes the assignment again then; a setter that threw the
// TypeError throws it again from there.
function setProperty(o: any, k: string, x: any): void {
  try {
    o[k] = x;
  } catch (e) {
    if (!(e instanceof TypeError)) throw e;
    Reflect.set(o, k, x);
  }
}

export function native$syscall$js$valueLength(v: any): number {
  return Number(fromRef(v).length);
}

// Value.Call calls a method of any value but undefined and null, a
// primitive's being its wrapper object's, as in JavaScript; Go's syscall/js
// panics with a ValueError for primitives.
export function native$syscall$js$valueCall(v: any, m: string, args: S<Iface | null>, valueOf: (x: Iface | null) => any): [any, boolean] {
  const a = jsArgs(args, valueOf);
  try {
    const o = fromRef(v);
    if (o == null) return [undefined, false];
    const f = native$syscall$js$valueGet(v, m);
    return [toRef(Reflect.apply(fromRef(f), o, a)), true];
  } catch (e) {
    return jsThrown(e);
  }
}

export function native$syscall$js$valueInvoke(v: any, args: S<Iface | null>, valueOf: (x: Iface | null) => any): [any, boolean] {
  const a = jsArgs(args, valueOf);
  try {
    return [toRef(Reflect.apply(fromRef(v), undefined, a)), true];
  } catch (e) {
    return jsThrown(e);
  }
}

export function native$syscall$js$valueNew(v: any, args: S<Iface | null>, valueOf: (x: Iface | null) => any): [any, boolean] {
  const a = jsArgs(args, valueOf);
  try {
    return [toRef(Reflect.construct(fromRef(v), a)), true];
  } catch (e) {
    return jsThrown(e);
  }
}

// The arguments of these are a JavaScript array of JavaScript values
// (Value.callJS, invokeJS and newJS).
export function native$syscall$js$valueCallJS(v: any, name: string, args: any[]): [any, boolean] {
  try {
    const o = fromRef(v);
    if (o == null) return [undefined, false];
    const f = o[name];
    return [toRef(Reflect.apply(f, o, args)), true];
  } catch (e) {
    return jsThrown(e);
  }
}

export function native$syscall$js$valueInvokeJS(v: any, args: any[]): [any, boolean] {
  try {
    return [toRef(Reflect.apply(fromRef(v), undefined, args)), true];
  } catch (e) {
    return jsThrown(e);
  }
}

export function native$syscall$js$valueNewJS(v: any, args: any[]): [any, boolean] {
  try {
    return [toRef(Reflect.construct(fromRef(v), args)), true];
  } catch (e) {
    return jsThrown(e);
  }
}

export function native$syscall$js$valueFloat(v: any): number {
  return v;
}

export function native$syscall$js$valueTruthy(v: any): boolean {
  return !!fromRef(v);
}

export function native$syscall$js$valueString(v: any): string {
  return fromJSString(String(fromRef(v)));
}

export function native$syscall$js$valueInstanceOf(v: any, t: any): boolean {
  return fromRef(v) instanceof fromRef(t);
}

function isByteArray(x: unknown): x is Uint8Array | Uint8ClampedArray {
  return x instanceof Uint8Array || x instanceof Uint8ClampedArray;
}

export function native$syscall$js$copyBytesToGo(dst: S<number>, src: any): [number, boolean] {
  const a = fromRef(src);
  if (!isByteArray(a)) return [0, false];
  const n = Math.min(dst === null ? 0 : dst.$length, a.length);
  for (let i = 0; i < n; i++) dst!.$array[dst!.$offset + i] = a[i];
  return [n, true];
}

export function native$syscall$js$copyBytesToJS(dst: any, src: S<number>): [number, boolean] {
  const a = fromRef(dst);
  if (!isByteArray(a)) return [0, false];
  const n = Math.min(a.length, src === null ? 0 : src.$length);
  for (let i = 0; i < n; i++) a[i] = src!.$array[src!.$offset + i];
  return [n, true];
}

// fn returns its result as a one-element slice, so a js.Value holding a
// Promise is told apart from the Promise of a Go function that blocks: the
// former is returned to JavaScript as it is, with its own resolution.
export function native$syscall$js$makeFunc(
  fn: (self: any, args: S<any>) => any,
  value: (r: any) => any,
  args: (a: S<any>) => S<any>,
  result: (x: any) => any,
): any {
  const out = (x: any) => fromRef(result(x));
  return function (this: any, ...a: any[]): any {
    const refs = a.map(toRef);
    let r;
    try {
      r = fn(value(toRef(this)), args(new Slice(refs, 0, refs.length, refs.length)));
    } catch (e) {
      throw goThrown(e); // a nil dereference is a TypeError until here
    }
    // A Go function that blocks was lowered to an async function; one that
    // does not returns its result as is.
    return r instanceof Promise ? r.then(out, (e) => { throw goThrown(e); }) : out(r);
  };
}

// ---- the host's fs and process, for package syscall ----
//
// Package syscall reaches files through an fs object with Node's callback
// API, which Go's wasm_exec.js puts in globalThis.fs. goesm hands package
// syscall its own (patch/syscall/fs_js.go), even if the host has a global fs
// (as wasm_exec.js users set up): it calls back before returning, which lets
// goesm lower syscall.fsCall as synchronous (internal/natives: syncFuncs), so
// writing to os.Stdout does not make callers async. A host fs with Node's
// asynchronous callbacks would break that.

function enosys(): Error {
  const err = new Error("not implemented");
  (err as any).code = "ENOSYS";
  return err;
}

const fsCalls = [
  "open", "close", "read", "write", "fstat", "stat", "lstat", "readdir", "mkdir", "unlink", "rmdir",
  "chmod", "fchmod", "chown", "fchown", "lchown", "utimes", "rename", "truncate", "ftruncate",
  "readlink", "link", "symlink", "fsync",
];

let theFS: any = null;

// hostValue gives package syscall the host's fs, process and path
// (patch/syscall/fs_js.go). v is the js.Value to set.
export function native$syscall$hostValue(v: any, name: string): void {
  v.ref = toRef(name === "fs" ? hostFS() : name === "path" ? hostPath() : name === "Uint8Array" ? Uint8Array : (globalThis as any).process ?? hostProcess());
}
export function native$syscall$hostFlag(name: string): number {
  const c = hostFS().constants[name];
  return typeof c === "number" ? c : -1;
}

// hostPath is node:path for syscall's jsPath.resolve, as wasm_exec_node.js
// provides it; without one (browsers) paths stay as they are.
function hostPath(): any {
  return hostBuiltin("path") ?? { resolve: (p: string) => p };
}

function hostFS(): any {
  if (theFS === null) {
    const fs = hostNodeFS();
    theFS = fs ? nodeFS(fs) : consoleFS();
  }
  return theFS;
}

// nodeFS adapts the synchronous API of node:fs (Node, Bun, Deno) to the
// callback API.
function nodeFS(fs: any): any {
  const shim: any = { constants: fs.constants };
  for (const name of fsCalls) {
    shim[name] = (...args: any[]) => {
      const cb = args.pop();
      // Integer flags and modes reach here as numbers that JavaScriptCore
      // may hold as doubles, which Bun's fs rejects ("The value of "flags"
      // is out of range") once the code is optimized.
      if (name === "open") {
        args[1] |= 0;
        args[2] |= 0;
      } else if (name === "mkdir" || name === "chmod" || name === "fchmod") {
        args[1] |= 0;
      }
      let r: any;
      try {
        r = name === "write" ? writeSyncAll(fs, args[0], args[1], args[2], args[3], args[4]) : fs[name + "Sync"](...args);
      } catch (e) {
        cb(e);
        return;
      }
      cb(null, r);
    };
  }
  return shim;
}

// consoleFS is a browser's file system: as in wasm_exec.js, standard output
// and standard error go to the console line by line, and everything else
// fails with ENOSYS.
function consoleFS(): any {
  const shim: any = {
    constants: { O_WRONLY: -1, O_RDWR: -1, O_CREAT: -1, O_TRUNC: -1, O_APPEND: -1, O_EXCL: -1, O_DIRECTORY: -1 },
    write(fd: number, buf: Uint8Array, off: number, len: number, pos: number | null, cb: (err: any, n?: number) => void) {
      if ((fd !== 1 && fd !== 2) || pos !== null) {
        cb(enosys());
        return;
      }
      writeConsole(fd, buf.subarray(off, off + len));
      cb(null, len);
    },
  };
  for (const name of fsCalls) {
    if (!(name in shim)) shim[name] = (...args: any[]) => args[args.length - 1](enosys());
  }
  return shim;
}

let theProcess: any = null;

function hostProcess(): any {
  theProcess ??= {
    getuid: () => -1, getgid: () => -1, geteuid: () => -1, getegid: () => -1,
    getgroups: () => { throw enosys(); },
    pid: -1, ppid: -1,
    umask: () => { throw enosys(); },
    cwd: () => { throw enosys(); },
    chdir: () => { throw enosys(); },
  };
  return theProcess;
}

// ---- syscall and os: the process ----

const gproc = (globalThis as any).process;

function goStrings(xs: string[]): Slice<string> {
  const a = xs.map(fromJSString);
  return new Slice(a, 0, a.length, a.length);
}

// The environment is the host's at start-up; package syscall keeps its own
// copy, so Setenv does not change the host's.
export function native$syscall$runtime_envs(): Slice<string> {
  const env = gproc?.env;
  return goStrings(env ? Object.keys(env).map((k) => k + "=" + env[k]) : []);
}

export function native$syscall$runtimeSetenv(_k: string, _v: string): void {}
export function native$syscall$runtimeUnsetenv(_k: string): void {}
export function native$syscall$runtimeClearenv(): void {}

// fmt's printStd (patch fmt/print.go): Print and Println without os.File.
export function native$fmt$writeStd(fd: number, s: string): string {
  try {
    writeStd(fd, s);
    return "";
  } catch (e: any) {
    return e?.code === "EBADF" ? "file already closed" : String(e?.message ?? e);
  }
}

// The standard logger's output (patch log/log.go), without os.File.
export function native$log$writeStderr(b: Slice<number> | null): string {
  return native$fmt$writeStd(2, bytesToString(b));
}

// ---- internal/godebug and runtime/debug ----

// GODEBUG settings come from the host's environment at start-up, and goesm has
// no default GODEBUG of its own. The last setting of a name counts. One with a
// pattern of the call stacks it is for (name=value#pattern) is off, as there
// are no call stacks to match.
let godebug: string | null = null;
export function native$internal$godebug$value(name: string): string {
  godebug ??= "," + fromJSString(gproc?.env?.GODEBUG ?? "");
  const i = godebug.lastIndexOf("," + name + "=");
  if (i < 0) return "";
  const v = godebug.slice(i + name.length + 2).split(",", 1)[0];
  return v.includes("#") ? "" : v;
}
// crypto/internal/fips140's service indicator and crypto/fips140's bypass
// flag are per-goroutine in gc; goroutines never run in parallel here, and
// both are only set and read within one synchronous call.
let fipsIndicator = 0, fipsBypass = false;
export function native$crypto$internal$fips140$getIndicator(): number { return fipsIndicator; }
export function native$crypto$internal$fips140$setIndicator(x: number): void { fipsIndicator = x; }
export function native$crypto$internal$fips140$fatal(msg: string): never {
  writeStd(2, "fatal error: " + msg + "\n");
  return exitProcess(2);
}
// The last fips140 setting of GODEBUG counts, as in internal/godebug.
export function native$crypto$internal$fips140$check$requested(): boolean {
  const s = "," + (gproc?.env?.GODEBUG ?? "");
  const i = s.lastIndexOf(",fips140=");
  return i >= 0 && !/^(off)?([,#]|$)/.test(s.slice(i + 9));
}
export function native$crypto$internal$fips140$alias$AnyOverlap(x: Slice<number> | null, y: Slice<number> | null): boolean {
  return x !== null && y !== null && x.$length > 0 && y.$length > 0 && x.$array === y.$array &&
    x.$offset < y.$offset + y.$length && y.$offset < x.$offset + x.$length;
}
export const native$vendor$golang$org$x$crypto$internal$alias$AnyOverlap = native$crypto$internal$fips140$alias$AnyOverlap;
// weak pointers: a weak handle per pointer (weak.Make(p) == weak.Make(p)),
// holding a WeakRef where the host has one.
const weakHandles = new WeakMap<object, { ref: { deref(): any } }>();
export function native$weak$runtime_registerWeakPointer(p: any): any {
  let h = weakHandles.get(p);
  if (h === undefined) {
    const W = (globalThis as any).WeakRef;
    h = { ref: W ? new W(p) : { deref: () => p } };
    weakHandles.set(p, h);
  }
  return h;
}
export function native$weak$runtime_makeStrongFromWeak(h: any): any {
  return h.ref.deref() ?? null;
}

// crypto/internal/boring/sig's markers are empty assembly functions that
// only label the binary.
export function native$crypto$internal$boring$sig$BoringCrypto(): void {}
export function native$crypto$internal$boring$sig$FIPSOnly(): void {}
export function native$crypto$internal$boring$sig$StandardCrypto(): void {}
export function native$crypto$fips140$setBypass(): void { fipsBypass = true; }
export function native$crypto$fips140$isBypassed(): boolean { return fipsBypass; }
export function native$crypto$fips140$unsetBypass(): void { fipsBypass = false; }

// The runtime/debug knobs have nothing to tune in a JS host: each setter
// records its value and returns the previous one.
const debugKnobs = { gcPercent: 100, maxStack: 1000000000, panicOnFault: false, maxThreads: 10000, memoryLimit: 0x7fffffffffffffffn };
export function native$runtime$debug$setGCPercent(p: number): number {
  const old = debugKnobs.gcPercent;
  debugKnobs.gcPercent = p;
  return old;
}
export function native$runtime$debug$setMaxStack(n: number): number {
  const old = debugKnobs.maxStack;
  debugKnobs.maxStack = n;
  return old;
}
export function native$runtime$debug$setPanicOnFault(b: boolean): boolean {
  const old = debugKnobs.panicOnFault;
  debugKnobs.panicOnFault = b;
  return old;
}
export function native$runtime$debug$setMaxThreads(n: number): number {
  const old = debugKnobs.maxThreads;
  debugKnobs.maxThreads = n;
  return old;
}
export function native$runtime$debug$setMemoryLimit(n: bigint): bigint {
  const old = debugKnobs.memoryLimit;
  if (n >= 0n) debugKnobs.memoryLimit = n; // a negative limit only reads it
  return old;
}
// No garbage collection has run: the pause history is empty, and the last
// GC time, GC count and total pause (the three values after it) are zero.
export function native$runtime$debug$readGCStats(pauses: { v: Slice<bigint> | null }): void {
  pauses.v = new Slice([0n, 0n, 0n], 0, 3, 3);
}
export function native$runtime$debug$freeOSMemory(): void {}
export function native$runtime$debug$SetTraceback(_level: string): void {}
export function native$runtime$debug$WriteHeapDump(_fd: number): void {}
export function native$runtime$debug$modinfo(): string {
  return fromJSString("");
}

export function native$syscall$Getpagesize(): number {
  return 65536;
}

export function native$syscall$Exit(code: number): never {
  return exitProcess(code);
}

export function native$syscall$now(): [bigint, number] {
  const [sec, nsec] = wallNow();
  return [sec, nsec];
}

// os.Args: the program (the script) and its arguments, as with go run.
export function native$os$runtime_args(): Slice<string> {
  const argv: string[] | undefined = gproc?.argv;
  return goStrings(Array.isArray(argv) && argv.length > 1 ? argv.slice(1) : ["js"]);
}

export function native$os$hostExecutable(): string {
  const script = gproc?.argv?.[1];
  return typeof script === "string" && /^(\/|[A-Za-z]:[\\/])/.test(script) ? fromJSString(script) : "";
}

// net/http: the receiver of a (*net.Dialer).Dial or DialContext method
// value, which goesm marks (dialerMethods in internal/lower), or nil.
export function native$net$http$dialerOf(dial: any): any {
  return dial?.$dialer ?? null;
}
export const native$net$http$dialerOfContext = native$net$http$dialerOf;

// net/http's server on the host (runtime/src/http.ts): hostSetServer
// receives the js.Func of hostServeJS, hostHandlerOf unwraps the Handler
// the runtime passes it, and hostListen starts the host's server.
export function native$net$http$hostSetServer(f: any): boolean {
  setHTTPServer(fromRef(f.Value.ref));
  return true;
}

export function native$net$http$hostHandlerOf(v: any): any {
  return fromRef(v.ref);
}

export function native$net$http$hostListen(
  id: number, host: string, port: number, h: Iface | null,
  listening: (ip: string, port: number) => void, done: (msg: string) => void,
): () => void {
  return hostListen(id, toJSString(host), port, h, (ip, p) => listening(fromJSString(ip), p),
    (err) => done(err === undefined ? "" : fromJSString(err.message ?? String(err))));
}

export function native$os$runtime_beforeExit(_code: number): void {}
export function native$os$sigpipe(): void {}

// os/signal: the host signals of syscall.Signal (GOOS=js numbers them
// SIGCHLD=1, SIGINT, SIGKILL, SIGTRAP, SIGQUIT, SIGTERM), heard through
// process.on, which also keeps them from terminating the process.
const signalNames = ["", "SIGCHLD", "SIGINT", "SIGKILL", "SIGTRAP", "SIGQUIT", "SIGTERM"];
const signalListeners = new Map<number, () => void>();

export function native$os$signal$hostSignal(sig: number, on: boolean, deliver: ((sig: number) => any) | null): void {
  const name = signalNames[sig];
  if (!name || typeof gproc?.on !== "function") return;
  const old = signalListeners.get(sig);
  if (old !== undefined) {
    gproc.off(name, old);
    signalListeners.delete(sig);
  }
  if (!on || deliver === null) return;
  const listener = () => { go(deliver, [sig]); };
  try {
    gproc.on(name, listener);
    signalListeners.set(sig, listener);
  } catch {
    // A signal the host cannot handle (SIGKILL), as with the gc runtime.
  }
}

// runtime.rand, which packages reach by linkname: random uint64s from the
// host's CSPRNG, drawn a block at a time.
const randBuf = /* @__PURE__ */ new BigUint64Array(64);
let randPos = randBuf.length;
function runtimeRand(): bigint {
  if (randPos === randBuf.length) {
    const c = (globalThis as any).crypto;
    if (c?.getRandomValues) c.getRandomValues(randBuf);
    else for (let i = 0; i < randBuf.length; i++) randBuf[i] = (BigInt(Math.floor(Math.random() * 2 ** 32)) << 32n) | BigInt(Math.floor(Math.random() * 2 ** 32));
    randPos = 0;
  }
  return randBuf[randPos++];
}


// crypto/rand reads the host's CSPRNG (Crypto.getRandomValues) in blocks of
// at most 64 KiB.
export function native$crypto$internal$sysrand$getRandomValues(b: Slice<number> | null): void {
  if (b === null || b.$length === 0) return;
  const c = (globalThis as any).crypto;
  if (!c?.getRandomValues) runtimePanic("crypto/rand: the host has no crypto.getRandomValues");
  const buf = new Uint8Array(b.$length);
  c.getRandomValues(buf);
  for (let i = 0; i < buf.length; i++) b.$array[b.$offset + i] = buf[i];
}

export function native$crypto$internal$sysrand$fatal(msg: string): never {
  writeStd(2, "fatal error: " + msg + "\n");
  return exitProcess(2);
}
// hash/maphash's hashes (runtime.memhash and the map hashers in gc): two
// 32-bit MurmurHash3 lanes seeded with the two halves of the seed. Go strings
// are byte strings, so a string and its bytes hash alike.
function murmurRound(h: number, k: number): number {
  k = Math.imul(k, 0xcc9e2d51);
  k = (k << 15) | (k >>> 17);
  h ^= Math.imul(k, 0x1b873593);
  h = (h << 13) | (h >>> 19);
  return (Math.imul(h, 5) + 0xe6546b64) | 0;
}
function murmurFinal(h: number): number {
  h ^= h >>> 16;
  h = Math.imul(h, 0x85ebca6b);
  h ^= h >>> 13;
  h = Math.imul(h, 0xc2b2ae35);
  return h ^ (h >>> 16);
}
function hash64(n: number, at: (i: number) => number, seed: bigint): bigint {
  let h1 = Number(seed & 0xffffffffn) | 0, h2 = Number(seed >> 32n) | 0;
  let i = 0;
  for (; i + 4 <= n; i += 4) {
    const k = at(i) | (at(i + 1) << 8) | (at(i + 2) << 16) | (at(i + 3) << 24);
    h1 = murmurRound(h1, k);
    h2 = murmurRound(h2, k ^ 0x5bd1e995);
  }
  let k = 0;
  for (let j = 0; i < n; i++, j += 8) k |= at(i) << j;
  h1 = murmurRound(h1 ^ n, k);
  h2 = murmurRound(h2 ^ n, k ^ 0x5bd1e995);
  h1 = (h1 + h2) | 0;
  h2 = (h2 + h1) | 0;
  h1 = murmurFinal(h1);
  h2 = murmurFinal(h2);
  h1 = (h1 + h2) | 0;
  h2 = (h2 + h1) | 0;
  return (BigInt(h2 >>> 0) << 32n) | BigInt(h1 >>> 0);
}
export function native$hash$maphash$hashBytes(b: Slice<number>, seed: bigint): bigint {
  const a = b.$array, off = b.$offset;
  return hash64(b.$length, (i) => a[off + i], seed);
}
export function native$hash$maphash$hashString(s: string, seed: bigint): bigint {
  return hash64(s.length, (i) => s.charCodeAt(i), seed);
}
export function native$hash$maphash$hashComparable(v: Iface | null, seed: bigint): bigint {
  const s = ifaceKeyString(v);
  return hash64(s.length, (i) => s.charCodeAt(i), seed);
}

export const native$os$runtime_rand = runtimeRand;
export const native$math$rand$runtime_rand = runtimeRand;
export const native$math$rand$v2$runtime_rand = runtimeRand;
export const native$hash$maphash$runtime_rand = runtimeRand;
export const native$net$runtime_rand = runtimeRand;
export const native$unique$runtime_rand = runtimeRand;
export const native$internal$sync$runtime_rand = runtimeRand;

// ---- internal/poll ----
//
// goesm's file I/O is synchronous, so the fd mutex is never contended.

export function native$internal$poll$runtime_Semacquire(sema: any): void {
  if (sema.v === 0) runtimePanic("goesm: internal/poll semaphore would block");
  sema.v--;
}

export function native$internal$poll$runtime_Semrelease(sema: any): void {
  sema.v++;
}

// ---- time: clocks ----
//
// The wall clock is Date.now, refined below the millisecond by
// performance.timeOrigin + performance.now while the two agree (the host's
// clock was not set since); the monotonic clock is performance.now, in
// nanoseconds since the program started.

const perf = (globalThis as any).performance;
const monoStart = perf ? perf.now() : Date.now();

function monoNanos(): bigint {
  return BigInt(Math.round(((perf ? perf.now() : Date.now()) - monoStart) * 1e6) + 1);
}

function wallNow(): [bigint, number, bigint] {
  let ms = Date.now();
  if (perf && typeof perf.timeOrigin === "number") {
    const precise = perf.timeOrigin + perf.now();
    if (Math.abs(precise - ms) < 1) ms = precise;
  }
  const sec = Math.floor(ms / 1000);
  return [BigInt(sec), Math.min(Math.round((ms - sec * 1000) * 1e6), 999999999), monoNanos()];
}

export const native$time$now = wallNow;
export const native$time$runtimeNow = wallNow;
export const native$time$runtimeNano = monoNanos;

// time.localOffset (internal/natives/patch/time/zoneinfo_js.go).
export function native$time$localOffset(): number {
  return -new Date().getTimezoneOffset();
}

// time.localOffsetAt (internal/natives/patch/time/zoneinfo.go), in seconds:
// the host's offset at a Unix time, 0 outside the range of a Date.
export function native$time$localOffsetAt(sec: bigint): number {
  return -Math.round(new Date(Number(sec) * 1000).getTimezoneOffset()) * 60 || 0;
}

// ---- time: timers ----
//
// time's timers (internal/natives/patch/time) are armed on the host's
// setTimeout. A pending timer keeps Node and Bun running, so a goroutine
// waiting for one is not a deadlock, as in Go.

const hostTimers = new Map<number, any>();
let nextTimerID = 1;
const maxDelay = 2 ** 31 - 1; // setTimeout's limit, in milliseconds

export function native$time$armTimer(when: bigint, period: bigint, fire: (delta: bigint) => any): number {
  const id = nextTimerID++;
  let target = when;
  const arm = () => {
    const ms = Number(target - monoNanos()) / 1e6;
    hostTimers.set(id, setTimeout(run, Math.min(Math.max(ms, 0), maxDelay)));
  };
  const run = () => {
    const delta = monoNanos() - target;
    if (delta < 0n) return arm(); // a delay beyond setTimeout's limit
    if (period > 0n) {
      target += period * (delta / period + 1n); // drop missed ticks
      arm();
    } else {
      hostTimers.delete(id);
    }
    go(fire, [delta]);
  };
  arm();
  return id;
}

export function native$time$disarmTimer(id: number): void {
  clearTimeout(hostTimers.get(id));
  hostTimers.delete(id);
}

export function native$time$runtimeIsBubbled(): boolean {
  return false;
}
