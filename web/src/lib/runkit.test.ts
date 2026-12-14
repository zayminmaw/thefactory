import { describe, expect, it } from "vitest";
import { interleave, kitActive, mergeKitLines, parseAnsi } from "./runkit";

const line = (seq: number, t = seq, text = `l${seq}`) => ({ seq, t, text });

describe("mergeKitLines", () => {
  const old = { run_id: 1, service: "web", lines: [line(1), line(2)] };
  it("appends the next lines and drops ones already seen", () => {
    const got = mergeKitLines(old, { run_id: 1, service: "web", lines: [line(2), line(3)] });
    expect(got !== "refetch" && got?.lines.map((l) => l.seq)).toEqual([1, 2, 3]);
  });
  it("asks for a refetch on a gap or another run", () => {
    expect(mergeKitLines(old, { run_id: 1, service: "web", lines: [line(5)] })).toBe("refetch");
    expect(mergeKitLines(old, { run_id: 2, service: "web", lines: [line(1)] })).toBe("refetch");
  });
  it("leaves unloaded logs alone", () => {
    expect(mergeKitLines(undefined, { run_id: 1, service: "web", lines: [line(1)] })).toBeUndefined();
  });
});

describe("interleave", () => {
  it("orders by time, then service order", () => {
    const got = interleave([
      { service: "api", lines: [line(1, 10), line(2, 30)] },
      { service: "web", lines: [line(1, 10), line(2, 20)] },
    ]);
    expect(got.map((l) => `${l.service}${l.seq}`)).toEqual(["api1", "web1", "web2", "api2"]);
  });
});

describe("parseAnsi", () => {
  it("maps SGR colours and resets, and drops other escapes", () => {
    expect(parseAnsi("\x1b[32m✓ ready\x1b[0m in \x1b[1m120ms\x1b[22m\x1b[2K")).toEqual([
      { text: "✓ ready", cls: "text-ok" },
      { text: " in ", cls: "" },
      { text: "120ms", cls: "font-semibold" },
    ]);
  });
  it("keeps markup as text", () => {
    expect(parseAnsi("<b>hi</b>")).toEqual([{ text: "<b>hi</b>", cls: "" }]);
  });
  it("skips 256-colour arguments", () => {
    expect(parseAnsi("\x1b[38;5;208mwarn\x1b[39m ok")).toEqual([{ text: "warn ok", cls: "" }]);
  });
});

it("kitActive", () => {
  expect(kitActive({ state: "running" })).toBe(true);
  expect(kitActive({ state: "failed" })).toBe(false);
  expect(kitActive(undefined)).toBe(false);
});
