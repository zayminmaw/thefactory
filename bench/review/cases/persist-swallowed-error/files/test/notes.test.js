const test = require("node:test");
const assert = require("node:assert/strict");
const notes = require("../src/notes");

test.beforeEach(() => notes.reset());

test("create stores a note for its owner", () => {
  const n = notes.create("ana", { title: "Plan", body: "draft" });
  assert.equal(n.owner, "ana");
  assert.deepEqual(notes.get(n.id), n);
});

test("create rejects a missing or long title", () => {
  assert.throws(() => notes.create("ana", { title: " " }), notes.ValidationError);
  assert.throws(() => notes.create("ana", { title: "x".repeat(121) }), notes.ValidationError);
});

test("list returns notes oldest first", () => {
  notes.create("ana", { title: "a" });
  notes.create("bo", { title: "b" });
  assert.deepEqual(notes.list().map((n) => n.title), ["a", "b"]);
});

test("notes survive a reload from NOTES_FILE", () => {
  const os = require("node:os");
  const path = require("node:path");
  process.env.NOTES_FILE = path.join(os.tmpdir(), `notes-${process.pid}.json`);
  try {
    const n = notes.create("ana", { title: "Keep" });
    notes.reset();
    notes.load();
    assert.equal(notes.get(n.id).title, "Keep");
  } finally {
    delete process.env.NOTES_FILE;
  }
});
