import { clipboardFiles, pasteIsImages } from "./images";

/**
 * Page-wide image paste. Screens that take images (card editor, new card
 * dialog, Ideas) register a target; a Cmd+V of images goes to the most
 * recently registered one, wherever the cursor is. A paste with text of its
 * own (see pasteIsImages) is left to the focused field.
 */
type Target = { take: (files: File[]) => void };
const targets: Target[] = [];

/** Registers a paste target; returns its removal. */
export function addPasteTarget(t: Target): () => void {
  targets.push(t);
  return () => {
    const i = targets.lastIndexOf(t);
    if (i >= 0) targets.splice(i, 1);
  };
}

/** The document's paste handler: hands images to the top target. */
export function handlePaste(e: Pick<ClipboardEvent, "clipboardData" | "defaultPrevented" | "preventDefault">) {
  const top = targets[targets.length - 1];
  if (!top || e.defaultPrevented || !pasteIsImages(e.clipboardData)) return;
  e.preventDefault();
  top.take(clipboardFiles(e.clipboardData));
}
