// A small unified-diff parser for `git diff` output. Enough for a readable
// side-free viewer: files, hunks, and numbered lines.

export type DiffLineType = "add" | "del" | "ctx" | "meta";

export interface DiffLine {
  type: DiffLineType;
  text: string;
  oldNo?: number;
  newNo?: number;
}

export interface DiffHunk {
  header: string;
  lines: DiffLine[];
}

export interface DiffFile {
  oldPath: string;
  newPath: string;
  /** Display path: the new path, or the old one for deletions. */
  path: string;
  status: "added" | "deleted" | "renamed" | "modified" | "binary";
  added: number;
  deleted: number;
  hunks: DiffHunk[];
}

const HUNK_RE = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/;

function stripPrefix(p: string): string {
  if (p === "/dev/null") return p;
  return p.replace(/^[ab]\//, "");
}

export function parseUnifiedDiff(text: string): DiffFile[] {
  const files: DiffFile[] = [];
  let file: DiffFile | null = null;
  let hunk: DiffHunk | null = null;
  let oldNo = 0;
  let newNo = 0;

  const lines = text.split("\n");
  // A trailing newline produces one empty last element that is not a line.
  if (lines.length && lines[lines.length - 1] === "") lines.pop();

  const startFile = (oldPath: string, newPath: string) => {
    file = { oldPath, newPath, path: newPath, status: "modified", added: 0, deleted: 0, hunks: [] };
    files.push(file);
    hunk = null;
  };

  for (const raw of lines) {
    const line = raw.replace(/\r$/, "");
    if (line.startsWith("diff --git ")) {
      const m = /^diff --git a\/(.+?) b\/(.+)$/.exec(line);
      startFile(m?.[1] ?? "", m?.[2] ?? "");
      continue;
    }
    if (!file) {
      // Diffs without a "diff --git" header start at "--- ".
      if (line.startsWith("--- ")) startFile(stripPrefix(line.slice(4)), "");
      else continue;
    }
    const f: DiffFile = file!;
    if (!hunk) {
      if (line.startsWith("--- ")) {
        f.oldPath = stripPrefix(line.slice(4).trim());
        continue;
      }
      if (line.startsWith("+++ ")) {
        f.newPath = stripPrefix(line.slice(4).trim());
        continue;
      }
      if (line.startsWith("new file mode")) f.status = "added";
      else if (line.startsWith("deleted file mode")) f.status = "deleted";
      else if (line.startsWith("rename from ")) {
        f.status = "renamed";
        f.oldPath = line.slice("rename from ".length);
      } else if (line.startsWith("rename to ")) f.newPath = line.slice("rename to ".length);
      else if (line.startsWith("Binary files")) f.status = "binary";
    }
    const hm = HUNK_RE.exec(line);
    if (hm) {
      oldNo = Number(hm[1]);
      newNo = Number(hm[2]);
      hunk = { header: line, lines: [] };
      f.hunks.push(hunk);
      continue;
    }
    if (!hunk) continue;
    const h: DiffHunk = hunk;
    if (line.startsWith("diff --git ")) continue;
    const c = line[0];
    if (c === "+") {
      h.lines.push({ type: "add", text: line.slice(1), newNo: newNo++ });
      f.added++;
    } else if (c === "-") {
      h.lines.push({ type: "del", text: line.slice(1), oldNo: oldNo++ });
      f.deleted++;
    } else if (c === "\\") {
      h.lines.push({ type: "meta", text: line });
    } else {
      h.lines.push({ type: "ctx", text: line.slice(1), oldNo: oldNo++, newNo: newNo++ });
    }
  }

  for (const f of files) {
    if (f.newPath === "/dev/null") {
      f.status = "deleted";
      f.path = f.oldPath;
    } else {
      f.path = f.newPath || f.oldPath;
      if (f.oldPath === "/dev/null") f.status = "added";
    }
  }
  return files;
}
