import { describe, expect, it } from "vitest";
import { gateButtons } from "./gates";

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
      "review_exhausted", "memory_proposal", "escalation", "setup_approval",
    ] as const) {
      expect(gateButtons(k).filter((b) => b.primary)).toHaveLength(1);
    }
  });
});
