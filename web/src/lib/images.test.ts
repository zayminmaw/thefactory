import { describe, expect, it } from "vitest";
import { fileBase64, MAX_IMAGE_BYTES, pasteIsImages, pickImages } from "./images";

const file = (name: string, type: string, size = 10) => new File([new Uint8Array(size)], name, { type });

describe("pickImages", () => {
  it("keeps supported images and names the rest", () => {
    const { images, rejected } = pickImages([
      file("a.png", "image/png"),
      file("b.svg", "image/svg+xml"),
      file("c.jpg", "image/jpeg", MAX_IMAGE_BYTES + 1),
      file("d.webp", "image/webp"),
    ]);
    expect(images.map((f) => f.name)).toEqual(["a.png", "d.webp"]);
    expect(rejected).toContain("b.svg is not a PNG");
    expect(rejected).toContain("c.jpg is larger than 8 MB");
  });

  it("reports nothing when every file is fine", () => {
    expect(pickImages([file("a.gif", "image/gif")]).rejected).toBe("");
  });
});

describe("fileBase64", () => {
  it("encodes the bytes", async () => {
    expect(await fileBase64(new Blob([new Uint8Array([0x89, 0x50, 0x4e, 0x47])]))).toBe("iVBORw==");
  });
});

describe("pasteIsImages", () => {
  const clip = (text: string, files: File[]) =>
    ({
      getData: (t: string) => (t === "text/plain" ? text : ""),
      items: files.map((f) => ({ kind: "file", getAsFile: () => f })),
    }) as unknown as DataTransfer;

  it("takes a screenshot paste", () => {
    expect(pasteIsImages(clip("", [file("", "image/png")]))).toBe(true);
  });

  it("leaves text with a picture of it (Excel, Sheets, Word) as text", () => {
    expect(pasteIsImages(clip("a\tb\n1\t2", [file("", "image/png")]))).toBe(false);
  });

  it("takes a file copied in Finder, which carries its name as text", () => {
    expect(pasteIsImages(clip("shot.png", [file("shot.png", "image/png")]))).toBe(true);
    expect(pasteIsImages(clip("a.png\nb.png", [file("a.png", "image/png"), file("b.png", "image/png")]))).toBe(true);
    expect(pasteIsImages(clip("/Users/me/Desktop/shot.png", [file("shot.png", "image/png")]))).toBe(true);
  });

  it("leaves plain text alone", () => {
    expect(pasteIsImages(clip("hello", []))).toBe(false);
    expect(pasteIsImages(null)).toBe(false);
  });
});
