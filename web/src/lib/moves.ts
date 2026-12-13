import type { Card, Column } from "../api/types";

/**
 * Client mirror of the server's board.HumanMove. The server stays the
 * authority (it answers 400 {error} for illegal moves); this only decides how
 * to show a drag optimistically and lets the board refuse obvious mistakes
 * without a round trip.
 */
export type MoveKind = "reorder" | "request_ready" | "release" | "reset" | "invalid";

export interface MoveVerdict {
  kind: MoveKind;
  reason?: string;
}

type MovableCard = Pick<Card, "column" | "held_for" | "is_draft">;

export function classifyMove(card: MovableCard, to: Column): MoveVerdict {
  if (to === card.column) return { kind: "reorder" };
  if (card.column === "done") return { kind: "invalid", reason: "cards in Done cannot move" };
  if (to === "todo") return { kind: "reset" };
  if (card.is_draft) return { kind: "invalid", reason: "send the draft to To do first" };
  if (card.column === "todo" && to === "ready") return { kind: "request_ready" };
  if (card.held_for && to === card.held_for) return { kind: "release" };
  if (to === "needs_you")
    return { kind: "invalid", reason: "only the factory moves cards into Needs you" };
  if (card.column === "needs_you")
    return { kind: "invalid", reason: "answer the open gate to move this card" };
  return {
    kind: "invalid",
    reason: `move ${card.column} -> ${to} is not allowed; the factory moves cards forward`,
  };
}

/** Applies a legal move to a card the way the server will, for an optimistic update. */
export function applyMove(card: Card, to: Column, position: number): Card {
  const { kind } = classifyMove(card, to);
  switch (kind) {
    case "reorder":
      return { ...card, position };
    case "request_ready":
      return { ...card, spec_requested: true };
    case "release":
      return { ...card, column: to, held_for: "", position };
    case "reset":
      return {
        ...card,
        column: "todo",
        position,
        spec_requested: false,
        review_round: 0,
        hint: "",
        return_column: "",
        stage_attempt: 0,
        preview_port: 0,
        held_for: "",
      };
    default:
      return card;
  }
}

/**
 * True while a card waits in To do for its spec check (the human dragged it to
 * Ready; the server moves it there only when the Spec Checker passes).
 */
export function isSpecPending(card: Pick<Card, "column" | "spec_requested">): boolean {
  return card.column === "todo" && card.spec_requested;
}

/**
 * The column the board draws a card in. A card waiting on its spec check is
 * drawn in Ready, where the human dropped it, marked as pending; its real
 * column stays To do.
 */
export function boardColumn(card: Pick<Card, "column" | "spec_requested">): Column {
  return isSpecPending(card) ? "ready" : card.column;
}

export function sortCards(cards: Card[]): Card[] {
  return [...cards].sort((a, b) => a.position - b.position || a.id - b.id);
}

/**
 * Position for a card dropped at `index` in `list` (the target column's
 * cards, sorted, without the moving card). Fractional, so only one card moves.
 */
export function positionAt(list: Pick<Card, "position">[], index: number): number {
  const i = Math.max(0, Math.min(index, list.length));
  const before = list[i - 1]?.position;
  const after = list[i]?.position;
  if (before === undefined && after === undefined) return 1000;
  if (before === undefined) return after! - 1000;
  if (after === undefined) return before + 1000;
  return (before + after) / 2;
}

type Dep = Pick<Card, "column" | "pushed_sha" | "merged">;

/**
 * Why a card waits on its blocked_by cards, as the server's scheduler sees it:
 * "card" while one is not Done, "merge" once all are Done but one is pushed
 * and not merged yet (cards start from the default branch, so they need its
 * work merged), "" when nothing holds it. A deleted card blocks nothing.
 */
export type BlockState = "" | "card" | "merge";

export function blockState(card: Pick<Card, "blocked_by">, byId: Map<number, Dep>): BlockState {
  let state: BlockState = "";
  for (const id of card.blocked_by) {
    const dep = byId.get(id);
    if (!dep) continue;
    if (dep.column !== "done") return "card";
    if (awaitsMerge(dep)) state = "merge";
  }
  return state;
}

/** True when a Done card's pushed branch still waits for the user's merge. */
export function awaitsMerge(card: Dep): boolean {
  return card.column === "done" && !!card.pushed_sha && !card.merged;
}

const TIER_RANK: Record<string, number> = { "": 0, low: 1, medium: 2, high: 3 };

/** An unknown tier ranks highest: tiers only rise, so never treat one as low. */
export function tierRank(t: string): number {
  return TIER_RANK[t] ?? TIER_RANK.high;
}

/** Tiers a human may pick: the current one or higher (raise-only). */
export function raisableTiers(current: string): ("low" | "medium" | "high")[] {
  return (["low", "medium", "high"] as const).filter((t) => tierRank(t) >= tierRank(current));
}
