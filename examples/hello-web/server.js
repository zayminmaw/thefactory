// A tiny web app for trying thefactory. No dependencies.
const http = require("node:http");
const { greeting } = require("./lib");

const port = Number(process.argv[process.argv.indexOf("--port") + 1] || process.env.PORT || 3000);

const page = (body) => `<!doctype html><html><head><meta charset="utf-8"><title>hello-web</title></head><body>${body}</body></html>`;

http
  .createServer((req, res) => {
    const url = new URL(req.url, "http://localhost");
    if (url.pathname === "/") {
      res.writeHead(200, { "content-type": "text/html" });
      res.end(page(`<h1 id="greeting">${greeting(url.searchParams.get("name"))}</h1>`));
      return;
    }
    res.writeHead(404, { "content-type": "text/plain" });
    res.end("not found");
  })
  .listen(port, "0.0.0.0", () => console.log(`hello-web on http://localhost:${port}/`));
