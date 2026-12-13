import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, errorMessage, unwrap } from "../api/client";
import { qk } from "../api/queries";
import type { NewProject, Project } from "../api/types";
import { Modal } from "./Modal";
import { Button, cx, Field, Switch } from "./ui";

export function NewProjectDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (p: Project) => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [source, setSource] = useState<"url" | "path">("url");
  const [repoUrl, setRepoUrl] = useState("");
  const [path, setPath] = useState("/mnt/source/");
  const [branch, setBranch] = useState("main");
  const [keyPrefix, setKeyPrefix] = useState("");
  const [greenfield, setGreenfield] = useState(false);

  const create = useMutation({
    meta: { toastError: false }, // the dialog shows the error inline
    mutationFn: () => {
      const body: NewProject = { name: name.trim(), default_branch: branch.trim() || undefined, greenfield };
      if (source === "url") body.repo_url = repoUrl.trim();
      else body.source_path = path.trim();
      if (keyPrefix.trim()) body.key_prefix = keyPrefix.trim();
      return unwrap(api.POST("/api/projects", { body }));
    },
    onSuccess: (p) => {
      qc.setQueryData<Project[]>(qk.projects, (l) => (l ? [...l.filter((x) => x.id !== p.id), p] : [p]));
      onCreated(p);
    },
  });

  const pathOk = source === "url" ? repoUrl.trim() !== "" : path.trim().startsWith("/mnt/source/") && path.trim().length > 12;

  return (
    <Modal title="New project" description="The factory clones the repo into its own volume. It never works in your checkout." onClose={onClose}>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate();
        }}
      >
        <Field label="Name">
          <input autoFocus value={name} placeholder="my-app" onChange={(e) => setName(e.target.value)} required />
        </Field>
        <div className="flex flex-col gap-1.5">
          <span className="text-xs font-medium text-ink-muted">Source</span>
          <div className="grid grid-cols-2 gap-1 rounded-lg bg-subtle p-1" role="radiogroup" aria-label="Source">
            {(
              [
                ["url", "Repo URL"],
                ["path", "Mounted path"],
              ] as const
            ).map(([v, l]) => (
              <button
                key={v}
                type="button"
                role="radio"
                aria-checked={source === v}
                onClick={() => setSource(v)}
                className={cx(
                  "h-7 cursor-pointer rounded-md text-[13px] font-medium transition-colors",
                  source === v ? "bg-surface text-ink shadow-card" : "text-ink-muted hover:text-ink",
                )}
              >
                {l}
              </button>
            ))}
          </div>
          {source === "url" ? (
            <input aria-label="Repo URL" className="font-mono" placeholder="git@github.com:you/repo.git" value={repoUrl} onChange={(e) => setRepoUrl(e.target.value)} />
          ) : (
            <input aria-label="Source path" className="font-mono" value={path} onChange={(e) => setPath(e.target.value)} />
          )}
          <span className="text-xs text-ink-faint">
            {source === "url"
              ? "Cloned into the factory's volume; pushes use the deploy key."
              : "A repo bind-mounted under /mnt/source. The factory clones it."}
          </span>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Default branch">
            <input className="font-mono" value={branch} onChange={(e) => setBranch(e.target.value)} />
          </Field>
          <Field label="Card key prefix" hint="Optional, e.g. WEB">
            <input className="font-mono" value={keyPrefix} placeholder="WEB" onChange={(e) => setKeyPrefix(e.target.value)} />
          </Field>
        </div>
        <div className="rounded-lg border border-line p-3">
          <Switch checked={greenfield} onChange={setGreenfield} label={<span className="font-medium text-ink">Greenfield project</span>} />
          <p className="mt-1 pl-10 text-xs text-ink-muted">An empty repo. You start with an idea chat instead of an onboarding scan.</p>
        </div>
        {create.error && <p className="text-[13px] text-err">{errorMessage(create.error)}</p>}
        <div className="flex justify-end gap-2 border-t border-line pt-4">
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" disabled={!name.trim() || !pathOk || create.isPending}>
            {create.isPending ? "Creating…" : "Create project"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
