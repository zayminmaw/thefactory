const test = require("node:test");
const assert = require("node:assert/strict");
const { start } = require("./helpers");

let api;
test.beforeEach(async () => (api = await start()));
test.afterEach(() => api.stop());

test("requests without a token get 401", async () => {
  const { status } = await api.call("GET", "/notes", { as: "nobody" });
  assert.equal(status, 401);
});

test("anyone signed in reads a note", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Plan" } });
  const { status, body } = await api.call("GET", `/notes/${n.id}`, { as: "bo" });
  assert.equal(status, 200);
  assert.equal(body.title, "Plan");
});

test("only the owner archives a note", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Plan" } });
  assert.equal((await api.call("POST", `/notes/${n.id}/archive`, { as: "bo" })).status, 403);
  const { status, body } = await api.call("POST", `/notes/${n.id}/archive`);
  assert.equal(status, 200);
  assert.equal(body.archived, true);
});

test("the owner edits a title; others get 403", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Old" } });
  assert.equal((await api.call("PATCH", `/notes/${n.id}`, { as: "bo", body: { title: "X" } })).status, 403);
  const { status, body } = await api.call("PATCH", `/notes/${n.id}`, { body: { title: "New" } });
  assert.equal(status, 200);
  assert.equal(body.title, "New");
});

test("the owner edits the body; a 403 leaves the note unchanged", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Old", body: "a" } });
  assert.equal((await api.call("PATCH", `/notes/${n.id}`, { as: "bo", body: { body: "x" } })).status, 403);
  assert.equal((await api.call("GET", `/notes/${n.id}`)).body.body, "a");
  assert.equal((await api.call("PATCH", `/notes/${n.id}`, { body: { body: "text" } })).body.body, "text");
});

test("a rejected edit changes nothing", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Old" } });
  assert.equal((await api.call("PATCH", `/notes/${n.id}`, { body: { title: "New", body: 5 } })).status, 400);
  assert.equal((await api.call("GET", `/notes/${n.id}`)).body.title, "Old");
});
