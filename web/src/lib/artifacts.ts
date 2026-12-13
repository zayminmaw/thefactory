import type { Artifact, ReviewVerdict } from "../api/types";

/** Artifacts of one kind, newest first. */
export function artifactsOfKind(list: Artifact[] | undefined, ...kinds: string[]): Artifact[] {
  return (list ?? [])
    .filter((a) => kinds.includes(a.kind))
    .sort((a, b) => b.created_at - a.created_at || b.id - a.id);
}

export function latestArtifact(list: Artifact[] | undefined, kind: string): Artifact | undefined {
  return artifactsOfKind(list, kind)[0];
}

/** Parses a review artifact leniently; returns null when it is not the expected JSON. */
export function parseReview(content: string): ReviewVerdict | null {
  try {
    const v = JSON.parse(content) as Partial<ReviewVerdict>;
    if (!v || typeof v !== "object") return null;
    return {
      verdict: String(v.verdict ?? ""),
      summary: String(v.summary ?? ""),
      findings: Array.isArray(v.findings) ? v.findings : [],
      ac_results: Array.isArray(v.ac_results) ? v.ac_results : [],
    };
  } catch {
    return null;
  }
}

export interface SmokePage {
  path: string;
  status: number;
  console_errors: string[];
  error: string;
  screenshot: string;
}

/** Parses the smoke artifact (smoke.json); not described in openapi.yaml. */
export function parseSmoke(content: string): { ok: boolean; pages: SmokePage[] } | null {
  try {
    const v = JSON.parse(content);
    if (!v || typeof v !== "object") return null;
    return { ok: !!v.ok, pages: Array.isArray(v.pages) ? v.pages : [] };
  } catch {
    return null;
  }
}
