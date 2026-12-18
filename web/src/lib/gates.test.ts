import { describe, expect, it } from "vitest";
import { gateButtons, gateCause, gateDetail, gateHasDetail, gateHeadline, repeatsSummary } from "./gates";

describe("gateButtons", () => {
  it("maps push approval to push, request changes and close", () => {
    expect(gateButtons("push_approval").map((b) => [b.decision, b.action])).toEqual([
      ["approve", ""],
      ["reject", "request_changes"],
      ["reject", "close"],
    ]);
  });

  it("offers overrule first for review rounds used up", () => {
    const [first] = gateButtons("review_exhausted");
    expect(first).toMatchObject({ decision: "approve", action: "overrule", primary: true });
  });

  it("has exactly one primary button per kind", () => {
    for (const k of [
      "spec_questions", "plan_approval", "push_approval", "fixer_exhausted",
      "review_exhausted", "memory_proposal", "escalation", "setup_approval", "merge_blocked", "pr_feedback",
    ] as const) {
      expect(gateButtons(k).filter((b) => b.primary)).toHaveLength(1);
    }
  });
});

describe("gateHeadline", () => {
  it("cuts a CI log tail off the summary", () => {
    const s = "verify rounds used up (2): E2E tests failed: ... # throw err; # ^ # Error: Cannot find module";
    expect(gateHeadline(s)).toBe("verify rounds used up (2): E2E tests failed");
    expect(gateHasDetail(s)).toBe(true);
  });
  it("keeps a short summary whole", () => {
    expect(gateHeadline("Plan ready for approval")).toBe("Plan ready for approval");
    expect(gateHasDetail("Plan ready for approval")).toBe(false);
  });
  it("clamps long lines", () => {
    expect(gateHeadline("x".repeat(200), 10)).toBe("xxxxxxxxx…");
  });
});

describe("gateCause", () => {
  it("finds the error line in a log tail", () => {
    const s = "verify rounds used up (2): E2E tests failed: ... # throw err; # ^ # Error: Cannot find module 'playwright' # Require stack: # - /x";
    expect(gateCause(s)).toBe("Cannot find module 'playwright'");
    expect(gateDetail(s).split("\n")).toContain("Error: Cannot find module 'playwright'");
  });
  it("is empty without an error line", () => {
    expect(gateCause("Plan ready for approval")).toBe("");
  });
});

describe("repeatsSummary", () => {
  it("keeps every value when the summary is empty", () => {
    expect(repeatsSummary("src/x.ts", "")).toBe(false);
    expect(repeatsSummary("high", "  ")).toBe(false);
  });
  it("keeps short values that merely appear in the summary", () => {
    expect(repeatsSummary("high", "Plan ready (high risk)")).toBe(false);
  });
  it("drops exact repeats of the summary or its headline", () => {
    expect(repeatsSummary("Plan ready", "Plan ready")).toBe(true);
    expect(repeatsSummary("Tests failed", "Tests failed\nlog tail here")).toBe(true);
  });
  it("drops long values the summary contains, or that contain a long headline", () => {
    const summary = "CI failed on the unit tests for checkout\nmore detail";
    expect(repeatsSummary("CI failed on the unit tests for checkout", summary)).toBe(true);
    expect(repeatsSummary("CI failed on the unit tests for checkout: see log", summary)).toBe(true);
  });
});
