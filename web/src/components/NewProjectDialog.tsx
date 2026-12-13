import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, errorMessage, unwrap } from "../api/client";
import { qk } from "../api/queries";
import type { NewProject, Project } from "../api/types";
import { Modal } from "./Modal";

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
    <Modal title="New project" onClose={onClose}>
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate();
        }}
      >
        <label className="field">
          <span>Name</span>
          <input autoFocus value={name} onChange={(e) => setName(e.target.value)} required />
        </label>
        <fieldset className="field">
          <legend>Source</legend>
          <label className="check">
            <input type="radio" checked={source === "url"} onChange={() => setSource("url")} /> Repo URL
          </label>
          <label className="check">
            <input type="radio" checked={source === "path"} onChange={() => setSource("path")} /> Mounted path
          </label>
          {source === "url" ? (
            <input
              aria-label="Repo URL"
              placeholder="git@github.com:you/repo.git"
              value={repoUrl}
              onChange={(e) => setRepoUrl(e.target.value)}
            />
          ) : (
            <input aria-label="Source path" value={path} onChange={(e) => setPath(e.target.value)} />
          )}
          <span className="muted small">
            {source === "url"
              ? "The factory clones it into its own volume and pushes with the deploy key."
              : "A repo bind-mounted under /mnt/source. The factory clones it; it never works in your checkout."}
          </span>
        </fieldset>
        <div className="grid2">
          <label className="field">
            <span>Default branch</span>
            <input value={branch} onChange={(e) => setBranch(e.target.value)} />
          </label>
          <label className="field">
            <span>Card key prefix (optional)</span>
            <input value={keyPrefix} placeholder="e.g. WEB" onChange={(e) => setKeyPrefix(e.target.value)} />
          </label>
        </div>
        <label className="check">
          <input type="checkbox" checked={greenfield} onChange={(e) => setGreenfield(e.target.checked)} /> Greenfield (empty repo;
          start with an idea chat)
        </label>
        {create.error && <p className="error-text">{errorMessage(create.error)}</p>}
        <div className="row">
          <button className="primary" type="submit" disabled={!name.trim() || !pathOk || create.isPending}>
            {create.isPending ? "Creating…" : "Create project"}
          </button>
          <button type="button" className="ghost" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
