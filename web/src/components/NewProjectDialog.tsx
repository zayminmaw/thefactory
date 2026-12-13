import { useMemo, useState } from "react";
import { Link } from "react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk, useSources } from "../api/queries";
import type { NewProject, Project, Source } from "../api/types";
import { IconArrowRight, IconBranch, IconFolder, IconSearch } from "./icons";
import { Modal } from "./Modal";
import { Badge, Button, cx, ErrorNote, Field, Loading, Switch } from "./ui";

/**
 * New project, like opening a folder in an editor: pick a repo from the mounted
 * source folder and go. Name, branch and key prefix come from the repo (the
 * server fills any left blank); a repo URL is the secondary path.
 */
export function NewProjectDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (p: Project) => void }) {
  const [mode, setMode] = useState<"pick" | "url">("pick");
  const qc = useQueryClient();
  const create = useMutation({
    meta: { toastError: false }, // shown inline
    mutationFn: (body: NewProject) => unwrap(api.POST("/api/projects", { body })),
    onSuccess: (p) => {
      qc.setQueryData<Project[]>(qk.projects, (l) => (l ? [...l.filter((x) => x.id !== p.id), p] : [p]));
      qc.invalidateQueries({ queryKey: qk.sources });
      onCreated(p);
    },
  });
  const swap = (m: "pick" | "url") => {
    create.reset();
    setMode(m);
  };
  return mode === "pick" ? (
    <Modal title="Open a project" description="Pick a repo from your folder. The factory clones it into its own volume and never works in your checkout." onClose={onClose}>
      <PickRepo create={create} onUrl={() => swap("url")} onClose={onClose} />
    </Modal>
  ) : (
    <Modal title="Clone from a URL" description="The factory clones the repo into its own volume. Pushes use the deploy key from Project setup." onClose={onClose}>
      <CloneUrl create={create} onPick={() => swap("pick")} onClose={onClose} />
    </Modal>
  );
}

type Create = ReturnType<typeof useMutation<Project, Error, NewProject>>;

function PickRepo({ create, onUrl, onClose }: { create: Create; onUrl: () => void; onClose: () => void }) {
  const sources = useSources();
  const [q, setQ] = useState("");
  const [picked, setPicked] = useState<string | null>(null);
  // Options belong to the repo they were typed for: the default selection
  // follows the search, and must not carry one repo's name to another.
  const [edited, setEdited] = useState<{ path: string; opts: Options } | null>(null);
  const list = useMemo(() => sources.data?.sources ?? [], [sources.data]);
  const shown = list.filter((s) => (s.rel + " " + s.name).toLowerCase().includes(q.trim().toLowerCase()));
  // Pre-select the first shown repo that is not a project yet. A repo the
  // search hides is never selected, so Enter can't create a project for it.
  const sel = picked === null ? shown.find((s) => s.project_id == null) : shown.find((s) => s.path === picked);
  const opts = edited && edited.path === sel?.path ? edited.opts : NO_OPTIONS;
  const setOpts = (o: Options) => sel && setEdited({ path: sel.path, opts: o });
  const go = (s: Source | undefined) =>
    s && s.project_id == null && !create.isPending && create.mutate({ source_path: s.path, ...(edited?.path === s.path ? withOptions(edited.opts) : {}) });

  if (sources.isPending) return <Loading what="repos" />;
  if (sources.error) return <ErrorNote error={sources.error} />;

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        go(sel);
      }}
    >
      {list.length === 0 ? (
        <NoRepos root={sources.data.root} />
      ) : (
        <div className="flex flex-col gap-2">
          {list.length > 5 && (
            <label className="relative">
              <IconSearch className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-ink-faint" />
              <input autoFocus className="pl-9" placeholder={`Search ${list.length} repos`} value={q} onChange={(e) => setQ(e.target.value)} aria-label="Search repos" />
            </label>
          )}
          <div role="radiogroup" aria-label="Repo" className="flex max-h-72 flex-col gap-1 overflow-y-auto rounded-lg border border-line bg-canvas p-1">
            {shown.map((s) => (
              <RepoRow
                key={s.path}
                s={s}
                selected={sel?.path === s.path}
                onSelect={() => {
                  setPicked(s.path);
                  setEdited(null);
                  create.reset();
                }}
                onOpen={() => go(s)}
                onClose={onClose}
              />
            ))}
            {shown.length === 0 && <p className="px-3 py-6 text-center text-[13px] text-ink-faint">No repo matches “{q}”.</p>}
          </div>
          <p className="text-xs text-ink-faint">
            Showing git repos in your FACTORY_SOURCE folder. From a terminal, run <code className="font-mono text-ink-muted">factory add .</code> inside one.
          </p>
        </div>
      )}

      {sel && sel.project_id == null && <OptionsEditor key={sel.path} opts={opts} onChange={setOpts} suggest={sel} />}
      {create.error && <ErrorNote error={create.error} />}

      <div className="flex items-center gap-2 border-t border-line pt-4">
        <Button variant="ghost" onClick={onUrl}>
          Clone from a URL instead
        </Button>
        <span className="flex-1" />
        <Button variant="ghost" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="primary" type="submit" disabled={!sel || sel.project_id != null || create.isPending}>
          {create.isPending ? "Opening…" : "Open project"}
        </Button>
      </div>
    </form>
  );
}

function RepoRow({ s, selected, onSelect, onOpen, onClose }: { s: Source; selected: boolean; onSelect: () => void; onOpen: () => void; onClose: () => void }) {
  const added = s.project_id != null;
  return (
    <div
      role="radio"
      aria-checked={selected}
      aria-disabled={added}
      tabIndex={added ? -1 : 0}
      onClick={() => !added && onSelect()}
      onDoubleClick={() => !added && onOpen()}
      onKeyDown={(e) => {
        if (added) return;
        if (e.key === " ") {
          e.preventDefault();
          onSelect();
        }
      }}
      className={cx(
        "flex items-center gap-3 rounded-md border px-3 py-2 text-left transition-colors",
        added ? "border-transparent opacity-60" : "cursor-pointer",
        selected ? "border-accent/50 bg-accent-soft" : !added && "border-transparent hover:bg-subtle",
      )}
    >
      <IconFolder className={cx("shrink-0", selected ? "text-accent" : "text-ink-faint")} />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[13px] font-medium text-ink">{s.name}</span>
        {s.rel !== s.name && <span className="block truncate font-mono text-[11px] text-ink-faint">{s.rel}</span>}
      </span>
      {s.empty ? (
        <Badge tone="info" title="No commits yet: you start with an idea chat">
          empty
        </Badge>
      ) : (
        s.has_config && (
          <Badge tone="ok" title="Has .factory/factory.yaml, so there is no onboarding scan">
            set up
          </Badge>
        )
      )}
      {!s.empty && (
        <span className="flex shrink-0 items-center gap-1 font-mono text-[11px] text-ink-muted" title={`Cards start from ${s.branch}`}>
          <IconBranch size={12} /> {s.branch}
        </span>
      )}
      {added && (
        <Link to={`/p/${s.project_id}`} onClick={onClose} className="flex shrink-0 items-center gap-1 text-xs font-medium text-accent hover:underline">
          Open <IconArrowRight size={12} />
        </Link>
      )}
    </div>
  );
}

function NoRepos({ root }: { root: string }) {
  return (
    <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed border-line px-6 py-8 text-center">
      <IconFolder size={22} className="text-ink-faint" />
      <p className="text-[13px] font-medium text-ink">No repos in your folder yet</p>
      <p className="max-w-sm text-xs text-ink-muted">
        The factory sees the folder mounted at <code className="font-mono">{root}</code>. Put repos in <code className="font-mono">./sources</code>, or set{" "}
        <code className="font-mono">FACTORY_SOURCE=~/code</code> in <code className="font-mono">.env</code> and run <code className="font-mono">docker compose up -d</code>.
      </p>
    </div>
  );
}

function CloneUrl({ create, onPick, onClose }: { create: Create; onPick: () => void; onClose: () => void }) {
  const [url, setUrl] = useState("");
  const [greenfield, setGreenfield] = useState(false);
  const [opts, setOpts] = useState<Options>(NO_OPTIONS);
  const guess = url.trim().replace(/\/+$/, "").split(/[/:]/).pop()?.replace(/\.git$/, "") ?? "";
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        create.mutate({ repo_url: url.trim(), greenfield, ...withOptions(opts) });
      }}
    >
      <Field label="Repo URL" hint="SSH or HTTPS. Pushes use the deploy key.">
        <input autoFocus className="font-mono" placeholder="git@github.com:you/repo.git" value={url} onChange={(e) => setUrl(e.target.value)} />
      </Field>
      <OptionsEditor opts={opts} onChange={setOpts} suggest={{ name: projectName(guess), branch: "main", key_prefix: keyPrefix(projectName(guess)) }} />
      <div className="rounded-lg border border-line p-3">
        <Switch checked={greenfield} onChange={setGreenfield} label={<span className="font-medium text-ink">Empty repo</span>} />
        <p className="mt-1 pl-10 text-xs text-ink-muted">You start with an idea chat instead of an onboarding scan.</p>
      </div>
      {create.error && <ErrorNote error={create.error} />}
      <div className="flex items-center gap-2 border-t border-line pt-4">
        <Button variant="ghost" onClick={onPick}>
          Pick a repo from your folder
        </Button>
        <span className="flex-1" />
        <Button variant="ghost" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="primary" type="submit" disabled={!url.trim() || create.isPending}>
          {create.isPending ? "Cloning…" : "Clone project"}
        </Button>
      </div>
    </form>
  );
}

// ---- options: blank means "use the suggestion", which the server also derives.

interface Options {
  name: string;
  key_prefix: string;
  default_branch: string;
}
const NO_OPTIONS: Options = { name: "", key_prefix: "", default_branch: "" };

function withOptions(o: Options): Partial<NewProject> {
  const out: Partial<NewProject> = {};
  if (o.name.trim()) out.name = o.name.trim();
  if (o.key_prefix.trim()) out.key_prefix = o.key_prefix.trim();
  if (o.default_branch.trim()) out.default_branch = o.default_branch.trim();
  return out;
}

function OptionsEditor({ opts, onChange, suggest }: { opts: Options; onChange: (o: Options) => void; suggest: { name: string; branch: string; key_prefix: string } }) {
  const [open, setOpen] = useState(false);
  const set = (k: keyof Options) => (e: React.ChangeEvent<HTMLInputElement>) => onChange({ ...opts, [k]: e.target.value });
  const name = opts.name.trim() || suggest.name || "–";
  const prefix = (opts.key_prefix.trim() || suggest.key_prefix).toUpperCase();
  const branch = opts.default_branch.trim() || suggest.branch;
  if (!open)
    return (
      <div className="flex items-center gap-2 text-xs text-ink-muted">
        <span>
          Project <b className="font-medium text-ink">{name}</b> · cards <b className="font-mono font-medium text-ink">{prefix}-1</b> · from{" "}
          <b className="font-mono font-medium text-ink">{branch}</b>
        </span>
        <button type="button" className="cursor-pointer font-medium text-accent hover:underline" onClick={() => setOpen(true)}>
          Change
        </button>
      </div>
    );
  return (
    <div className="grid grid-cols-3 gap-3">
      <Field label="Name">
        <input value={opts.name} placeholder={suggest.name} onChange={set("name")} />
      </Field>
      <Field label="Card key prefix">
        <input className="font-mono uppercase" value={opts.key_prefix} placeholder={suggest.key_prefix} onChange={set("key_prefix")} />
      </Field>
      <Field label="Default branch">
        <input className="font-mono" value={opts.default_branch} placeholder={suggest.branch} onChange={set("default_branch")} />
      </Field>
    </div>
  );
}

// Mirrors the server's defaults (engine/sources.go) for the URL form's preview.
function projectName(folder: string): string {
  return folder
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, "-")
    .replace(/^[-._]+|[-._]+$/g, "")
    .slice(0, 63);
}

function keyPrefix(name: string): string {
  return name.replace(/[^a-zA-Z]/g, "").toUpperCase().slice(0, 4) || "FAC";
}
