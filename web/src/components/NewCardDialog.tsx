import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, errorMessage, unwrap } from "../api/client";
import { qk } from "../api/queries";
import type { ACInput, Card, CardType } from "../api/types";
import { CARD_TYPES, parseLabels } from "../lib/cardForm";
import { ACEditor } from "./CardEditor";
import { Modal } from "./Modal";
import { Button, Field } from "./ui";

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
    <Modal title="New card" description="Cards start in To do. Drag one to Ready to run the spec check." onClose={onClose} wide>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (title.trim()) create.mutate();
        }}
      >
        <Field label="Title">
          <input autoFocus value={title} placeholder="What should change?" onChange={(e) => setTitle(e.target.value)} required />
        </Field>
        <Field label="Description" hint="Markdown. Say who it's for and why it matters.">
          <textarea rows={4} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Type">
            <select value={type} onChange={(e) => setType(e.target.value as CardType)}>
              {CARD_TYPES.map((t) => (
                <option key={t}>{t}</option>
              ))}
            </select>
          </Field>
          <Field label="Labels">
            <input value={labels} placeholder="comma, separated" onChange={(e) => setLabels(e.target.value)} />
          </Field>
        </div>
        <ACEditor acs={acs} onChange={setAcs} />
        {create.error && <p className="text-[13px] text-err">{errorMessage(create.error)}</p>}
        <div className="flex justify-end gap-2 border-t border-line pt-4">
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" disabled={!title.trim() || create.isPending}>
            Create card
          </Button>
        </div>
      </form>
    </Modal>
  );
}
