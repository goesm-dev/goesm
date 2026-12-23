// The JS calling ABI: how Go values cross into JavaScript and back when Go
// calls a function or reads a value imported with //goesm:import
// (internal/lower/jsimport.go). The lowering converts strings and numbers
// inline and calls goToJS and jsToGo with the type descriptor for the rest.
//
//	| Go                               | JavaScript                         |
//	| -------------------------------- | ---------------------------------- |
//	| bool, integers, floats           | boolean, number                    |
//	| int64, uint64                    | bigint                             |
//	| string                           | string                             |
//	| js.Value, js.Func                | the value itself                   |
//	| []byte                           | Uint8Array (a copy)                |
//	| other slices and arrays          | Array (a copy; nil is empty)       |
//	| map[string]T                     | plain object (a copy; nil is {})   |
//	| struct, *struct                  | plain object of the exported       |
//	|                                  | fields named by their js tag or as |
//	|                                  | encoding/json does                 |
//	| time.Time, *time.Time            | Date (to the millisecond; to Go,   |
//	|                                  | in UTC)                            |
//	| func (Go to JS only)             | function                           |
//	| any                              | the dynamic value's conversion; to |
//	|                                  | Go, JSON-shaped values (a Date is  |
//	|                                  | its JSON, a string)                |
//
// Everything is copied: a slice or struct changed on the other side does not
// change the original.
//
// The exported functions and methods of the package a build starts from are
// called from JavaScript through wrappers (exportWrapper in
// internal/lower/jsexport.go) that use the same table the other way round,
// with argToGo and resultToJS. There, Go values without a plain JavaScript
// counterpart pass as they are, as handles JavaScript gives back to Go: a
// pointer to a struct type with methods, a non-empty interface, a channel.
// A Go value JavaScript passes back where its type is expected is taken as
// it is, a struct value copied. An error result is thrown as a GoError.

// jsabi.ts is a separate module (@goesm/runtime/jsabi), imported only by the
// modules that use //goesm:import and by entry modules whose export wrappers
// convert more than numbers; like natives.ts, it uses the runtime only
// through its public module, so split builds share one runtime.
import {
  GoMap, GoPanic, Goexit, Iface, Kind, ProgramExit, Slice, Type, addMethods, box, isIfaceValue, cell, classTypes, errorType, fromJSString, hasMethods,
  fromRef, funcOf, goThrown, implementsIface, interfaceOf, makeMap, mapOf, mapRange, mapSet, methodType, named, newBytes, plainPanic,
  ptrTo, setUnderlying, sliceOf, toJSString, toRef, tuple, untuple,
  tBool, tFloat64, tInt64, tString, tUnsafePointer,
} from "./index.ts";

// crossesAs is how the struct type t crosses: field by field (""), or as what
// one of these types stands for.
function crossesAs(t: Type): "" | "Value" | "Func" | "Time" {
  if (t.pkgPath === "syscall/js" && (t.name === "Value" || t.name === "Func")) return t.name;
  return isTime(t) ? "Time" : "";
}

// jsString converts a JS value Go declared a string to a Go string.
export function jsString(x: any): string {
  return typeof x === "string" ? fromJSString(x) : x === null || x === undefined ? "" : fromJSString(String(x));
}

export function jsInt(x: any): number {
  return Math.trunc(Number(x)) || 0;
}

export function jsInt64(x: any): bigint {
  return BigInt.asIntN(64, typeof x === "bigint" ? x : BigInt(jsInt(x)));
}

export function jsUint64(x: any): bigint {
  return BigInt.asUintN(64, typeof x === "bigint" ? x : BigInt(jsInt(x)));
}

// goToJS converts the Go value v of type t to a JavaScript value. ex is set
// for the results of exported functions, where Go values without a
// JavaScript counterpart are handles (see the top of this file).
export function goToJS(t: Type, v: any, ex = false): any {
  switch (t.kind) {
    case Kind.String:
      return toJSString(v);
    case Kind.Slice: {
      // A nil slice is an empty array, as JavaScript code would return.
      if (v === null) return t.elem!.kind === Kind.Uint8 ? new Uint8Array(0) : [];
      const s = v as Slice<any>, a = s.$array, o = s.$offset, n = s.$length;
      if (t.elem!.kind === Kind.Uint8) {
        if (a instanceof Uint8Array) return a.slice(o, o + n);
        const b = new Uint8Array(n);
        for (let i = 0; i < n; i++) b[i] = a[o + i];
        return b;
      }
      const e = t.elem!, out = new Array(n);
      if (e.kind === Kind.String) for (let i = 0; i < n; i++) out[i] = toJSString(a[o + i]);
      else if (plain(e)) for (let i = 0; i < n; i++) out[i] = a[o + i];
      else for (let i = 0; i < n; i++) out[i] = goToJS(e, a[o + i], ex);
      return out;
    }
    case Kind.Array:
      return plain(t.elem!) ? (v as any[]).slice() : (v as any[]).map((x) => goToJS(t.elem!, x, ex));
    case Kind.Map: {
      if (t.key!.kind !== Kind.String) {
        if (!ex) plainPanic(`goesm: a ${t.str} cannot be passed to JavaScript`);
        const m = new Map();
        if (v !== null) for (const [k, x] of mapRange(v as GoMap<any, any>)) m.set(goToJS(t.key!, k, ex), goToJS(t.elem!, x, ex));
        return m;
      }
      const o: Record<string, any> = {};
      if (v !== null) for (const [k, x] of mapRange(v as GoMap<any, any>)) setProp(o, toJSString(k), goToJS(t.elem!, x, ex));
      return o;
    }
    case Kind.Struct: {
      const fs = jsFields(t);
      switch (fs.as) {
        case "Value": return fromRef(v.ref);
        case "Func": return fromRef(v.Value.ref);
        case "Time": return timeToJS(t, v);
      }
      const o: Record<string, any> = {};
      for (let i = 0; i < fs.length; i++) {
        const f = fs[i], x = v[f.prop];
        if (f.simple) o[f.name] = typeof x === "string" ? toJSString(x) : x;
        else if (!f.flatten) setProp(o, f.name, goToJS(f.type, x, ex));
        else {
          const p = goToJS(f.type, x, ex && f.type.kind !== Kind.Pointer); // null for a nil *T: no fields, as encoding/json
          // As in encoding/json, a field of the outer struct hides one of
          // the same name further down.
          if (p !== null) for (const k of Object.keys(p)) if (!fs.direct.has(k) && !Object.hasOwn(o, k)) setProp(o, k, p[k]);
        }
      }
      return o;
    }
    case Kind.Pointer:
      if (v === null) return null;
      if (ex && isHandle(t)) return withJSMethods(t, v);
      return goToJS(t.elem!, t.elem!.kind === Kind.Struct || t.elem!.kind === Kind.Array ? v : v.v, ex);
    case Kind.Interface:
      if (v === null) return null;
      if (ex) {
        if (t === errorType) return goError(v);
        if (t.imethods.length > 0) return v;
      }
      return goToJS(v.t, v.v, ex);
    case Kind.Func:
      return v === null ? null : goFuncToJS(t, v, ex);
    case Kind.Complex64: case Kind.Complex128: case Kind.Chan: case Kind.UnsafePointer:
      if (ex) return v;
      plainPanic(`goesm: a ${t.str} cannot be passed to JavaScript`);
  }
  return v;
}

// setProp sets the property k of o, as an own property also when k is
// "__proto__", which an assignment would take for o's prototype.
function setProp(o: Record<string, any>, k: string, x: any): void {
  if (k === "__proto__") Object.defineProperty(o, k, { value: x, enumerable: true, writable: true, configurable: true });
  else o[k] = x;
}

// withJSMethods returns the handle v of pointer type t with its exported
// methods callable from JavaScript. The lowering gives the classes of the
// handles an exported signature names their JS methods (emitJSMethods);
// a handle it could not see coming, such as one held by an `any` or of a
// generic type (whose class all instantiations share), gets them here, from
// t's method set: a prototype of t's own comes between the object and its
// prototype, its class's or, for a pointer made with unsafe, one that reads the
// fields (view in unsafe.ts).
function withJSMethods(t: Type, v: any): any {
  const base = Object.getPrototypeOf(v);
  if (Object.hasOwn(base, jsMethods)) return v;
  let protos = methodProtos.get(base);
  if (protos === undefined) methodProtos.set(base, protos = new WeakMap());
  let proto = protos.get(t);
  if (proto === undefined) {
    proto = Object.create(base, { [jsMethods]: { value: true } }) as object;
    for (const [key, m] of t.methods) {
      // An unexported method's key is qualified by its package path.
      if (key.includes(".") || key in base || isFieldName(t.elem!, key)) continue;
      Object.defineProperty(proto, key, {
        value(this: any, ...args: any[]): any {
          return callGo(methodType(m), m.fn, this, args, true);
        },
        configurable: true,
        writable: true,
      });
    }
    protos.set(t, proto);
  }
  Object.setPrototypeOf(v, proto);
  return v;
}

// methodProtos are the prototypes withJSMethods made, by the prototype below
// them and the pointer type; jsMethods marks them.
const methodProtos = /* @__PURE__ */ new WeakMap<object, WeakMap<Type, object>>();
const jsMethods = /* @__PURE__ */ Symbol();

function isFieldName(t: Type, name: string): boolean {
  return t.fields.some((f) => f.name === name);
}

// isHandle reports whether the pointer type t crosses to JavaScript as the Go
// object itself: a pointer to a struct type with methods, other than
// *time.Time, which is a Date or null.
function isHandle(t: Type): boolean {
  return t.elem!.kind === Kind.Struct && hasMethods(t) && !isTime(t.elem!);
}

// isTime reports whether t is time.Time, which crosses as a Date
// (isTimeType in internal/lower/jsexport.go).
function isTime(t: Type): boolean {
  return t.named && t.name === "Time" && t.pkgPath === "time";
}

// The constants of package time's representation of a Time: wall holds a
// flag for a monotonic reading, then 33 bits of seconds since 1885 when it
// has one, then 30 bits of nanoseconds; ext holds the seconds since year 1
// when it has none (the monotonic reading otherwise). A nil loc is UTC.
const hasMonotonic = 1n << 63n;
const nsecMask = (1n << 30n) - 1n;
const wallToInternal = 59453308800n; // seconds from year 1 to 1885
const unixToInternal = 62135596800n; // seconds from year 1 to 1970

function timeField(t: Type, name: string): string {
  return t.fields.find((f) => f.name === name)!.prop;
}

// timeToJS converts the time.Time v to the Date of its instant, to the
// millisecond, as Time.UnixMilli rounds: the location and the monotonic
// reading do not cross. A time out of the range of a Date is an invalid
// Date.
function timeToJS(t: Type, v: any): Date {
  const wall: bigint = v[timeField(t, "wall")], ext: bigint = v[timeField(t, "ext")];
  const sec = wall & hasMonotonic ? wallToInternal + (BigInt.asUintN(64, wall << 1n) >> 31n) : ext;
  return new Date(Number(sec - unixToInternal) * 1000 + Math.floor(Number(wall & nsecMask) / 1e6));
}

// timeFromJS converts the Date x to the time.Time of its instant in UTC, as
// encoding/json decodes the Date's JSON (Date.prototype.toJSON); v is the
// zero Time it fills.
function timeFromJS(t: Type, v: any, x: any): any {
  const ms = x instanceof Date ? x.getTime() : NaN;
  if (Number.isNaN(ms)) plainPanic(x instanceof Date ? "goesm: an invalid Date cannot be converted to time.Time" : "goesm: a JavaScript value other than a Date cannot be converted to time.Time");
  const msec = BigInt(ms), rem = ((msec % 1000n) + 1000n) % 1000n;
  v[timeField(t, "wall")] = rem * 1000000n;
  v[timeField(t, "ext")] = (msec - rem) / 1000n + unixToInternal;
  return v;
}

// plainSliceToJS, stringsToJS and stringsToGo are goToJS and jsToGo for
// slices of booleans and numbers other than bytes, and of strings. Export
// wrappers call them directly, so that a bundle that converts no more
// leaves the rest of this module out.
export function plainSliceToJS(s: Slice<any> | null): any[] {
  if (s === null) return [];
  const a = s.$array, o = s.$offset, n = s.$length, out = new Array(n);
  for (let i = 0; i < n; i++) out[i] = a[o + i];
  return out;
}

export function stringsToJS(s: Slice<string> | null): string[] {
  if (s === null) return [];
  const a = s.$array, o = s.$offset, n = s.$length, out = new Array<string>(n);
  for (let i = 0; i < n; i++) out[i] = toJSString(a[o + i]);
  return out;
}

export function stringsToGo(x: any): Slice<string> | null {
  if (x === null || x === undefined) return null;
  if (x instanceof Slice) return x;
  const n = x.length >>> 0, a = new Array<string>(n);
  for (let i = 0; i < n; i++) a[i] = jsString(x[i]);
  return new Slice(a, 0, n, n);
}

// resultToJS converts the result v of type t of an exported Go function for
// its JavaScript caller. methods is the entry module's $jsm, passed so that
// the handles' JS methods are kept where handles can cross.
export function resultToJS(t: Type, v: any, methods?: unknown): any {
  return goToJS(t, v, true);
}

// argToGo converts the argument x JavaScript passes to an exported Go
// function for a parameter of type t.
export function argToGo(t: Type, x: any, methods?: unknown): any {
  return jsToGo(t, x, true);
}

// GoError is what JavaScript receives for a Go error: an exported function's
// error result is thrown as one. Passed back to Go where an error is
// expected, it is the Go error again.
export class GoError extends Error {
  declare value: Iface;
  constructor(value: Iface) {
    const m = value.t.methods.get("Error");
    super(m ? toJSString(m.fn(value.v)) : value.t.str);
    this.value = value;
    this.name = "GoError";
  }
}

// goError is the GoError of the non-nil error err.
export function goError(err: Iface): GoError {
  return new GoError(err);
}

interface JSField {
  prop: string; // the Go value's property
  name: string; // the JS object's
  type: Type;
  simple: boolean; // its values are strings, or the same in Go and JavaScript
  flatten: boolean; // an embedded struct or *struct without a json name: its fields are the object's
}

// jsFields are the fields of struct type t that cross the boundary: the
// exported ones, named by their js tag, or else as encoding/json names them
// (a json tag name, or the Go name), without those tagged "-". An embedded struct or
// pointer to struct, exported or not, promotes its fields; an embedded
// time.Time or *time.Time, which is a Date, is a field named Time.
type JSFields = JSField[] & { direct: Set<string>; as: ReturnType<typeof crossesAs> }; // direct: the names of the fields not flattened; as: how the struct crosses (crossesAs)

const fieldCache = /* @__PURE__ */ new WeakMap<Type, JSFields>();

function jsFields(t: Type): JSFields {
  let fs = fieldCache.get(t);
  if (fs) return fs;
  fs = Object.assign([] as JSField[], { direct: new Set<string>(), as: crossesAs(t) });
  for (const f of t.fields) {
    const e = f.type.kind === Kind.Pointer ? f.type.elem! : f.type;
    const promotes = f.embedded && e.kind === Kind.Struct && !isTime(e);
    if (f.pkgPath !== "" && !promotes) continue;
    const m = /(?:^|\s)js:"([^"]*)"/.exec(f.tag) ?? /(?:^|\s)json:"([^"]*)"/.exec(f.tag);
    const tagName = m ? m[1].split(",")[0] : "";
    if (tagName === "-") continue;
    const name = tagName || f.name;
    fs.push({ prop: f.prop, name, type: f.type, simple: (f.type.kind === Kind.String || plain(f.type)) && name !== "__proto__", flatten: promotes && !tagName });
    if (!promotes || tagName) fs.direct.add(name);
  }
  fieldCache.set(t, fs);
  return fs;
}

// plain reports whether values of t are the same in Go and JavaScript.
function plain(t: Type): boolean {
  switch (t.kind) {
    case Kind.Bool: case Kind.Int: case Kind.Int8: case Kind.Int16: case Kind.Int32: case Kind.Int64:
    case Kind.Uint: case Kind.Uint16: case Kind.Uint32: case Kind.Uint64: case Kind.Uintptr:
    case Kind.Float32: case Kind.Float64:
      return true;
  }
  return false;
}

// goArgsToJS converts the variadic arguments s of element type elem to the
// arguments of a JavaScript call.
export function goArgsToJS(elem: Type, s: Slice<any> | null): any[] {
  if (s === null) return [];
  const out = new Array(s.$length);
  for (let i = 0; i < s.$length; i++) out[i] = goToJS(elem, s.$array[s.$offset + i]);
  return out;
}

// goFuncToJS wraps a Go function of type t for JavaScript to call. ex is
// set for a function an exported function returns, which converts like an
// export wrapper: its final error result, if any, is thrown when it is not
// nil and left out of the results. A program may hold many of them (each
// component of a page has its own functions), so a wrapper is one closure,
// and the function it calls a property of it: an entry of a WeakMap costs the
// garbage collector more.
function goFuncToJS(t: Type, f: (...a: any[]) => any, ex = false): (...a: any[]) => any {
  const n = t.variadic ? 2 : t.params.length;
  // A function without parameters or with one, as most that a page calls are,
  // is called without arrays of arguments.
  const js: any = n === 0 ? () => callGo1(t, f, noRecv, undefined, ex)
    : n === 1 ? (x: any) => callGo1(t, f, noRecv, x, ex)
    : (...args: any[]) => callGo(t, f, noRecv, args, ex);
  js[goFunc] = f;
  return js;
}

// goFunc is the property of the functions goFuncToJS made that holds the Go
// function they call, so a Go function that comes back to Go is itself again.
const goFunc = /* @__PURE__ */ Symbol();
// noRecv is callGo's recv for a function that is not a method.
const noRecv = /* @__PURE__ */ Symbol();

type Convert = (t: Type, v: any, i?: number) => any;

// callGo calls the Go function f of type t, or the method f with the receiver
// recv, with the arguments args of a JavaScript caller, and returns its result
// converted for the caller by convert, or else goToJS; see goFuncToJS for ex.
function callGo(t: Type, f: (...a: any[]) => any, recv: any, args: any[], ex: boolean, convert?: Convert): any {
  const ps = t.params, n = ps.length;
  if (n < 2 && !t.variadic) return callGo1(t, f, recv, args[0], ex, convert);
  const a: any[] = recv === noRecv ? [] : [recv];
  for (let i = 0; i < n; i++) {
    if (t.variadic && i === n - 1) {
      const rest: any[] = [];
      for (let j = i; j < args.length; j++) rest.push(jsToGo(ps[i].elem!, args[j], ex));
      a.push(new Slice(rest, 0, rest.length, rest.length));
    } else a.push(jsToGo(ps[i], args[i], ex));
  }
  let r;
  try {
    r = f(...a);
  } catch (e) {
    throw goThrown(e);
  }
  return goReturned(t, r, ex, convert);
}

// callGo1 is callGo for a function without parameters, or with one, whose
// argument is x.
function callGo1(t: Type, f: (...a: any[]) => any, recv: any, x: any, ex: boolean, convert?: Convert): any {
  const one = t.params.length === 1;
  if (one) x = jsToGo(t.params[0], x, ex);
  let r;
  try {
    r = recv === noRecv ? (one ? f(x) : f()) : one ? f(recv, x) : f(recv);
  } catch (e) {
    throw goThrown(e);
  }
  return goReturned(t, r, ex, convert);
}

// goReturned converts what a call of a Go function of type t returned. One
// that blocks was lowered to an async function, which returns all results in
// an array.
function goReturned(t: Type, r: any, ex: boolean, convert?: Convert): any {
  if (r instanceof Promise) return r.then((r) => goResult(t, r, ex, convert), (e) => { throw goThrown(e); });
  return goResult(t, t.results.length > 1 ? tuple(r, t.results.length) : r, ex, convert);
}

// goResult converts the result r of a Go function of type t, an array of its
// results when it has several.
function goResult(t: Type, r: any, ex: boolean, convert?: Convert): any {
  const rs = t.results;
  let n = rs.length;
  if (ex && n > 0 && rs[n - 1] === errorType) {
    const err = n-- === 1 ? r : r[n];
    if (err !== null) throw goError(err);
  }
  if (n === 0) return undefined;
  if (rs.length === 1) return convert ? convert(rs[0], r) : goToJS(rs[0], r, ex);
  if (n === 1) return convert ? convert(rs[0], r[0]) : goToJS(rs[0], r[0], ex);
  const out = new Array(n);
  for (let i = 0; i < n; i++) out[i] = convert ? convert(rs[i], r[i], i) : goToJS(rs[i], r[i], ex);
  return out;
}

// copies reports whether a value of type t crosses to JavaScript for
// goToJSAgain to take what was made of the value before: as copies only,
// without handles, functions and js.Values. The dynamic type of an interface
// value in it is not known, and it does not compare embedded structs, fields
// that share a name and the keys of a Map.
export function copies(t: Type): boolean {
  let r = copyTypes.get(t);
  if (r === undefined) copyTypes.set(t, r = copiesIn(t, new Set()));
  return r;
}
const copyTypes = /* @__PURE__ */ new WeakMap<Type, boolean>();
function copiesIn(t: Type, seen: Set<Type>): boolean {
  if (seen.has(t)) return true;
  seen.add(t);
  switch (t.kind) {
    case Kind.Slice: case Kind.Array:
      return copiesIn(t.elem!, seen);
    case Kind.Map:
      return t.key!.kind === Kind.String && copiesIn(t.elem!, seen);
    case Kind.Struct: {
      const fs = jsFields(t);
      return fs.as === "Time" || fs.as === "" && fs.direct.size === fs.length && fs.every((f) => f.name !== "__proto__" && copiesIn(f.type, seen));
    }
    case Kind.Pointer:
      return !isHandle(t) && copiesIn(t.elem!, seen);
    case Kind.Interface: case Kind.Func: case Kind.Chan: case Kind.UnsafePointer: case Kind.Complex64: case Kind.Complex128:
      return false;
  }
  return true;
}

// goToJSAgain is goToJS for a value of a type t that copies(t) holds for, where
// before was made of one of the same type: before itself when that is what
// goToJS would make, and otherwise a new value that holds the parts of before
// that are. So a template bridge such as gosfc's that converts the state of a
// component again makes no objects for what did not change, and the parts of a
// page that show it see the same object. The elements of an array that moved
// are found by their first field, such as an ID, if it is a string or a number.
export function goToJSAgain(t: Type, v: any, before: any): any {
  if (before === null || typeof before !== "object") return goToJS(t, v, true);
  switch (t.kind) {
    case Kind.Slice:
      if (v === null) return before.length === 0 ? before : goToJS(t, v, true);
      if (t.elem!.kind === Kind.Uint8) {
        const b = goToJS(t, v, true) as Uint8Array;
        return b.length === before.length && b.every((x, i) => x === before[i]) ? before : b;
      }
      return arrayAgain(t.elem!, v.$array, v.$offset, v.$length, before);
    case Kind.Array:
      return arrayAgain(t.elem!, v, 0, t.len, before);
    case Kind.Map: {
      let n = 0, same = true;
      const o: Record<string, any> = {};
      if (v !== null) for (const [k, x] of mapRange(v as GoMap<any, any>)) {
        const name = toJSString(k), b = Object.hasOwn(before, name) ? before[name] : undefined, y = goToJSAgain(t.elem!, x, b);
        setProp(o, name, y);
        same &&= Object.is(y, b);
        n++;
      }
      return same && Object.keys(before).length === n ? before : o;
    }
    case Kind.Struct: {
      const fs = jsFields(t);
      if (fs.as === "Time") {
        const d = timeToJS(t, v);
        return Object.is(d.getTime(), before.getTime()) ? before : d;
      }
      let o: Record<string, any> | null = null;
      for (let i = 0; i < fs.length; i++) {
        const f = fs[i], x = v[f.prop], b = before[f.name];
        const y = f.simple ? typeof x === "string" ? toJSString(x) : x : goToJSAgain(f.type, x, b);
        if (o !== null) o[f.name] = y;
        else if (!Object.is(y, b)) {
          o = {};
          for (let j = 0; j < i; j++) o[fs[j].name] = before[fs[j].name];
          o[f.name] = y;
        }
      }
      return o ?? before;
    }
    case Kind.Pointer:
      if (v === null) return null;
      return goToJSAgain(t.elem!, t.elem!.kind === Kind.Struct || t.elem!.kind === Kind.Array ? v : v.v, before);
  }
  return goToJS(t, v, true);
}

function arrayAgain(t: Type, a: any[], o: number, n: number, before: any[]): any[] {
  let out: any[] | null = null;
  let moved: Map<any, any> | null = null;
  const s = t.kind === Kind.Pointer ? t.elem! : t;
  const id = s.kind === Kind.Struct ? jsFields(s)[0] : undefined;
  const keyed = id !== undefined && id.simple && id.type.kind !== Kind.Bool;
  for (let i = 0; i < n; i++) {
    const x = a[o + i];
    let b = before[i];
    if (keyed && x !== null) {
      const k = id.type.kind === Kind.String ? toJSString(x[id.prop]) : x[id.prop];
      if (b === null || b === undefined || b[id.name] !== k) {
        if (moved === null) {
          moved = new Map();
          for (const y of before) if (y !== null && typeof y === "object" && !moved.has(y[id.name])) moved.set(y[id.name], y);
        }
        b = moved.get(k);
      }
    }
    const y = t.kind === Kind.String ? toJSString(x) : goToJSAgain(t, x, b);
    if (out !== null) out[i] = y;
    else if (i >= before.length || !Object.is(y, before[i])) {
      out = new Array(n);
      for (let j = 0; j < i; j++) out[j] = before[j];
      out[i] = y;
    }
  }
  return out ?? (n === before.length ? before : before.slice(0, n));
}

// goFuncOf is the Go function the JavaScript function f calls when goFuncToJS
// made f, and otherwise undefined. With callGoFunc it lets a program that takes
// many functions from Go, as gosfc does for each component of a page, do
// without a wrapper for each: the Go function of its lookup function returns the
// others as the interface values they are.
export function goFuncOf(f: any): ((...a: any[]) => any) | undefined {
  return f[goFunc];
}

// callGoFunc calls the Go function v holds with args, converting these and
// the results as the wrapper goFuncToJS makes of a function an exported
// function returns does. convert, if given, takes the place of goToJS for the
// results, with their index if there are several.
export function callGoFunc(v: Iface, args: any[], convert?: Convert): any {
  return callGo(v.t, v.v, noRecv, args, true, convert);
}

// callGoMethod calls the exported method called name of the Go value v holds,
// as callGoFunc calls a function.
export function callGoMethod(v: Iface, name: string, args: any[], convert?: Convert): any {
  const m = v.t.methods.get(name)!;
  return callGo(methodType(m), m.fn, v.v, args, true, convert);
}

// jsFuncToGo wraps the JavaScript function f for Go to call as a function of
// type t: the arguments are converted to JavaScript, the results to Go. An
// exception is returned as the final error result if there is one, and
// panics otherwise.
function jsFuncToGo(t: Type, f: any): any {
  if (f === null || f === undefined) return null;
  if (typeof f !== "function") plainPanic(`goesm: a JavaScript ${typeof f} cannot be converted to ${t.str}`);
  const g = f[goFunc];
  if (g !== undefined) return g;
  const ps = t.params, rs = t.results;
  const hasErr = rs.length > 0 && rs[rs.length - 1] === errorType;
  const nres = hasErr ? rs.length - 1 : rs.length;
  return (...a: any[]): any => {
    const args = new Array(a.length);
    for (let i = 0; i < a.length; i++) {
      args[i] = t.variadic && i === ps.length - 1 ? goArgsToJS(ps[i].elem!, a[i]) : goToJS(ps[i], a[i], true);
    }
    if (t.variadic) args.push(...args.pop());
    let r;
    try {
      r = f(...args);
    } catch (e) {
      if (!hasErr) jsPanic(e, null);
      const zeros = rs.slice(0, nres).map((rt) => rt.zero());
      return nres === 0 ? jsError(e, null) : untuple([...zeros, jsError(e, null)]);
    }
    if (nres === 0) return hasErr ? null : undefined;
    if (nres === 1 && !hasErr) return jsToGo(rs[0], r, true);
    const out = rs.slice(0, nres).map((rt, i) => jsToGo(rt, nres === 1 ? r : r?.[i], true));
    if (hasErr) out.push(null);
    return untuple(out);
  };
}

// jsToGo converts the JavaScript value x to a Go value of type t. A Go value
// of that type is taken as it is (a struct copied). ex is set for the
// arguments of exported functions (see the top of this file). embedding
// holds the struct types whose embedded fields are being filled from x: a
// struct type embedded in itself, directly or not, is left zero there, as
// encoding/json leaves it.
export function jsToGo(t: Type, x: any, ex = false, embedding: Type[] | null = null): any {
  switch (t.kind) {
    case Kind.Bool:
      return !!x;
    case Kind.Int: case Kind.Uint: case Kind.Uintptr:
      return jsInt(x);
    case Kind.Int8:
      return (Number(x) << 24) >> 24;
    case Kind.Int16:
      return (Number(x) << 16) >> 16;
    case Kind.Int32:
      return Number(x) | 0;
    case Kind.Uint8:
      return Number(x) & 255;
    case Kind.Uint16:
      return Number(x) & 65535;
    case Kind.Uint32:
      return Number(x) >>> 0;
    case Kind.Int64:
      return jsInt64(x);
    case Kind.Uint64:
      return jsUint64(x);
    case Kind.Float32:
      return Math.fround(Number(x));
    case Kind.Float64:
      return Number(x);
    case Kind.String:
      return jsString(x);
    case Kind.Slice: {
      if (x === null || x === undefined) return null;
      if (x instanceof Slice) return x;
      const n = x.length >>> 0;
      if (t.elem!.kind === Kind.Uint8) {
        const b = newBytes(n);
        if (x instanceof Uint8Array) b.set(x);
        else for (let i = 0; i < n; i++) b[i] = x[i] & 255;
        return new Slice(b as any, 0, n, n);
      }
      const a = new Array(n);
      for (let i = 0; i < n; i++) a[i] = jsToGo(t.elem!, x[i], ex);
      return new Slice(a, 0, n, n);
    }
    case Kind.Array: {
      const a = new Array(t.len);
      for (let i = 0; i < t.len; i++) a[i] = x === null || x === undefined ? t.elem!.zero() : jsToGo(t.elem!, x[i], ex);
      return a;
    }
    case Kind.Map: {
      if (x === null || x === undefined) return null;
      if (x instanceof GoMap) return x;
      const m = makeMap(t.key!);
      if (x instanceof Map) for (const [k, y] of x) mapSet(m, jsToGo(t.key!, k, ex), jsToGo(t.elem!, y, ex));
      else for (const k of Object.keys(x)) mapSet(m, jsToGo(t.key!, k, ex), jsToGo(t.elem!, x[k], ex));
      return m;
    }
    case Kind.Struct: {
      const v = t.zero(), fs = jsFields(t);
      switch (fs.as) {
        case "Value": v.ref = toRef(x); return v;
        case "Func": v.Value.ref = toRef(x); return v;
      }
      if (x === null || x === undefined) return v;
      if (t.ctor !== null && x instanceof t.ctor) return x.$clone(t);
      if (fs.as === "Time") return timeFromJS(t, v, x);
      for (const f of fs) {
        if (f.flatten) {
          const e = f.type.kind === Kind.Pointer ? f.type.elem! : f.type;
          if (e === t || embedding?.includes(e)) continue;
          v[f.prop] = jsToGo(f.type, x, ex && f.type.kind !== Kind.Pointer, embedding ? [...embedding, t] : [t]);
          continue;
        }
        const y = f.name === "__proto__" && !Object.hasOwn(x, f.name) ? undefined : x[f.name];
        if (y !== undefined) v[f.prop] = jsToGo(f.type, y, ex);
      }
      return v;
    }
    case Kind.Pointer:
      if (x === null || x === undefined) return null;
      if (t.elem!.ctor !== null && x instanceof t.elem!.ctor) return x;
      if (t.elem!.kind !== Kind.Struct && t.elem!.kind !== Kind.Array) {
        // A *int and the like cross to JavaScript as the value they point
        // to (goToJS), and come back as a pointer to a copy of it.
        return cell(jsToGo(t.elem!, x, ex));
      }
      return jsToGo(t.elem!, x, ex, embedding); // a pointer to a struct is the struct object
    case Kind.Interface:
      if (isIfaceValue(x)) return x;
      if (ex) {
        if (t === errorType) return x === null || x === undefined ? null : x instanceof GoError ? x.value : jsError(x, null);
        if (x === null || x === undefined) return null;
        // A Go struct object: a handle, or a value of a struct class.
        const ct = typeof x === "object" ? classTypes.get(x.constructor) : undefined;
        if (t.imethods.length > 0) {
          if (ct && implementsIface(ct, t)) return box(ct, x.$clone(ct));
          if (ct && implementsIface(ptrTo(ct), t)) return box(ptrTo(ct), x);
          break;
        }
        if (ct) return box(ptrTo(ct), x);
      }
      return jsonToAny(x);
    case Kind.Func:
      if (ex) return jsFuncToGo(t, x);
      break;
    case Kind.Chan: case Kind.UnsafePointer: case Kind.Complex64: case Kind.Complex128:
      if (ex) return x;
      break;
  }
  plainPanic(`goesm: a JavaScript value cannot be converted to ${t.str}`);
}

// jsonToAny converts x as encoding/json decodes into an any.
function jsonToAny(x: any): Iface | null {
  switch (typeof x) {
    case "undefined": return null;
    case "boolean": return box(tBool, x);
    case "number": return box(tFloat64, x);
    case "bigint": return box(tInt64, BigInt.asIntN(64, x));
    case "string": return box(tString, fromJSString(x));
    case "object":
      if (x === null) return null;
      // A Date's JSON is a string, or null for an invalid Date.
      if (x instanceof Date) return jsonToAny(x.toJSON());
      if (Array.isArray(x)) {
        const t = sliceOf(interfaceOf([]));
        return box(t, jsToGo(t, x));
      }
      const t = mapOf(tString, interfaceOf([]));
      return box(t, jsToGo(t, x));
  }
  plainPanic(`goesm: a JavaScript ${typeof x} cannot be converted to a Go value`);
}

// The error a JavaScript exception becomes: js.Error where the calling
// package imports syscall/js (the lowering passes its descriptor), otherwise
// this type, whose Error method returns the same text.
// It is made on first use, so that bundles without //goesm:import do not
// carry it.
let jsErrorType: Type | null = null;

function jsErrorT(): Type {
  if (jsErrorType === null) {
    jsErrorType = named("goesm", "jsError");
    setUnderlying(jsErrorType, tUnsafePointer);
    addMethods(jsErrorType, {
      Error: [(v: any) => "JavaScript error: " + jsString(errorMessage(v)), funcOf([], [tString], false)],
    });
  }
  return jsErrorType;
}

function errorMessage(e: any): string {
  if (e !== null && (typeof e === "object" || typeof e === "function")) {
    const m = e.message;
    return m === undefined ? "<undefined>" : String(m);
  }
  return "<undefined>";
}

// jsError converts the exception e thrown by JavaScript into a Go error of
// type errType (js.Error) or of the runtime's own type. A Go panic, a
// Goexit or an exit raised by Go code called back from JavaScript keeps
// unwinding. A thrown value that is not an object, such as a string or
// null, is wrapped in an Error with it as the message (and the cause), since
// js.Error's Error method reads the message property.
export function jsError(e: unknown, errType: Type | null): Iface {
  if (e instanceof GoPanic || e instanceof Goexit || e instanceof ProgramExit) throw e;
  if (e === null || (typeof e !== "object" && typeof e !== "function")) e = new Error(String(e), { cause: e });
  if (errType === null) return new Iface(jsErrorT(), e);
  const v = errType.zero();
  v.Value.ref = toRef(e);
  return box(errType, v)!;
}

// notAwaited panics for the Promise p, returned to a function imported
// without await. The Promise's rejection, if any, is handled here so that it
// is not also reported as unhandled.
export function notAwaited(p: Promise<unknown>, msg: string): never {
  p.catch(() => {});
  plainPanic(msg);
}

// jsPanic is the panic of a JavaScript exception in a call whose Go
// declaration has no error result, as syscall/js's Value.Call panics.
export function jsPanic(e: unknown, errType: Type | null): never {
  throw new GoPanic(jsError(e, errType));
}
