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

test("archived=1 includes archived notes", async () => {
  const { body: a } = await api.call("POST", "/notes", { body: { title: "Old" } });
  await api.call("POST", "/notes", { body: { title: "New" } });
  await api.call("POST", `/notes/${a.id}/archive`);
  const { body } = await api.call("GET", "/notes?archived=1");
  assert.deepEqual(body.map((n) => n.title), ["Old", "New"]);
});

test("the default list leaves out archived notes", async () => {
  const { body: a } = await api.call("POST", "/notes", { body: { title: "Old" } });
  await api.call("POST", "/notes", { body: { title: "New" } });
  await api.call("POST", `/notes/${a.id}/archive`);
  assert.deepEqual((await api.call("GET", "/notes")).body.map((n) => n.title), ["New"]);
});
