const { createServer } = require("../src/server");
const notes = require("../src/notes");

// start runs the API on a free port with two users, ana and bo.
async function start() {
  notes.reset();
  const server = createServer({ tokens: new Map([["t-ana", "ana"], ["t-bo", "bo"]]) });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const base = `http://127.0.0.1:${server.address().port}`;
  const call = async (method, path, { as = "ana", body } = {}) => {
    const headers = { authorization: `Bearer t-${as}` };
    if (body !== undefined) headers["content-type"] = "application/json";
    const res = await fetch(base + path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
    const text = await res.text();
    return { status: res.status, body: text ? JSON.parse(text) : undefined };
  };
  return { call, stop: () => new Promise((resolve) => server.close(resolve)) };
}

module.exports = { start };
