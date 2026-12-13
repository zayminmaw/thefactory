import { useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk } from "../api/queries";
import type { ACInput, Card, CardPatch, CardType } from "../api/types";
import { CARD_TYPES, parseLabels } from "../lib/cardForm";
import { raisableTiers } from "../lib/moves";
import { useToast } from "./Toast";

/** Roles whose backend can be overridden per card (role names from the server's engine). */
export const CARD_ROLES = ["spec_checker", "planner", "test_author", "implementer", "fixer", "reviewer", "release"];
const BACKENDS = ["claude", "codex"];

interface Form {
  title: string;
  description: string;
  type: CardType;
  priority: number;
  labels: string;
  blocked_by: number[];
  acs: (ACInput & { locked?: boolean })[];
  test_author: boolean | null;
  risk_tier: string;
  allow_protected: boolean;
  backend_overrides: Record<string, string>;
}

function toForm(c: Card): Form {
  return {
    title: c.title,
    description: c.description,
    type: c.type,
    priority: c.priority,
    labels: (c.labels ?? []).join(", "),
    blocked_by: c.blocked_by ?? [],
    acs: (c.acceptance_criteria ?? []).map((a) => ({ key: a.key, given: a.given, when: a.when, then: a.then, locked: a.locked })),
    test_author: c.test_author ?? null,
    risk_tier: c.risk_tier,
    allow_protected: c.allow_protected,
    backend_overrides: { ...(c.backend_overrides ?? {}) },
  };
}

const eq = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

function diffPatch(card: Card, f: Form): CardPatch {
  const base = toForm(card);
  const p: CardPatch = {};
  if (f.title !== base.title) p.title = f.title;
  if (f.description !== base.description) p.description = f.description;
  if (f.type !== base.type) p.type = f.type;
  if (f.priority !== base.priority) p.priority = f.priority;
  const labels = parseLabels(f.labels);
  if (!eq(labels, card.labels ?? [])) p.labels = labels;
  if (!eq(f.blocked_by, base.blocked_by)) p.blocked_by = f.blocked_by;
  if (!eq(f.acs, base.acs)) p.acceptance_criteria = f.acs.map(({ key, given, when, then }) => ({ key, given, when, then }));
  if (f.test_author !== base.test_author) p.test_author = f.test_author;
  if (f.risk_tier !== base.risk_tier && (f.risk_tier === "low" || f.risk_tier === "medium" || f.risk_tier === "high"))
    p.risk_tier = f.risk_tier;
  if (f.allow_protected !== base.allow_protected) p.allow_protected = f.allow_protected;
  const bo = Object.fromEntries(Object.entries(f.backend_overrides).filter(([, v]) => v));
  if (!eq(bo, Object.fromEntries(Object.entries(base.backend_overrides).filter(([, v]) => v)))) p.backend_overrides = bo;
  return p;
}

export function CardEditor({ card, allCards, compact }: { card: Card; allCards: Card[]; compact?: boolean }) {
  const [f, setF] = useState<Form>(() => toForm(card));
  const qc = useQueryClient();
  const toast = useToast();

  // Take server updates when the user has no local edits.
  // (Adjusting state during render when a prop changes, per the React docs.)
  const [baseline, setBaseline] = useState(card);
  if (card !== baseline) {
    setBaseline(card);
    if (eq(diffPatch(baseline, f), {})) setF(toForm(card));
  }

  const patch = useMemo(() => diffPatch(baseline, f), [baseline, f]);
  const dirty = Object.keys(patch).length > 0;

  const save = useMutation({
    mutationFn: () => unwrap(api.PATCH("/api/cards/{id}", { params: { path: { id: card.id } }, body: patch })),
    onSuccess: (c) => {
      qc.setQueryData(qk.card(c.id), c);
      qc.setQueryData<Card[]>(qk.cards(c.project_id), (l) => l?.map((x) => (x.id === c.id ? c : x)));
      setBaseline(c);
      setF(toForm(c));
      toast("Saved", "ok");
    },
  });

  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((cur) => ({ ...cur, [k]: v }));
  const others = allCards.filter((c) => c.id !== card.id && !f.blocked_by.includes(c.id));
  const byId = new Map(allCards.map((c) => [c.id, c]));

  return (
    <form
      className="editor"
      onSubmit={(e) => {
        e.preventDefault();
        if (dirty) save.mutate();
      }}
    >
      <label className="field">
        <span>Title</span>
        <input value={f.title} onChange={(e) => set("title", e.target.value)} required />
      </label>
      <label className="field">
        <span>Description</span>
        <textarea rows={compact ? 3 : 6} value={f.description} onChange={(e) => set("description", e.target.value)} />
      </label>
      <div className="grid3">
        <label className="field">
          <span>Type</span>
          <select value={f.type} onChange={(e) => set("type", e.target.value as CardType)}>
            {CARD_TYPES.map((t) => (
              <option key={t}>{t}</option>
            ))}
          </select>
        </label>
        <label className="field">
          <span>Priority</span>
          <input type="number" value={f.priority} onChange={(e) => set("priority", Number(e.target.value) || 0)} />
        </label>
        <label className="field">
          <span>Labels</span>
          <input value={f.labels} placeholder="comma, separated" onChange={(e) => set("labels", e.target.value)} />
        </label>
      </div>

      <div className="field">
        <span>Blocked by</span>
        <div className="chips">
          {f.blocked_by.map((id) => (
            <span key={id} className="chip">
              {byId.get(id)?.key ?? `#${id}`}
              <button type="button" className="ghost small" aria-label="Remove" onClick={() => set("blocked_by", f.blocked_by.filter((x) => x !== id))}>
                ×
              </button>
            </span>
          ))}
          {others.length > 0 && (
            <select
              value=""
              aria-label="Add dependency"
              onChange={(e) => e.target.value && set("blocked_by", [...f.blocked_by, Number(e.target.value)])}
            >
              <option value="">add…</option>
              {others.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.key} {c.title}
                </option>
              ))}
            </select>
          )}
        </div>
      </div>

      <div className="field">
        <span>Acceptance criteria</span>
        <ol className="acs">
          {f.acs.map((ac, i) => {
            const upd = (k: "given" | "when" | "then", v: string) =>
              set("acs", f.acs.map((x, j) => (j === i ? { ...x, [k]: v } : x)));
            return (
              <li key={ac.key || `new-${i}`} className="ac">
                <div className="ac-head">
                  <span className="mono">{ac.key || "new"}</span>
                  {ac.locked && <span className="badge" title="Locked by the Test Author's contract tests">locked</span>}
                  {!ac.locked && (
                    <button type="button" className="ghost small" onClick={() => set("acs", f.acs.filter((_, j) => j !== i))}>
                      remove
                    </button>
                  )}
                </div>
                <ACLines ac={ac} disabled={ac.locked} onChange={upd} />
              </li>
            );
          })}
        </ol>
        <button type="button" className="small" onClick={() => set("acs", [...f.acs, { given: "", when: "", then: "" }])}>
          Add criterion
        </button>
      </div>

      {!compact && (
        <>
          <div className="grid3">
            <label className="field">
              <span>Test Author</span>
              <select
                value={f.test_author === null ? "" : f.test_author ? "on" : "off"}
                onChange={(e) => set("test_author", e.target.value === "" ? null : e.target.value === "on")}
              >
                <option value="">project default</option>
                <option value="on">on</option>
                <option value="off">off</option>
              </select>
            </label>
            <label className="field">
              <span>Risk tier (raise only)</span>
              <select value={f.risk_tier} onChange={(e) => set("risk_tier", e.target.value)}>
                {baseline.risk_tier === "" && <option value="">not set</option>}
                {raisableTiers(baseline.risk_tier).map((t) => (
                  <option key={t}>{t}</option>
                ))}
              </select>
            </label>
            <label className="field check">
              <input type="checkbox" checked={f.allow_protected} onChange={(e) => set("allow_protected", e.target.checked)} />
              <span>Allow protected paths</span>
            </label>
          </div>
          {baseline.risk_reasons?.length > 0 && (
            <p className="muted small">
              Tier reasons: {baseline.risk_reasons.join("; ")} (planner {baseline.planner_tier || "–"}, rules {baseline.rule_tier || "–"})
            </p>
          )}
          <div className="field">
            <span>Backend per role</span>
            <div className="overrides">
              {CARD_ROLES.map((role) => (
                <label key={role} className="override">
                  <span className="mono small">{role}</span>
                  <select
                    value={f.backend_overrides[role] ?? ""}
                    onChange={(e) => set("backend_overrides", { ...f.backend_overrides, [role]: e.target.value })}
                  >
                    <option value="">default</option>
                    {BACKENDS.map((b) => (
                      <option key={b}>{b}</option>
                    ))}
                  </select>
                </label>
              ))}
            </div>
          </div>
        </>
      )}

      <div className="row sticky-actions">
        <button className="primary" type="submit" disabled={!dirty || save.isPending}>
          {save.isPending ? "Saving…" : "Save"}
        </button>
        {dirty && (
          <button type="button" className="ghost" onClick={() => setF(toForm(baseline))}>
            Discard
          </button>
        )}
      </div>
    </form>
  );
}

/** The Given / When / Then inputs of one acceptance criterion. Shared with NewCardDialog. */
export function ACLines({
  ac,
  disabled,
  onChange,
}: {
  ac: Pick<ACInput, "given" | "when" | "then">;
  disabled?: boolean;
  onChange: (k: "given" | "when" | "then", v: string) => void;
}) {
  return (
    <>
      {(["given", "when", "then"] as const).map((k) => (
        <label key={k} className="ac-line">
          <span>{k[0].toUpperCase() + k.slice(1)}</span>
          <input value={ac[k]} disabled={disabled} onChange={(e) => onChange(k, e.target.value)} />
        </label>
      ))}
    </>
  );
}
