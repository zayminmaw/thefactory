import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk, useCards, useIdea } from "../api/queries";
import type { Attachment, Card } from "../api/types";
import { AttachButton, CardImages, ImageDrop, Thumb, uploadIdeaImage, useImageIntake, usePasteImages } from "../components/Attachments";
import { attachmentUrl } from "../lib/images";
import { Spinner } from "../components/Badges";
import { IconArrowRight, IconSend, IconSpark } from "../components/icons";
import { Badge, Button, cx, EmptyNote, ErrorNote } from "../components/ui";
import { CardEditor } from "../components/CardEditor";
import { Markdown } from "../components/Markdown";
import { useToast } from "../components/Toast";
import { useProjectId } from "../hooks";

// openapi.yaml has no endpoint to list idea sessions, so the current session
// id is kept per project in localStorage.
const sessionKey = (pid: number) => `tf.idea.${pid}`;

export function Ideas() {
  const pid = useProjectId()!;
  const qc = useQueryClient();
  const [sessionId, setSessionId] = useState<number | undefined>(() => Number(localStorage.getItem(sessionKey(pid))) || undefined);
  const idea = useIdea(sessionId);
  const cards = useCards(pid);
  const [message, setMessage] = useState("");
  // Images uploaded for the next message; their ids go with it.
  const [images, setImages] = useState<Attachment[]>([]);
  const end = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);

  // The input starts at one line and grows to two as you type, then scrolls.
  useLayoutEffect(() => {
    const el = input.current;
    if (!el) return;
    el.style.height = "auto";
    const cs = getComputedStyle(el);
    const px = (v: string) => parseFloat(v) || 0;
    const border = px(cs.borderTopWidth) + px(cs.borderBottomWidth);
    const max = 2 * (px(cs.lineHeight) || 20) + px(cs.paddingTop) + px(cs.paddingBottom) + border;
    el.style.height = `${Math.min(el.scrollHeight + border, max)}px`;
  }, [message]);

  useEffect(() => {
    setSessionId(Number(localStorage.getItem(sessionKey(pid))) || undefined);
    setImages([]); // uploads belong to one project
  }, [pid]);

  const upload = useMutation({
    mutationFn: async (files: File[]) => {
      for (const f of files) {
        const a = await uploadIdeaImage(pid, f);
        setImages((cur) => [...cur, a]);
      }
    },
  });
  const intake = useImageIntake((files) => upload.mutate(files));
  usePasteImages(intake.take);

  const send = useMutation({
    mutationFn: (text: string) =>
      unwrap(
        api.POST("/api/ideas", {
          body: { project_id: pid, session_id: sessionId, message: text, image_ids: images.map((a) => a.id) },
        }),
      ),
    onSuccess: (view) => {
      localStorage.setItem(sessionKey(pid), String(view.id));
      setSessionId(view.id);
      qc.setQueryData(qk.idea(view.id), view);
      setMessage("");
      setImages([]);
    },
  });

  const messages = idea.data?.messages ?? [];
  useEffect(() => {
    // Braces matter: newer browsers return a Promise from scrollIntoView, which React would take as a cleanup.
    end.current?.scrollIntoView({ block: "nearest" });
  }, [messages.length]);

  // Prefer the live board copy of each draft (card.updated keeps it fresh).
  const byId = new Map((cards.data ?? []).map((c) => [c.id, c]));
  const drafts = (idea.data?.drafts ?? []).map((d) => byId.get(d.id) ?? d);
  const busy = idea.data?.busy || send.isPending;

  const pending = drafts.filter((d) => d.is_draft).length;
  const canSend = (message.trim() !== "" || images.length > 0) && !busy && !upload.isPending;
  const submit = () => canSend && send.mutate(message.trim());

  return (
    <div className="flex h-full min-h-0">
      <section className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-14 shrink-0 items-center gap-3 border-b border-line bg-surface px-6">
          <IconSpark className="text-accent" />
          <div className="flex-1">
            <h1 className="text-[15px] font-semibold">Ideas</h1>
            <p className="text-xs text-ink-muted">The Ticket Writer turns a rough idea into draft cards.</p>
          </div>
          {sessionId && (
            <Button
              variant="ghost"
              onClick={() => {
                localStorage.removeItem(sessionKey(pid));
                setSessionId(undefined);
              }}
            >
              New conversation
            </Button>
          )}
        </header>

        <div className="flex-1 overflow-y-auto scrollbar-thin">
          <div className="mx-auto box-content flex max-w-2xl flex-col gap-4 px-6 py-6">
            {idea.error && <ErrorNote error={idea.error} />}
            {messages.length === 0 && !busy && (
              <div className="flex flex-col items-center py-10 text-center">
                <span className="mb-4 flex size-11 items-center justify-center rounded-xl bg-accent-soft text-accent">
                  <IconSpark size={20} />
                </span>
                <h2 className="text-base font-semibold">What do you want to build?</h2>
                <p className="mt-1.5 max-w-md text-[13px] text-ink-muted">
                  Describe it in a sentence or two. The Ticket Writer asks about goals, users and must-haves, then writes draft cards on
                  the right for you to review.
                </p>
                <div className="mt-6 flex flex-wrap justify-center gap-2">
                  {[
                    "Add sign-in with email links",
                    "Let users export their data as CSV",
                    "A settings page for notification preferences",
                  ].map((ex) => (
                    <button
                      key={ex}
                      type="button"
                      onClick={() => setMessage(ex)}
                      className="cursor-pointer rounded-full border border-line bg-surface px-3 py-1.5 text-[13px] text-ink-muted shadow-card transition-colors hover:border-accent-line hover:text-ink"
                    >
                      {ex}
                    </button>
                  ))}
                </div>
              </div>
            )}
            <ol className="flex flex-col gap-4">
              {messages.map((m, i) => (
                <li key={i} className={cx("flex", m.role === "human" ? "justify-end" : "justify-start")}>
                  <div
                    className={cx(
                      "max-w-[85%] rounded-2xl px-4 py-2.5",
                      m.role === "human"
                        ? "rounded-br-md bg-accent text-accent-ink"
                        : m.role === "system"
                          ? "border border-line bg-canvas text-ink-muted"
                          : "rounded-bl-md border border-line bg-surface shadow-card",
                    )}
                  >
                    {m.role !== "human" && (
                      <div className="mb-1 text-[11px] font-semibold text-ink-faint">{m.role === "system" ? "System" : "Ticket Writer"}</div>
                    )}
                    {m.images && m.images.length > 0 && (
                      <div className={cx("flex flex-wrap gap-1.5", m.text && "mb-2")}>
                        {m.images.map((id) => (
                          <Thumb key={id} src={attachmentUrl(id)} name={`image ${id}`} />
                        ))}
                      </div>
                    )}
                    {m.text && <Markdown source={m.text} onAccent={m.role === "human"} />}
                  </div>
                </li>
              ))}
              {busy && (
                <li className="flex items-center gap-2 text-[13px] text-ink-muted">
                  <Spinner label="thinking" /> The Ticket Writer is writing…
                </li>
              )}
              <div ref={end} />
            </ol>
          </div>
        </div>

        <form
          className="border-t border-line bg-surface px-6 py-4"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <ImageDrop
            onFiles={intake.take}
            className="mx-auto flex max-w-2xl flex-col rounded-xl border border-line bg-canvas p-1.5 focus-within:border-accent focus-within:ring-3 focus-within:ring-accent/15"
          >
          {(images.length > 0 || upload.isPending) && (
            <div className="flex flex-wrap items-center gap-2 px-1.5 pt-1 pb-2">
              {images.map((a) => (
                <Thumb key={a.id} src={attachmentUrl(a.id)} name={a.name} small onRemove={() => setImages((cur) => cur.filter((x) => x.id !== a.id))} />
              ))}
              {upload.isPending && <Spinner label="uploading" />}
            </div>
          )}
          <div className="flex items-end gap-2">
            <AttachButton onFiles={intake.take} disabled={busy} label="Attach images" iconOnly />
            <textarea
              ref={input}
              rows={1}
              autoFocus
              className="min-h-0 resize-none overflow-y-auto border-0 bg-transparent shadow-none scrollbar-thin focus:ring-0"
              placeholder={messages.length ? "Reply…" : "Describe your idea…"}
              value={message}
              onChange={(e) => setMessage(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                  e.preventDefault();
                  submit();
                }
              }}
            />
            <Button variant="primary" size="md" type="submit" disabled={!canSend} title="Send (⌘↵)">
              <IconSend size={14} /> Send
            </Button>
          </div>
          </ImageDrop>
          <p className="mx-auto mt-1.5 max-w-2xl text-[11px] text-ink-faint">⌘↵ to send · paste, drop or attach screenshots and mockups</p>
        </form>
      </section>

      <aside className="flex w-[24rem] shrink-0 flex-col border-l border-line bg-surface">
        <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line px-5">
          <h2 className="flex-1 text-[13px] font-semibold">Draft cards</h2>
          {pending > 0 && <Badge tone="accent">{pending} to review</Badge>}
          {pending > 1 && <SendAll drafts={drafts.filter((d) => d.is_draft)} />}
        </header>
        <div className="flex flex-1 flex-col gap-3 overflow-y-auto p-4 scrollbar-thin">
          {cards.error && <ErrorNote error={cards.error} />}
          {drafts.length === 0 && (
            <EmptyNote>Drafts appear here as the Ticket Writer writes them.</EmptyNote>
          )}
          {drafts.map((d) => (
            <DraftCard key={d.id} card={d} allCards={cards.data ?? []} />
          ))}
        </div>
      </aside>
    </div>
  );
}

/** Sends a draft to To do. */
const sendDraft = (id: number) => unwrap(api.PATCH("/api/cards/{id}", { params: { path: { id } }, body: { is_draft: false } }));

/** Puts sent cards into the project's cached card list. */
function putCards(qc: ReturnType<typeof useQueryClient>, sent: Card[]) {
  if (!sent.length) return;
  const byId = new Map(sent.map((c) => [c.id, c]));
  qc.setQueryData<Card[]>(qk.cards(sent[0].project_id), (l) => l?.map((x) => byId.get(x.id) ?? x));
}

function SendAll({ drafts }: { drafts: Card[] }) {
  const qc = useQueryClient();
  const toast = useToast();
  const all = useMutation({
    // One PATCH per draft (there is no bulk endpoint); failures are reported, the rest still go.
    mutationFn: () =>
      Promise.allSettled(drafts.map((d) => sendDraft(d.id))),
    onSuccess: (results) => {
      const sent = results.flatMap((r) => (r.status === "fulfilled" ? [r.value] : []));
      putCards(qc, sent);
      const failed = results.length - sent.length;
      toast(
        failed ? `${sent.length} sent to To do, ${failed} failed` : `${sent.length} cards sent to To do`,
        failed ? "error" : "ok",
      );
    },
  });
  return (
    <Button size="xs" variant="primary" onClick={() => all.mutate()} disabled={all.isPending}>
      Send all to To do <IconArrowRight size={12} />
    </Button>
  );
}

function DraftCard({ card, allCards }: { card: Card; allCards: Card[] }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [editing, setEditing] = useState(false);
  const promote = useMutation({
    mutationFn: () => sendDraft(card.id),
    onSuccess: (c) => {
      putCards(qc, [c]);
      toast(`${c.key} sent to To do`, "ok");
    },
  });
  return (
    <article className={cx("rounded-xl border bg-surface p-3.5 shadow-card", card.is_draft ? "border-line" : "border-ok/25 opacity-70")}>
      <div className="flex items-start gap-2">
        <span className="mt-0.5 font-mono text-[11px] text-ink-faint">{card.key}</span>
        <b className="flex-1 text-[13px] leading-snug font-semibold">{card.title}</b>
      </div>
      {editing ? (
        <div className="mt-3">
          <CardEditor card={card} allCards={allCards} compact onDone={() => setEditing(false)} />
        </div>
      ) : (
        <>
          {card.description && (
            <div className="mt-2 line-clamp-4 text-[13px] text-ink-muted">
              <Markdown source={card.description} />
            </div>
          )}
          <CardImages cardId={card.id} small className="mt-2" />
          {card.acceptance_criteria?.length > 0 && (
            <ol className="mt-2 flex flex-col gap-1 text-xs text-ink-muted">
              {card.acceptance_criteria.map((a) => (
                <li key={a.key}>
                  <span className="text-ink-faint">Given</span> {a.given}, <span className="text-ink-faint">when</span> {a.when},{" "}
                  <span className="text-ink-faint">then</span> {a.then}
                </li>
              ))}
            </ol>
          )}
        </>
      )}
      <div className="mt-3 flex items-center justify-end gap-2 border-t border-line pt-3">
        {card.is_draft ? (
          <>
            {!editing && (
              <Button size="xs" variant="ghost" onClick={() => setEditing(true)}>
                Edit
              </Button>
            )}
            <Button size="xs" variant="primary" onClick={() => promote.mutate()} disabled={promote.isPending}>
              Send to To do <IconArrowRight size={12} />
            </Button>
          </>
        ) : (
          <Badge tone="ok">In To do</Badge>
        )}
      </div>
    </article>
  );
}
