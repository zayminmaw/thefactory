import { describe, expect, it } from "vitest";
import type { Artifact } from "../api/types";
import { artifactsOfKind, latestArtifact, parseReview } from "./artifacts";

const a = (id: number, kind: string, created_at: number): Artifact => ({
  id, kind, created_at, card_id: 1, run_id: null, name: kind, path: "", sha256: "",
});

describe("artifacts", () => {
  it("picks the newest of a kind", () => {
    const list = [a(1, "plan", 10), a(2, "ci_log", 20), a(3, "plan", 30), a(4, "plan", 30)];
    expect(latestArtifact(list, "plan")?.id).toBe(4);
    expect(artifactsOfKind(list, "plan", "ci_log").map((x) => x.id)).toEqual([4, 3, 2, 1]);
    expect(latestArtifact(undefined, "plan")).toBeUndefined();
  });

  it("parses review JSON leniently", () => {
    expect(parseReview("not json")).toBeNull();
    expect(parseReview('{"verdict":"pass"}')).toEqual({ verdict: "pass", summary: "", findings: [], ac_results: [] });
  });
});
