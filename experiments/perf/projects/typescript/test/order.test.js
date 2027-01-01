const assert = require("node:assert/strict");
const { test } = require("node:test");
const { totals } = require("../dist/order");

const sample = { sku: "p", cents: 45, units: 2 };
test("groups lines in order of first appearance", () => {
  const order = [sample, { ...sample, sku: "q" }, { ...sample, units: 1 }];
  assert.deepEqual([...totals(order)], [["p", 135], ["q", 90]]);
});

test("validates a batch", () => {
  for (const invalid of [null, {}, { ...sample, units: 0 }, { ...sample, sku: " " }]) {
    assert.throws(() => totals([sample, invalid]), TypeError);
  }
  assert.throws(() => totals([{ ...sample, units: Number.MAX_SAFE_INTEGER }]), RangeError);
});
