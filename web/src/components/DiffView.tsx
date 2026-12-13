import { useMemo, useState } from "react";
import { parseUnifiedDiff, type DiffFile } from "../lib/diff";
import { Chevron, EmptyNote } from "./ui";

export function DiffView({ diff, base }: { diff: string; base?: string }) {
  const files = useMemo(() => parseUnifiedDiff(diff), [diff]);
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  if (!diff.trim())
    return <EmptyNote>No changes{base ? ` against ${base}` : ""} yet.</EmptyNote>;
  const added = files.reduce((n, f) => n + f.added, 0);
  const deleted = files.reduce((n, f) => n + f.deleted, 0);
  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center gap-2 text-[13px]">
        <b className="font-semibold">
          {files.length} file{files.length === 1 ? "" : "s"} changed
        </b>
        <span className="font-mono text-xs text-ok">+{added}</span>
        <span className="font-mono text-xs text-err">−{deleted}</span>
        {base && <span className="text-xs text-ink-faint">against {base}</span>}
      </div>
      <ul className="flex flex-col divide-y divide-line rounded-lg border border-line text-[12px]">
        {files.map((f) => (
          <li key={f.path} className="flex items-center gap-2 px-3 py-1.5">
            <a className="flex-1 truncate font-mono text-ink hover:text-accent" href={`#diff-${f.path}`}>
              {f.path}
            </a>
            <FileStat f={f} />
          </li>
        ))}
      </ul>
      {files.map((f) => (
        <section key={f.path} className="scroll-mt-4 overflow-hidden rounded-lg border border-line" id={`diff-${f.path}`}>
          <button
            type="button"
            className="sticky top-0 flex w-full cursor-pointer items-center gap-2 border-b border-line bg-canvas px-3 py-2 text-left text-[12px] hover:bg-subtle"
            onClick={() => setCollapsed((c) => ({ ...c, [f.path]: !c[f.path] }))}
          >
            <Chevron open={!collapsed[f.path]} />
            <span className="flex-1 truncate font-mono font-medium">{f.status === "renamed" ? `${f.oldPath} → ${f.newPath}` : f.path}</span>
            <FileStat f={f} />
          </button>
          {!collapsed[f.path] &&
            (f.status === "binary" ? (
              <p className="p-3 text-[13px] text-ink-faint">Binary file</p>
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
    <span className="flex shrink-0 items-center gap-1.5 font-mono text-[11px]">
      {f.status !== "modified" && <span className="rounded bg-subtle px-1.5 font-sans text-ink-muted">{f.status}</span>}
      <span className="text-ok">+{f.added}</span>
      <span className="text-err">−{f.deleted}</span>
    </span>
  );
}
