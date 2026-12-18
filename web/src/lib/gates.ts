import type { GateAction, GateKind } from "../api/types";

/** One button on a gate. decision picks POST /approve or /reject. */
export interface GateButton {
  label: string;
  decision: "approve" | "reject";
  action: GateAction;
  /** What happens, shown as a tooltip. */
  hint: string;
  /** The default action for the `a` key. */
  primary?: boolean;
  danger?: boolean;
  /** The server uses the note for this action (as a hint or comment). */
  usesNote?: boolean;
}

const b = (
  label: string,
  decision: GateButton["decision"],
  action: GateAction,
  hint: string,
  extra: Partial<GateButton> = {},
): GateButton => ({ label, decision, action, hint, ...extra });

/** Buttons per gate kind, following engine.Decide on the server. */
export function gateButtons(kind: GateKind): GateButton[] {
  switch (kind) {
    case "spec_questions":
      return [
        b("Re-check", "approve", "", "Your answers and note go back to the Spec Checker, which runs again with them", { primary: true, usesNote: true }),
        b("Re-check, allow protected paths", "approve", "allow_protected", "As Re-check, and this card may edit protected paths (.factory/, CI config)", {
          usesNote: true,
        }),
        b("Back to To do", "reject", "", "Return the card to To do for edits", { usesNote: true }),
      ];
    case "plan_approval":
      return [
        b("Approve plan", "approve", "", "Start Building with this plan", { primary: true }),
        b("Re-plan", "reject", "", "The Planner runs again with your note", { usesNote: true }),
      ];
    case "push_approval":
      return [
        b("Push", "approve", "", "Push the branch; the card goes to Done", { primary: true }),
        b("Request changes", "reject", "request_changes", "Back to Building with your note", { usesNote: true }),
        b("Close", "reject", "close", "Close the card without pushing", { danger: true }),
      ];
    case "fixer_exhausted":
    case "escalation":
      return [
        b("Retry with hint", "approve", "", "Retry the stage with your note as a hint", { primary: true, usesNote: true }),
        b("Take over", "approve", "take_over", "You finish the work by hand in the worktree"),
        b("Close", "reject", "", "Close the card", { danger: true }),
      ];
    case "review_exhausted":
      return [
        b("Overrule reviewer", "approve", "overrule", "Send the card on to Verifying", { primary: true }),
        b("Retry with hint", "approve", "", "Another Building round with your note as a hint", { usesNote: true }),
        b("Close", "reject", "", "Close the card", { danger: true }),
      ];
    case "memory_proposal":
      return [
        b("Accept", "approve", "", "Push the memory branch", { primary: true }),
        b("Revise", "reject", "revise", "The Librarian runs again with your note", { usesNote: true }),
        b("Reject", "reject", "", "Drop the proposal", { danger: true }),
      ];
    case "setup_approval":
      return [
        b("Approve setup", "approve", "", "Commit the setup files on this card's branch and push it", { primary: true }),
        b("Reject", "reject", "", "Close the setup proposal", { danger: true }),
      ];
    case "merge_blocked":
      return [
        b("Try merge again", "approve", "", "Fix the cause on GitHub first; the factory tries the merge again", { primary: true }),
        b("I'll merge it", "reject", "", "Turn auto-merge off for this card; you merge the pull request on GitHub"),
      ];
    case "pr_feedback":
      return [
        b("Send to the factory", "approve", "", "Back to Building with this feedback and your note; the next push updates the pull request", {
          primary: true,
          usesNote: true,
        }),
        b("Ignore", "reject", "", "Leave the card in Done; the pull request stays as it is"),
      ];
    default:
      return [b("Approve", "approve", "", "Approve", { primary: true }), b("Reject", "reject", "", "Reject", { danger: true })];
  }
}

export type Evidence = "card" | "thread" | "plan" | "diff" | "ci" | "review" | "playwright" | "preview" | "setup";

/** Which evidence panels a gate shows on its one screen. */
export function gateEvidence(kind: GateKind): Evidence[] {
  switch (kind) {
    case "spec_questions":
      return ["card", "thread"];
    case "plan_approval":
      return ["card", "plan"];
    case "push_approval":
      return ["card", "plan", "diff", "ci", "review", "playwright", "preview"];
    case "fixer_exhausted":
      return ["card", "plan", "diff", "ci"];
    case "review_exhausted":
      return ["card", "plan", "diff", "review", "ci"];
    case "escalation":
      return ["card", "thread", "diff", "ci"];
    case "memory_proposal":
      return ["card", "diff"];
    case "setup_approval":
      return ["setup", "diff"];
    case "merge_blocked":
      return ["card", "diff", "ci", "review"];
    case "pr_feedback":
      return ["card", "thread", "diff"];
    default:
      return ["card"];
  }
}

export const GATE_LABEL: Record<GateKind, string> = {
  spec_questions: "Spec questions",
  plan_approval: "Plan approval",
  push_approval: "Push approval",
  fixer_exhausted: "Fixer out of tries",
  review_exhausted: "Review rounds used up",
  memory_proposal: "Memory proposal",
  escalation: "Escalation",
  setup_approval: "Setup approval",
  merge_blocked: "Merge blocked",
  pr_feedback: "PR feedback",
};

/**
 * A one-line headline for a gate summary. Summaries can carry a whole CI log
 * tail ("E2E tests failed: ... # throw err ..."); the list shows only the part
 * before the first log fragment.
 */
export function gateHeadline(summary: string, max = 140): string {
  const first = summary.split(/\n|\s(?:\.\.\.|#)\s/)[0].trim().replace(/[:\s]+$/, "");
  return first.length > max ? `${first.slice(0, max - 1).trimEnd()}…` : first;
}

/**
 * True when a payload string only restates the gate summary, so it need not be shown again.
 * Short values (tiers, paths, ids) are kept unless they are the whole summary or headline:
 * matching them as substrings would hide real facts that happen to appear in the prose.
 */
export function repeatsSummary(value: string, summary: string): boolean {
  const v = value.trim();
  const s = summary.trim();
  if (!v || !s) return false;
  const headline = gateHeadline(s, Infinity);
  if (v === s || v === headline) return true;
  const LONG = 24;
  return v.length >= LONG && (s.includes(v) || (headline.length >= LONG && v.includes(headline)));
}

/** True when the summary holds more than its headline (shown as details). */
export function gateHasDetail(summary: string): boolean {
  return gateHeadline(summary, Infinity) !== summary.trim();
}

/**
 * The most telling error line in a summary's log tail, e.g.
 * "Cannot find module 'playwright'". Empty when there is none.
 */
export function gateCause(summary: string): string {
  const m = summary.match(/\b(?:[A-Z][A-Za-z]*)?Error:\s*([^#\n]+?)(?=\s+#|\s+\.\.\.|\n|$)/);
  return m ? m[1].trim() : "";
}

/** A log tail flattened into " # " separated fragments, back on separate lines. */
export function gateDetail(summary: string): string {
  return summary.replace(/\s+#\s+/g, "\n").replace(/\s+\.\.\.\s+/g, "\n…\n");
}

/** Headline plus the telling error line, e.g. "E2E tests failed: Cannot find module 'playwright'". */
export function gateReason(summary: string, max = 140): string {
  const cause = gateCause(summary);
  const head = gateHeadline(summary, Infinity);
  const s = cause && !head.includes(cause) ? `${head}: ${cause}` : head;
  return s.length > max ? `${s.slice(0, max - 1).trimEnd()}…` : s;
}
