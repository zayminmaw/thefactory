import type { CardType } from "../api/types";

/** Card types offered by the card forms, in display order. */
export const CARD_TYPES: CardType[] = ["feature", "bug", "chore", "spike"];

/** Splits a comma-separated labels field into trimmed, non-empty labels. */
export function parseLabels(s: string): string[] {
  return s
    .split(",")
    .map((l) => l.trim())
    .filter(Boolean);
}
