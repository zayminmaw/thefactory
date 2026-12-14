import { useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk } from "../api/queries";
import type { ACInput, Card, CardType } from "../api/types";
import { CARD_TYPES, parseLabels } from "../lib/cardForm";
import { ACEditor } from "./CardEditor";
import { Modal } from "./Modal";
import { ImagesField, Thumb, uploadCardImage, useImageIntake, usePasteImages } from "./Attachments";
import { useToast } from "./Toast";
import { Button, ErrorNote, Field } from "./ui";

export function NewCardDialog({ projectId, onClose }: { projectId: number; onClose: () => void }) {
  const qc = useQueryClient();
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [type, setType] = useState<CardType>("feature");
  const [labels, setLabels] = useState("");
  const [acs, setAcs] = useState<ACInput[]>([{ given: "", when: "", then: "" }]);
  // Images wait here until the card exists, then upload to it.
  const [images, setImages] = useState<{ file: File; url: string }[]>([]);
  const toast = useToast();
  const intake = useImageIntake((files) => setImages((cur) => [...cur, ...files.map((file) => ({ file, url: URL.createObjectURL(file) }))]));
  usePasteImages(intake.take);
  const urls = useRef(images);
  urls.current = images;
  useEffect(() => () => urls.current.forEach((i) => URL.revokeObjectURL(i.url)), []);

  const create = useMutation({
    meta: { toastError: false }, // the dialog shows the error inline
    mutationFn: async () => {
      const card = await unwrap(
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
      );
      // The card exists now: an image that fails is reported, not a reason to fail the create.
      const failed: string[] = [];
      for (const i of images) await uploadCardImage(card.id, i.file).catch(() => failed.push(i.file.name || "image"));
      if (failed.length) toast(`${card.key} was created, but these images did not upload: ${failed.join(", ")}`, "error");
      return card;
    },
    onSuccess: (c) => {
      qc.invalidateQueries({ queryKey: qk.attachments(c.id) });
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
        <ImagesField onFiles={intake.take} hint="Drop them here or paste them (⌘V) anywhere in this dialog.">
          {images.map((i) => (
            <Thumb
              key={i.url}
              src={i.url}
              name={i.file.name}
              onRemove={() => {
                URL.revokeObjectURL(i.url);
                setImages((cur) => cur.filter((x) => x !== i));
              }}
            />
          ))}
        </ImagesField>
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
        {create.error && <ErrorNote error={create.error} />}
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
