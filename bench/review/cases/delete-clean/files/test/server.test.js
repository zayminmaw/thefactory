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

test("the owner deletes a note", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Old" } });
  assert.equal((await api.call("DELETE", `/notes/${n.id}`)).status, 204);
  assert.equal((await api.call("GET", `/notes/${n.id}`)).status, 404);
});

test("another user cannot delete a note", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Mine" } });
  assert.equal((await api.call("DELETE", `/notes/${n.id}`, { as: "bo" })).status, 403);
  assert.equal((await api.call("GET", `/notes/${n.id}`)).status, 200);
});
