import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, artifactFileUrl, errorMessage, unwrap } from "../api/client";
import { qk, useArtifact, useArtifacts, useDecideGate, useDiff, useThread } from "../api/queries";
import type { Artifact, Card, Gate } from "../api/types";
import { artifactsOfKind, latestArtifact, parseReview, parseSmoke } from "../lib/artifacts";
import { dateTime, timeAgo } from "../lib/format";
import { DiffView } from "./DiffView";
import { Markdown } from "./Markdown";
import { useToast } from "./Toast";

// Evidence panels shared by the card drawer and the Needs you inbox.

export function Loading({ what }: { what?: string }) {
  return <p className="muted">Loading{what ? ` ${what}` : ""}…</p>;
}

export function ErrorNote({ error }: { error: unknown }) {
  return <p className="error-text">{errorMessage(error)}</p>;
}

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
  if (!plan) return <p className="muted">No plan yet.</p>;
  if (content.isPending) return <Loading what="plan" />;
  if (content.error) return <ErrorNote error={content.error} />;
  const md = content.data.content;

  return (
    <div className="plan">
      <div className="panel-meta muted">
        {plan.name} · {timeAgo(plan.created_at)}
        {editable && draft === null && (
          <button className="small" onClick={() => setDraft(md)}>
            Edit plan
          </button>
        )}
      </div>
      {draft !== null ? (
        <div className="stack">
          <textarea className="mono tall" value={draft} onChange={(e) => setDraft(e.target.value)} />
          <div className="row">
            <button className="primary" disabled={save.isPending} onClick={() => save.mutate(true)}>
              Save and approve
            </button>
            <button disabled={save.isPending} onClick={() => save.mutate(false)}>
              Save
            </button>
            <button className="ghost" onClick={() => setDraft(null)}>
              Cancel
            </button>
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
    <div className="artifact">
      <button className="fold" onClick={() => setShow(!show)} aria-expanded={show}>
        <span className="caret">{show ? "▾" : "▸"}</span>
        {artifact.name || artifact.kind} <span className="muted">· {dateTime(artifact.created_at)}</span>
      </button>
      {show && (c.isPending ? <Loading /> : c.error ? <ErrorNote error={c.error} /> : <pre className="log">{c.data.content || "(empty)"}</pre>)}
    </div>
  );
}

export function CiPanel({ cardId }: { cardId: number }) {
  const arts = useArtifacts(cardId);
  if (arts.isPending) return <Loading what="CI logs" />;
  if (arts.error) return <ErrorNote error={arts.error} />;
  const logs = artifactsOfKind(arts.data, "ci_log");
  if (!logs.length) return <p className="muted">No CI runs yet.</p>;
  return (
    <div className="stack">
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
  if (!rev) return <p className="muted">No review yet.</p>;
  if (c.isPending) return <Loading what="review" />;
  if (c.error) return <ErrorNote error={c.error} />;
  const v = parseReview(c.data.content);
  if (!v) return <pre className="log">{c.data.content}</pre>;
  return (
    <div className="review stack">
      <div className="row">
        <span className={`verdict verdict-${v.verdict}`}>{v.verdict || "no verdict"}</span>
        <span className="muted">{timeAgo(rev.created_at)}</span>
      </div>
      {v.summary && <Markdown source={v.summary} />}
      {v.findings.length > 0 && (
        <>
          <h4>Findings</h4>
          <ul className="findings">
            {v.findings.map((f, i) => (
              <li key={i} className={`sev-${f.severity}`}>
                <span className={`badge sev sev-${f.severity}`}>{f.severity}</span> <b>{f.title}</b>
                <div className="mono muted small">
                  {f.file}
                  {f.line ? `:${f.line}` : ""}
                  {f.ac ? ` · ${f.ac}` : ""}
                </div>
                {f.detail && <div className="finding-detail">{f.detail}</div>}
              </li>
            ))}
          </ul>
        </>
      )}
      {v.ac_results.length > 0 && (
        <>
          <h4>Acceptance criteria</h4>
          <table className="table">
            <tbody>
              {v.ac_results.map((r) => (
                <tr key={r.ac}>
                  <td className="mono">{r.ac}</td>
                  <td>
                    <span className={`badge ac-${r.status}`}>{r.status.replace("_", " ")}</span>
                  </td>
                  <td>{r.evidence}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
    </div>
  );
}

function ReportFiles({ artifact }: { artifact: Artifact }) {
  const c = useArtifact(artifact.id);
  if (c.isPending) return <Loading />;
  if (c.error) return <ErrorNote error={c.error} />;
  const files = c.data.files ?? [];
  const html = files.find((f) => f === "html/index.html") ?? files.find((f) => f.endsWith("index.html"));
  if (artifact.kind === "smoke") {
    const s = parseSmoke(c.data.content);
    if (!s) return <pre className="log">{c.data.content}</pre>;
    return (
      <div className="stack">
        <div className={s.ok ? "ok-text" : "error-text"}>{s.ok ? "Smoke check passed" : "Smoke check failed"}</div>
        <table className="table">
          <thead>
            <tr>
              <th>Path</th>
              <th>Status</th>
              <th>Console errors</th>
              <th>Screenshot</th>
            </tr>
          </thead>
          <tbody>
            {s.pages.map((p) => (
              <tr key={p.path}>
                <td className="mono">{p.path}</td>
                <td>{p.status || "–"}</td>
                <td>
                  {p.error && <div className="error-text">{p.error}</div>}
                  {(p.console_errors ?? []).map((e, i) => (
                    <div key={i} className="mono small">
                      {e}
                    </div>
                  ))}
                  {!p.error && !(p.console_errors ?? []).length && <span className="muted">none</span>}
                </td>
                <td>
                  {p.screenshot && files.includes(p.screenshot) ? (
                    <a href={artifactFileUrl(artifact.id, p.screenshot)} target="_blank" rel="noreferrer">
                      <img className="thumb" src={artifactFileUrl(artifact.id, p.screenshot)} alt={`Screenshot of ${p.path}`} />
                    </a>
                  ) : (
                    <span className="muted">–</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  }
  return (
    <div className="stack">
      {html && (
        <a className="button" href={artifactFileUrl(artifact.id, html)} target="_blank" rel="noreferrer">
          Open HTML report
        </a>
      )}
      {c.data.content && <pre className="log">{c.data.content}</pre>}
      {files.length > 0 && (
        <details>
          <summary>{files.length} files</summary>
          <ul className="mono small">
            {files.map((f) => (
              <li key={f}>
                <a href={artifactFileUrl(artifact.id, f)} target="_blank" rel="noreferrer">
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
  if (!report && !smoke) return <p className="muted">No Playwright report or smoke check yet.</p>;
  return (
    <div className="stack">
      {report && (
        <section>
          <h4>Playwright · {timeAgo(report.created_at)}</h4>
          <ReportFiles artifact={report} />
        </section>
      )}
      {smoke && (
        <section>
          <h4>Smoke check · {timeAgo(smoke.created_at)}</h4>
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
  if (!(card.preview_port > 0)) return <p className="muted">No preview running for this card.</p>;
  const url = previewUrl(card.preview_port);
  return (
    <p>
      Preview:{" "}
      <a href={url} target="_blank" rel="noreferrer" className="mono">
        {url}
      </a>
    </p>
  );
}

export function ThreadPanel({ cardId, compact }: { cardId: number; compact?: boolean }) {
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
    <div className="thread">
      {t.isPending ? (
        <Loading what="thread" />
      ) : t.error ? (
        <ErrorNote error={t.error} />
      ) : t.data.length === 0 ? (
        <p className="muted">No messages.</p>
      ) : (
        <ol className="messages">
          {t.data.map((m) => (
            <li key={m.id} className={`msg msg-${m.kind}`}>
              <div className="msg-head">
                <b>{m.author}</b> <span className="badge">{m.kind}</span> <span className="muted">{timeAgo(m.at)}</span>
              </div>
              <Markdown source={m.body} />
            </li>
          ))}
        </ol>
      )}
      <form
        className="reply"
        onSubmit={(e) => {
          e.preventDefault();
          if (body.trim()) post.mutate();
        }}
      >
        <textarea
          rows={compact ? 2 : 3}
          placeholder="Reply to the thread…"
          value={body}
          onChange={(e) => setBody(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && body.trim()) post.mutate();
          }}
        />
        <div className="row">
          <select value={kind} onChange={(e) => setKind(e.target.value as "answer" | "note")} aria-label="Message kind">
            <option value="answer">answer</option>
            <option value="note">note</option>
          </select>
          <button className="primary" type="submit" disabled={!body.trim() || post.isPending}>
            Send
          </button>
        </div>
      </form>
    </div>
  );
}
