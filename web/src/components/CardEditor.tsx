import { useMemo, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk } from "../api/queries";
import type { ACInput, Card, CardPatch, CardType } from "../api/types";
import { CARD_TYPES, parseLabels } from "../lib/cardForm";
import { raisableTiers } from "../lib/moves";
import { CardImages, useCardImageUpload, usePasteImages } from "./Attachments";
import { IconLock, IconPlus, IconX } from "./icons";
import { useToast } from "./Toast";
import { Button, cx, Field, IconButton } from "./ui";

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
    labels: c.labels.join(", "),
    blocked_by: c.blocked_by,
    acs: c.acceptance_criteria.map((a) => ({ key: a.key, given: a.given, when: a.when, then: a.then, locked: a.locked })),
    test_author: c.test_author ?? null,
    risk_tier: c.risk_tier,
    allow_protected: c.allow_protected,
    backend_overrides: { ...c.backend_overrides },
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
  if (!eq(labels, card.labels)) p.labels = labels;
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

export function CardEditor({
  card,
  allCards,
  compact,
  onDone,
}: {
  card: Card;
  allCards: Card[];
  compact?: boolean;
  /** Called after a save or a cancel; omit to keep the form open. */
  onDone?: () => void;
}) {
  const [f, setF] = useState<Form>(() => toForm(card));
  const qc = useQueryClient();
  const toast = useToast();
  const images = useCardImageUpload(card.id);
  usePasteImages(images.take);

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
      onDone?.();
    },
  });

  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((cur) => ({ ...cur, [k]: v }));
  const others = allCards.filter((c) => c.id !== card.id && !f.blocked_by.includes(c.id));
  const byId = new Map(allCards.map((c) => [c.id, c]));

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (dirty) save.mutate();
      }}
    >
      <Field label="Title">
        <input value={f.title} onChange={(e) => set("title", e.target.value)} required />
      </Field>
      <Field label="Description" hint={compact ? undefined : "Markdown"}>
        <textarea
          rows={compact ? 3 : 6}
          value={f.description}
          onChange={(e) => set("description", e.target.value)}
        />
      </Field>
      <CardImages cardId={card.id} editable small={compact} />
      <div className="grid grid-cols-3 gap-3">
        <Field label="Type">
          <select value={f.type} onChange={(e) => set("type", e.target.value as CardType)}>
            {CARD_TYPES.map((t) => (
              <option key={t}>{t}</option>
            ))}
          </select>
        </Field>
        <Field label="Priority">
          <input type="number" value={f.priority} onChange={(e) => set("priority", Number(e.target.value) || 0)} />
        </Field>
        <Field label="Labels">
          <input value={f.labels} placeholder="comma, separated" onChange={(e) => set("labels", e.target.value)} />
        </Field>
      </div>

      <div className="flex flex-col gap-1.5">
        <span className="text-xs font-medium text-ink-muted">Blocked by</span>
        <div className="flex flex-wrap items-center gap-1.5">
          {f.blocked_by.map((id) => (
            <span key={id} className="inline-flex h-7 items-center gap-1 rounded-md border border-line bg-subtle pr-0.5 pl-2 font-mono text-xs">
              {byId.get(id)?.key ?? `#${id}`}
              <IconButton label="Remove dependency" className="size-6" onClick={() => set("blocked_by", f.blocked_by.filter((x) => x !== id))}>
                <IconX size={12} />
              </IconButton>
            </span>
          ))}
          {others.length > 0 && (
            <select
              value=""
              aria-label="Add dependency"
              className="h-7 w-auto py-0 text-[13px]"
              onChange={(e) => e.target.value && set("blocked_by", [...f.blocked_by, Number(e.target.value)])}
            >
              <option value="">Add dependency…</option>
              {others.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.key} {c.title}
                </option>
              ))}
            </select>
          )}
          {!f.blocked_by.length && !others.length && <span className="text-[13px] text-ink-faint">No other cards</span>}
        </div>
      </div>

      <ACEditor acs={f.acs} onChange={(acs) => set("acs", acs)} />

      {!compact && (
        <div className="flex flex-col gap-4 rounded-xl border border-line bg-canvas p-4">
          <div className="text-xs font-semibold tracking-wide text-ink-faint uppercase">Pipeline</div>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Test Author">
              <select
                value={f.test_author === null ? "" : f.test_author ? "on" : "off"}
                onChange={(e) => set("test_author", e.target.value === "" ? null : e.target.value === "on")}
              >
                <option value="">Project default</option>
                <option value="on">On</option>
                <option value="off">Off</option>
              </select>
            </Field>
            <Field
              label="Risk tier"
              hint={
                baseline.risk_reasons?.length
                  ? `${baseline.risk_reasons.join("; ")} (planner ${baseline.planner_tier || "–"}, rules ${baseline.rule_tier || "–"})`
                  : "Can only be raised."
              }
            >
              <select value={f.risk_tier} onChange={(e) => set("risk_tier", e.target.value)}>
                {baseline.risk_tier === "" && <option value="">Not set</option>}
                {raisableTiers(baseline.risk_tier).map((t) => (
                  <option key={t}>{t}</option>
                ))}
              </select>
            </Field>
          </div>
          <label className="flex items-center gap-2 text-[13px]">
            <input type="checkbox" checked={f.allow_protected} onChange={(e) => set("allow_protected", e.target.checked)} />
            Allow changes to protected paths
          </label>
          <div className="flex flex-col gap-1.5">
            <span className="text-xs font-medium text-ink-muted">Backend per role</span>
            <div className="grid grid-cols-2 gap-x-4 gap-y-1.5 lg:grid-cols-3">
              {CARD_ROLES.map((role) => (
                <label key={role} className="flex items-center gap-2">
                  <span className="w-24 shrink-0 truncate font-mono text-xs text-ink-muted">{role}</span>
                  <select
                    className="h-7 py-0 text-[13px]"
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
        </div>
      )}

      <div className="sticky bottom-0 -mx-1 flex items-center justify-end gap-2 border-t border-line bg-surface/95 px-1 py-3 backdrop-blur">
        {dirty && <span className="mr-auto text-xs text-ink-muted">Unsaved changes</span>}
        {(dirty || onDone) && (
          <Button
            variant="ghost"
            onClick={() => {
              setF(toForm(baseline));
              onDone?.();
            }}
          >
            {dirty ? "Discard" : "Cancel"}
          </Button>
        )}
        <Button variant="primary" type="submit" disabled={!dirty || save.isPending}>
          {save.isPending ? "Saving…" : "Save changes"}
        </Button>
      </div>
    </form>
  );
}

type EditableAC = ACInput & { locked?: boolean };

/** Acceptance criteria as Given / When / Then rows. Shared with NewCardDialog. */
export function ACEditor<T extends EditableAC>({ acs, onChange }: { acs: T[]; onChange: (acs: T[]) => void }) {
  return (
    <div className="flex flex-col gap-1.5">
      <span className="text-xs font-medium text-ink-muted">Acceptance criteria</span>
      <ol className="flex flex-col gap-2">
        {acs.map((ac, i) => {
          const upd = (k: "given" | "when" | "then", v: string) => onChange(acs.map((x, j) => (j === i ? { ...x, [k]: v } : x)));
          return (
            <li key={ac.key || `new-${i}`} className={cx("rounded-lg border border-line bg-canvas p-2.5", ac.locked && "opacity-80")}>
              <div className="mb-1.5 flex items-center gap-2">
                <span className="font-mono text-[11px] font-medium text-ink-faint">{ac.key || `AC ${i + 1}`}</span>
                {ac.locked && (
                  <span className="inline-flex items-center gap-1 text-[11px] text-ink-muted" title="Locked by the Test Author's contract tests">
                    <IconLock size={12} /> locked
                  </span>
                )}
                <span className="flex-1" />
                {!ac.locked && acs.length > 0 && (
                  <IconButton label="Remove criterion" className="size-6" onClick={() => onChange(acs.filter((_, j) => j !== i))}>
                    <IconX size={12} />
                  </IconButton>
                )}
              </div>
              <div className="grid grid-cols-[3.25rem_1fr] items-center gap-x-2 gap-y-1.5">
                {(["given", "when", "then"] as const).map((k) => (
                  <label key={k} className="contents">
                    <span className="text-right text-xs font-medium text-ink-muted capitalize">{k}</span>
                    <input className="h-8 py-0" value={ac[k]} disabled={ac.locked} onChange={(e) => upd(k, e.target.value)} />
                  </label>
                ))}
              </div>
            </li>
          );
        })}
      </ol>
      <Button variant="ghost" className="self-start" onClick={() => onChange([...acs, { given: "", when: "", then: "" } as T])}>
        <IconPlus size={14} /> Add criterion
      </Button>
    </div>
  );
}
