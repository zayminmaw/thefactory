const test = require("node:test");
const assert = require("node:assert/strict");
const notes = require("../src/notes");

test.beforeEach(() => notes.reset());

test("create stores a note for its owner", () => {
  const n = notes.create("ana", { title: "Plan", body: "draft" });
  assert.deepEqual(notes.get(n.id), { ...n, owner: "ana" });
});

test("create rejects a missing or long title", () => {
  for (const title of [" ", "x".repeat(121)]) {
    assert.throws(() => notes.create("ana", { title }), notes.ValidationError);
  }
});

test("list returns notes oldest first", () => {
  notes.create("ana", { title: "a" });
  notes.create("bo", { title: "b" });
  assert.deepEqual(notes.list().map((n) => n.title), ["a", "b"]);
});

test("create trims the title", () => {
  assert.equal(notes.create("ana", { title: "  Plan  " }).title, "Plan");
});
