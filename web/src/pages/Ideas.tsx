import { useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk, useCards, useIdea } from "../api/queries";
import type { Card } from "../api/types";
import { Spinner } from "../components/Badges";
import { CardEditor } from "../components/CardEditor";
import { ErrorNote } from "../components/Evidence";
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
  const end = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setSessionId(Number(localStorage.getItem(sessionKey(pid))) || undefined);
  }, [pid]);

  const send = useMutation({
    mutationFn: (text: string) =>
      unwrap(api.POST("/api/ideas", { body: { project_id: pid, session_id: sessionId, message: text } })),
    onSuccess: (view) => {
      localStorage.setItem(sessionKey(pid), String(view.id));
      setSessionId(view.id);
      qc.setQueryData(qk.idea(view.id), view);
      setMessage("");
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

  return (
    <div className="ideas">
      <section className="chat">
        <header className="row">
          <h2>New idea</h2>
          <span className="grow" />
          {sessionId && (
            <button
              className="small ghost"
              onClick={() => {
                localStorage.removeItem(sessionKey(pid));
                setSessionId(undefined);
              }}
            >
              Start over
            </button>
          )}
        </header>
        <p className="muted small">
          Describe what you want. The Ticket Writer asks about goals, users and must-haves, then writes draft cards beside the chat.
        </p>
        {idea.error && <ErrorNote error={idea.error} />}
        <ol className="chat-log">
          {messages.map((m, i) => (
            <li key={i} className={`chat-msg chat-${m.role}`}>
              <div className="muted small">{m.role === "human" ? "You" : m.role === "system" ? "System" : "Ticket Writer"}</div>
              <Markdown source={m.text} />
            </li>
          ))}
          {busy && (
            <li className="chat-msg chat-assistant muted">
              <Spinner label="thinking" /> The Ticket Writer is writing…
            </li>
          )}
          <div ref={end} />
        </ol>
        <form
          className="reply"
          onSubmit={(e) => {
            e.preventDefault();
            if (message.trim() && !busy) send.mutate(message.trim());
          }}
        >
          <textarea
            rows={3}
            autoFocus
            placeholder="Your idea…  (Ctrl/Cmd+Enter to send)"
            value={message}
            onChange={(e) => setMessage(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && message.trim() && !busy) send.mutate(message.trim());
            }}
          />
          <button className="primary" type="submit" disabled={!message.trim() || busy}>
            Send
          </button>
        </form>
      </section>
      <section className="drafts">
        <h3>Draft cards ({drafts.filter((d) => d.is_draft).length})</h3>
        {drafts.length === 0 && <p className="muted">Drafts appear here as the Ticket Writer writes them.</p>}
        {drafts.map((d) => (
          <DraftCard key={d.id} card={d} allCards={cards.data ?? []} />
        ))}
      </section>
    </div>
  );
}

function DraftCard({ card, allCards }: { card: Card; allCards: Card[] }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [editing, setEditing] = useState(false);
  const promote = useMutation({
    mutationFn: () => unwrap(api.PATCH("/api/cards/{id}", { params: { path: { id: card.id } }, body: { is_draft: false } })),
    onSuccess: (c) => {
      qc.setQueryData<Card[]>(qk.cards(c.project_id), (l) => l?.map((x) => (x.id === c.id ? c : x)));
      toast(`${c.key} sent to To do`, "ok");
    },
  });
  return (
    <article className={`draft-card${card.is_draft ? "" : " sent"}`}>
      <div className="row">
        <span className="mono muted">{card.key}</span>
        <b className="grow">{card.title}</b>
        {card.is_draft ? (
          <>
            <button className="small ghost" onClick={() => setEditing(!editing)}>
              {editing ? "Close" : "Edit"}
            </button>
            <button className="small primary" onClick={() => promote.mutate()} disabled={promote.isPending}>
              Send to To do
            </button>
          </>
        ) : (
          <span className="badge ok">in To do</span>
        )}
      </div>
      {editing ? (
        <CardEditor card={card} allCards={allCards} compact />
      ) : (
        <>
          {card.description && <Markdown source={card.description} />}
          {card.acceptance_criteria?.length > 0 && (
            <ol className="ac-list small">
              {card.acceptance_criteria.map((a) => (
                <li key={a.key}>
                  <b>Given</b> {a.given} <b>when</b> {a.when} <b>then</b> {a.then}
                </li>
              ))}
            </ol>
          )}
        </>
      )}
    </article>
  );
}
