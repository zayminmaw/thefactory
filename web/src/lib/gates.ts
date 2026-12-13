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
        b("Re-check", "approve", "", "Answer in the thread first; the Spec Checker runs again", { primary: true }),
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
        b("Approve setup", "approve", "", "Push the factory/setup branch", { primary: true }),
        b("Reject", "reject", "", "Close the setup proposal", { danger: true }),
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
};
