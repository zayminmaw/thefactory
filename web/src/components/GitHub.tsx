// GitHub: the token (Agents and settings), the project's remote and merging
// (Project setup) and the card's pull request (card drawer). docs/github.md.
import { useState, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk, useCardPR, useGitHubToken, usePatchProject, useRemote } from "../api/queries";
import type { Card, Project, RemoteCheck } from "../api/types";
import { IconAlert, IconExternal } from "./icons";
import { Modal } from "./Modal";
import { Badge, Button, buttonClass, Callout, ErrorNote, ErrorText, Facts, Field, Loading, Panel, Switch } from "./ui";
import { useToast } from "./Toast";

const TOKEN_URL = "https://github.com/settings/personal-access-tokens/new";

/** The factory-wide GitHub token, on Agents and settings. */
export function GitHubTokenPanel() {
  const qc = useQueryClient();
  const toast = useToast();
  const status = useGitHubToken();
  const [token, setToken] = useState("");
  const [replacing, setReplacing] = useState(false);
  const save = useMutation({
    mutationFn: () => unwrap(api.PUT("/api/github/token", { body: { token } })),
    onSuccess: (st) => {
      setToken("");
      setReplacing(false);
      qc.setQueryData(qk.githubToken, st);
      qc.invalidateQueries({ queryKey: qk.remoteAll });
      toast(`GitHub token saved for ${st.login}`, "ok");
    },
  });
  const clear = useMutation({
    mutationFn: () => unwrap(api.DELETE("/api/github/token")),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: qk.githubToken });
      qc.invalidateQueries({ queryKey: qk.remoteAll });
      toast("GitHub token removed", "ok");
    },
  });
  const st = status.data;
  // A working token folds the how-to and the form behind "Replace token".
  const showForm = !st?.set || !!st.error || replacing;
  return (
    <Panel
      title="GitHub"
      description="One fine-grained token lets the factory push to GitHub, open a pull request for every card, and merge the ones you allow. Only the git service can read it; the board never shows it again."
    >
      {status.isPending ? (
        <Loading />
      ) : status.error ? (
        <ErrorNote error={status.error} />
      ) : (
        <div className="flex flex-col gap-4">
          {st?.set && (
            <div className="flex flex-wrap items-center gap-3">
              {st.error ? <Badge tone="err">Not working</Badge> : <Badge tone="ok">Connected</Badge>}
              <span className="text-[13px]">
                {st.login ? (
                  <>
                    Signed in as <b className="font-semibold">{st.login}</b>
                  </>
                ) : (
                  "Token stored"
                )}
                {st.expires ? <span className="text-ink-muted"> · expires {st.expires}</span> : <span className="text-ink-muted"> · no expiry</span>}
              </span>
              <span className="flex-1" />
              {!showForm && (
                <Button size="xs" variant="ghost" onClick={() => setReplacing(true)}>
                  Replace token
                </Button>
              )}
              <Button
                size="xs"
                variant="danger-ghost"
                disabled={clear.isPending}
                onClick={() => confirm("Remove the GitHub token? Pushes to GitHub, pull requests and merges stop until you add one again.") && clear.mutate()}
              >
                Remove token
              </Button>
            </div>
          )}
          {st?.error && <ErrorText error={st.error} />}
          {showForm && (
            <>
              <ol className="list-decimal space-y-1 pl-5 text-[13px] text-ink-muted">
                <li>
                  <a className="text-accent underline" href={TOKEN_URL} target="_blank" rel="noreferrer">
                    Create a fine-grained token
                  </a>{" "}
                  with access to only the repositories the factory works on.
                </li>
                <li>
                  Repository permissions: <b>Contents</b> read and write, <b>Pull requests</b> read and write, <b>Commit statuses</b> read. GitHub adds{" "}
                  <b>Metadata</b> read itself.
                </li>
                <li>Paste it here and save.</li>
              </ol>
              <form
                className="flex items-end gap-2"
                onSubmit={(e) => {
                  e.preventDefault();
                  if (token.trim()) save.mutate();
                }}
              >
                <Field label={st?.set ? "Replace token" : "Token"} className="flex-1">
                  <input
                    type="password"
                    autoComplete="off"
                    spellCheck={false}
                    placeholder="github_pat_…"
                    value={token}
                    onChange={(e) => setToken(e.target.value)}
                  />
                </Field>
                <Button type="submit" variant="primary" size="md" disabled={!token.trim() || save.isPending}>
                  {save.isPending ? "Checking…" : "Save"}
                </Button>
                {replacing && (
                  <Button
                    variant="ghost"
                    size="md"
                    onClick={() => {
                      setReplacing(false);
                      setToken("");
                    }}
                  >
                    Cancel
                  </Button>
                )}
              </form>
              {save.error && <ErrorText error={save.error} />}
            </>
          )}
        </div>
      )}
    </Panel>
  );
}

/** Where the project pushes, and connecting it to GitHub. */
export function RemotePanel({ project }: { project: Project }) {
  const pid = project.id;
  const toast = useToast();
  const remote = useRemote(pid);
  const [url, setUrl] = useState<string | null>(null);
  const [check, setCheck] = useState<RemoteCheck | null>(null);
  const r = remote.data;
  const target = url ?? r?.connect_url ?? "";
  const test = useMutation({
    mutationFn: () => unwrap(api.POST("/api/projects/{id}/remote/test", { params: { path: { id: pid } }, body: { url: target } })),
    onSuccess: setCheck,
    onMutate: () => setCheck(null),
  });
  const connect = usePatchProject(pid, {
    onSuccess: (proj) => {
      setCheck(null);
      setUrl(null);
      toast(proj.repo_url ? `Connected to ${proj.repo_url}` : "Pushes go to the source folder again", "ok");
    },
  });
  return (
    <Panel title="Remote" description="Where the factory fetches from and pushes card branches to.">
      {remote.isPending ? (
        <Loading />
      ) : remote.error ? (
        <ErrorNote error={remote.error} />
      ) : (
        r && (
          <div className="flex flex-col gap-3">
            <Facts
              items={[
                [
                  "Pushes go to",
                  <span className="font-mono text-xs break-all">
                    {r.upstream}
                    {r.kind === "folder" && <span className="ml-2 font-sans text-ink-muted">(your local folder, not its remote)</span>}
                  </span>,
                ],
                ...(r.origin_url ? ([["Folder's origin", <span className="font-mono text-xs break-all">{r.origin_url}</span>]] as [string, ReactNode][]) : []),
                [
                  "GitHub token",
                  r.token.set && !r.token.error ? (
                    <span className="text-[13px]">{r.token.login}</span>
                  ) : (
                    <span className="text-[13px] text-warn">{r.token.set ? "not working" : "none"}: add one on Agents and settings</span>
                  ),
                ],
              ]}
            />
            {r.kind === "folder" && (
              <>
                <p className="text-[13px] text-ink-muted">
                  Connect the project to GitHub and the factory fetches from it and pushes card branches there, and opens a pull request for each. Cards and
                  history stay. Your folder is not touched again.
                </p>
                <div className="flex items-end gap-2">
                  <Field label="Repository URL" className="flex-1">
                    <input value={target} placeholder="https://github.com/owner/repo.git" onChange={(e) => setUrl(e.target.value)} spellCheck={false} />
                  </Field>
                  <Button size="md" onClick={() => test.mutate()} disabled={!target.trim() || test.isPending}>
                    {test.isPending ? "Testing…" : "Test"}
                  </Button>
                  <Button variant="primary" size="md" onClick={() => connect.mutate({ repo_url: target })} disabled={!check?.can_push || connect.isPending}>
                    Connect
                  </Button>
                </div>
              </>
            )}
            {r.kind !== "folder" && project.source_path && (
              <div>
                <Button
                  size="xs"
                  variant="ghost"
                  disabled={connect.isPending}
                  onClick={() => confirm("Push to the source folder again instead of the remote?") && connect.mutate({ repo_url: "" })}
                >
                  Go back to the source folder
                </Button>
              </div>
            )}
            {check && (
              <Callout tone={check.can_push ? "ok" : "warn"}>
                {check.detail}
                {check.default_branch && check.default_branch !== project.default_branch && (
                  <>
                    . Its default branch is <span className="font-mono">{check.default_branch}</span>; the project uses{" "}
                    <span className="font-mono">{project.default_branch}</span>.
                  </>
                )}
              </Callout>
            )}
            {test.error && <ErrorText error={test.error} />}
            {connect.error && <ErrorText error={connect.error} />}
          </div>
        )
      )}
    </Panel>
  );
}

/** Auto-merge for low tier, dark factory mode, and what PR feedback does. */
export function MergingPanel({ project }: { project: Project }) {
  const pid = project.id;
  const toast = useToast();
  const remote = useRemote(pid);
  const [confirmDark, setConfirmDark] = useState(false);
  const patch = usePatchProject(pid, {
    onSuccess: (_p, body) => {
      if (body.dark_factory !== undefined) toast(body.dark_factory ? "Dark factory mode is on" : "Dark factory mode is off", body.dark_factory ? "info" : "ok");
      if (body.pr_feedback !== undefined)
        toast(body.pr_feedback === "auto" ? "New PR feedback now reworks cards automatically" : "New PR feedback now waits for you in Needs you", "ok");
    },
  });
  const s = project.settings;
  // Until the factory can merge, the switches only turn off (the server
  // refuses to turn them on): on, they would skip your approvals and still
  // merge nothing.
  const blocked = !!remote.data && !remote.data.can_merge;
  const whyBlocked = blocked ? `The factory cannot merge yet: ${remote.data?.cant_merge}` : undefined;
  return (
    <Panel
      title="Merging"
      description="Which pull requests the factory merges itself, once GitHub's checks pass, and what it does with feedback on them. The method comes from factory.yaml (merge.method, default squash)."
    >
      <div className="flex flex-col gap-4">
        {blocked && (
          <Callout tone="warn" icon={<IconAlert />}>
            {whyBlocked}.
            {(s.auto_merge_low || s.dark_factory) && " Until then nothing is merged, so turn these off or connect the remote."}
          </Callout>
        )}
        <div>
          <Switch
            checked={s.auto_merge_low}
            onChange={(v) => patch.mutate({ auto_merge_low: v })}
            disabled={blocked && !s.auto_merge_low}
            title={whyBlocked}
            label={
              <>
                <b className="font-semibold text-ink">Auto-merge low-risk cards.</b> Medium and high still wait for you to merge.
              </>
            }
          />
        </div>
        <div className="flex flex-col gap-1">
          <Switch
            checked={s.pr_feedback === "auto"}
            onChange={(v) => patch.mutate({ pr_feedback: v ? "auto" : "ask" })}
            label={
              <>
                <b className="font-semibold text-ink">Rework cards on pull request feedback automatically.</b> Off: new reviews and comments wait for
                you in Needs you.
              </>
            }
          />
          <p className="pl-11 text-xs text-ink-muted">
            On, any review or comment on a factory pull request (yours, a teammate's or a bot's) sends the card back to Building with the feedback, at most
            three times per card; then it asks you. Anyone who can comment on the repository can then make agents run.
          </p>
        </div>
        <div className="flex flex-col gap-2 rounded-lg border border-line p-3">
          <div className="flex items-center gap-3">
            <Switch
              checked={s.dark_factory}
              onChange={(v) => (v ? setConfirmDark(true) : patch.mutate({ dark_factory: false }))}
              disabled={blocked && !s.dark_factory}
              title={whyBlocked}
              label={<b className="font-semibold text-ink">Dark factory mode</b>}
            />
            {s.dark_factory && <Badge tone="warn">On</Badge>}
            <Badge tone="err">Not recommended</Badge>
          </div>
          <p className="text-xs text-ink-muted">
            No plan or push approvals, and the factory merges every pull request, at every risk tier. Questions from the Spec Checker, Test Author, Implementer
            and Fixer go to the Answerer (a strong-tier model). Planner questions, memory proposals, review deadlocks and failures still come to you.
          </p>
        </div>
        {patch.error && <ErrorText error={patch.error} />}
      </div>
      {confirmDark && (
        <Modal title="Turn on dark factory mode?" onClose={() => setConfirmDark(false)}>
          <div className="flex flex-col gap-4 text-[13px]">
            <Callout tone="err" icon={<IconAlert />}>
              <b className="font-semibold">We don't recommend it.</b> Nobody reviews a change before it reaches{" "}
              <span className="font-mono">{project.default_branch}</span>, including high-risk ones: auth, payments, data migrations, dependencies and
              infrastructure.
            </Callout>
            <ul className="list-disc space-y-1 pl-5 text-ink-muted">
              <li>High-risk plans start Building without your approval.</li>
              <li>Medium- and high-risk changes are pushed without your approval.</li>
              <li>The factory merges every pull request once GitHub's checks pass.</li>
              <li>A model answers most agent questions in your place.</li>
            </ul>
            <p className="text-ink-muted">Branch protection on GitHub still applies: a required review stops the merge and the card comes to Needs you.</p>
            <div className="flex justify-end gap-2">
              <Button onClick={() => setConfirmDark(false)}>Keep it off</Button>
              <Button
                variant="danger"
                disabled={patch.isPending}
                onClick={() => patch.mutate({ dark_factory: true }, { onSuccess: () => setConfirmDark(false) })}
              >
                Turn on dark factory mode
              </Button>
            </div>
          </div>
        </Modal>
      )}
    </Panel>
  );
}

/** The card's PR link (from the card itself), or a button that opens GitHub's pre-filled PR form. Render it for pushed cards. */
export function CardPRLink({ card }: { card: Card }) {
  const link = useCardPR(card.id, card.pushed_sha, card.pr_number === 0);
  if (card.pr_number > 0) {
    return (
      <span className="inline-flex flex-wrap items-center gap-2 text-[13px]">
        <a href={card.pr_url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-accent underline">
          #{card.pr_number} <IconExternal size={12} />
        </a>
        {card.merged ? <Badge tone="ok">merged</Badge> : card.auto_merge ? <Badge tone="info">the factory merges it</Badge> : <Badge>you merge it</Badge>}
      </span>
    );
  }
  if (!link.data) return null;
  if (link.data.compare_url) {
    return (
      <a href={link.data.compare_url} target="_blank" rel="noreferrer" className={buttonClass("secondary", "xs")}>
        Open pull request <IconExternal size={12} />
      </a>
    );
  }
  return <span className="text-[13px] text-ink-faint">none (the remote is not on GitHub)</span>;
}
