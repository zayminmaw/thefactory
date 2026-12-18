# Conventions

- No dependencies: Node's standard library and `node:test` only.
- Errors: throw `ValidationError` (400) from `src/notes.js` or `HttpError` from `src/server.js`; the server turns them into JSON `{ "error": ... }`.
- Changes to a note check `canEdit` from `src/access.js` and answer 403 when it fails.
