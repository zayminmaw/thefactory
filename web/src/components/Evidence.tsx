import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, artifactFileUrl, unwrap } from "../api/client";
import { qk, useArtifact, useArtifacts, useDecideGate, useDiff, useThread } from "../api/queries";
import type { Artifact, Card, Gate } from "../api/types";
import { artifactsOfKind, latestArtifact, parseReview, parseSmoke } from "../lib/artifacts";
import { dateTime, timeAgo } from "../lib/format";
import { DiffView } from "./DiffView";
import { Markdown } from "./Markdown";
import { IconExternal, IconSend } from "./icons";
import { useToast } from "./Toast";
import { Badge, Button, buttonClass, Chevron, cx, EmptyNote, ErrorNote, ErrorText, Loading, type Tone } from "./ui";

// Evidence panels shared by the card drawer and the Needs you inbox.

export function PlanPanel({ cardId, gate }: { cardId: number; gate?: Gate }) {
  const arts = useArtifacts(cardId);
  const plan = latestArtifact(arts.data, "plan");
  const content = useArtifact(plan?.id);
  const qc = useQueryClient();
  const toast = useToast();
  const [draft, setDraft] = useState<string | null>(null);
  const editable = gate?.kind === "plan_approval" && gate.status === "open";

  // Errors surface once, through `save`.
  const decide = useDecideGate({ meta: { toastError: false } });
  const save = useMutation({
    mutationFn: async (approve: boolean) => {
      await unwrap(api.PUT("/api/cards/{id}/plan", { params: { path: { id: cardId } }, body: { markdown: draft ?? "" } }));
      if (approve && gate) await decide.mutateAsync({ id: gate.id, approve: true });
    },
    onSuccess: (_, approve) => {
      setDraft(null);
      qc.invalidateQueries({ queryKey: qk.artifacts(cardId) });
      toast(approve ? "Plan saved and approved" : "Plan saved", "ok");
    },
  });

  if (arts.isPending) return <Loading what="plan" />;
  if (arts.error) return <ErrorNote error={arts.error} />;
  if (!plan) return <EmptyNote>No plan yet. The Planner writes one when the card reaches Planning.</EmptyNote>;
  if (content.isPending) return <Loading what="plan" />;
  if (content.error) return <ErrorNote error={content.error} />;
  const md = content.data.content;

  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center gap-2 text-xs text-ink-faint">
        <span className="flex-1">
          {plan.name} · {timeAgo(plan.created_at)}
        </span>
        {editable && draft === null && (
          <Button size="xs" onClick={() => setDraft(md)}>
            Edit plan
          </Button>
        )}
      </div>
      {draft !== null ? (
        <div className="flex flex-col gap-3">
          <textarea className="min-h-96 font-mono text-[12px]" value={draft} onChange={(e) => setDraft(e.target.value)} />
          <div className="flex gap-2">
            <Button variant="primary" disabled={save.isPending} onClick={() => save.mutate(true)}>
              Save and approve
            </Button>
            <Button disabled={save.isPending} onClick={() => save.mutate(false)}>
              Save
            </Button>
            <Button variant="ghost" onClick={() => setDraft(null)}>
              Cancel
            </Button>
          </div>
        </div>
      ) : (
        <Markdown source={md} />
      )}
    </div>
  );
}

export function DiffPanel({ cardId }: { cardId: number }) {
  const d = useDiff(cardId);
  if (d.isPending) return <Loading what="diff" />;
  if (d.error) return <ErrorNote error={d.error} />;
  return <DiffView diff={d.data.diff} base={d.data.base} />;
}

function ArtifactText({ artifact, open }: { artifact: Artifact; open: boolean }) {
  const [show, setShow] = useState(open);
  const c = useArtifact(show ? artifact.id : undefined);
  return (
    <div className="overflow-hidden rounded-lg border border-line">
      <button
        type="button"
        className="flex w-full cursor-pointer items-center gap-2 bg-canvas px-3 py-2 text-left text-[13px] hover:bg-subtle"
        onClick={() => setShow(!show)}
        aria-expanded={show}
      >
        <Chevron open={show} />
        <span className="flex-1 font-medium">{artifact.name || artifact.kind}</span>
        <span className="text-xs text-ink-faint">{dateTime(artifact.created_at)}</span>
      </button>
      {show && (
        <div className="border-t border-line p-2">
          {c.isPending ? <Loading /> : c.error ? <ErrorNote error={c.error} /> : <pre className="log border-0">{c.data.content || "(empty)"}</pre>}
        </div>
      )}
    </div>
  );
}

export function CiPanel({ cardId }: { cardId: number }) {
  const arts = useArtifacts(cardId);
  if (arts.isPending) return <Loading what="CI logs" />;
  if (arts.error) return <ErrorNote error={arts.error} />;
  const logs = artifactsOfKind(arts.data, "ci_log");
  if (!logs.length) return <EmptyNote>No CI runs yet.</EmptyNote>;
  return (
    <div className="flex flex-col gap-2">
      {logs.map((a, i) => (
        <ArtifactText key={a.id} artifact={a} open={i === 0} />
      ))}
    </div>
  );
}

export function ReviewPanel({ cardId }: { cardId: number }) {
  const arts = useArtifacts(cardId);
  const rev = latestArtifact(arts.data, "review");
  const c = useArtifact(rev?.id);
  if (arts.isPending) return <Loading what="review" />;
  if (arts.error) return <ErrorNote error={arts.error} />;
  if (!rev) return <EmptyNote>No review yet.</EmptyNote>;
  if (c.isPending) return <Loading what="review" />;
  if (c.error) return <ErrorNote error={c.error} />;
  const v = parseReview(c.data.content);
  if (!v) return <pre className="log">{c.data.content}</pre>;
  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center gap-2">
        <Badge tone={v.verdict === "pass" ? "ok" : v.verdict === "fail" ? "err" : "neutral"} className="h-6 px-2.5 text-xs uppercase">
          {v.verdict || "no verdict"}
        </Badge>
        <span className="text-xs text-ink-faint">{timeAgo(rev.created_at)}</span>
      </div>
      {v.summary && <Markdown source={v.summary} />}
      {v.findings.length > 0 && (
        <ul className="flex flex-col divide-y divide-line rounded-lg border border-line">
          {v.findings.map((f, i) => (
            <li key={i} className="flex flex-col gap-1 px-3.5 py-3">
              <div className="flex items-center gap-2">
                <Badge tone={SEVERITY_TONE[f.severity] ?? "neutral"}>{f.severity}</Badge>
                <b className="text-[13px] font-semibold">{f.title}</b>
              </div>
              <div className="font-mono text-[11px] text-ink-faint">
                {f.file}
                {f.line ? `:${f.line}` : ""}
                {f.ac ? ` · ${f.ac}` : ""}
              </div>
              {f.detail && <div className="text-[13px] text-ink-muted">{f.detail}</div>}
            </li>
          ))}
        </ul>
      )}
      {v.ac_results.length > 0 && (
        <table className="w-full overflow-hidden rounded-lg text-[13px] ring-1 ring-line">
          <tbody className="divide-y divide-line">
            {v.ac_results.map((r) => (
              <tr key={r.ac}>
                <td className="w-16 px-3 py-2 font-mono text-[11px] text-ink-faint">{r.ac}</td>
                <td className="w-28 px-3 py-2">
                  <Badge tone={r.status === "met" ? "ok" : r.status === "not_met" ? "err" : "warn"}>{r.status.replace("_", " ")}</Badge>
                </td>
                <td className="px-3 py-2 text-ink-muted">{r.evidence}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

const SEVERITY_TONE: Record<string, Tone> = { blocker: "err", major: "warn", minor: "info", nit: "neutral" };

function ReportFiles({ artifact }: { artifact: Artifact }) {
  const c = useArtifact(artifact.id);
  if (c.isPending) return <Loading />;
  if (c.error) return <ErrorNote error={c.error} />;
  const files = c.data.files;
  const html = files.find((f) => f === "html/index.html") ?? files.find((f) => f.endsWith("index.html"));
  if (artifact.kind === "smoke") {
    const s = parseSmoke(c.data.content);
    if (!s) return <pre className="log">{c.data.content}</pre>;
    return (
      <div className="flex flex-col gap-3">
        <Badge tone={s.ok ? "ok" : "err"} className="self-start">
          {s.ok ? "Smoke check passed" : "Smoke check failed"}
        </Badge>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          {s.pages.map((p) => {
            const shot = p.screenshot && files.includes(p.screenshot) ? artifactFileUrl(artifact.id, p.screenshot) : null;
            const errs = p.console_errors ?? [];
            return (
              <figure key={p.path} className="overflow-hidden rounded-lg border border-line bg-canvas">
                {shot ? (
                  <a href={shot} target="_blank" rel="noreferrer">
                    <img className="aspect-video w-full border-b border-line object-cover object-top" src={shot} alt={`Screenshot of ${p.path}`} />
                  </a>
                ) : (
                  <div className="flex aspect-video items-center justify-center border-b border-line text-xs text-ink-faint">No screenshot</div>
                )}
                <figcaption className="flex flex-col gap-1 px-3 py-2 text-[12px]">
                  <div className="flex items-center gap-2">
                    <span className="flex-1 truncate font-mono">{p.path}</span>
                    <Badge tone={p.error || errs.length ? "err" : "ok"}>{p.status || "–"}</Badge>
                  </div>
                  {p.error && <div className="text-err">{p.error}</div>}
                  {errs.map((e, i) => (
                    <div key={i} className="font-mono text-[11px] text-err">
                      {e}
                    </div>
                  ))}
                </figcaption>
              </figure>
            );
          })}
        </div>
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-3">
      {html && (
        <a className={buttonClass("secondary", "sm", "self-start")} href={artifactFileUrl(artifact.id, html)} target="_blank" rel="noreferrer">
          <IconExternal size={14} /> Open HTML report
        </a>
      )}
      {c.data.content && <pre className="log">{c.data.content}</pre>}
      {files.length > 0 && (
        <details className="text-[13px]">
          <summary className="cursor-pointer text-ink-muted">{files.length} files</summary>
          <ul className="mt-2 flex flex-col gap-0.5 font-mono text-xs">
            {files.map((f) => (
              <li key={f}>
                <a className="text-accent hover:underline" href={artifactFileUrl(artifact.id, f)} target="_blank" rel="noreferrer">
                  {f}
                </a>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}

export function PlaywrightPanel({ cardId }: { cardId: number }) {
  const arts = useArtifacts(cardId);
  if (arts.isPending) return <Loading what="reports" />;
  if (arts.error) return <ErrorNote error={arts.error} />;
  const report = latestArtifact(arts.data, "playwright_report");
  const smoke = latestArtifact(arts.data, "smoke");
  if (!report && !smoke) return <EmptyNote>No Playwright report or smoke check yet.</EmptyNote>;
  return (
    <div className="flex flex-col gap-5">
      {report && (
        <section className="flex flex-col gap-2">
          <h4 className="text-[13px] font-semibold">
            Playwright <span className="font-normal text-ink-faint">· {timeAgo(report.created_at)}</span>
          </h4>
          <ReportFiles artifact={report} />
        </section>
      )}
      {smoke && (
        <section className="flex flex-col gap-2">
          <h4 className="text-[13px] font-semibold">
            Smoke check <span className="font-normal text-ink-faint">· {timeAgo(smoke.created_at)}</span>
          </h4>
          <ReportFiles artifact={smoke} />
        </section>
      )}
    </div>
  );
}

export function previewUrl(port: number): string {
  return `${location.protocol}//${location.hostname}:${port}/`;
}

export function PreviewPanel({ card }: { card: Card }) {
  if (!(card.preview_port > 0)) return <EmptyNote>No preview running for this card.</EmptyNote>;
  const url = previewUrl(card.preview_port);
  return (
    <a href={url} target="_blank" rel="noreferrer" className={buttonClass("secondary", "sm", "self-start font-mono")}>
      <IconExternal size={14} /> {url}
    </a>
  );
}

const AUTHOR_STYLE: Record<string, string> = {
  question: "border-warn/30 bg-warn-soft",
  answer: "border-line bg-surface",
  note: "border-line bg-canvas",
};

/** closed: the card is done with no open gate, so no agent reads the thread
 * again; the server refuses new messages too. */
export function ThreadPanel({ cardId, compact, closed }: { cardId: number; compact?: boolean; closed?: boolean }) {
  const t = useThread(cardId);
  const qc = useQueryClient();
  const [body, setBody] = useState("");
  const [kind, setKind] = useState<"answer" | "note">("answer");
  const post = useMutation({
    mutationFn: () => unwrap(api.POST("/api/cards/{id}/thread", { params: { path: { id: cardId } }, body: { body, kind } })),
    onSuccess: (m) => {
      setBody("");
      qc.setQueryData(qk.thread(cardId), (l: typeof t.data) => (l && !l.some((x) => x.id === m.id) ? [...l, m] : l));
    },
  });
  return (
    <div className="flex flex-col gap-4">
      {t.isPending ? (
        <Loading what="thread" />
      ) : t.error ? (
        <ErrorNote error={t.error} />
      ) : t.data.length === 0 ? (
        <EmptyNote>No messages. Agents ask questions here; you can leave notes for them too.</EmptyNote>
      ) : (
        <ol className="flex flex-col gap-2.5">
          {t.data.map((m) => (
            <li key={m.id} className={cx("rounded-lg border px-3.5 py-2.5", AUTHOR_STYLE[m.kind] ?? "border-line")}>
              <div className="mb-1 flex items-center gap-2 text-xs">
                <b className="font-semibold text-ink">{m.author}</b>
                <Badge tone={m.kind === "question" ? "warn" : "neutral"}>{m.kind}</Badge>
                <span className="text-ink-faint">{timeAgo(m.at)}</span>
              </div>
              <Markdown source={m.body} />
            </li>
          ))}
        </ol>
      )}
      {closed ? (
        <EmptyNote>This card is done, so no agent reads its thread any more. Open a new card for follow-up work.</EmptyNote>
      ) : (
        <>
          <form
            className="flex flex-col overflow-hidden rounded-lg border border-line bg-surface focus-within:border-accent focus-within:ring-3 focus-within:ring-accent/15"
            onSubmit={(e) => {
              e.preventDefault();
              if (body.trim()) post.mutate();
            }}
          >
            <textarea
              rows={compact ? 2 : 3}
              className="rounded-none border-0 shadow-none focus:ring-0"
              placeholder="Reply to the thread… (⌘↵ to send)"
              value={body}
              onChange={(e) => setBody(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && body.trim()) post.mutate();
              }}
            />
            <div className="flex items-center gap-2 border-t border-line bg-canvas px-2 py-1.5">
              <select
                className="h-7 w-auto border-0 bg-transparent py-0 text-[13px] shadow-none"
                value={kind}
                onChange={(e) => setKind(e.target.value as "answer" | "note")}
                aria-label="Message kind"
              >
                <option value="answer">Answer</option>
                <option value="note">Note</option>
              </select>
              <span className="flex-1" />
              <Button variant="primary" size="xs" type="submit" disabled={!body.trim() || post.isPending}>
                <IconSend size={12} /> Send
              </Button>
            </div>
          </form>
          {post.error && <ErrorText error={post.error} />}
        </>
      )}
    </div>
  );
}
