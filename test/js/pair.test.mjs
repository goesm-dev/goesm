// The runtime's operations on int64 and uint64 as two int32 halves, against
// BigInt.
import { test } from "node:test";
import assert from "node:assert/strict";
import * as rt from "../../runtime/src/pair.ts";

const u64 = (x) => BigInt.asUintN(64, x);
const i64 = (x) => BigInt.asIntN(64, x);
const halves = (x) => [Number(BigInt.asIntN(32, x >> 32n)), Number(BigInt.asIntN(32, x))];
const join = (hi, lo) => {
  assert.ok((hi | 0) === hi && (lo | 0) === lo, `not int32 halves: ${hi} ${lo}`);
  return (BigInt(hi >>> 0) << 32n) | BigInt(lo >>> 0);
};
// first and second read the results of the operation called last.
const first = (lo) => join(rt.hi64(), lo);
const second = () => join(rt.hi2(), rt.lo2());

const edges = [0n, 1n, 2n, 3n, 7n, 10n, 60n, 1000n, 65535n, 65536n];
for (const n of [21n, 30n, 31n, 32n, 33n, 52n, 53n, 62n, 63n, 64n]) {
  edges.push((1n << n) - 1n, u64(1n << n), u64((1n << n) + 1n));
}

// An xorshift generator, so that a failure is repeatable.
let seed = 88172645463325252n;
function random() {
  seed ^= u64(seed << 13n);
  seed ^= seed >> 7n;
  seed ^= u64(seed << 17n);
  return seed;
}

function* operands() {
  for (const a of edges) {
    for (const b of edges) yield [a, b];
  }
  for (let i = 0; i < 40000; i++) {
    const a = random() >> (random() & 63n), b = random() >> (random() & 63n);
    yield [a, b];
    // Around a multiple of b, where a rounded quotient is off by one.
    if (b !== 0n) yield [u64((a / b) * b + (random() % 5n) - 2n), b];
  }
}

test("conversions", () => {
  for (const [a, b] of operands()) {
    const [ah, al] = halves(a);
    assert.equal(first(rt.lo64(a)), a);
    assert.equal(first(rt.lo64(i64(a))), a);
    assert.equal(rt.pairU64(ah, al), a);
    assert.equal(rt.pairI64(ah, al), i64(a));
    const int = Number(i64(b) >> 11n);
    assert.equal(join(rt.intHi(int), int | 0), u64(BigInt(int)));
    const f = Number(a);
    assert.equal(rt.float64Of(...halves(first(rt.float64Lo(f)))), f);
  }
});

test("division", () => {
  for (const [a, b] of operands()) {
    if (b === 0n) {
      for (const div of [rt.pairDivU, rt.pairRemU, rt.pairDivS, rt.pairRemS]) {
        assert.throws(() => div(...halves(a), 0, 0), /integer divide by zero/);
      }
      continue;
    }
    const xs = [...halves(a), ...halves(b)];
    assert.equal(first(rt.pairDivU(...xs)), a / b, `${a} / ${b}`);
    assert.equal(first(rt.pairRemU(...xs)), a % b, `${a} % ${b}`);
    assert.equal(first(rt.pairDivS(...xs)), u64(i64(a) / i64(b)), `${i64(a)} / ${i64(b)}`);
    assert.equal(first(rt.pairRemS(...xs)), u64(i64(a) % i64(b)), `${i64(a)} % ${i64(b)}`);
  }
});

test("two results", () => {
  for (const [a, b] of operands()) {
    const xs = [...halves(a), ...halves(b)];
    assert.equal(first(rt.pairMul(...xs)), (a * b) >> 64n);
    assert.equal(second(), u64(a * b));
    for (const c of [0, 1]) {
      const sum = a + b + BigInt(c), diff = a - b - BigInt(c);
      assert.equal(first(rt.pairAdd(...xs, c)), u64(sum));
      assert.equal(second(), sum >> 64n);
      assert.equal(first(rt.pairSub(...xs, c)), u64(diff));
      assert.equal(second(), diff < 0n ? 1n : 0n);
    }
  }
});

test("shifts and bits", () => {
  for (const a of edges.concat(Array.from({ length: 500 }, random))) {
    const xs = halves(a), bits = a.toString(2).padStart(64, "0");
    for (let n = 0; n < 200; n = n < 66 ? n + 1 : n * 2) {
      assert.equal(first(rt.pairShl(...xs, n)), u64(a << BigInt(n)), `${a} << ${n}`);
      assert.equal(first(rt.pairShr(...xs, n)), a >> BigInt(n), `${a} >> ${n}`);
      assert.equal(first(rt.pairSar(...xs, n)), u64(i64(a) >> BigInt(n)), `${i64(a)} >> ${n}`);
      const k = n & 63;
      assert.equal(first(rt.pairRotl(...xs, n)), BigInt("0b" + bits.slice(k) + bits.slice(0, k)), `rotate ${a} ${n}`);
      assert.equal(first(rt.pairRotl(...xs, -n)), BigInt("0b" + bits.slice(64 - k) + bits.slice(0, 64 - k)), `rotate ${a} ${-n}`);
    }
    for (const shift of [rt.pairShl, rt.pairShr, rt.pairSar]) {
      assert.throws(() => shift(...xs, -1), /negative shift amount/);
    }
    assert.equal(rt.pairCtz(...xs), a === 0n ? 64 : 63 - bits.lastIndexOf("1"));
    assert.equal(rt.pairOnes(...xs), bits.replaceAll("0", "").length);
    const bytes = bits.match(/.{8}/g);
    assert.equal(join(rt.bswap32(xs[1]), rt.bswap32(xs[0])), BigInt("0b" + bytes.reverse().join("")));
  }
});
