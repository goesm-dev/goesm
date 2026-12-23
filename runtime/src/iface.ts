// Interface values, equality and hashing.
//
// A non-nil Go interface value is an Iface pairing the dynamic type
// descriptor with the dynamic value; a nil interface is JS null. Because the
// dynamic type travels with the value, `MyInt(1)` and `int(1)` stored in an
// `any` stay distinguishable, an interface holding a nil *T is not nil, and
// method dispatch goes through the type's method table instead of relying on
// JS structural typing.

import { BoxMode, Kind, Type, holderOf, implementsIface, isAggregate, setIfaceProto, tBool, tFloat64, tInt, tString, zeroSized } from "./types.ts";
import { ceq } from "./complex.ts";
import { GoPanic, runtimePanic, typeAssertionErrorType } from "./panic.ts";
import { $R } from "./results.ts";

export class Iface {
  declare t: Type;
  declare v: any;
  constructor(t: Type, v: any) {
    this.t = t;
    this.v = v;
  }
}
setIfaceProto(Iface.prototype);

// boxOf is the interface value holding v (already copied) of type t, an
// instance of t's box class if the lowering emitted one (setBox).
export function boxOf(t: Type, v: any): Iface {
  const B = t.B;
  if (B === null) return new Iface(t, v);
  switch (t.boxMode) {
    case BoxMode.Flat: return B.$of(v);
    // A pointer may also be an object of the runtime's (a *rtype is a Type).
    case BoxMode.Self: return v === null ? new Iface(t, v) : v.t === t ? v : new (holderOf(t))(t, v);
  }
  return new B(t, v);
}

// isIfaceValue reports whether x is an interface value: an Iface, or a
// struct object of a Flat or Self box class (setBox).
export function isIfaceValue(x: any): boolean {
  return x instanceof Iface || (typeof x === "object" && x !== null && x.v === x && x.t instanceof Type);
}

// ptrIface converts a pointer p to a struct, of type t, to an interface
// value: p itself if it is an object of t's box class (BoxMode.Self).
// Otherwise, as interface values never change, the one made last for p is
// kept on the struct (under a symbol, which JS code does not see): code
// storing the same pointer in interfaces again and again, as Go does freely
// since the conversion costs nothing there, allocates once.
const ifaceOf = Symbol("iface");
export function ptrIface(t: Type, p: any): Iface {
  if (p === null || t.boxMode === BoxMode.Self && p.t === t) return boxOf(t, p);
  const c: Iface | undefined = p[ifaceOf];
  if (c !== undefined && c.t === t) return c;
  return (p[ifaceOf] = boxOf(t, p));
}

// box converts a value of static type t to an interface value. Aggregates must
// already be copied by the caller (the lowering emits the copy).
export function box(t: Type, v: any): Iface | null {
  if (t.kind === Kind.Interface) return v;
  return boxOf(t, v);
}

// copy returns a Go copy of v of type t. Used where the static type is a type
// parameter so the lowering cannot know whether v is an aggregate.
// noElems is the value of every zero-length array (nothing in it can change).
export const noElems: any[] = [];

export function copy(t: Type, v: any): any {
  if (typeof v !== "object" || v === null) return v; // not an aggregate
  if (t.kind === Kind.Struct) return v.$clone(t);
  if (t.kind === Kind.Array) {
    if (t.len === 0) return v;
    const e = t.elem!;
    return isAggregate(e) ? v.map((x: any) => copy(e, x)) : v.slice();
  }
  return v;
}

// uncalled stands in a method table for a method the program never calls
// through an interface (internal/lower/methods.go).
export function uncalled(): never {
  throw new Error("goesm: a method compiled as never called dynamically was called");
}

function imethod(x: Iface | null, key: string): (recv: any, ...args: any[]) => any {
  if (x === null) runtimePanic("invalid memory address or nil pointer dereference");
  const m = x.t.methods.get(key);
  if (!m) runtimePanic(`method ${key} not found on ${x.t.str}`);
  return m.fn;
}

export function icall(x: Iface | null, key: string, ...args: any[]): any {
  return imethod(x, key)(x!.v, ...args);
}

// icall0 to icall3 are icall for a method of 0 to 3 parameters, the common
// case, without the rest parameter and spread V8 does not optimize away.
export function icall0(x: Iface | null, key: string): any {
  return imethod(x, key)(x!.v);
}

export function icall1(x: Iface | null, key: string, a: any): any {
  return imethod(x, key)(x!.v, a);
}

export function icall2(x: Iface | null, key: string, a: any, b: any): any {
  return imethod(x, key)(x!.v, a, b);
}

export function icall3(x: Iface | null, key: string, a: any, b: any, c: any): any {
  return imethod(x, key)(x!.v, a, b, c);
}

export function typeIs(x: Iface | null, t: Type): boolean {
  if (x === null) return false;
  if (t.kind === Kind.Interface) return implementsIface(x.t, t);
  return x.t === t;
}

function assertionError(x: Iface | null, src: Type, t: Type): never {
  const have = x === null ? "nil" : x.t.str;
  let msg = `interface conversion: ${src.str === "interface {}" ? "interface {}" : src.str} is ${have}, not ${t.str}`;
  if (x !== null && t.kind === Kind.Interface) {
    const missing = t.imethods.find((m) => !x.t.methods.has(m.pkgPath ? `${m.pkgPath}.${m.name}` : m.name));
    msg = `interface conversion: ${x.t.str} is not ${t.str}: missing method ${missing ? missing.name : "?"}`;
  } else if (x !== null && x.t.str === t.str) {
    msg += x.t.pkgPath !== t.pkgPath ? " (types from different packages)" : " (types from different scopes)";
  }
  throw new GoPanic(new Iface(typeAssertionErrorType, msg));
}

export function assert(x: Iface | null, src: Type, t: Type): any {
  if (!typeIs(x, t)) assertionError(x, src, t);
  return t.kind === Kind.Interface ? x : copy(t, x!.v);
}

// assertV is assert for a type t that is not an interface and whose values
// are not copied (see mapGetV): the dynamic type is t itself.
export function assertV(x: Iface | null, src: Type, t: Type): any {
  if (x === null || x.t !== t) assertionError(x, src, t);
  return x.v;
}

// unboxAs is the value of x, known to have type t, as a t: a type switch's
// variable in a case of type parameter type.
export function unboxAs(t: Type, x: Iface | null): any {
  return t.kind === Kind.Interface ? x : copy(t, x!.v);
}

// assertOk is v, ok := x.(t): it returns v and leaves ok in $R.r1.
export function assertOk(x: Iface | null, t: Type): any {
  if (!typeIs(x, t)) return ($R.r1 = false, t.zero());
  return ($R.r1 = true, t.kind === Kind.Interface ? x : copy(t, x!.v));
}

// assertOkV is assertOk as assertV is assert, with zero the zero value of t.
export function assertOkV(x: Iface | null, t: Type, zero: any): any {
  if (x !== null && x.t === t) return ($R.r1 = true, x.v);
  return ($R.r1 = false, zero);
}

function comparable(t: Type): boolean {
  switch (t.kind) {
    case Kind.Slice: case Kind.Map: case Kind.Func:
      return false;
    case Kind.Array:
      return comparable(t.elem!);
    case Kind.Struct:
      return t.fields.every((f) => comparable(f.type));
  }
  return true;
}

export function equal(t: Type, a: any, b: any): boolean {
  // Numbers (NaN included), BigInts, strings and booleans compare as in Go.
  const ta = typeof a;
  if (ta === "number" || ta === "string" || ta === "boolean" || ta === "bigint") return a === b;
  switch (t.kind) {
    case Kind.Struct:
      for (const f of t.fields) {
        if (f.name === "_") continue;
        if (!equal(f.type, a[f.prop], b[f.prop])) return false;
      }
      return true;
    case Kind.Array:
      for (let i = 0; i < t.len; i++) if (!equal(t.elem!, a[i], b[i])) return false;
      return true;
    case Kind.Interface:
      return ifaceEq(a, b);
    case Kind.Complex64: case Kind.Complex128:
      return ceq(a, b);
    case Kind.Pointer:
      // Like gc, pointers to zero-size values all share one address.
      if (zeroSized(t.elem!)) return a === null ? b === null : b !== null;
      return a === b;
    case Kind.Slice: case Kind.Map: case Kind.Func:
      if (a !== null && b !== null) runtimePanic(`comparing uncomparable type ${t.str}`);
      return a === b;
  }
  return a === b;
}

export function ifaceEq(a: Iface | null, b: Iface | null): boolean {
  if (a === null || b === null) return a === b;
  if (a.t !== b.t) return false;
  // Pointers, the most common dynamic type compared, first.
  if (a.t.kind === Kind.Pointer) return a.v === b.v || (a.v !== null && b.v !== null && zeroSized(a.t.elem!));
  if (!comparable(a.t)) runtimePanic(`comparing uncomparable type ${a.t.str}`);
  return equal(a.t, a.v, b.v);
}

// Map keys. hashFn(t) is the function that maps the values of type t to JS
// values which a JS Map compares (SameValueZero) as Go compares the values:
// null for a type whose values it compares so as they are (integers,
// strings, booleans, channels, most pointers). NaN never equals itself, so each
// NaN is a symbol of its own. A struct or an array is a string of its fields' or
// elements' values, each of which ends where it can be told to end, or the
// value of its only field; two integers, such as a point's coordinates, are
// one number where they fit, for which no string is made.
const objIDs = new WeakMap<object, number>();
let nextObjID = 1;
function objID(o: object | null): string {
  if (o === null) return "nil";
  let id = objIDs.get(o);
  if (id === undefined) {
    id = nextObjID++;
    objIDs.set(o, id);
  }
  return "#" + id;
}

type Hash = (v: any) => any;

export function hashFn(t: Type): Hash | null {
  if (t.hash === undefined) t.hash = makeHash(t);
  return t.hash;
}

function makeHash(t: Type): Hash | null {
  switch (t.kind) {
    case Kind.Float32: case Kind.Float64:
      return (v) => (v !== v ? Symbol("NaN") : v);
    case Kind.Complex64: case Kind.Complex128:
      return (v) => text(t, v);
    case Kind.Pointer:
      return zeroSized(t.elem!) ? (v) => (v === null ? v : zerobaseKey) : null;
    case Kind.Slice: case Kind.Map: case Kind.Func:
      return () => runtimePanic(`hash of unhashable type ${t.str}`);
    case Kind.Interface:
      return ifaceHash;
    case Kind.Array:
      // A digest: its bytes as a string.
      if (t.elem!.kind === Kind.Uint8 && t.len <= 1024) return (v) => String.fromCharCode.apply(null, v);
      if (t.len === 2 && isIntNumber(t.elem!)) return (v) => intPair(v[0], v[1]);
      return (v) => text(t, v);
    case Kind.Struct: {
      const fs = t.fields.filter((f) => f.name !== "_");
      const [f, g] = fs;
      if (fs.length === 1) {
        const p = f.prop, h = hashFn(f.type);
        return h === null ? (v) => v[p] : (v) => h(v[p]);
      }
      if (fs.length === 2) {
        const p = f.prop, q = g.prop;
        if (isIntNumber(f.type) && isIntNumber(g.type)) return (v) => intPair(v[p], v[q]);
        // The last string needs no length before it.
        if (g.type.kind === Kind.String) return (v) => text(f.type, v[p]) + v[q];
      }
      return (v) => text(t, v);
    }
  }
  return null;
}

// intPair is the hash of two integers. Two from -small to small-1 make a
// number JS holds exactly.
const small = 2 ** 25;
function intPair(a: number, b: number): number | string {
  return a >= -small && a < small && b >= -small && b < small ? (a + small) * (2 * small) + b + small : a + "," + b;
}

// isIntNumber reports whether the values of t are integers held as JS numbers.
function isIntNumber(t: Type): boolean {
  return t.kind >= Kind.Int && t.kind <= Kind.Uintptr && t.kind !== Kind.Int64 && t.kind !== Kind.Uint64;
}

// ifaceHash is the hash of interface values. The basic types used most are
// their values themselves, which differ in JS as their types do; the others
// are strings that begin with a NUL and the type, and a string beginning with
// a NUL has another NUL before it.
function ifaceHash(x: Iface | null): any {
  if (x === null) return x;
  const t = x.t, v = x.v;
  if (t === tString) return v.charCodeAt(0) === 0 ? "\0" + v : v;
  if (t === tInt || t === tBool) return v;
  return "\0" + ifaceKeyString(x);
}

// ifaceKeyString returns a string that is equal for equal interface values
// (hash/maphash.Comparable); it panics for unhashable dynamic types.
export function ifaceKeyString(x: Iface | null): string {
  if (x === null) return "nil,";
  if (!comparable(x.t)) runtimePanic(`hash of unhashable type ${x.t.str}`);
  return `<${x.t.id}>` + text(x.t, x.v);
}

const zerobaseKey = Symbol("zerobase");

// text returns a string that is equal for equal values of type t and that no
// other value's begins with.
function text(t: Type, v: any): string {
  switch (t.kind) {
    case Kind.String:
      return v.length + ":" + v;
    case Kind.Struct: {
      let s = "";
      for (const f of t.fields) if (f.name !== "_") s += text(f.type, v[f.prop]);
      return s;
    }
    case Kind.Array: {
      let s = "";
      for (const x of v as any[]) s += text(t.elem!, x);
      return s;
    }
    case Kind.Interface:
      return ifaceKeyString(v);
    case Kind.Float32: case Kind.Float64:
      if (v !== v) return "NaN#" + nextObjID++ + ","; // NaN != NaN: every such key is distinct
      break;
    case Kind.Complex64: case Kind.Complex128:
      return text(tFloat64, v.re) + text(tFloat64, v.im);
    case Kind.Pointer:
      return v !== null && zeroSized(t.elem!) ? "zerobase," : objID(v) + ",";
    case Kind.Chan: case Kind.UnsafePointer:
      return objID(v) + ",";
  }
  return v + ","; // -0 is "0"
}
