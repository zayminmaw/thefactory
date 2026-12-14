import { afterEach, describe, expect, it, vi } from "vitest";
import { addPasteTarget, handlePaste } from "./paste";

const png = new File([new Uint8Array(4)], "shot.png", { type: "image/png" });
const paste = (text: string, files: File[]) => {
  const e = {
    defaultPrevented: false,
    preventDefault: vi.fn(() => (e.defaultPrevented = true)),
    clipboardData: {
      getData: (t: string) => (t === "text/plain" ? text : ""),
      items: files.map((f) => ({ kind: "file", getAsFile: () => f })),
    } as unknown as DataTransfer,
  };
  return e;
};

const cleanup: (() => void)[] = [];
afterEach(() => cleanup.splice(0).forEach((f) => f()));

describe("handlePaste", () => {
  it("does nothing with no screen registered", () => {
    const e = paste("", [png]);
    handlePaste(e);
    expect(e.preventDefault).not.toHaveBeenCalled();
  });

  it("gives an image paste to the most recent screen only", () => {
    const below = vi.fn();
    const top = vi.fn();
    cleanup.push(addPasteTarget({ take: below }), addPasteTarget({ take: top }));
    const e = paste("", [png]);
    handlePaste(e);
    expect(e.preventDefault).toHaveBeenCalled();
    expect(top).toHaveBeenCalledWith([png]);
    expect(below).not.toHaveBeenCalled();
  });

  it("goes back to the screen below when the top one closes", () => {
    const below = vi.fn();
    cleanup.push(addPasteTarget({ take: below }));
    addPasteTarget({ take: vi.fn() })();
    handlePaste(paste("", [png]));
    expect(below).toHaveBeenCalledWith([png]);
  });

  it("leaves text pastes to the focused field", () => {
    const take = vi.fn();
    cleanup.push(addPasteTarget({ take }));
    const e = paste("Name\tQty", [png]);
    handlePaste(e);
    expect(e.preventDefault).not.toHaveBeenCalled();
    expect(take).not.toHaveBeenCalled();
  });
});
