import { useEffect, useRef, useState, type DragEvent, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk, useCardAttachments } from "../api/queries";
import { attachmentUrl, fileBase64, IMAGE_ACCEPT, pickImages } from "../lib/images";
import { addPasteTarget, handlePaste } from "../lib/paste";
import { IconImage, IconX } from "./icons";
import { useToast } from "./Toast";
import { Button, cx, IconButton } from "./ui";

/** Uploads one image to a card. */
export async function uploadCardImage(cardId: number, f: File) {
  return unwrap(
    api.POST("/api/cards/{id}/attachments", { params: { path: { id: cardId } }, body: { name: f.name, data: await fileBase64(f) } }),
  );
}

/** Uploads one image for the next idea chat message. */
export async function uploadIdeaImage(projectId: number, f: File) {
  return unwrap(
    api.POST("/api/projects/{id}/attachments", { params: { path: { id: projectId } }, body: { name: f.name, data: await fileBase64(f) } }),
  );
}

/**
 * Filters files to images the server takes, toasting about the rest, and
 * hands the good ones on. Shared by the pickers, drop zones and
 * usePasteImages.
 */
export function useImageIntake(onImages: (files: File[]) => void) {
  const toast = useToast();
  const take = (files: Iterable<File>) => {
    const { images, rejected } = pickImages(files);
    if (rejected) toast(rejected, "error");
    if (images.length) onImages(images);
  };
  return {
    take,
  };
}

/**
 * While the calling screen is open, Cmd+V of images anywhere on the page
 * hands them to take (the newest open screen wins; text pastes are left to
 * the focused field).
 */
export function usePasteImages(take: (files: File[]) => void) {
  const ref = useRef(take);
  useEffect(() => {
    ref.current = take;
  });
  useEffect(() => {
    const removeTarget = addPasteTarget({ take: (files) => ref.current(files) });
    if (!listening++) document.addEventListener("paste", handlePaste);
    return () => {
      removeTarget();
      if (!--listening) document.removeEventListener("paste", handlePaste);
    };
  }, []);
}

let listening = 0;

/** A drop target for image files. */
export function ImageDrop({ onFiles, className, children }: { onFiles: (files: File[]) => void; className?: string; children: ReactNode }) {
  const [over, setOver] = useState(false);
  const hasFiles = (e: DragEvent) => Array.from(e.dataTransfer.types).includes("Files");
  return (
    <div
      className={cx(className, over && "ring-2 ring-accent/40")}
      onDragOver={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        setOver(false);
        onFiles(Array.from(e.dataTransfer.files));
      }}
    >
      {children}
    </div>
  );
}

/** A button that opens the file picker for images. */
export function AttachButton({ onFiles, disabled, label = "Add image", iconOnly }: { onFiles: (files: File[]) => void; disabled?: boolean; label?: string; iconOnly?: boolean }) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <input
        ref={input}
        type="file"
        accept={IMAGE_ACCEPT}
        multiple
        hidden
        onChange={(e) => {
          onFiles(Array.from(e.target.files ?? []));
          e.target.value = "";
        }}
      />
      {iconOnly ? (
        <IconButton label={label} disabled={disabled} className="size-9" onClick={() => input.current?.click()}>
          <IconImage />
        </IconButton>
      ) : (
        <Button variant="ghost" disabled={disabled} onClick={() => input.current?.click()}>
          <IconImage size={14} /> {label}
        </Button>
      )}
    </>
  );
}

/** A thumbnail that opens the full image in a new tab. */
export function Thumb({ src, name, onRemove, small }: { src: string; name: string; onRemove?: () => void; small?: boolean }) {
  return (
    <span className={cx("group relative inline-block shrink-0 overflow-hidden rounded-lg border border-line bg-canvas", small ? "size-12" : "size-20")}>
      <a href={src} target="_blank" rel="noreferrer" title={name || "image"}>
        <img src={src} alt={name || "attached image"} className="size-full object-cover" loading="lazy" />
      </a>
      {onRemove && (
        <IconButton
          label={`Remove ${name || "image"}`}
          className={cx(
            "absolute top-1 right-1 rounded-full bg-surface/90 opacity-0 shadow-card group-focus-within:opacity-100 group-hover:opacity-100 hover:bg-err-soft hover:text-err",
            small ? "size-4" : "size-5",
          )}
          onClick={onRemove}
        >
          <IconX size={small ? 9 : 10} />
        </IconButton>
      )}
    </span>
  );
}

/** The "Images" form field: a drop zone with the thumbnails and an add button. */
export function ImagesField({
  onFiles,
  pending,
  hint,
  className,
  children,
}: {
  onFiles: (files: File[]) => void;
  pending?: boolean;
  hint: string;
  className?: string;
  children: ReactNode;
}) {
  return (
    <ImageDrop onFiles={onFiles} className={cx("flex flex-col gap-1.5 rounded-lg", className)}>
      <span className="text-xs font-medium text-ink-muted">Images</span>
      <div className="flex flex-wrap items-center gap-2">
        {children}
        <AttachButton onFiles={onFiles} disabled={pending} label={pending ? "Uploading…" : "Add image"} />
      </div>
      <span className="text-xs text-ink-faint">Screenshots or mockups for the agents. {hint}</span>
    </ImageDrop>
  );
}

/** Uploads images to a card one at a time and refreshes its list. */
export function useCardImageUpload(cardId: number) {
  const qc = useQueryClient();
  const upload = useMutation({
    mutationFn: async (files: File[]) => {
      for (const f of files) await uploadCardImage(cardId, f);
    },
    onSettled: () => qc.invalidateQueries({ queryKey: qk.attachments(cardId) }),
  });
  return { ...useImageIntake((files) => upload.mutate(files)), pending: upload.isPending };
}

/**
 * A card's images. Editable: add (picker, drop, paste via the returned
 * handler) and remove; changes save at once, apart from the card form.
 */
export function CardImages({ cardId, editable, small, className }: { cardId: number; editable?: boolean; small?: boolean; className?: string }) {
  const qc = useQueryClient();
  const list = useCardAttachments(cardId);
  const { take, pending } = useCardImageUpload(cardId);
  const remove = useMutation({
    mutationFn: (id: number) => unwrap(api.DELETE("/api/attachments/{id}", { params: { path: { id } } })),
    onSettled: () => qc.invalidateQueries({ queryKey: qk.attachments(cardId) }),
  });
  const items = list.data ?? [];
  if (!editable && !items.length) return null;
  const thumbs = items.map((a) => (
    <Thumb key={a.id} src={attachmentUrl(a.id)} name={a.name} small={small} onRemove={editable ? () => remove.mutate(a.id) : undefined} />
  ));
  if (!editable) return <div className={cx("flex flex-wrap gap-2", className)}>{thumbs}</div>;
  return (
    <ImagesField onFiles={take} pending={pending} className={className} hint="Drop them here or paste into the description; they save at once.">
      {thumbs}
    </ImagesField>
  );
}
