import { useMemo, useState } from "react";
import { parseUnifiedDiff, type DiffFile } from "../lib/diff";

export function DiffView({ diff, base }: { diff: string; base?: string }) {
  const files = useMemo(() => parseUnifiedDiff(diff), [diff]);
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  if (!diff.trim()) return <p className="muted">No changes{base ? ` against ${base}` : ""} yet.</p>;
  const added = files.reduce((n, f) => n + f.added, 0);
  const deleted = files.reduce((n, f) => n + f.deleted, 0);
  return (
    <div className="diff">
      <div className="diff-summary">
        {files.length} file{files.length === 1 ? "" : "s"} <span className="add">+{added}</span>{" "}
        <span className="del">−{deleted}</span>
        {base && <span className="muted"> against {base}</span>}
      </div>
      <ul className="diff-files">
        {files.map((f) => (
          <li key={f.path}>
            <a href={`#diff-${f.path}`}>{f.path}</a> <FileStat f={f} />
          </li>
        ))}
      </ul>
      {files.map((f) => (
        <section key={f.path} className="diff-file" id={`diff-${f.path}`}>
          <button className="diff-file-head" onClick={() => setCollapsed((c) => ({ ...c, [f.path]: !c[f.path] }))}>
            <span className="caret">{collapsed[f.path] ? "▸" : "▾"}</span>
            <span className="mono">{f.status === "renamed" ? `${f.oldPath} → ${f.newPath}` : f.path}</span>
            <FileStat f={f} />
          </button>
          {!collapsed[f.path] &&
            (f.status === "binary" ? (
              <p className="muted pad">Binary file</p>
            ) : (
              <table className="diff-table">
                <tbody>
                  {f.hunks.map((h, hi) => [
                    <tr key={`h${hi}`} className="diff-hunk">
                      <td colSpan={3}>{h.header}</td>
                    </tr>,
                    ...h.lines.map((l, li) => (
                      <tr key={`${hi}-${li}`} className={`diff-${l.type}`}>
                        <td className="ln">{l.oldNo ?? ""}</td>
                        <td className="ln">{l.newNo ?? ""}</td>
                        <td className="code">
                          <span className="sign">{l.type === "add" ? "+" : l.type === "del" ? "-" : " "}</span>
                          {l.text}
                        </td>
                      </tr>
                    )),
                  ])}
                </tbody>
              </table>
            ))}
        </section>
      ))}
    </div>
  );
}

function FileStat({ f }: { f: DiffFile }) {
  return (
    <span className="filestat">
      {f.status !== "modified" && <span className={`fstatus fstatus-${f.status}`}>{f.status}</span>}
      <span className="add">+{f.added}</span> <span className="del">−{f.deleted}</span>
    </span>
  );
}
