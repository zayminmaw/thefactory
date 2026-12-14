/** Image types the server accepts (it sniffs the bytes; SVG is refused). */
export const IMAGE_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];
export const IMAGE_ACCEPT = IMAGE_TYPES.join(",");
/** Matches engine.MaxAttachmentBytes. */
export const MAX_IMAGE_BYTES = 8 << 20;

/** URL that serves an attachment's bytes. */
export const attachmentUrl = (id: number) => `/api/attachments/${id}`;

/**
 * Splits picked, dropped or pasted files into images the server will take and
 * a message about the rest (empty when every file is fine).
 */
export function pickImages(files: Iterable<File>): { images: File[]; rejected: string } {
  const images: File[] = [];
  const bad: string[] = [];
  for (const f of files) {
    if (!IMAGE_TYPES.includes(f.type)) bad.push(`${f.name || "file"} is not a PNG, JPEG, GIF or WebP image`);
    else if (f.size > MAX_IMAGE_BYTES) bad.push(`${f.name || "image"} is larger than ${MAX_IMAGE_BYTES >> 20} MB`);
    else images.push(f);
  }
  return { images, rejected: bad.join("; ") };
}

/** Files on a clipboard paste (a screenshot copied to the clipboard has no name). */
export function clipboardFiles(data: DataTransfer | null): File[] {
  if (!data) return [];
  return Array.from(data.items)
    .filter((i) => i.kind === "file")
    .flatMap((i) => {
      const f = i.getAsFile();
      return f ? [f] : [];
    });
}

/**
 * Whether a paste should be taken as images: when it has files and no text
 * of its own. Excel, Sheets, Word and web pages put a picture next to copied
 * text; the user meant the text. A file copied in Finder or Explorer comes
 * with its name as text; that is still an image paste.
 */
export function pasteIsImages(data: DataTransfer | null): boolean {
  const files = clipboardFiles(data);
  if (!data || !files.length) return false;
  const names = new Set(files.map((f) => f.name));
  return data
    .getData("text/plain")
    .split(/[\r\n]+/)
    .map((l) => l.trim())
    .every((l) => l === "" || names.has(l) || names.has(l.split(/[\\/]/).pop() ?? ""));
}

/** The file's bytes as base64, as the upload endpoints take them. */
export async function fileBase64(f: Blob): Promise<string> {
  const bytes = new Uint8Array(await f.arrayBuffer());
  let bin = "";
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(bin);
}
