import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  closestCenter,
  DndContext,
  DragOverlay,
  KeyboardSensor,
  PointerSensor,
  pointerWithin,
  useDroppable,
  useSensor,
  useSensors,
  type CollisionDetection,
  type DragEndEvent,
  type DragStartEvent,
} from "@dnd-kit/core";
import { arrayMove, SortableContext, sortableKeyboardCoordinates, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { api, unwrap } from "../api/client";
import { qk, useCards } from "../api/queries";
import { COLUMN_LABEL, COLUMNS, MODAL_COLUMNS, type Card, type Column, type Project } from "../api/types";
import { BackendMark, Spinner, TierBadge } from "../components/Badges";
import { CardDrawer } from "../components/CardDrawer";
import { ErrorNote, Loading } from "../components/Evidence";
import { NewCardDialog } from "../components/NewCardDialog";
import { useToast } from "../components/Toast";
import { useHotkeys, useProject, useProjectId } from "../hooks";
import { latestRunKey, type LatestRuns } from "../live/stream";
import { applyMove, classifyMove, isBlocked, positionAt, sortCards } from "../lib/moves";
import { rememberProject } from "./Home";

/**
 * Drop target = what is under the pointer, preferring a card over its column
 * (columns are tall, so corner-distance strategies pick the wrong one).
 * Keyboard drags have no pointer and fall back to the closest center.
 */
const collision: CollisionDetection = (args) => {
  const hits = pointerWithin(args);
  if (!hits.length) return closestCenter(args);
  const cards = hits.filter((h) => !String(h.id).startsWith("col:"));
  return cards.length ? cards : hits;
};

interface MoveVars {
  card: Card;
  to: Column;
  position?: number;
}

export function Board() {
  const pid = useProjectId()!;
  const project = useProject();
  const { cardId } = useParams();
  const openId = cardId ? Number(cardId) : undefined;
  const navigate = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const cards = useCards(pid);
  const latest = useQuery<LatestRuns>({
    queryKey: latestRunKey,
    queryFn: () => qc.getQueryData<LatestRuns>(latestRunKey) ?? {},
    staleTime: Infinity,
  });
  const [params, setParams] = useSearchParams();
  const tierFilter = params.get("tier") ?? "";
  const labelFilter = params.get("label") ?? "";
  const [creating, setCreating] = useState(false);
  const [selected, setSelected] = useState<number | undefined>();
  const [dragging, setDragging] = useState<Card | null>(null);

  useEffect(() => {
    rememberProject(pid);
  }, [pid]);

  const all = cards.data ?? [];
  const byId = useMemo(() => new Map(all.map((c) => [c.id, c])), [all]);
  const labels = useMemo(() => [...new Set(all.flatMap((c) => c.labels ?? []))].sort(), [all]);
  const visible = useMemo(
    () =>
      all.filter(
        (c) =>
          (!tierFilter || (tierFilter === "none" ? c.risk_tier === "" : c.risk_tier === tierFilter)) &&
          (!labelFilter || (c.labels ?? []).includes(labelFilter)),
      ),
    [all, tierFilter, labelFilter],
  );
  const byColumn = useMemo(() => {
    const m = new Map<Column, Card[]>(COLUMNS.map((c) => [c, []]));
    for (const c of sortCards(visible)) m.get(c.column)?.push(c);
    return m;
  }, [visible]);
  const flat = useMemo(() => COLUMNS.flatMap((c) => byColumn.get(c) ?? []), [byColumn]);

  const move = useMutation({
    mutationFn: ({ card, to, position }: MoveVars) =>
      unwrap(api.POST("/api/cards/{id}/move", { params: { path: { id: card.id } }, body: { to_column: to, position } })),
    onMutate: async ({ card, to, position }) => {
      await qc.cancelQueries({ queryKey: qk.cards(pid) });
      const prev = qc.getQueryData<Card[]>(qk.cards(pid));
      if (classifyMove(card, to).kind !== "invalid") {
        qc.setQueryData<Card[]>(qk.cards(pid), (l) =>
          l?.map((c) => (c.id === card.id ? applyMove(c, to, position ?? c.position) : c)),
        );
      }
      return { prev };
    },
    onError: (_e, _v, ctx) => {
      // Snap back to where the card was; the global MutationCache handler shows the server's reason.
      if (ctx?.prev) qc.setQueryData(qk.cards(pid), ctx.prev);
    },
    onSuccess: (card, { to }) => {
      qc.setQueryData<Card[]>(qk.cards(pid), (l) => l?.map((c) => (c.id === card.id ? card : c)));
      qc.setQueryData(qk.card(card.id), card);
      if (card.spec_requested && to === "ready" && card.column === "todo") toast(`${card.key}: spec check requested`, "info");
    },
  });

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 5 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  );

  // A drop ends with a click on the card under the pointer; don't open the drawer for it.
  const lastDrop = useRef(0);
  const onDragStart = (e: DragStartEvent) => setDragging(byId.get(Number(e.active.id)) ?? null);

  const onDragEnd = (e: DragEndEvent) => {
    setDragging(null);
    lastDrop.current = Date.now();
    const card = byId.get(Number(e.active.id));
    if (!card || !e.over) return;
    const overId = String(e.over.id);
    let to: Column;
    let overCard: Card | undefined;
    if (overId.startsWith("col:")) to = overId.slice(4) as Column;
    else {
      overCard = byId.get(Number(overId));
      if (!overCard) return;
      to = overCard.column;
    }
    const list = byColumn.get(to) ?? [];
    let position: number | undefined;
    if (to === card.column) {
      if (!overCard || overCard.id === card.id) return; // dropped on itself or on empty column space
      const from = list.findIndex((c) => c.id === card.id);
      const over = list.findIndex((c) => c.id === overCard!.id);
      const final = arrayMove(list, from, over).filter((c) => c.id !== card.id);
      position = positionAt(final, over);
    } else {
      const without = list.filter((c) => c.id !== card.id);
      const idx = overCard ? without.findIndex((c) => c.id === overCard!.id) : without.length;
      position = positionAt(without, idx < 0 ? without.length : idx);
    }
    // To do -> Ready only requests the spec check; the card keeps its place.
    if (card.column === "todo" && to === "ready") position = undefined;
    move.mutate({ card, to, position });
  };

  const open = (id: number) => navigate(`/p/${pid}/card/${id}${params.size ? `?${params}` : ""}`);
  // Stable so memoized cards don't re-render on every board render.
  const onOpen = useCallback(
    (id: number) => {
      if (Date.now() - lastDrop.current < 300) return;
      setSelected(id);
      navigate(`/p/${pid}/card/${id}${params.size ? `?${params}` : ""}`);
    },
    [navigate, pid, params],
  );
  const step = (d: number) => {
    if (!flat.length) return;
    const i = flat.findIndex((c) => c.id === (selected ?? openId));
    const next = flat[Math.max(0, Math.min(flat.length - 1, i < 0 ? 0 : i + d))];
    setSelected(next.id);
    document.getElementById(`card-${next.id}`)?.scrollIntoView({ block: "nearest", inline: "nearest" });
    if (openId) open(next.id);
  };
  useHotkeys({
    n: () => setCreating(true),
    j: () => step(1),
    k: () => step(-1),
    Enter: () => selected && open(selected),
    o: () => selected && open(selected),
  });

  const setFilter = (k: string, v: string) => {
    const p = new URLSearchParams(params);
    if (v) p.set(k, v);
    else p.delete(k);
    setParams(p, { replace: true });
  };

  if (cards.isPending) return <Loading what="board" />;
  if (cards.error) return <ErrorNote error={cards.error} />;

  return (
    <div className="board-page">
      <div className="toolbar">
        <button className="primary small" onClick={() => setCreating(true)} title="New card (n)">
          New card
        </button>
        <label className="inline">
          Tier
          <select value={tierFilter} onChange={(e) => setFilter("tier", e.target.value)}>
            <option value="">all</option>
            <option value="low">low</option>
            <option value="medium">medium</option>
            <option value="high">high</option>
            <option value="none">not set</option>
          </select>
        </label>
        <label className="inline">
          Label
          <select value={labelFilter} onChange={(e) => setFilter("label", e.target.value)}>
            <option value="">all</option>
            {labels.map((l) => (
              <option key={l}>{l}</option>
            ))}
          </select>
        </label>
        <span className="muted small">
          {visible.length} of {all.length} cards · keys: n new, j/k move, Enter open
        </span>
      </div>

      <DndContext
        sensors={sensors}
        collisionDetection={collision}
        onDragStart={onDragStart}
        onDragEnd={onDragEnd}
        onDragCancel={() => setDragging(null)}
      >
        <div className="board">
          {COLUMNS.map((col) => (
            <ColumnView
              key={col}
              column={col}
              project={project}
              cards={byColumn.get(col) ?? []}
              byId={byId}
              latest={latest.data ?? {}}
              selected={selected ?? openId}
              onOpen={onOpen}
            />
          ))}
        </div>
        <DragOverlay>
          {dragging && <CardChip card={dragging} run={latest.data?.[dragging.id]} blocked={isBlocked(dragging, byId)} overlay />}
        </DragOverlay>
      </DndContext>

      {creating && <NewCardDialog projectId={pid} onClose={() => setCreating(false)} />}
      {openId && (
        <CardDrawer
          cardId={openId}
          allCards={all}
          onClose={() => navigate(`/p/${pid}${params.size ? `?${params}` : ""}`)}
        />
      )}
    </div>
  );
}

function ColumnView(props: {
  column: Column;
  project?: Project;
  cards: Card[];
  byId: Map<number, Card>;
  latest: LatestRuns;
  selected?: number;
  onOpen: (id: number) => void;
}) {
  const { column, project, cards } = props;
  const { setNodeRef, isOver } = useDroppable({ id: `col:${column}` });
  const qc = useQueryClient();
  const modal = MODAL_COLUMNS.includes(column);
  const mode = project?.settings.column_modes?.[column] ?? "auto";
  const setMode = useMutation({
    mutationFn: (m: "auto" | "manual") =>
      unwrap(
        api.PUT("/api/projects/{id}/columns/{column}/mode", {
          params: { path: { id: project!.id, column } },
          body: { mode: m },
        }),
      ),
    onSuccess: (p) => qc.setQueryData<Project[]>(qk.projects, (l) => l?.map((x) => (x.id === p.id ? p : x))),
  });

  return (
    <section className={`column col-${column}${isOver ? " drop-over" : ""}`} aria-label={COLUMN_LABEL[column]}>
      <header className="column-head">
        <h3>{COLUMN_LABEL[column]}</h3>
        <span className="count">{cards.length}</span>
        {modal && project && (
          <button
            className={`mode mode-${mode}`}
            title={
              mode === "auto"
                ? "Auto: the stage runs as soon as a card arrives. Click for manual."
                : "Manual: cards wait for a drag before the stage runs. Click for auto."
            }
            disabled={setMode.isPending}
            onClick={() => setMode.mutate(mode === "auto" ? "manual" : "auto")}
          >
            {mode}
          </button>
        )}
      </header>
      <SortableContext items={cards.map((c) => c.id)} strategy={verticalListSortingStrategy}>
        <div className="column-body" ref={setNodeRef}>
          {cards.map((c) => (
            <SortableCard
              key={c.id}
              card={c}
              run={props.latest[c.id]}
              blocked={isBlocked(c, props.byId)}
              selected={props.selected === c.id}
              onOpen={props.onOpen}
            />
          ))}
          {cards.length === 0 && <div className="column-empty muted">—</div>}
        </div>
      </SortableContext>
    </section>
  );
}

type LatestRun = LatestRuns[number];

// Memoized: each card gets only its own latest run and derived flags, so an
// update to one card or run re-renders only that card.
const SortableCard = memo(function SortableCard({
  card,
  run,
  blocked,
  selected,
  onOpen,
}: {
  card: Card;
  run?: LatestRun;
  blocked: boolean;
  selected: boolean;
  onOpen: (id: number) => void;
}) {
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({ id: card.id });
  return (
    <div
      ref={setNodeRef}
      id={`card-${card.id}`}
      style={{ transform: CSS.Translate.toString(transform), transition, opacity: isDragging ? 0.35 : 1 }}
      {...attributes}
      {...listeners}
      onClick={() => onOpen(card.id)}
      onKeyDown={(e) => {
        if (e.key === "Enter" && !isDragging) onOpen(card.id);
        else listeners?.onKeyDown?.(e);
      }}
    >
      <CardChip card={card} run={run} blocked={blocked} selected={selected} />
    </div>
  );
});

export const CardChip = memo(function CardChip({
  card,
  run,
  blocked,
  selected,
  overlay,
}: {
  card: Card;
  run?: LatestRun;
  blocked: boolean;
  selected?: boolean;
  overlay?: boolean;
}) {
  return (
    <article className={`chip-card${selected ? " selected" : ""}${overlay ? " overlay" : ""}${card.is_draft ? " draft" : ""}`}>
      <div className="chip-top">
        <span className="mono muted">{card.key}</span>
        <TierBadge tier={card.risk_tier} />
        {card.kind !== "normal" && <span className="badge">{card.kind}</span>}
        <span className="grow" />
        {run && <BackendMark name={run.backend} title={`${run.role} on ${run.backend}`} />}
        {card.run_state === "running" && <Spinner />}
      </div>
      <div className="chip-title">{card.title}</div>
      <div className="chip-badges">
        {blocked && (
          <span className="badge warn" title="Waiting on a card that is not Done">
            blocked
          </span>
        )}
        {card.held_for && (
          <span className="badge info" title="Column is manual: drag the card on to start the stage">
            held for {COLUMN_LABEL[card.held_for as Column] ?? card.held_for}
          </span>
        )}
        {card.spec_requested && card.column === "todo" && <span className="badge info">spec check requested</span>}
        {card.is_draft && <span className="badge">draft</span>}
        {card.merged && <span className="badge ok">merged</span>}
        {(card.labels ?? []).map((l) => (
          <span key={l} className="label">
            {l}
          </span>
        ))}
      </div>
    </article>
  );
});
