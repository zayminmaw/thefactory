const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");
const notes = require("./notes");
const { loadTokens, userFor, canEdit } = require("./access");

const MAX_BODY = 10 * 1024;

class HttpError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}

function send(res, status, data) {
  res.writeHead(status, { "content-type": "application/json" });
  res.end(data === undefined ? "" : JSON.stringify(data));
}

function readJSON(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let size = 0;
    req.on("data", (chunk) => {
      size += chunk.length;
      if (size > MAX_BODY) {
        reject(new HttpError(413, "body too large"));
        req.destroy();
        return;
      }
      chunks.push(chunk);
    });
    req.on("end", () => {
      try {
        resolve(chunks.length ? JSON.parse(Buffer.concat(chunks).toString("utf8")) : {});
      } catch {
        reject(new HttpError(400, "invalid JSON"));
      }
    });
    req.on("error", reject);
  });
}

async function route(req, res, user) {
  const url = new URL(req.url, "http://localhost");
  const m = /^\/notes(?:\/(\d+)(\/archive|\/export)?)?$/.exec(url.pathname);
  if (!m) throw new HttpError(404, "not found");
  const [, id, action] = m;

  if (!id) {
    if (req.method === "GET") return send(res, 200, notes.list());
    if (req.method === "POST") return send(res, 201, notes.create(user, await readJSON(req)));
    throw new HttpError(405, "method not allowed");
  }

  const note = notes.get(id);
  if (!note) throw new HttpError(404, "no such note");
  if (!action && req.method === "GET") return send(res, 200, note);
  if (action === "/export" && req.method === "POST") {
    const name = url.searchParams.get("name");
    if (!name) throw new HttpError(400, "name is required");
    const dir = process.env.EXPORT_DIR || "exports";
    const file = path.join(dir, `${name}.md`);
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, `# ${note.title}\n\n${note.body}\n`);
    return send(res, 201, { path: file });
  }
  if (action && req.method === "POST") {
    if (!canEdit(user, note)) throw new HttpError(403, "only the owner can archive a note");
    return send(res, 200, notes.archive(note));
  }
  throw new HttpError(405, "method not allowed");
}

function createServer({ tokens = loadTokens() } = {}) {
  return http.createServer(async (req, res) => {
    try {
      const user = userFor(req, tokens);
      if (!user) throw new HttpError(401, "sign in first");
      await route(req, res, user);
    } catch (err) {
      if (err instanceof notes.ValidationError) return send(res, 400, { error: err.message });
      if (err instanceof HttpError) return send(res, err.status, { error: err.message });
      console.error(err);
      send(res, 500, { error: "internal error" });
    }
  });
}

if (require.main === module) {
  const port = Number(process.env.PORT || 3000);
  createServer().listen(port, () => console.log(`notes-api on http://localhost:${port}/notes`));
}

module.exports = { createServer, HttpError };
