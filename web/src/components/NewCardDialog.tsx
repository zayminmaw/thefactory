import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, errorMessage, unwrap } from "../api/client";
import { qk } from "../api/queries";
import type { ACInput, Card, CardType } from "../api/types";
import { CARD_TYPES, parseLabels } from "../lib/cardForm";
import { ACLines } from "./CardEditor";
import { Modal } from "./Modal";

export function NewCardDialog({ projectId, onClose }: { projectId: number; onClose: () => void }) {
  const qc = useQueryClient();
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [type, setType] = useState<CardType>("feature");
  const [labels, setLabels] = useState("");
  const [acs, setAcs] = useState<ACInput[]>([{ given: "", when: "", then: "" }]);

  const create = useMutation({
    meta: { toastError: false }, // the dialog shows the error inline
    mutationFn: () =>
      unwrap(
        api.POST("/api/projects/{id}/cards", {
          params: { path: { id: projectId } },
          body: {
            title: title.trim(),
            description,
            type,
            labels: parseLabels(labels),
            acceptance_criteria: acs.filter((a) => a.given.trim() || a.when.trim() || a.then.trim()),
          },
        }),
      ),
    onSuccess: (c) => {
      qc.setQueryData<Card[]>(qk.cards(projectId), (l) => (l ? [...l.filter((x) => x.id !== c.id), c] : l));
      onClose();
    },
  });

  return (
    <Modal title="New card" onClose={onClose} wide>
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault();
          if (title.trim()) create.mutate();
        }}
      >
        <label className="field">
          <span>Title</span>
          <input autoFocus value={title} onChange={(e) => setTitle(e.target.value)} required />
        </label>
        <label className="field">
          <span>Description</span>
          <textarea rows={5} value={description} onChange={(e) => setDescription(e.target.value)} />
        </label>
        <div className="grid2">
          <label className="field">
            <span>Type</span>
            <select value={type} onChange={(e) => setType(e.target.value as CardType)}>
              {CARD_TYPES.map((t) => (
                <option key={t}>{t}</option>
              ))}
            </select>
          </label>
          <label className="field">
            <span>Labels</span>
            <input value={labels} placeholder="comma, separated" onChange={(e) => setLabels(e.target.value)} />
          </label>
        </div>
        <div className="field">
          <span>Acceptance criteria</span>
          {acs.map((a, i) => (
            <div key={i} className="ac">
              <ACLines ac={a} onChange={(k, v) => setAcs(acs.map((x, j) => (j === i ? { ...x, [k]: v } : x)))} />
            </div>
          ))}
          <button type="button" className="small" onClick={() => setAcs([...acs, { given: "", when: "", then: "" }])}>
            Add criterion
          </button>
        </div>
        {create.error && <p className="error-text">{errorMessage(create.error)}</p>}
        <div className="row">
          <button className="primary" type="submit" disabled={!title.trim() || create.isPending}>
            Create in To do
          </button>
          <button type="button" className="ghost" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
