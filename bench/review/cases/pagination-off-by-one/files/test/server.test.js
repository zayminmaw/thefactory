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

test("per_page limits the list and is capped at 100", async () => {
  for (let i = 1; i <= 250; i++) await api.call("POST", "/notes", { body: { title: `n${i}` } });
  assert.equal((await api.call("GET", "/notes?page=1&per_page=20")).body.length, 20);
  assert.equal((await api.call("GET", "/notes?page=1&per_page=500")).body.length, 100);
  assert.equal((await api.call("GET", "/notes?page=0")).status, 400);
});
