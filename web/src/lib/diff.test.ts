import { describe, expect, it } from "vitest";
import { parseUnifiedDiff } from "./diff";

const sample = `diff --git a/src/app.ts b/src/app.ts
index 111..222 100644
--- a/src/app.ts
+++ b/src/app.ts
@@ -1,4 +1,5 @@
 import x from "x";
-const a = 1;
+const a = 2;
+const b = 3;
 export { a };
\\ No newline at end of file
diff --git a/new.txt b/new.txt
new file mode 100644
--- /dev/null
+++ b/new.txt
@@ -0,0 +1 @@
+hello
diff --git a/old.txt b/old.txt
deleted file mode 100644
--- a/old.txt
+++ /dev/null
@@ -1 +0,0 @@
-bye
diff --git a/a.png b/a.png
Binary files a/a.png and b/a.png differ
`;

describe("parseUnifiedDiff", () => {
  const files = parseUnifiedDiff(sample);

  it("splits files and reads statuses", () => {
    expect(files.map((f) => [f.path, f.status])).toEqual([
      ["src/app.ts", "modified"],
      ["new.txt", "added"],
      ["old.txt", "deleted"],
      ["a.png", "binary"],
    ]);
  });

  it("counts and numbers lines", () => {
    const f = files[0];
    expect(f.added).toBe(2);
    expect(f.deleted).toBe(1);
    const lines = f.hunks[0].lines;
    expect(lines[0]).toMatchObject({ type: "ctx", oldNo: 1, newNo: 1, text: 'import x from "x";' });
    expect(lines[1]).toMatchObject({ type: "del", oldNo: 2 });
    expect(lines[2]).toMatchObject({ type: "add", newNo: 2, text: "const a = 2;" });
    expect(lines[3]).toMatchObject({ type: "add", newNo: 3 });
    expect(lines[4]).toMatchObject({ type: "ctx", oldNo: 3, newNo: 4 });
    expect(lines[5].type).toBe("meta");
  });

  it("keeps lines that look like headers inside a hunk", () => {
    const d = "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,2 +1,2 @@\n--- not a header\n+++ also not\n";
    const [f] = parseUnifiedDiff(d);
    expect(f.hunks[0].lines.map((l) => l.type)).toEqual(["del", "add"]);
    expect(f.hunks[0].lines[0].text).toBe("-- not a header");
  });

  it("handles a renamed file and an empty diff", () => {
    const d = "diff --git a/a.ts b/b.ts\nsimilarity index 100%\nrename from a.ts\nrename to b.ts\n";
    expect(parseUnifiedDiff(d)[0]).toMatchObject({ status: "renamed", oldPath: "a.ts", path: "b.ts" });
    expect(parseUnifiedDiff("")).toEqual([]);
  });
});
