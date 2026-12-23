// What the runtime's encoders and decoders of protobuf messages
// (protojson.ts, protowire.ts) know of a message type: its plan.
//
// Package impl's patch describes a type once, from its descriptors, when a
// value of it is met for the first time: the functions that encode and
// decode then return the value to describe, and the patches of protojson and
// proto have it described and call them again.
//
// Extensions, required fields, messages of the opaque API or of hand-written
// types have no plan, and the package's own code does them.

import { Kind, Type, ptrIface, ptrTo } from "./index.ts";
import type { GoMap, Iface, S } from "./index.ts";
import { abort } from "./json.ts";

// protoreflect.Kind
export const PK = {
  Double: 1, Float: 2, Int64: 3, Uint64: 4, Int32: 5, Fixed64: 6, Fixed32: 7, Bool: 8, String: 9, Group: 10,
  Message: 11, Bytes: 12, Uint32: 13, Enum: 14, Sfixed32: 15, Sfixed64: 16, Sint32: 17, Sint64: 18,
} as const;

// The messages with a JSON form of their own (well_known_types.go).
export const Known = { None: 0, Any: 1, Timestamp: 2, Duration: 3, Wrapper: 4, Struct: 5, ListValue: 6, Value: 7, FieldMask: 8 } as const;

function knownOf(fullName: string): number {
  const pkg = "google.protobuf.";
  if (!fullName.startsWith(pkg)) return Known.None;
  switch (fullName.slice(pkg.length)) {
    case "Any": return Known.Any;
    case "Timestamp": return Known.Timestamp;
    case "Duration": return Known.Duration;
    case "BoolValue": case "Int32Value": case "Int64Value": case "UInt32Value": case "UInt64Value":
    case "FloatValue": case "DoubleValue": case "StringValue": case "BytesValue":
      return Known.Wrapper;
    case "Struct": return Known.Struct;
    case "ListValue": return Known.ListValue;
    case "Value": return Known.Value;
    case "FieldMask": return Known.FieldMask;
  }
  return Known.None;
}

// How a field holds its values.
export const Shape = { Single: 0, List: 1, Map: 2 } as const;

// The flags of a field (GoesmDescribe in impl's patch).
const fPresence = 1, fList = 2, fMap = 4, fInOneof = 8, fPacked = 16, fUTF8 = 32;

class Enum {
  desc: Iface; // the protoreflect.EnumDescriptor
  isNull: boolean; // google.protobuf.NullValue
  names: Map<number, string> | null = null; // the names quoted; null until described
  numbers = new Map<string, number>();
  constructor(desc: Iface, isNull: boolean) {
    this.desc = desc;
    this.isNull = isNull;
  }
}

export class Field {
  // The names as they are written in JSON, without and with the comma before
  // them.
  declare json: string;
  declare jsonNext: string;
  declare text: string;
  declare textNext: string;
  declare num: number;
  declare tag: number; // with the wire type, once wireOrder has set it
  declare index: number;
  declare shape: number;
  declare presence: boolean; // of a Single: a nil pointer or []byte is an unset field
  declare cell: boolean; // a Single scalar behind a pointer
  declare inOneof: boolean; // also of the oneof of an optional field
  declare prop: string; // the message's property: the oneof's for a member of one
  // For a member of a oneof: the pointer type and the struct type of its
  // wrapper, the wrapper's property, and the oneof's number.
  declare wrapPtr: Type | null;
  declare wrap: Type | null;
  declare wrapProp: string;
  declare oneof: number;
  // Of the values: a list's elements and a map's.
  declare kind: number;
  declare msg: Type | null;
  declare plan: Plan | null; // of msg, once known
  declare enum: Enum | null;
  declare keyKind: number;
  declare type: Type; // the property's (of a list or a map)
  declare packed: boolean;
  declare utf8: boolean; // whether strings, keys too, must be valid UTF-8
}

export class Plan {
  type: Type;
  known: number;
  fields: Field[] = [];
  byName = new Map<string, Field>();
  props: string[]; // what a decoded message is copied by
  ext: string; // the property of the extension fields, or ""
  unknown: string | null = ""; // that of the unknown fields; null for one of an old type
  // The fields in the order they are encoded in, and those of low numbers by
  // their numbers (protowire.ts).
  wire: Field[] | null = null;
  dense: (Field | undefined)[] | null = null;
  groups = false; // whether a name may also be a group's
  oneofs = 0;
  constructor(type: Type, known: number) {
    this.type = type;
    this.known = known;
    this.props = type.fields.filter((f) => f.name !== "state").map((f) => f.prop);
    this.ext = type.fields.find((f) => f.name === "extensionFields")?.prop ?? "";
    const u = type.fields.find((f) => f.name === "unknownFields" || f.name === "XXX_unrecognized");
    if (u !== undefined) this.unknown = u.type.kind === Kind.Slice ? u.prop : null;
  }
}

// The plans by the struct type of the messages; null for a type without one.
const plans = new Map<Type, Plan | null>();
const enums = new Map<object, Enum>();

// What has to be described before a call can be done: a message, for its
// type, or an enum descriptor.
export const needed: { message: Iface | null; enum: Iface | null } = { message: null, enum: null };

// planOf returns the plan of the message type t, of which m is a value.
export function planOf(t: Type, m?: Iface): Plan {
  const p = plans.get(t);
  if (p === undefined) {
    needed.message = m ?? ptrIface(ptrTo(t), t.zero());
    abort();
  }
  return p ?? abort();
}

export function planOfField(f: Field): Plan {
  return f.plan ?? (f.plan = planOf(f.msg!));
}

// ---- The descriptions ----

// tagNumber is the field number in a struct tag protobuf:"varint,1,opt,...",
// found as impl's makeStructInfo finds it, or -1.
function tagNumber(tag: string): number {
  const m = /(?:^|\s)protobuf:"([^"]*)"/.exec(tag);
  const n = m === null ? undefined : m[1].split(",").find((s) => /^\d+$/.test(s));
  return n === undefined ? -1 : +n;
}

// newPlan starts the description of the message type of x: wrappers are its
// oneof wrappers, and ok is false for a type that gets no plan.
export function newPlan(x: Iface, fullName: string, wrappers: S<Iface>, ok: boolean): any {
  const t = x.t.elem!;
  // The fields of the opaque API have their presence in a bit set, and may
  // be decoded lazily.
  ok &&= t.kind === Kind.Struct && !t.fields.some((f) => f.name === "XXX_presence" || f.name === "XXX_lazyUnmarshalInfo");
  if (!ok) {
    plans.set(t, null);
    return null;
  }
  const p = new Plan(t, knownOf(fullName));
  const slots = new Map<number, { prop: string; type: Type }>(), oneofs = new Map<string, string>();
  for (const f of t.fields) {
    const n = tagNumber(f.tag);
    if (n >= 0) slots.set(n, f);
    const o = /(?:^|\s)protobuf_oneof:"([^"]*)"/.exec(f.tag);
    if (o !== null) oneofs.set(o[1], f.prop);
  }
  const wraps = new Map<number, Type>();
  for (let i = 0; i < (wrappers === null ? 0 : wrappers.$length); i++) {
    const w: Type = wrappers!.$array[wrappers!.$offset + i]!.t.elem!;
    wraps.set(tagNumber(w.fields[0].tag), w);
  }
  return { p, slots, oneofs, wraps, seen: new Map<string, number>(), ok: true };
}

// goKind is the Go kind of the values of a protobuf kind.
function goKind(kind: number): number {
  switch (kind) {
    case PK.Bool: return Kind.Bool;
    case PK.Int32: case PK.Sint32: case PK.Sfixed32: case PK.Enum: return Kind.Int32;
    case PK.Uint32: case PK.Fixed32: return Kind.Uint32;
    case PK.Int64: case PK.Sint64: case PK.Sfixed64: return Kind.Int64;
    case PK.Uint64: case PK.Fixed64: return Kind.Uint64;
    case PK.Float: return Kind.Float32;
    case PK.Double: return Kind.Float64;
    case PK.String: return Kind.String;
    case PK.Bytes: return Kind.Slice;
    case PK.Message: case PK.Group: return Kind.Pointer;
  }
  return Kind.Invalid;
}

function holds(t: Type, kind: number): boolean {
  if (t.kind !== goKind(kind)) return false;
  if (kind === PK.Bytes) return t.elem!.kind === Kind.Uint8;
  return t.kind !== Kind.Pointer || t.elem!.kind === Kind.Struct;
}

const plainName = /^[\x20\x21\x23-\x5b\x5d-\x7e]*$/;

// addField describes a field: the kinds are those of its values and, for a
// map, of its keys, oneof the name of the oneof it is a member of (unless it
// is that of an optional field) or "", and enumDesc the descriptor of its
// values' enum.
export function addField(d: any, num: number, jsonName: string, textName: string, oneof: string, kind: number, keyKind: number, flags: number, enumDesc: Iface | null, isNull: boolean): void {
  if (d === null || !d.ok) return;
  const p: Plan = d.p, f = new Field();
  d.ok = plainName.test(jsonName) && plainName.test(textName);
  f.num = num;
  f.tag = 0;
  f.index = p.fields.length;
  f.json = `"${jsonName}":`;
  f.jsonNext = "," + f.json;
  f.text = `"${textName}":`;
  f.textNext = "," + f.text;
  f.shape = flags & fList ? Shape.List : flags & fMap ? Shape.Map : Shape.Single;
  f.presence = (flags & fPresence) !== 0;
  f.inOneof = (flags & fInOneof) !== 0;
  f.cell = false;
  f.wrap = f.wrapPtr = null;
  f.wrapProp = "";
  f.oneof = 0;
  f.kind = kind;
  f.keyKind = keyKind;
  f.packed = (flags & fPacked) !== 0;
  f.utf8 = (flags & fUTF8) !== 0;
  f.plan = null;
  f.enum = null;
  let t: Type | undefined;
  if (oneof !== "") {
    const w: Type | undefined = d.wraps.get(num), prop = d.oneofs.get(oneof);
    if (w === undefined || prop === undefined) {
      d.ok = false;
      return;
    }
    f.prop = prop;
    f.wrap = w;
    f.wrapPtr = ptrTo(w);
    f.wrapProp = w.fields[0].prop;
    if (!d.seen.has(oneof)) d.seen.set(oneof, p.oneofs++);
    f.oneof = d.seen.get(oneof);
    t = w.fields[0].type;
    d.ok &&= p.oneofs < 31 && f.shape === Shape.Single;
  } else {
    const s = d.slots.get(num);
    if (s === undefined) {
      d.ok = false;
      return;
    }
    f.prop = s.prop;
    t = s.type as Type;
  }
  f.type = t!;
  if (f.shape === Shape.List) {
    d.ok &&= t!.kind === Kind.Slice;
    t = t!.elem!;
  } else if (f.shape === Shape.Map) {
    d.ok &&= t!.kind === Kind.Map && holds(t!.key!, keyKind);
    t = t!.elem!;
  } else if (f.wrap === null && kind !== PK.Message && kind !== PK.Group && t!.kind === Kind.Pointer) {
    f.cell = true;
    t = t!.elem!;
  }
  d.ok &&= t !== null && holds(t!, kind);
  // A scalar has a pointer if its presence is explicit, or is a []byte.
  if (f.shape === Shape.Single && f.wrap === null && kind !== PK.Message && kind !== PK.Group) d.ok &&= f.cell ? f.presence : !f.presence || kind === PK.Bytes;
  if (!d.ok) return;
  f.msg = kind === PK.Message || kind === PK.Group ? t!.elem! : null;
  p.groups ||= kind === PK.Group;
  if (kind === PK.Enum) {
    let e = enums.get(enumDesc!.v);
    if (e === undefined) enums.set(enumDesc!.v, (e = new Enum(enumDesc!, isNull)));
    f.enum = e;
  }
  p.fields.push(f);
  p.byName.set(jsonName, f);
}

// noPlan leaves the message type of x without a plan.
export function noPlan(x: Iface): void {
  plans.set(x.t.elem!, null);
}

export function endPlan(d: any): void {
  if (d === null) return;
  const p: Plan = d.p;
  // A name is a JSON name before it is a proto name.
  for (const f of p.fields) {
    const n = f.text.slice(1, -2);
    if (!p.byName.has(n)) p.byName.set(n, f);
  }
  plans.set(p.type, d.ok && p.fields.length < 4096 ? p : null);
}

export function addEnumValue(desc: Iface, name: string, num: number): void {
  const e = enums.get(desc.v)!;
  if (!e.names!.has(num)) e.names!.set(num, `"${name}"`);
  if (!e.numbers.has(name)) e.numbers.set(name, num);
}

export function newEnum(desc: Iface): void {
  enums.get(desc.v)!.names = new Map();
}

export function described(e: Enum): Enum {
  if (e.names === null) {
    needed.enum = e.desc;
    abort();
  }
  return e;
}

// ---- What the encoders share ----

const byNumber = (a: number | bigint, b: number | bigint) => (a < b ? -1 : a > b ? 1 : 0);

// keysOf returns the keys of a map in the order protojson writes them, and
// proto if it is asked to be deterministic: false before true, numbers by
// value, strings by their bytes. Maps with keys of these kinds map the keys
// themselves (GoMap's direct).
export function keysOf(f: Field, m: GoMap<any, any>): any[] {
  const ks = Array.from(m.entries.keys());
  if (ks.length > 1) {
    if (f.keyKind === PK.String) ks.sort();
    else ks.sort(byNumber);
  }
  return ks;
}

// isSet reports whether the scalar field f, of implicit presence, is set.
export function isSet(f: Field, v: any): boolean {
  switch (f.kind) {
    case PK.String: return v !== "";
    case PK.Bool: return v;
    case PK.Int64: case PK.Sint64: case PK.Sfixed64: case PK.Uint64: case PK.Fixed64: return v !== 0n;
    case PK.Double: case PK.Float: return v !== 0 || 1 / v < 0;
    case PK.Bytes: return v !== null && v.$length > 0;
  }
  return v !== 0;
}
