// google.golang.org/protobuf/encoding/protojson's Marshal and Unmarshal for
// generated messages (see the patches of protojson and internal/impl).
//
// protojson works through protoreflect: each field is a descriptor, an
// interface value with several method calls, a protoreflect.Value and a
// pointer computed from the field's offset, which costs little natively and
// 10 to 30 times as much as reading a property here. This reads and writes
// the properties of the message objects themselves. What it needs to know of
// a message type (a Plan) protojson's patch tells it once, from the same
// descriptors, when a value of the type is met for the first time: the
// functions below then return the value to describe, and the patch calls them
// again.
//
// Whatever is not covered (google.protobuf.Any, extensions, required fields,
// messages of the opaque API or of hand-written types, deep nesting) and
// every error makes them give up without a result, and protojson's own code
// does the work from the start, which gives its exact output or error.

// Like natives.ts, which imports it, this uses the runtime only through its
// public module, so that split builds share one runtime.
import { Cell, GoMap, Iface, Kind, Slice, Type, append, appendString, bytesToString, makeMap, ptrIface, ptrTo, sliceLit, stringToBytes } from "./index.ts";
import type { S } from "./index.ts";
import { Abort, Decoder, abort, utf8Len } from "./json.ts";

// protoreflect.Kind
const PK = {
  Double: 1, Float: 2, Int64: 3, Uint64: 4, Int32: 5, Fixed64: 6, Fixed32: 7, Bool: 8, String: 9, Group: 10,
  Message: 11, Bytes: 12, Uint32: 13, Enum: 14, Sfixed32: 15, Sfixed64: 16, Sint32: 17, Sint64: 18,
} as const;

// The messages with a JSON form of their own (well_known_types.go).
const Known = { None: 0, Any: 1, Timestamp: 2, Duration: 3, Wrapper: 4, Struct: 5, ListValue: 6, Value: 7, FieldMask: 8 } as const;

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
const Shape = { Single: 0, List: 1, Map: 2 } as const;

// The flags of a field (goesmDescribe in protojson's patch).
const fPresence = 1, fList = 2, fMap = 4, fInOneof = 8;

// The options of a call (the patches of protojson's Marshal and Unmarshal).
const oProtoNames = 1, oEnumNumbers = 2, oUnpopulated = 4, oDefaults = 8, oDiscard = 1;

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

class Field {
  // The names as they are written, without and with the comma before them.
  declare json: string;
  declare jsonNext: string;
  declare text: string;
  declare textNext: string;
  declare num: number;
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
}

class Plan {
  type: Type;
  known: number;
  fields: Field[] = [];
  byName = new Map<string, Field>();
  props: string[]; // what a decoded message is copied by
  ext: string; // the property of the extension fields, or ""
  groups = false; // whether a name may also be a group's
  oneofs = 0;
  constructor(type: Type, known: number) {
    this.type = type;
    this.known = known;
    this.props = type.fields.filter((f) => f.name !== "state").map((f) => f.prop);
    this.ext = type.fields.find((f) => f.name === "extensionFields")?.prop ?? "";
  }
}

// The plans by the struct type of the messages; null for a type that
// protojson's own code always does.
const plans = new Map<Type, Plan | null>();
const enums = new Map<object, Enum>();

// What the patch has to describe before the call can be done: a message, for
// its type, or an enum descriptor.
let needMessage: Iface | null = null;
let needEnum: Iface | null = null;

// planOf returns the plan of the message type t, of which m is a value.
function planOf(t: Type, m?: Iface): Plan {
  const p = plans.get(t);
  if (p === undefined) {
    needMessage = m ?? ptrIface(ptrTo(t), t.zero());
    abort();
  }
  return p ?? abort();
}

function planOfField(f: Field): Plan {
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
// oneof wrappers, or null for a type to leave to protojson.
export function newPlan(x: Iface, fullName: string, wrappers: S<Iface>, ok: boolean): any {
  const t = x.t.elem!;
  const known = knownOf(fullName);
  // The fields of the opaque API have their presence in a bit set, and may
  // be decoded lazily.
  ok &&= t.kind === Kind.Struct && known !== Known.Any && !t.fields.some((f) => f.name === "XXX_presence" || f.name === "XXX_lazyUnmarshalInfo");
  if (!ok) {
    plans.set(t, null);
    return null;
  }
  const p = new Plan(t, known);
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

function described(e: Enum): Enum {
  if (e.names === null) {
    needEnum = e.desc;
    abort();
  }
  return e;
}

// ---- Marshal ----

// quoted is internal/encoding/json's appendString, giving up on invalid
// UTF-8.
function quoted(s: string): string {
  const n = s.length;
  for (let i = 0; i < n; i++) {
    const c = s.charCodeAt(i);
    if (c < 0x20 || c === 0x22 || c === 0x5c || c >= 0x80) return escaped(s, i);
  }
  return '"' + s + '"';
}

function escaped(s: string, i: number): string {
  let r = '"', start = 0;
  while (i < s.length) {
    const c = s.charCodeAt(i);
    if (c >= 0x80) {
      const n = utf8Len(s, i);
      if (n === 0) abort();
      i += n;
      continue;
    }
    if (c < 0x20 || c === 0x22 || c === 0x5c) {
      r += s.slice(start, i);
      switch (c) {
        case 0x22: r += '\\"'; break;
        case 0x5c: r += "\\\\"; break;
        case 0x08: r += "\\b"; break;
        case 0x0c: r += "\\f"; break;
        case 0x0a: r += "\\n"; break;
        case 0x0d: r += "\\r"; break;
        case 0x09: r += "\\t"; break;
        default: r += (c < 0x10 ? "\\u000" : "\\u00") + c.toString(16);
      }
      start = i + 1;
    }
    i++;
  }
  return r + s.slice(start) + '"';
}

const scratch = /* @__PURE__ */ new DataView(/* @__PURE__ */ new ArrayBuffer(8));

// float32Text returns the shortest digits that give the float32 v, and of
// those the nearest to v, or the even ones of two that are equally near.
function float32Text(v: number): string {
  if (v < 0) return "-" + float32Text(-v);
  scratch.setFloat32(0, v);
  const power = (scratch.getUint32(0) & 0x7fffff) === 0;
  for (let n = 1; n < 9; n++) {
    const s = v.toPrecision(n);
    let d = +s;
    if (Math.fround(d) === v) {
      // toPrecision rounds a tie up. Only multiples of 2**-12 can be halfway
      // between two numbers of so few digits that both give v.
      if (n > 6 && d > v && Number.isInteger(v * 4096)) {
        const t = v.toPrecision(n + 1);
        if (+t === v && /[02468]\.?5$/.test(t)) {
          const down = +t.slice(0, -1);
          if (Math.fround(down) === v) d = down;
        }
      }
      return String(d);
    }
    if (power && d < v) {
      // The float32 below a power of two is nearer to it than the one
      // above, so the next n digits may give v where the nearest do not.
      // Where that carries they are fewer than n, which was tried already.
      d = +s.replace(/[0-8](?=e|$)/, (c) => String(+c + 1));
      if (Math.fround(d) === v) return String(d);
    }
  }
  return String(+v.toPrecision(9));
}

function floatText(v: number, single: boolean): string {
  if (!Number.isFinite(v)) return v !== v ? '"NaN"' : v > 0 ? '"Infinity"' : '"-Infinity"';
  if (v === 0) return 1 / v < 0 ? "-0" : "0";
  return single && !(Number.isInteger(v) && Math.abs(v) < 1 << 24) ? float32Text(v) : String(v);
}

function intText(v: bigint): string {
  const n = Number(v);
  return Number.isSafeInteger(n) ? String(n) : v.toString();
}

function encValue(f: Field, v: any, o: number, depth: number): string {
  switch (f.kind) {
    case PK.String:
      return quoted(v);
    case PK.Message: case PK.Group:
      return encMessage(planOfField(f), v, o, depth + 1);
    case PK.Int32: case PK.Sint32: case PK.Sfixed32: case PK.Uint32: case PK.Fixed32:
      return String(v);
    case PK.Bool:
      return v ? "true" : "false";
    case PK.Enum: {
      const e = f.enum!;
      if (e.isNull) return "null";
      return ((o & oEnumNumbers) === 0 ? described(e).names!.get(v) : undefined) ?? String(v);
    }
    case PK.Int64: case PK.Sint64: case PK.Sfixed64: case PK.Uint64: case PK.Fixed64:
      return '"' + intText(v) + '"';
    case PK.Double:
      return floatText(v, false);
    case PK.Float:
      return floatText(v, true);
    case PK.Bytes:
      return v === null ? '""' : '"' + btoa(bytesToString(v)) + '"';
  }
  return abort();
}

function encList(f: Field, v: S<any>, o: number, depth: number): string {
  if (v === null || v.$length === 0) return "[]";
  const a = v.$array, off = v.$offset, n = v.$length;
  let r = "[" + encValue(f, a[off], o, depth);
  for (let i = 1; i < n; i++) r += "," + encValue(f, a[off + i], o, depth);
  return r + "]";
}

const byNumber = (a: number | bigint, b: number | bigint) => (a < b ? -1 : a > b ? 1 : 0);

// keysOf returns the keys of a map in the order protojson writes them: false
// before true, numbers by value, strings by their bytes. Maps with keys of
// these kinds map the keys themselves (GoMap's direct).
function keysOf(f: Field, m: GoMap<any, any>): any[] {
  const ks = Array.from(m.entries.keys());
  if (ks.length > 1) {
    if (f.keyKind === PK.String) ks.sort();
    else ks.sort(byNumber);
  }
  return ks;
}

function encMap(f: Field, m: GoMap<any, any> | null, o: number, depth: number): string {
  if (m === null || m.entries.size === 0) return "{}";
  let r = "";
  for (const k of keysOf(f, m)) {
    r += (r === "" ? "{" : ",") + (f.keyKind === PK.String ? quoted(k) : '"' + k + '"') + ":" + encValue(f, m.entries.get(k), o, depth);
  }
  return r + "}";
}

// isSet reports whether the scalar field f, of implicit presence, is set.
function isSet(f: Field, v: any): boolean {
  switch (f.kind) {
    case PK.String: return v !== "";
    case PK.Bool: return v;
    case PK.Int64: case PK.Sint64: case PK.Sfixed64: case PK.Uint64: case PK.Fixed64: return v !== 0n;
    case PK.Double: case PK.Float: return v !== 0 || 1 / v < 0;
    case PK.Bytes: return v !== null && v.$length > 0;
  }
  return v !== 0;
}

function encMessage(p: Plan, x: any, o: number, depth: number): string {
  if (depth > 100) abort(); // possibly a cycle
  if (p.known !== Known.None) return encKnown(p, x, o, depth);
  if (x === null) {
    // A nil message in a list, a map or a oneof is an empty one.
    if (o & (oUnpopulated | oDefaults)) abort();
    return "{}";
  }
  if (p.ext !== "" && x[p.ext] !== null && x[p.ext].entries.size > 0) abort();
  const fs = p.fields, protoNames = (o & oProtoNames) !== 0;
  let r = "{", first = true;
  for (let i = 0; i < fs.length; i++) {
    const f = fs[i];
    let v = x[f.prop], t: string;
    if (f.shape === Shape.Single) {
      let set: boolean;
      if (f.wrap !== null) {
        if (v === null || v.t !== f.wrapPtr || v.v === null) continue;
        v = v.v[f.wrapProp];
        set = true;
      } else if (f.presence || f.msg !== null) set = v !== null;
      else set = isSet(f, v);
      if (set) t = encValue(f, f.cell ? v.v : v, o, depth);
      else {
        if ((o & (oUnpopulated | oDefaults)) === 0 || f.inOneof) continue;
        if (f.presence || f.msg !== null) {
          if ((o & oUnpopulated) === 0) continue;
          t = "null";
        } else t = encValue(f, v, o, depth);
      }
    } else if (f.shape === Shape.List) {
      if ((v === null || v.$length === 0) && (o & (oUnpopulated | oDefaults)) === 0) continue;
      t = encList(f, v, o, depth);
    } else {
      if ((v === null || v.entries.size === 0) && (o & (oUnpopulated | oDefaults)) === 0) continue;
      t = encMap(f, v, o, depth);
    }
    r += (protoNames ? (first ? f.text : f.textNext) : first ? f.json : f.jsonNext) + t;
    first = false;
  }
  return r + "}";
}

function encKnown(p: Plan, x: any, o: number, depth: number): string {
  if (x === null) abort();
  const fs = p.fields;
  switch (p.known) {
    case Known.Timestamp: {
      const secs = Number(x[fs[0].prop]), nanos: number = x[fs[1].prop];
      if (secs < -62135596800 || secs > 253402300799 || nanos < 0 || nanos > 999999999) abort();
      return '"' + dateTime(secs) + fraction(nanos) + 'Z"';
    }
    case Known.Duration: {
      let secs = Number(x[fs[0].prop]), nanos: number = x[fs[1].prop], sign = "";
      if (Math.abs(secs) > 315576000000 || Math.abs(nanos) > 999999999 || secs * nanos < 0) abort();
      if (secs < 0 || nanos < 0) {
        sign = "-";
        secs = Math.abs(secs);
        nanos = Math.abs(nanos);
      }
      return '"' + sign + secs + fraction(nanos) + 's"';
    }
    case Known.Wrapper:
      return encValue(fs[0], x[fs[0].prop], o, depth);
    case Known.Struct:
      return encMap(fs[0], x[fs[0].prop], o, depth);
    case Known.ListValue:
      return encList(fs[0], x[fs[0].prop], o, depth);
    case Known.Value: {
      const v = x[fs[0].prop];
      if (v === null || v.v === null) abort();
      for (let i = 0; i < fs.length; i++) {
        const f = fs[i];
        if (v.t !== f.wrapPtr) continue;
        const y = v.v[f.wrapProp];
        if (f.kind === PK.Double && !Number.isFinite(y)) abort();
        return encValue(f, y, o, depth);
      }
      return abort();
    }
    case Known.FieldMask: {
      const v: S<string> = x[fs[0].prop];
      let r = "";
      for (let i = 0; i < (v === null ? 0 : v.$length); i++) {
        const s = v!.$array[v!.$offset + i];
        if (!fullName.test(s)) abort();
        const cc = s.replace(/_+([^_]|$)/g, (_, c: string) => (c >= "a" && c <= "z" ? c.toUpperCase() : c));
        if (snakeCase(cc) !== s) abort();
        r += (i > 0 ? "," : "") + cc;
      }
      return '"' + r + '"';
    }
  }
  return abort();
}

const fullName = /^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*$/;

// snakeCase is strs.JSONSnakeCase.
function snakeCase(s: string): string {
  return s.replace(/[A-Z]/g, (c) => "_" + c.toLowerCase());
}

const pad2 = (n: number) => (n < 10 ? "0" + n : String(n));

// The date of the day encoded last: the times of a response are often of the
// same few days.
let lastDay = NaN;
let lastDate = "";

// dateTime is the time secs seconds after 1970 as 2006-01-02T15:04:05.
function dateTime(secs: number): string {
  const day = Math.floor(secs / 86400), s = secs - day * 86400;
  if (day !== lastDay) {
    lastDate = new Date(day * 86400000).toISOString().slice(0, 11); // years 1 to 9999 have four digits
    lastDay = day;
  }
  return lastDate + pad2((s / 3600) | 0) + ":" + pad2(((s / 60) | 0) % 60) + ":" + pad2(s % 60);
}

// fraction is nanos as 0, 3, 6 or 9 digits after a point.
function fraction(nanos: number): string {
  if (nanos === 0) return "";
  const s = String(1000000000 + nanos);
  return "." + s.slice(1, nanos % 1000000 === 0 ? 4 : nanos % 1000 === 0 ? 7 : 10);
}

// protoMarshal is protojson's Marshal of m appended to b. Its results are
// the bytes, or nil for protojson's own code to do it, and what to describe
// before another call.
export function protoMarshal(b: S<number>, m: Iface, o: number): [S<number>, Iface | null, Iface | null] {
  needMessage = needEnum = null;
  if (m.v === null || m.t.kind !== Kind.Pointer) return [null, null, null];
  try {
    const s = encMessage(planOf(m.t.elem!, m), m.v, o, 0);
    return [b === null || b.$capacity === 0 ? stringToBytes(s) : appendString(b, s), null, null];
  } catch (e) {
    if (e !== Abort) throw e;
    return [null, needMessage, needEnum];
  }
}

// ---- Unmarshal ----

// Unset is the value of an enum name that is unknown and discarded.
const Unset = { unset: true };

function isDigit(c: number): boolean {
  return c >= 0x30 && c <= 0x39;
}

// decInt decodes an integer, a number or a string of one, of kind as a
// number or, past 2^53 or if big, a bigint. Numbers with a fraction or an
// exponent, which protojson takes if they are integers, are left to it.
function decInt(d: Decoder, big: boolean, lo: number, hi: number, wide: (v: bigint) => boolean): any {
  const s = d.s, str = d.ws() === 0x22;
  let i = d.i + (str ? 1 : 0);
  const start = i, neg = s.charCodeAt(i) === 0x2d;
  if (neg) i++;
  const from = i;
  let n = 0, c = s.charCodeAt(i);
  if (c === 0x30) c = s.charCodeAt(++i);
  else while (isDigit(c)) { n = n * 10 + (c - 0x30); c = s.charCodeAt(++i); }
  if (i === from || isDigit(c)) abort();
  if (str) {
    if (c !== 0x22) abort();
  } else if (c === 0x2e || c === 0x65 || c === 0x45) abort();
  const end = i;
  d.i = str ? i + 1 : i;
  if (end - from > 15) {
    if (!big || end - from > 20) abort();
    const v = BigInt(s.slice(start, end));
    if (!wide(v)) abort();
    return v;
  }
  if (neg) n = 0 - n; // not -0
  if (n < lo || n > hi) abort();
  return big ? BigInt(n) : n;
}

const isInt64 = (v: bigint) => BigInt.asIntN(64, v) === v;
const isUint64 = (v: bigint) => BigInt.asUintN(64, v) === v;
const never = () => false;

function decFloat(d: Decoder, single: boolean): number {
  let v: number;
  if (d.ws() === 0x22) {
    const s = d.str();
    switch (s) {
      case "NaN": // with the bits of math.NaN
        scratch.setBigUint64(0, 0x7FF8000000000001n);
        return scratch.getFloat64(0);
      case "Infinity": return Infinity;
      case "-Infinity": return -Infinity;
    }
    const e = new Decoder(s);
    if (s.charCodeAt(0) <= 0x20) abort();
    v = Number(e.num());
    if (e.i !== s.length) abort();
  } else v = Number(d.num());
  if (single) {
    // A number between two float32s, equally far from both as a float64,
    // may be nearer to one of them.
    const f = Math.fround(v), g = 2 * v - f;
    if (f !== v && Math.fround(g) === g) abort();
    v = f;
  }
  if (!Number.isFinite(v)) abort();
  return v;
}

const b64 = /* @__PURE__ */ (() => {
  const t = new Int8Array(128).fill(-1);
  for (let i = 0; i < 64; i++) t["ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".charCodeAt(i)] = i;
  t[0x2d] = 62; // -
  t[0x5f] = 63; // _
  return t;
})();

// decBytes decodes base64 as unmarshalBytes: of either alphabet, though not
// of both, with or without padding.
function decBytes(s: string): Slice<number> {
  let n = s.length;
  if (/[-_]/.test(s) && /[+/]/.test(s)) abort();
  if (n % 4 === 0 && n > 0 && s.charCodeAt(n - 1) === 0x3d) n -= s.charCodeAt(n - 2) === 0x3d ? 2 : 1;
  if (n % 4 === 1) abort();
  const out = new Uint8Array((n * 3) >> 2);
  let bits = 0, acc = 0, k = 0;
  for (let i = 0; i < n; i++) {
    const c = s.charCodeAt(i), x = c < 128 ? b64[c] : -1;
    if (x < 0) abort();
    acc = ((acc << 6) | x) & 0xffffff;
    bits += 6;
    if (bits >= 8) {
      bits -= 8;
      out[k++] = acc >> bits;
    }
  }
  return new Slice(out as any, 0, out.length, out.length);
}

function decValue(d: Decoder, f: Field, o: number, depth: number): any {
  switch (f.kind) {
    case PK.String:
      return d.str();
    case PK.Message: case PK.Group: {
      const p = planOfField(f), x = p.type.zero();
      decMessage(d, p, x, o, depth + 1);
      return x;
    }
    case PK.Int32: case PK.Sint32: case PK.Sfixed32:
      return decInt(d, false, -2147483648, 2147483647, never);
    case PK.Uint32: case PK.Fixed32:
      return decInt(d, false, 0, 4294967295, never);
    case PK.Bool:
      d.ws();
      if (d.literal("true")) return true;
      if (d.literal("false")) return false;
      return abort();
    case PK.Enum: {
      const e = f.enum!, c = d.ws();
      if (c === 0x22) {
        const n = described(e).numbers.get(d.str());
        if (n !== undefined) return n;
        return (o & oDiscard) !== 0 ? Unset : abort();
      }
      if (c === 0x6e && e.isNull && d.literal("null")) return 0;
      return decInt(d, false, -2147483648, 2147483647, never);
    }
    case PK.Int64: case PK.Sint64: case PK.Sfixed64:
      return decInt(d, true, -Infinity, Infinity, isInt64);
    case PK.Uint64: case PK.Fixed64:
      return decInt(d, true, 0, Infinity, isUint64);
    case PK.Double:
      return decFloat(d, false);
    case PK.Float:
      return decFloat(d, true);
    case PK.Bytes:
      return decBytes(d.str());
  }
  return abort();
}

function decList(d: Decoder, f: Field, o: number, depth: number): Slice<any> | null {
  if (d.ws() !== 0x5b) abort();
  d.i++;
  if (d.ws() === 0x5d) {
    d.i++;
    return null;
  }
  const a: any[] = [];
  for (;;) {
    const v = decValue(d, f, o, depth);
    if (v !== Unset) a.push(v);
    const c = d.ws();
    d.i++;
    if (c === 0x5d) break;
    if (c !== 0x2c) abort();
  }
  return a.length === 0 ? null : sliceLit(a);
}

// mapKey is the map key written as the name s.
function mapKey(kind: number, s: string): any {
  switch (kind) {
    case PK.String: return s;
    case PK.Bool: return s === "true" ? true : s === "false" ? false : abort();
  }
  // The decimal forms strconv takes, but for a sign + and leading zeros.
  if (!/^(?:0|-?[1-9]\d{0,19})$/.test(s)) abort();
  switch (kind) {
    case PK.Int32: case PK.Sint32: case PK.Sfixed32: {
      const n = Number(s);
      return n === (n | 0) ? n : abort();
    }
    case PK.Uint32: case PK.Fixed32: {
      const n = Number(s);
      return n === n >>> 0 ? n : abort();
    }
    case PK.Int64: case PK.Sint64: case PK.Sfixed64: {
      const n = BigInt(s);
      return isInt64(n) ? n : abort();
    }
    case PK.Uint64: case PK.Fixed64: {
      const n = BigInt(s);
      return isUint64(n) ? n : abort();
    }
  }
  return abort();
}

function decMap(d: Decoder, f: Field, o: number, depth: number): GoMap<any, any> {
  const m = makeMap(f.type.key!);
  if (d.ws() !== 0x7b) abort();
  d.i++;
  if (d.ws() === 0x7d) {
    d.i++;
    return m;
  }
  for (;;) {
    const k = mapKey(f.keyKind, d.str());
    d.expect(0x3a);
    if (m.entries.has(k)) abort();
    const v = decValue(d, f, o, depth);
    if (v !== Unset) m.entries.set(k, v);
    const c = d.ws();
    d.i++;
    if (c === 0x7d) return m;
    if (c !== 0x2c) abort();
  }
}

// setMember sets the member f of a oneof of x to v.
function setMember(x: any, f: Field, v: any): void {
  const w = f.wrap!.zero();
  w[f.wrapProp] = v;
  x[f.prop] = ptrIface(f.wrapPtr!, w);
}

function decMessage(d: Decoder, p: Plan, x: any, o: number, depth: number): void {
  if (depth > 100) abort();
  if (p.known !== Known.None) {
    decKnown(d, p, x, o, depth);
    return;
  }
  if (d.ws() !== 0x7b) abort();
  d.i++;
  if (d.ws() === 0x7d) {
    d.i++;
    return;
  }
  const fs = p.fields;
  // The fields seen: a bit each, in more words from the 32nd on.
  let seen = 0, oneofs = 0, next = 0;
  let more: number[] | null = null;
  for (;;) {
    // Fields usually come in their declared order, so the next one's name
    // is tried first.
    let f: Field | undefined;
    if (next < fs.length && d.ws() === 0x22 && d.at(fs[next].json)) {
      f = fs[next];
      d.i += f.json.length;
    } else {
      const k = d.str();
      d.expect(0x3a);
      f = p.byName.get(k);
      // An extension's name, or a group's in lower case.
      if (f === undefined && (p.groups || k.charCodeAt(0) === 0x5b)) abort();
    }
    if (f === undefined) {
      if ((o & oDiscard) === 0) abort();
      d.skip(depth + 1);
    } else {
      const i = f.index;
      next = i + 1;
      if (i < 31) {
        if (seen & (1 << i)) abort();
        seen |= 1 << i;
      } else {
        more ??= [];
        const w = i >> 5, b = 1 << (i & 31);
        if ((more[w] ?? 0) & b) abort();
        more[w] = (more[w] ?? 0) | b;
      }
      // null leaves a field unset, unless null is one of its values.
      if (d.ws() === 0x6e && (f.shape === Shape.Map || !(f.enum?.isNull || (f.msg !== null && planOfField(f).known === Known.Value)))) {
        if (!d.literal("null")) abort();
      } else if (f.shape === Shape.List) {
        x[f.prop] = decList(d, f, o, depth);
      } else if (f.shape === Shape.Map) {
        x[f.prop] = decMap(d, f, o, depth);
      } else {
        if (f.wrap !== null) {
          if (oneofs & (1 << f.oneof)) abort();
          oneofs |= 1 << f.oneof;
        }
        const v = decValue(d, f, o, depth);
        if (v !== Unset) {
          if (f.wrap !== null) setMember(x, f, v);
          else if (f.cell) x[f.prop] = new Cell(v);
          else if (f.kind === PK.Bytes && !f.presence && v.$length === 0) x[f.prop] = null;
          else x[f.prop] = v;
        }
      }
    }
    const c = d.ws();
    d.i++;
    if (c === 0x7d) return;
    if (c !== 0x2c) abort();
  }
}

function decKnown(d: Decoder, p: Plan, x: any, o: number, depth: number): void {
  const fs = p.fields;
  switch (p.known) {
    case Known.Timestamp:
      decTimestamp(d.str(), x, fs);
      return;
    case Known.Duration: {
      const m = /^(-?)(0|[1-9]\d{0,11})(?:\.(\d{1,9}))?s$/.exec(d.str());
      if (m === null) abort();
      let secs = +m![2], nanos = m![3] === undefined ? 0 : +m![3].padEnd(9, "0");
      if (secs > 315576000000) abort();
      if (m![1] !== "") {
        secs = 0 - secs;
        nanos = 0 - nanos;
      }
      x[fs[0].prop] = BigInt(secs);
      x[fs[1].prop] = nanos;
      return;
    }
    case Known.Wrapper: {
      const v = decValue(d, fs[0], o, depth);
      x[fs[0].prop] = fs[0].kind === PK.Bytes && v.$length === 0 ? null : v;
      return;
    }
    case Known.Struct:
      x[fs[0].prop] = decMap(d, fs[0], o, depth);
      return;
    case Known.ListValue:
      x[fs[0].prop] = decList(d, fs[0], o, depth);
      return;
    case Known.Value: {
      let n: number;
      switch (d.ws()) {
        case 0x6e: n = 1; break; // null_value
        case 0x22: n = 3; break; // string_value
        case 0x74: case 0x66: n = 4; break; // bool_value
        case 0x7b: n = 5; break; // struct_value
        case 0x5b: n = 6; break; // list_value
        default: n = 2; // number_value
      }
      const f = fs[n - 1];
      if (f === undefined || f.num !== n) abort();
      setMember(x, f, decValue(d, f, o, depth));
      return;
    }
    case Known.FieldMask: {
      const s = d.str();
      if (s === "") return;
      if (/[\s\x80-\xff]/.test(s)) abort();
      const a = s.split(",");
      for (let i = 0; i < a.length; i++) {
        const t = snakeCase(a[i]);
        if (a[i].indexOf("_") >= 0 || !fullName.test(t)) abort();
        a[i] = t;
      }
      x[fs[0].prop] = sliceLit(a);
      return;
    }
  }
  abort();
}

const monthDays = [31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];

function decTimestamp(s: string, x: any, fs: Field[]): void {
  // The two digits at i, which NaN and other characters make fail the
  // comparisons below.
  const two = (i: number) => {
    const a = s.charCodeAt(i) - 0x30, b = s.charCodeAt(i + 1) - 0x30;
    return a >= 0 && a <= 9 && b >= 0 && b <= 9 ? a * 10 + b : 100;
  };
  const c0 = two(0), c1 = two(2), mon = two(5), day = two(8), hour = two(11), min = two(14), sec = two(17);
  const year = c0 * 100 + c1;
  if (c0 > 99 || c1 > 99 || !(mon >= 1 && mon <= 12) || hour > 23 || min > 59 || sec > 59) abort();
  const leap = mon === 2 && year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0);
  if (day < 1 || day > monthDays[mon - 1] + (leap ? 1 : 0)) abort();
  if (s[4] !== "-" || s[7] !== "-" || s[10] !== "T" || s[13] !== ":" || s[16] !== ":") abort();
  let i = 19, nanos = 0;
  if (s[i] === ".") {
    let n = 0, c = s.charCodeAt(++i);
    for (; isDigit(c) && n < 9; n++) {
      nanos = nanos * 10 + (c - 0x30);
      c = s.charCodeAt(++i);
    }
    if (n === 0 || isDigit(c)) abort();
    for (; n < 9; n++) nanos *= 10;
  }
  // Days since 1970, counting years from March.
  const y = mon > 2 ? year : year - 1, era = Math.floor(y / 400), yoe = y - era * 400;
  const doy = Math.floor((153 * (mon > 2 ? mon - 3 : mon + 9) + 2) / 5) + day - 1;
  const days = era * 146097 + yoe * 365 + Math.floor(yoe / 4) - Math.floor(yoe / 100) + doy - 719468;
  let secs = days * 86400 + hour * 3600 + min * 60 + sec;
  if (s[i] === "Z") i++;
  else {
    const h = two(i + 1), m = two(i + 4);
    if ((s[i] !== "+" && s[i] !== "-") || h > 23 || m > 59 || s[i + 3] !== ":") abort();
    secs -= (s[i] === "-" ? -1 : 1) * (h * 3600 + m * 60);
    i += 6;
  }
  if (i !== s.length || secs < -62135596800 || secs > 253402300799) abort();
  x[fs[0].prop] = BigInt(secs);
  x[fs[1].prop] = nanos;
}

// protoUnmarshal is protojson's Unmarshal of b into m, which has been reset.
// It reports whether it has decoded b, and what to describe before another
// call; without the first, m is unchanged.
export function protoUnmarshal(b: S<number>, m: Iface, o: number): [boolean, Iface | null, Iface | null] {
  needMessage = needEnum = null;
  if (m.v === null || m.t.kind !== Kind.Pointer) return [false, null, null];
  try {
    const p = planOf(m.t.elem!, m), d = new Decoder(bytesToString(b)), x = p.type.zero();
    decMessage(d, p, x, o, 1);
    if (d.ws() === d.ws()) abort(); // not the end, where it is NaN
    const to = m.v, ps = p.props;
    for (let i = 0; i < ps.length; i++) to[ps[i]] = x[ps[i]];
    return [true, null, null];
  } catch (e) {
    if (e !== Abort) throw e;
    return [false, needMessage, needEnum];
  }
}
