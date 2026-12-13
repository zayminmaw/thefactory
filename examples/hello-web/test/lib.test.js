const test = require("node:test");
const assert = require("node:assert");
const { greeting } = require("../lib");

test("greets the world by default", () => {
  assert.strictEqual(greeting(), "Hello, world!");
});

test("greets by name", () => {
  assert.strictEqual(greeting("Ada"), "Hello, Ada!");
});
