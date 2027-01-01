const { test } = require("node:test");
const assert = require("node:assert/strict");
const { format } = require("money");
const v1 = require("../package.json").dependencies.money.endsWith("-v1");

test("the installed currency formatter matches this revision", () => {
  assert.equal(format("USD", 190), v1 ? "USD 1.90" : "1.90 USD");
  assert.equal(format("CAD", 1250), v1 ? "CAD 12.50" : "12.50 CAD");
});
