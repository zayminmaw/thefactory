# Conventions

- No dependencies. Use Node's standard library only.
- Unit tests use `node:test` in `test/`; E2E tests use Playwright in `e2e/` and read `BASE_URL`.
- Keep request handling in `server.js` and pure logic in `lib.js`, where it is unit-tested.
