// Runtime integration tests: import the ES modules goesm built and check
// the values the PoC must produce. Paths come from the Go test driver.
import { test } from "node:test";
import assert from "node:assert/strict";

const load = (env) => import(process.env[env]);

test("package import: Result() from example.com/app/main", async () => {
  const m = await load("GOESM_EXAMPLE");
  assert.equal(m.Result(), 3);
});

test("function", async () => {
  const m = await load("GOESM_BASICS");
  assert.equal(m.PointerExample(), 10);
  assert.equal(m.Sum([1, 2, 3]), 6);
});

test("struct + method", async () => {
  const m = await load("GOESM_BASICS");
  // A struct value is a plain object; its methods are functions of the module.
  const child = m.NewUser("b", 3);
  assert.deepEqual(child, { Name: "b", Age: 3 });
  assert.equal(m.User$Adult({ Name: "a", Age: 20 }), true);
  assert.equal(m.User$Adult(child), false);
  // Value semantics are Go's, not JS reference semantics.
  assert.deepEqual(m.StructCopy(), [19, 30, 100, 19]);
});

test("slice + range", async () => {
  const m = await load("GOESM_BASICS");
  assert.equal(m.SliceRange(), 10);
  assert.deepEqual(m.SliceAliasing(), [3, 10, 5, 5, 9, 7, 2, 9]);
});

test("map keeps Go semantics", async () => {
  const m = await load("GOESM_BASICS");
  // value, ok := m["a"]; missing value; deleted key; len; m["b"]
  assert.deepEqual(m.Map(), [1, true, 0, false, false, 1, 2]);
  assert.deepEqual(m.MapStructKeys(), [15, 1, 2]);
  // int(1), int64(1), "1" and Point{1,1} are four distinct interface keys.
  assert.equal(m.MapInterfaceKeys()[0], 4);
});

test("pointer", async () => {
  const m = await load("GOESM_BASICS");
  assert.equal(m.PointerExample(), 10);
  assert.deepEqual(m.PointerIdentity(), [true, false, true, false, true, true]);
});

test("defer follows Go return semantics", async () => {
  const m = await load("GOESM_BASICS");
  assert.deepEqual(m.DeferExample(), [1, 2]);
  assert.deepEqual(m.DeferNamed(), [1, 2, 3]);
});

test("interface dispatch", async () => {
  const m = await load("GOESM_BASICS");
  // An object of a Go struct class whose type has the methods is the interface value.
  assert.equal(m.Format(new m.Named("gopher")), "gopher");
  // A value whose type lacks String() is not a Stringer, whatever its JS shape.
  assert.deepEqual(m.TypeAssert(), ["x", true, false, "x", true]);
});

test("generics", async () => {
  const m = await load("GOESM_GENERICS");
  assert.equal(m.FirstInt(), 7);
  assert.equal(m.FirstString(), "a");
  assert.deepEqual(m.GenericMethod(), ["10", "20", "30"]);
  assert.equal(m.GenericMethodOnGenericType(), "123");
});

test("goroutine + channel", async () => {
  const m = await load("GOESM_GOROUTINES");
  const p = m.Example();
  assert.ok(p instanceof Promise, "blocking Go functions return Promises at the JS boundary");
  assert.equal(await p, 42);
  assert.deepEqual(await m.Pipeline(), [1, 4, 9, 16]);
});

test("panic surfaces as a GoPanic with a .go stack", async () => {
  const m = await load("GOESM_PANICS");
  assert.equal(m.Recover(), "recovered: boom");
  assert.throws(() => m.MustPositive(-1), (e) => {
    assert.ok(e instanceof Error && e.name === "GoPanic");
    assert.equal(e.message, "panic: negative");
    // With --enable-source-maps, frames point at the original Go file.
    assert.match(e.stack, /panics\.go:\d+/);
    return true;
  });
});

test("a nil dereference surfaces as a GoPanic, not a TypeError", async () => {
  const m = await load("GOESM_PANICS");
  for (const f of [() => m.Deref(null), () => m.IndexArrayPtr(null), () => m.FieldOf(null), () => m.NextVal({ Next: null, Val: 0 }), () => m.Call(null)]) assert.throws(f, (e) => {
    assert.equal(e.name, "GoPanic");
    assert.equal(e.message, "panic: runtime error: invalid memory address or nil pointer dereference");
    return true;
  });
});

test("js.FuncOf passes a returned Promise to JavaScript as it is", async () => {
  const m = await load("GOESM_JSFUNCS");
  m.Setup();
  const f = globalThis.jsfuncs;
  assert.equal(f.value(21), 42);
  const resolved = f.resolve("ok");
  assert.ok(resolved instanceof Promise);
  assert.equal(await resolved, "ok");
  await assert.rejects(f.reject("x"), (e) => {
    assert.ok(e instanceof Error && e.name !== "GoPanic");
    assert.equal(e.message, "x");
    return true;
  });
});

test("js.FuncOf of a blocking Go function returns a Promise of its result", async () => {
  const m = await load("GOESM_JSFUNCS_BLOCKING");
  m.Setup();
  const f = globalThis.jsfuncsblocking;
  // The functions that do not block still return their results directly.
  assert.equal(f.value(21), 42);
  assert.equal(await f.resolve("ok"), "ok");
  assert.ok(f.blocking(5) instanceof Promise);
  assert.equal(await f.blocking(5), 15);
  for (const p of [f.reject("x"), f.blockingReject("y")]) {
    await assert.rejects(p, (e) => {
      assert.ok(e instanceof Error && e.name !== "GoPanic");
      assert.match(e.message, /^[xy]$/);
      return true;
    });
  }
  await assert.rejects(f.blockingPanic("boom"), (e) => {
    assert.equal(e.name, "GoPanic");
    assert.equal(e.message, "panic: boom");
    return true;
  });
});

test("strings convert between UTF-8 Go strings and UTF-16 JS strings", async () => {
  const rt = await import(new URL("../../runtime/src/index.ts", import.meta.url).href);
  const latin1 = (bytes) => String.fromCharCode(...bytes);
  const samples = ["", "hello", "こんにちは、世界", "é ß ü", "😀 𝄞 emoji", "ǅࠀ￿\u{10000}\u{10ffff}", "あ".repeat(20000)];
  // Long runs of ASCII or of surrogate pairs still go to String.fromCharCode in bounded chunks.
  samples.push("é" + "a".repeat(1 << 20), "😀".repeat(1 << 18));
  for (const s of samples) {
    const goStr = rt.fromJSString(s);
    if (s.length < 100) assert.equal(goStr, latin1(new TextEncoder().encode(s)), s);
    else assert.equal(goStr.length, new TextEncoder().encode(s).length);
    assert.equal(rt.toJSString(goStr), s);
  }
  // A lone surrogate becomes U+FFFD, as Go converts it.
  assert.equal(rt.toJSString(rt.fromJSString("a\ud800b\udc00")), "a�b�");
  // Each byte of an invalid sequence becomes U+FFFD, as range over a Go string decodes it.
  assert.equal(rt.toJSString("\xff"), "�");
  assert.equal(rt.toJSString("\xe3\x81x"), "��x");
  assert.equal(rt.toJSString("\xed\xa0\x80"), "���"); // an encoded surrogate
  assert.equal(rt.toJSString("\xf0\x9f\x98"), "���");
  // Strings of 64 units and more go through the engine's encoder and
  // decoders: a BOM stays, invalid UTF-8 still becomes one U+FFFD per byte,
  // and bytes 0x80-0x9f come back as they were.
  const pad = "a".repeat(100);
  for (const s of [pad + "é", "\ufeff" + pad, "€‚ƒ„…†‡ˆ‰Š‹ŒŽ‘’“”•–—˜™š›œžŸ".repeat(4), pad + "€Ÿ" + pad, "\ud800" + pad]) {
    const goStr = rt.fromJSString(s);
    assert.equal(goStr, latin1(new TextEncoder().encode(s)), s);
    assert.equal(rt.toJSString(goStr), s.replace("\ud800", "\ufffd"), s);
  }
  assert.equal(rt.toJSString("\xe3\x81x" + pad), "��x" + pad);
  assert.equal(rt.toJSString(pad + "\xf0\x9f\x98"), pad + "���");
  const all = latin1(Array.from({ length: 256 }, (_, i) => i));
  for (const goStr of [all, all.repeat(8), pad + "\x80\x81\x9f\xa0\xff" + pad, pad + "\xe2\x82\xac" + pad]) {
    assert.equal(rt.bytesToString(rt.stringToBytes(goStr)), goStr);
  }
  // A string made from valid UTF-8 bytes converts back to the JS string
  // they were decoded to.
  for (const s of [pad + "é—€\u{1f600}" + pad, "日本語".repeat(40)]) {
    const goStr = rt.bytesToString(rt.stringToBytes(rt.fromJSString(s)));
    assert.equal(goStr, latin1(new TextEncoder().encode(s)), s);
    assert.equal(rt.toJSString(goStr), s);
  }
});

test("JS calling ABI: strings, numbers and results", async () => {
  const m = await load("GOESM_JSEXPORT");
  // Strings cross as JS strings: no conversion by hand, and no mojibake.
  assert.equal(m.Weekday(2026, 10, 5), "月曜日");
  assert.deepEqual(m.Count("日本語"), [3, 9]);
  assert.equal(m.Join("・", "東京", "大阪", "名古屋"), "東京・大阪・名古屋");
  assert.equal(m.Join(","), "");
  assert.equal(m.Square64(3_000_000_000n), 9_000_000_000_000_000_000n);
  assert.equal(m.Square64(12), 144n);
  assert.equal(await m.Later("今"), "later 今");
});

test("JS calling ABI: errors are thrown and come back as Go errors", async () => {
  const m = await load("GOESM_JSEXPORT");
  assert.equal(m.Sum("1, 2, 3"), 6);
  assert.throws(() => m.Sum("1, x"), (e) => {
    assert.ok(e instanceof Error);
    assert.equal(e.name, "GoError");
    assert.equal(e.message, 'strconv.Atoi: parsing "x": invalid syntax');
    assert.equal(m.IsEmpty(e), false);
    return true;
  });
  assert.throws(() => m.Sum(" "), (e) => m.IsEmpty(e));
  assert.equal(m.IsEmpty(null), false);
  assert.equal(m.IsEmpty(new Error("other")), false);
  assert.equal(m.Check(1), undefined);
  assert.throws(() => m.Check(-2), { name: "GoError", message: "negative: -2" });
});

test("JS calling ABI: structs, slices and maps are plain values", async () => {
  const m = await load("GOESM_JSEXPORT");
  const items = [
    { name: "りんご", price: 120, quantity: 3 },
    { name: "pan", price: 250 },
  ];
  assert.equal(m.Total({ ID: 1n, Items: items }), 610);
  assert.equal(m.Total({}), 0);
  assert.deepEqual(m.Cheapest(items), { name: "りんご", price: 120, quantity: 3, Tags: [] });
  assert.deepEqual(m.Rename({ ID: 1, name: "a", Skip: 5, note: "x", id: 9, n: "y" }), { ID: 2, name: "a", note: "x" });
  assert.deepEqual(m.NilParts(), [[], [], new Uint8Array(0), {}, new Map()]);
  assert.deepEqual(m.Counts(["a", "b", "a"]), { a: 2, b: 1 });
  assert.deepEqual(m.Lengths(["go", "js", "ts!"]), new Map([[2, ["go", "js"]], [3, ["ts!"]]]));
  const b = m.Bytes(new Uint8Array([1, 2, 3]));
  assert.ok(b instanceof Uint8Array);
  assert.deepEqual([...b], [3, 2, 1]);
  assert.deepEqual([...m.Bytes([4, 5])], [5, 4]);
  assert.deepEqual(m.Decode('{"a": [1, "x", true, null]}'), { a: [1, "x", true, null] });
  assert.equal(m.Describe("é"), "string é");
  assert.equal(m.Describe({ a: 1 }), "object of 1");
  assert.equal(m.Describe([1, 2]), "array of 2");
  assert.equal(m.Describe(undefined), "nil");
});

test("JS calling ABI: pointers to types with methods are handles", async () => {
  const m = await load("GOESM_JSEXPORT");
  const c = m.NewCart("かなで");
  assert.ok(c instanceof m.Cart);
  c.Add({ name: "みかん", price: 100 }, { name: "柿", price: 80 });
  m.Cart$Add(c, { name: "梨", price: 300 });
  assert.equal(c.Len(), 3);
  assert.equal(c.Owner(), "かなで");
  assert.equal(m.Cart$Owner(c), "かなで");
  assert.deepEqual(c.Items().map((it) => it.name), ["みかん", "柿", "梨"]);
  assert.equal(m.Describe(c), "cart of かなで");
});

test("JS calling ABI: functions cross both ways", async () => {
  const m = await load("GOESM_JSEXPORT");
  assert.deepEqual(m.MapStrings(["あ", "b"], (s) => s + s), ["ああ", "bb"]);
  const ex = m.Exclaim();
  assert.equal(ex("やった"), "やった!");
  // A Go function that comes back to Go is called directly.
  assert.deepEqual(m.MapStrings(["x"], ex), ["x!"]);
  // A Go function that waits comes back to an export no Go code calls.
  assert.equal(await m.Apply(m.LaterFunc("あ")), "later あ!");
  // ... and in a function field of a struct an export takes.
  assert.equal(await m.ApplyField({ F: m.LaterFunc("い") }), "later い?");
  // ... and from a JavaScript import Go gave it to.
  m.KeepLater();
  assert.equal(await m.ApplyInt(globalThis.goesmKept), "later 7!");
});

test("JS calling ABI: values Go gave JavaScript come back", async () => {
  const m = await load("GOESM_JSPASSBACK");
  // A reader whose Read waits, to an export no Go code calls.
  assert.equal(await m.ReadAll(m.NewSlow("あいう")), "あいう");
  // A function that waits, to a method of a handle.
  assert.equal(await m.NewBox().Call(m.Later()), "later!");
  // Such values in fields of struct types without a name, near and deep
  // inside an argument, and in the receiver of a method.
  assert.equal(await m.DoField({ D: m.NewDoer("あ") }), "あ!");
  assert.equal(await m.CallField({ F: m.Later() }), "later!");
  assert.equal(await m.DoNested({ M: { a: [{ D: m.NewDoer("い") }] } }), "い!");
  assert.equal(await m.Options$Run({ OnDone: m.Later() }), "later!");
  // In the result of a JavaScript function Go calls, and in the argument
  // of a Go function JavaScript calls.
  assert.equal(await m.DoResult(() => ({ D: m.NewDoer("う") })), "うう!");
  assert.equal(await m.Hook()({ D: m.NewDoer("え") }), "え!");
  // Handles whose types no Go code converts to the interface.
  assert.equal(await m.DoAll([m.NewDoer("a"), m.NewWaiter("b"), m.NewSlowHandle("c")]), "abc");
  // To methods of handles: of a generic type, of a type of another
  // package, and of one that only a variable names.
  assert.equal(await m.NewCell().Fill(m.Later()), "later");
  assert.equal(await m.NewHandle().Call(m.Later()), "later!");
  assert.equal(await m.NewHandle().Run(m.NewSlowHandle("お")), "お!");
  m.Holder.Set(m.NewDoer("か"));
  assert.equal(await m.Holder.Do(), "か!");
  // To an any that Go prints with the methods of the fields it finds.
  assert.equal(m.Show(m.NewShown()), "&{shown}");
  assert.equal(m.Show(m.NewKeeper()), "&{kept}");
});

test("JS calling ABI: handles of other packages' types have their methods", async () => {
  const m = await load("GOESM_JSEXPORT");
  const b = m.NewBuilder("日本");
  b.WriteString("語");
  assert.equal(b.String(), "日本語");
  assert.equal(b.Len(), 9);
});

test("JS calling ABI: handles inside an any, of generic types, have their methods", async () => {
  const m = await load("GOESM_JSEXPORT");
  const box = m.Lookup("box");
  assert.equal(box.Get(), 7);
  box.Set(8);
  assert.equal(box.Get(), 8);
  // The methods convert their arguments and results for their own type
  // arguments, though both instantiations share a class.
  const names = m.Lookup("names");
  assert.deepEqual(names.Get(), ["あ"]);
  names.Set(["い", "う"]);
  assert.deepEqual(names.Get(), ["い", "う"]);
  // The methods are not fields, and are the same for the handles of a type.
  assert.deepEqual(Object.keys(box), Object.keys(box).filter((k) => k !== "Get" && k !== "Set"));
  assert.equal(m.Lookup("box").Get, box.Get);
  assert.notEqual(names.Get, box.Get);
  // A pointer to a value of another type reads that type's fields, also after
  // an ordinary handle of its own type got the methods.
  assert.equal(m.Lookup("cast").Get(), 11);
  assert.equal(m.Lookup("cast").Get(), 11);
  assert.equal(m.Lookup("box").Get(), 7);
  // A handle another package of the module boxed, which the entry forwards.
  assert.equal(m.Lookup("registry").N(), 3);
  // Handles that generic code boxed, from a type parameter.
  assert.equal(m.Lookup("boxed").N(), 4);
  assert.equal(m.Lookup("held").N(), 5);
  // Handles inside a slice and a struct inside an any.
  assert.deepEqual(m.Lookup("list").map((l) => l.N()), [6, 7]);
  assert.equal(m.Lookup("pair").First.N(), 8);
  // A handle a method of a boxed handle returns.
  assert.equal(m.Lookup("outer").Inner().N(), 9);
  // A handle inside a slice of another interface type inside an any.
  assert.equal(m.Lookup("values")[0].N(), 10);
  // A function field of a struct a method of such a handle takes holds
  // what JavaScript gives, here a Go function that waits.
  assert.equal(await m.Lookup("runner").Run({ F: m.LaterFunc("う") }), "later う#");
  // A handle JavaScript passes for an interface its type is never
  // converted to in Go.
  assert.equal(m.Greet(m.NewDog("ポチ")), "ポチ: わん");
});

test("JS calling ABI: pointers, self-embedding structs and returned functions", async () => {
  const m = await load("GOESM_JSEXPORT");
  assert.equal(m.Inc(41), 42);
  assert.deepEqual(m.MakeNode(1), { Value: 1 });
  assert.equal(m.Depth({ Value: 1 }), 0);
  const parse = m.Parser();
  assert.equal(parse("42"), 42);
  assert.throws(() => parse("x"), { name: "GoError", message: 'strconv.Atoi: parsing "x": invalid syntax' });
  assert.deepEqual(m.Grouper()(["go", "ts!"]), new Map([[2, ["go"]], [3, ["ts!"]]]));
});

test("JS calling ABI: functions inside an any, by the shape of their type", async () => {
  const m = await load("GOESM_JSEXPORT");
  const none = m.Func("none");
  assert.equal(none(), undefined);
  assert.equal(m.Func("calls")(), 1);
  // A Go function that comes back to Go is itself again, and arguments
  // beyond the parameters are dropped.
  assert.equal(m.Func("same")(none, 1, 2), true);
  assert.equal(m.Func("calls")("x"), 2);
  assert.deepEqual(m.Func("two")("あ", "い"), ["いあ", 3]);
  assert.deepEqual(m.Func("two")("あ"), ["あ", 3]);
  const sum = m.Func("sum");
  assert.deepEqual([sum(), sum(1), sum(1, 2), sum(1, 2, 3)], [0, 1, 3, 6]);
  assert.equal(m.Func("check")(true), undefined);
  assert.throws(() => m.Func("check")(false), { name: "GoError", message: "empty input" });
  assert.equal(m.Func("parse")("ff", 16), 255n);
  assert.throws(() => m.Func("parse")("ff", 10), { name: "GoError" });
  assert.deepEqual(await m.Func("later")("う"), ["later う", 3]);
  assert.throws(() => m.Func("fail")(), { name: "GoPanic", message: /だめ/ });
  // They have no properties a caller would see.
  assert.deepEqual(Object.keys(none), []);
});

test("JS calling ABI: a Go function and its wrapper", async () => {
  const src = "../../runtime/src/";
  const rt = await import(new URL(src + "index.ts", import.meta.url).href);
  const abi = await import(new URL(src + "jsabi.ts", import.meta.url).href);
  const t = rt.funcOf([rt.tString], [rt.tString], false);
  const f = (s) => s + "!";
  const js = abi.goToJS(t, f, true);
  assert.equal(js("あ"), "あ!");
  assert.equal(abi.goFuncOf(js), f);
  assert.equal(abi.goFuncOf(f), undefined);
  assert.equal(abi.callGoFunc(rt.box(t, f), ["あ"]), "あ!");
});

test("JS calling ABI: the Go value an object was made of", async () => {
  const src = "../../runtime/src/";
  const rt = await import(new URL(src + "index.ts", import.meta.url).href);
  const abi = await import(new URL(src + "jsabi.ts", import.meta.url).href);
  class Point {
    X = 0;
    Tags = null;
    $clone() { return Object.assign(new Point(), this); }
  }
  const point = rt.structOf([["X", rt.tInt, 0, `json:"x"`], ["Tags", rt.sliceOf(rt.tString), 0, `json:"tags"`]], Point);
  const p = point.zero();
  p.X = 1;
  p.Tags = new rt.Slice(["a", "b", "c"], 1, 1, 2);
  const list = rt.sliceOf(point), byName = rt.mapOf(rt.tString, rt.ptrTo(point));
  const points = new rt.Slice([p], 0, 1, 1);

  // Not asked to, goToJS remembers nothing.
  assert.equal(abi.sourceType(abi.goToJS(list, points, true)), undefined);
  abi.keepSources(true);
  const js = abi.goToJS(list, points, true);
  const ptr = abi.goToJS(rt.ptrTo(point), p, true);
  const none = abi.goToJS(list, null, true);
  const m = rt.makeMap(rt.tString);
  rt.mapSet(m, "p", p);
  const o = abi.goToJS(byName, m, true);
  // What a js.Value stands for is not made of it.
  const doc = { a: 1 };
  const value = rt.named("syscall/js", "Value");
  rt.setUnderlying(value, rt.structOf([], class {}));
  assert.equal(abi.goToJS(rt.ptrTo(value), { ref: rt.toRef(doc) }, true), doc);
  assert.equal(abi.sourceType(doc), undefined);
  abi.keepSources(false);

  assert.deepEqual(js, [{ x: 1, tags: ["b"] }]);
  assert.deepEqual(Reflect.ownKeys(js[0]), ["x", "tags"]);
  assert.equal(abi.sourceType(js), list);
  assert.equal(abi.sourceOf(list, js).$array, points.$array);
  assert.equal(abi.sourceOf(point, js[0]), p);
  assert.equal(abi.sourceOf(rt.sliceOf(rt.tInt), js), undefined);
  assert.equal(abi.sourceOf(list, none), null);
  assert.equal(abi.sourceOf(byName, o), m);
  // The slice has no room to append to that another slice may hold.
  const tags = abi.sourceOf(rt.sliceOf(rt.tString), js[0].tags);
  assert.deepEqual([tags.$array, tags.$offset, tags.$length, tags.$capacity], [p.Tags.$array, 1, 1, 1]);
  // A pointer is one to the same struct, and a struct of it a copy; a struct
  // is no pointer to itself.
  assert.equal(abi.sourceOf(rt.ptrTo(point), ptr), p);
  assert.equal(abi.sourceOf(rt.ptrTo(point), o.p), p);
  assert.equal(abi.sourceOf(rt.ptrTo(point), js[0]), undefined);
  const copy = abi.jsToGo(point, abi.sourceOf(point, ptr), true);
  assert.notEqual(copy, p);
  assert.equal(copy.X, 1);
  // A copy of the object, and a Proxy of it, may differ from the Go value.
  for (const x of [{ ...js[0] }, new Proxy(js[0], {}), structuredClone(js[0]), doc]) assert.equal(abi.sourceOf(point, x), undefined);
  // An object that stands for another takes its source, also none.
  const spread = { ...js[0] };
  abi.moveSource(spread, js[0]);
  assert.equal(abi.sourceOf(point, spread), p);
  abi.moveSource(spread, doc);
  assert.equal(abi.sourceOf(point, spread), undefined);
  assert.equal(abi.sourceType(spread), undefined);

  assert.equal(abi.fieldType(point, "tags"), rt.sliceOf(rt.tString));
  assert.equal(abi.fieldType(point, "Tags"), undefined);
});

test("JS calling ABI: counting what is handed on as it is", async () => {
  const src = "../../runtime/src/";
  const rt = await import(new URL(src + "index.ts", import.meta.url).href);
  const abi = await import(new URL(src + "jsabi.ts", import.meta.url).href);
  const any = rt.interfaceOf([]);
  const count = (t, v) => {
    const n = abi.handed;
    abi.goToJS(t, v, true);
    return abi.handed - n;
  };
  assert.equal(count(rt.sliceOf(rt.tString), new rt.Slice(["a", "b"], 0, 2, 2)), 0);
  assert.equal(count(any, rt.box(rt.tInt, 1)), 0);
  const c = new rt.Complex(1, 2), tComplex = rt.tComplex128;
  assert.equal(count(tComplex, c), 1);
  assert.equal(count(rt.sliceOf(any), new rt.Slice([rt.box(tComplex, c), null, rt.box(tComplex, c)], 0, 3, 3)), 2);
});

test("JS calling ABI: a time.Time is a Date", async () => {
  const m = await load("GOESM_JSEXPORT");
  const at = m.Launch();
  assert.ok(at instanceof Date);
  // The instant, to the millisecond, without the location.
  assert.equal(at.toISOString(), "2026-11-22T00:30:15.123Z");
  assert.ok(Math.abs(m.Clock().getTime() - Date.now()) < 60_000);
  // A Date is the time.Time of its instant in UTC, as encoding/json decodes
  // its JSON.
  assert.equal(m.TimeOf(at), "UTC 1795307415123 123000000 false");
  assert.equal(m.TimeOf(new Date(-1500)), "UTC -1500 500000000 false");
  assert.equal(m.TimeOf(new Date("0001-01-01T00:00:00Z")), "UTC -62135596800000 0 true");
  assert.equal(m.TimeOf(null), "UTC -62135596800000 0 true");
  assert.throws(() => m.TimeOf(new Date(NaN)), { name: "GoPanic", message: /an invalid Date cannot be converted to time\.Time/ });
  assert.throws(() => m.TimeOf("2026-11-22"), { name: "GoPanic", message: /other than a Date cannot be converted to time\.Time/ });
  // In structs, pointers, slices and maps.
  const later = m.Postpone({ name: "a", at, end: at });
  assert.deepEqual(later, { name: "a", at: new Date("2026-11-22T01:30:15.123Z"), end: new Date("2026-11-22T01:30:15.123Z") });
  assert.deepEqual(m.Postpone({ name: "b", at }), { name: "b", at: new Date("2026-11-22T01:30:15.123Z"), end: null });
  assert.deepEqual(m.Index([at, new Date(0)]), { 0: at, 1: new Date(0) });
  // Inside an any.
  assert.deepEqual(m.Moments(), { at, list: [at, 1], ptr: at, event: { name: "x", at, end: null }, none: null });
  // A Date passed for an any is its JSON, a string, as encoding/json
  // decodes it; an invalid Date's JSON is null.
  assert.equal(m.TypeOf(at), "string 2026-11-22T00:30:15.123Z");
  assert.equal(m.TypeOf(new Date(NaN)), "nil");
  // An embedded time.Time or *time.Time is a field named Time.
  const hour = (d) => new Date(d.getTime() + 3_600_000);
  assert.deepEqual(m.Restamp({ Time: at, Name: "a" }), { Time: hour(at), Name: "a" });
  assert.deepEqual(m.Restamp(m.Restamp({ Name: "b" })), { Time: new Date("0001-01-01T02:00:00Z"), Name: "b" });
  assert.deepEqual(m.Remark({ Time: at, name: "c" }), { Time: hour(at), name: "c" });
  assert.deepEqual(m.Remark({ name: "d" }), { Time: null, name: "d" });
});
