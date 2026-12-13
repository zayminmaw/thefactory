// thefactory smoke check: node smoke.cjs <baseURL> <pathsJSON> <outDir>
// CommonJS on purpose: require() honors NODE_PATH, where the image installs
// Playwright globally; ES module imports do not.
// Visits each path in Chromium. A page passes when it answers below 400 and
// logs no console errors. Prints one JSON object on the last line.
const { chromium } = require("playwright");
const { mkdirSync } = require("node:fs");
const { join } = require("node:path");

const [baseURL, pathsJSON, outDir] = process.argv.slice(2);
const paths = JSON.parse(pathsJSON || '["/"]');
mkdirSync(outDir, { recursive: true });

(async () => {
  const result = { ok: true, pages: [] };
  let browser;
  try {
    browser = await chromium.launch();
    for (const [i, path] of paths.entries()) {
      const page = await browser.newPage();
      const consoleErrors = [];
      page.on("console", (m) => m.type() === "error" && consoleErrors.push(m.text()));
      page.on("pageerror", (e) => consoleErrors.push(String(e)));
      const entry = { path, status: 0, console_errors: consoleErrors, error: "", screenshot: "" };
      try {
        const resp = await page.goto(new URL(path, baseURL).toString(), { waitUntil: "load", timeout: 30000 });
        entry.status = resp ? resp.status() : 0;
        await page.waitForTimeout(500);
        entry.screenshot = `smoke-${i}.png`;
        await page.screenshot({ path: join(outDir, entry.screenshot), fullPage: true });
      } catch (e) {
        entry.error = String(e);
      }
      if (entry.error || entry.status >= 400 || entry.status === 0 || consoleErrors.length) result.ok = false;
      result.pages.push(entry);
      await page.close();
    }
  } catch (e) {
    result.ok = false;
    result.error = String(e);
  } finally {
    if (browser) await browser.close();
  }
  console.log("\n" + JSON.stringify(result));
})();
