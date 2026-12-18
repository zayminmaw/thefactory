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

test("pages hold the right notes, oldest first", async () => {
  for (let i = 1; i <= 45; i++) await api.call("POST", "/notes", { body: { title: `n${i}` } });
  const first = (await api.call("GET", "/notes?page=1&per_page=20")).body.map((n) => n.title);
  assert.deepEqual(first, Array.from({ length: 20 }, (_, i) => `n${i + 1}`));
  const last = (await api.call("GET", "/notes?page=3&per_page=20")).body.map((n) => n.title);
  assert.deepEqual(last, ["n41", "n42", "n43", "n44", "n45"]);
});
