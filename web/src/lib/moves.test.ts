import { describe, expect, it } from "vitest";
import { awaitsMerge, blockState, classifyMove, positionAt, raisableTiers, boardColumn, isSpecPending, tierRank } from "./moves";

const card = (column: string, extra: Record<string, unknown> = {}) =>
  ({ column, held_for: "", is_draft: false, ...extra }) as Parameters<typeof classifyMove>[0];

describe("classifyMove", () => {
  it("mirrors the server's legal human moves", () => {
    expect(classifyMove(card("todo"), "ready").kind).toBe("request_ready");
    expect(classifyMove(card("building"), "todo").kind).toBe("reset");
    expect(classifyMove(card("review"), "review").kind).toBe("reorder");
    expect(classifyMove(card("planning", { held_for: "building" }), "building").kind).toBe("release");
  });

  it("rejects illegal moves with the server's reasons", () => {
    expect(classifyMove(card("done"), "todo")).toEqual({ kind: "invalid", reason: "cards in Done cannot move" });
    expect(classifyMove(card("todo", { is_draft: true }), "ready").kind).toBe("invalid");
    expect(classifyMove(card("todo", { is_draft: true }), "todo").kind).toBe("reorder");
    expect(classifyMove(card("building"), "needs_you").reason).toMatch(/only the factory/);
    expect(classifyMove(card("needs_you"), "building").reason).toMatch(/open gate/);
    expect(classifyMove(card("planning"), "building").kind).toBe("invalid");
    expect(classifyMove(card("ready"), "planning").kind).toBe("invalid");
  });
});

describe("positionAt", () => {
  const list = [{ position: 10 }, { position: 20 }];
  it("places between, before and after neighbours", () => {
    expect(positionAt([], 0)).toBe(1000);
    expect(positionAt(list, 0)).toBe(-990);
    expect(positionAt(list, 1)).toBe(15);
    expect(positionAt(list, 2)).toBe(1020);
    expect(positionAt(list, 99)).toBe(1020);
  });
});

describe("blockState", () => {
  const byId = new Map([
    [1, { column: "done" as const, pushed_sha: "", merged: false }],
    [2, { column: "building" as const, pushed_sha: "", merged: false }],
    [3, { column: "done" as const, pushed_sha: "abc", merged: false }],
    [4, { column: "done" as const, pushed_sha: "abc", merged: true }],
  ]);
  it("is blocked only by known cards that are unfinished", () => {
    expect(blockState({ blocked_by: [1] }, byId)).toBe("");
    expect(blockState({ blocked_by: [1, 2] }, byId)).toBe("card");
    expect(blockState({ blocked_by: [99] }, byId)).toBe("");
    expect(blockState({ blocked_by: [4] }, byId)).toBe("");
  });
  it("waits for a merge once every blocker is done but one is not merged", () => {
    expect(blockState({ blocked_by: [3, 4] }, byId)).toBe("merge");
    expect(blockState({ blocked_by: [3, 2] }, byId)).toBe("card");
    expect(blockState({ blocked_by: [2, 3] }, byId)).toBe("card");
    expect(awaitsMerge(byId.get(3)!)).toBe(true);
    expect(awaitsMerge(byId.get(4)!)).toBe(false);
  });
});

describe("raisableTiers", () => {
  it("never offers a lower tier", () => {
    expect(raisableTiers("")).toEqual(["low", "medium", "high"]);
    expect(raisableTiers("medium")).toEqual(["medium", "high"]);
  });
});

describe("boardColumn", () => {
  it("draws a card waiting on its spec check in Ready", () => {
    expect(boardColumn({ column: "todo", spec_requested: true })).toBe("ready");
    expect(isSpecPending({ column: "todo", spec_requested: true })).toBe(true);
  });
  it("leaves every other card in its own column", () => {
    expect(boardColumn({ column: "todo", spec_requested: false })).toBe("todo");
    expect(boardColumn({ column: "needs_you", spec_requested: true })).toBe("needs_you");
    expect(isSpecPending({ column: "ready", spec_requested: true })).toBe(false);
  });
});

describe("tierRank", () => {
  it("ranks an unknown tier highest, so it is never treated as low", () => {
    expect(tierRank("bogus")).toBe(tierRank("high"));
    expect(tierRank("")).toBeLessThan(tierRank("low"));
    expect(raisableTiers("bogus")).toEqual(["high"]);
  });
});
