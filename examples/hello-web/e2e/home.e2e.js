// Playwright E2E with node:test. BASE_URL is set by thefactory to the preview.
const test = require("node:test");
const assert = require("node:assert");
const { chromium } = require("playwright");

test("home page greets the world", async () => {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage();
    await page.goto(process.env.BASE_URL || "http://localhost:3000/");
    assert.strictEqual(await page.textContent("#greeting"), "Hello, world!");
  } finally {
    await browser.close();
  }
});
