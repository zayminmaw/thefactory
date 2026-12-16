import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  closestCenter,
  DndContext,
  DragOverlay,
  KeyboardSensor,
  PointerSensor,
  MeasuringStrategy,
  pointerWithin,
  useDroppable,
  useSensor,
  useSensors,
  type CollisionDetection,
  type DragEndEvent,
  type DragOverEvent,
  type DragStartEvent,
} from "@dnd-kit/core";
import { arrayMove, SortableContext, sortableKeyboardCoordinates, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { api, unwrap } from "../api/client";
import { qk, useCards, useGates } from "../api/queries";
import { COLUMN_LABEL, COLUMNS, MODAL_COLUMNS, type Card, type Column, type Gate, type Project } from "../api/types";
import { Spinner, TierBadge } from "../components/Badges";
import { CardDrawer } from "../components/CardDrawer";
import { NewCardDialog } from "../components/NewCardDialog";
import { IconAlert, IconArrowRight, IconBoard, IconLock, IconPlus, IconRefresh } from "../components/icons";
import { useToast } from "../components/Toast";
import { Badge, Button, cx, EmptyState, ErrorNote, Loading } from "../components/ui";
import { humanize } from "../lib/format";
import { GATE_LABEL, gateReason } from "../lib/gates";
import { useHotkeys, useProject, useProjectId } from "../hooks";
import { latestRunKey, type LatestRuns } from "../live/stream";
import { applyMove, awaitsMerge, blockState, boardColumn, classifyMove, isSpecPending, positionAt, sortCards, type BlockState, type MoveVerdict } from "../lib/moves";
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
  const gates = useGates(pid);
  const gateByCard = useMemo(() => {
    const m = new Map<number, Gate>();
    for (const g of gates.data ?? []) if (g.card_id != null && g.status === "open" && !m.has(g.card_id)) m.set(g.card_id, g);
    return m;
  }, [gates.data]);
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
  // Columns stay laid out for dragging until the drop animation has finished,
  // so nothing shifts under the card while it settles.
  const [layout, setLayout] = useState<Card | null>(null);
  const [overCol, setOverCol] = useState<Column | null>(null);
  // Decided when the card is dropped (the overlay reads it after the drag state clears).
  const [animateDrop, setAnimateDrop] = useState(true);
  const settle = useRef<ReturnType<typeof setTimeout>>(undefined);
  const endDrag = () => {
    setDragging(null);
    setOverCol(null);
    clearTimeout(settle.current);
    settle.current = setTimeout(() => setLayout(null), DROP_MS + 30);
  };
  useEffect(() => () => clearTimeout(settle.current), []);

  useEffect(() => {
    rememberProject(pid);
  }, [pid]);

  const all = cards.data ?? [];
  const byId = useMemo(() => new Map(all.map((c) => [c.id, c])), [all]);
  const unmerged = all.some(awaitsMerge);
  const labels = useMemo(() => [...new Set(all.flatMap((c) => c.labels))].sort(), [all]);
  const visible = useMemo(
    () =>
      all.filter(
        (c) =>
          (!tierFilter || (tierFilter === "none" ? c.risk_tier === "" : c.risk_tier === tierFilter)) &&
          (!labelFilter || c.labels.includes(labelFilter)),
      ),
    [all, tierFilter, labelFilter],
  );
  const byColumn = useMemo(() => {
    const m = new Map<Column, Card[]>(COLUMNS.map((c) => [c, []]));
    for (const c of sortCards(visible)) m.get(boardColumn(c))?.push(c);
    return m;
  }, [visible]);
  const flat = useMemo(() => COLUMNS.flatMap((c) => byColumn.get(c) ?? []), [byColumn]);

  const checkMerges = useMutation({
    mutationFn: () => unwrap(api.POST("/api/projects/{id}/merges/check", { params: { path: { id: pid } } })),
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: qk.cards(pid) });
      if (r.merged.length) toast(`Merged: ${r.merged.join(", ")}. Cards waiting on ${r.merged.length > 1 ? "them" : "it"} start shortly.`, "ok");
      if (r.waiting.length) toast(`Not merged yet: ${r.waiting.join(", ")}.`, "info");
      if (!r.merged.length && !r.waiting.length) toast("No pushed cards are waiting for a merge.", "info");
    },
  });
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
    onSuccess: (card) => {
      qc.setQueryData<Card[]>(qk.cards(pid), (l) => l?.map((c) => (c.id === card.id ? card : c)));
      qc.setQueryData(qk.card(card.id), card);
    },
  });

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 5 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  );

  // A drop ends with a click on the card under the pointer; don't open the drawer for it.
  const lastDrop = useRef(0);
  const onDragStart = (e: DragStartEvent) => {
    const c = byId.get(Number(e.active.id)) ?? null;
    clearTimeout(settle.current);
    setDragging(c);
    if (c) setLayout(c);
  };
  const onDragOver = (e: DragOverEvent) => setOverCol(e.over ? columnOf(String(e.over.id)) : null);
  const columnOf = (overId: string): Column | null => {
    if (overId.startsWith("col:")) return overId.slice(4) as Column;
    const c = byId.get(Number(overId));
    return c ? boardColumn(c) : null;
  };

  const onDragEnd = (e: DragEndEvent) => {
    const card = byId.get(Number(e.active.id));
    const overId = e.over ? String(e.over.id) : null;
    const to = overId ? columnOf(overId) : null;
    const verdict = card && to ? classifyMove(card, to) : null;
    // Cards that change column (including To do -> Ready, drawn as pending in Ready) land without a fly-back.
    setAnimateDrop(!(verdict?.kind === "release" || verdict?.kind === "reset" || verdict?.kind === "request_ready"));
    endDrag();
    lastDrop.current = Date.now();
    if (!card || !overId || !to || !verdict) return;
    const overCard = overId.startsWith("col:") ? undefined : byId.get(Number(overId));
    if (verdict.kind === "invalid") {
      toast(`${card.key}: ${verdict.reason}`, "error");
      return;
    }
    // Ready also draws To do cards waiting on a spec check. Their positions are To do positions, so the
    // drop is placed in the on-screen order, and the new position comes only from cards really in `to`.
    const shown = byColumn.get(to) ?? [];
    const inColumn = (c: Card) => c.column === to && c.id !== card.id;
    let order: Card[]; // on-screen order of the target column after the drop, including the moved card
    if (to === card.column) {
      if (!overCard || overCard.id === card.id) return; // dropped on itself or on empty column space
      const from = shown.findIndex((c) => c.id === card.id);
      const over = shown.findIndex((c) => c.id === overCard!.id);
      order = arrayMove(shown, from, over);
    } else {
      const without = shown.filter((c) => c.id !== card.id);
      const idx = overCard ? without.findIndex((c) => c.id === overCard!.id) : -1;
      order = [...without];
      order.splice(idx < 0 ? without.length : idx, 0, card);
    }
    const at = order.slice(0, order.findIndex((c) => c.id === card.id)).filter(inColumn).length;
    let position: number | undefined = positionAt(order.filter(inColumn), at);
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

  const filtered = tierFilter || labelFilter;
  return (
    <div className="flex h-full flex-col">
      <header className="flex min-h-14 shrink-0 flex-wrap items-center gap-3 border-b border-line bg-surface px-6 py-2">
        <div className="mr-2 flex items-baseline gap-2">
          <h1 className="text-[15px] font-semibold tracking-tight">{project?.name ?? "Board"}</h1>
          <span className="text-xs text-ink-faint tabular-nums">
            {filtered ? `${visible.length} of ${all.length}` : all.length} cards
          </span>
        </div>
        <FilterSelect label="Tier" value={tierFilter} onChange={(v) => setFilter("tier", v)}>
          <option value="">Any tier</option>
          <option value="low">Low</option>
          <option value="medium">Medium</option>
          <option value="high">High</option>
          <option value="none">Not set</option>
        </FilterSelect>
        <FilterSelect label="Label" value={labelFilter} onChange={(v) => setFilter("label", v)}>
          <option value="">Any label</option>
          {labels.map((l) => (
            <option key={l} value={l}>
              #{l}
            </option>
          ))}
        </FilterSelect>
        {filtered && (
          <Button variant="ghost" onClick={() => setParams(new URLSearchParams(), { replace: true })}>
            Clear
          </Button>
        )}
        <span className="flex-1" />
        {unmerged && (
          <Button
            onClick={() => checkMerges.mutate()}
            disabled={checkMerges.isPending}
            title="Fetch now and mark pushed cards you have merged, so the cards waiting on them can start"
          >
            {checkMerges.isPending ? <Spinner /> : <IconRefresh size={14} />} Check for merges
          </Button>
        )}
        <span className="hidden items-center gap-1.5 text-xs text-ink-faint xl:flex">
          <kbd>n</kbd> new <kbd>j</kbd>
          <kbd>k</kbd> move <kbd>↵</kbd> open
        </span>
        <Button variant="primary" onClick={() => setCreating(true)} title="New card (n)">
          <IconPlus size={14} /> New card
        </Button>
      </header>
      {gates.error && (
        <div className="px-6 pt-3">
          <ErrorNote error={gates.error} />
        </div>
      )}

      {all.length === 0 ? (
        <div className="flex flex-1 items-center justify-center">
          <EmptyState
            icon={<IconBoard size={18} />}
            title="No cards yet"
            action={
              <div className="flex gap-2">
                <Button variant="primary" onClick={() => setCreating(true)}>
                  <IconPlus size={14} /> New card
                </Button>
                <Button onClick={() => navigate(`/p/${pid}/ideas`)}>Start from an idea</Button>
              </div>
            }
          >
            Write a card yourself, or describe an idea and let the Ticket Writer draft cards for you.
          </EmptyState>
        </div>
      ) : (
        <DndContext
          sensors={sensors}
          collisionDetection={collision}
          // Columns resize (animated) when a drag starts, so drop targets are re-measured
          // every 60 ms while the pointer moves instead of only once at the start.
          measuring={{ droppable: { strategy: MeasuringStrategy.Always, frequency: 60 } }}
          onDragStart={onDragStart}
          onDragOver={onDragOver}
          onDragEnd={onDragEnd}
          onDragCancel={endDrag}
        >
          <div className="flex min-h-0 flex-1 gap-2 overflow-x-auto px-4 py-4 scrollbar-thin">
            {COLUMNS.map((col) => (
              <ColumnView
                key={col}
                column={col}
                project={project}
                cards={byColumn.get(col) ?? []}
                byId={byId}
                latest={latest.data ?? {}}
                gateByCard={gateByCard}
                selected={selected ?? openId}
                verdict={layout ? classifyMove(layout, col) : undefined}
                onOpen={onOpen}
              />
            ))}
          </div>
          <DragOverlay
            // A card dropped into another column appears there at once; animating the
            // overlay back to its old slot would look like it bounced. Reorders and
            // refused drops do animate back, which is the right feedback for them.
            dropAnimation={animateDrop ? { duration: DROP_MS, easing: "cubic-bezier(0.2, 0.8, 0.2, 1)" } : null}
          >
            {dragging && (
              <div className="relative">
                <DropHint card={dragging} over={overCol} />
                <CardChip
                  card={dragging}
                  run={latest.data?.[dragging.id]}
                  gate={gateByCard.get(dragging.id)}
                  blocked={blockState(dragging, byId)}
                  overlay
                />
              </div>
            )}
          </DragOverlay>
        </DndContext>
      )}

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

function FilterSelect({ label, value, onChange, children }: { label: string; value: string; onChange: (v: string) => void; children: React.ReactNode }) {
  return (
    <select
      aria-label={label}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      className={cx("h-7 w-auto py-0 text-[13px]", value && "border-accent-line bg-accent-soft text-accent")}
    >
      {children}
    </select>
  );
}

/** Stage colour per column: a small dot in the header. */
const COLUMN_DOT: Record<Column, string> = {
  todo: "bg-ink-faint",
  ready: "bg-info",
  planning: "bg-accent",
  building: "bg-accent",
  review: "bg-accent",
  verifying: "bg-accent",
  done: "bg-ok",
  needs_you: "bg-err",
};

const DROP_MS = 220;

/** What a drop does, in words, per move kind. */
const MOVE_LABEL: Record<MoveVerdict["kind"], (to: Column) => string> = {
  reorder: () => "Reorder",
  request_ready: () => "Request spec check",
  release: (to) => `Start ${COLUMN_LABEL[to]}`,
  reset: () => "Send back to To do",
  invalid: (to) => `Can't drop in ${COLUMN_LABEL[to]}`,
};

/** A label above the dragged card naming the target column and what dropping does. */
function DropHint({ card, over }: { card: Card; over: Column | null }) {
  if (!over) return null;
  const v = classifyMove(card, over);
  const bad = v.kind === "invalid";
  return (
    <div
      className={cx(
        "absolute -top-8 left-0 flex max-w-[22rem] items-center gap-1.5 rounded-md px-2 py-1 text-xs font-medium whitespace-nowrap shadow-pop",
        bad ? "bg-err text-white" : "bg-accent text-accent-ink",
      )}
    >
      {bad ? <IconAlert size={12} /> : <IconArrowRight size={12} />}
      <span className="truncate">{bad ? `${MOVE_LABEL.invalid(over)}: ${v.reason}` : v.kind === "reorder" ? `Reorder in ${COLUMN_LABEL[over]}` : `${COLUMN_LABEL[over]} · ${MOVE_LABEL[v.kind](over)}`}</span>
    </div>
  );
}

function ColumnView(props: {
  column: Column;
  project?: Project;
  cards: Card[];
  byId: Map<number, Card>;
  latest: LatestRuns;
  gateByCard: Map<number, Gate>;
  selected?: number;
  /** What dropping the dragged card here would do; set while a drag is in progress or settling. */
  verdict?: MoveVerdict;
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
  const needsYou = column === "needs_you";
  const v = props.verdict;
  const dragging = v !== undefined;
  const blocked = v?.kind === "invalid";
  // At rest, empty columns fold to rails. During a drag, columns the card may go to
  // open up and say what dropping does; the rest fold and dim, with the reason.
  const rail = dragging ? blocked : cards.length === 0;

  return (
    <section
      ref={rail ? setNodeRef : undefined}
      aria-label={rail && cards.length === 0 ? `${COLUMN_LABEL[column]} (empty)` : COLUMN_LABEL[column]}
      title={blocked ? `Can't drop here: ${v.reason}` : rail ? `${COLUMN_LABEL[column]}: ${cards.length || "empty"}` : undefined}
      className={cx(
        "flex shrink-0 flex-col overflow-hidden rounded-xl transition-[width,background-color,border-color] duration-200 ease-out",
        rail ? "w-10 items-center border border-dashed border-line" : "w-[17rem]",
        needsYou
          ? cx("sticky right-0 z-10 border border-solid border-err/25 bg-err-soft", !rail && "shadow-[-12px_0_24px_-12px_rgb(0_0_0/0.12)]")
          : !rail && "bg-sunken/60",
        blocked && "cursor-not-allowed opacity-40",
        isOver && (blocked ? "border-err" : rail ? "border-accent bg-accent-soft" : "bg-accent-soft ring-2 ring-accent"),
      )}
    >
      {rail ? (
        <div className="flex flex-col items-center gap-3 py-3">
          <span className={cx("size-2 rounded-full", COLUMN_DOT[column])} />
          <span className={cx("text-xs font-medium whitespace-nowrap [writing-mode:vertical-rl]", needsYou ? "text-err" : "text-ink-faint")}>
            {COLUMN_LABEL[column]}
            {cards.length > 0 && ` · ${cards.length}`}
          </span>
          {modal && mode === "manual" && <IconLock size={12} className="text-ink-faint" aria-label="manual" />}
        </div>
      ) : (
        <>
          <header className="flex h-10 w-[17rem] shrink-0 items-center gap-2 px-3">
            <span className={cx("size-2 rounded-full", COLUMN_DOT[column])} />
            <h3 className={cx("text-[13px] font-semibold", needsYou ? "text-err" : "text-ink")}>{COLUMN_LABEL[column]}</h3>
            <span className="text-xs text-ink-faint tabular-nums">{cards.length}</span>
            <span className="flex-1" />
            {modal && project && (
              <button
                type="button"
                className={cx(
                  "flex h-5 cursor-pointer items-center gap-1 rounded-full px-2 text-[11px] font-medium transition-colors",
                  mode === "auto" ? "text-ink-faint hover:bg-subtle hover:text-ink" : "bg-warn-soft text-warn",
                )}
                title={
                  mode === "auto"
                    ? "Auto: the stage runs as soon as a card arrives. Click to hold cards here (manual)."
                    : "Manual: cards wait here until you drag them on. Click to run automatically."
                }
                disabled={setMode.isPending}
                onClick={() => setMode.mutate(mode === "auto" ? "manual" : "auto")}
              >
                {mode === "manual" && <IconLock size={11} />}
                {mode === "auto" ? "Auto" : "Manual"}
              </button>
            )}
          </header>
          <SortableContext items={cards.map((c) => c.id)} strategy={verticalListSortingStrategy}>
            <div className="flex min-h-16 w-[17rem] flex-1 flex-col gap-2 overflow-y-auto px-2 pb-2 scrollbar-thin" ref={setNodeRef}>
              {cards.map((c) => (
                <SortableCard
                  key={c.id}
                  card={c}
                  run={props.latest[c.id]}
                  gate={props.gateByCard.get(c.id)}
                  blocked={blockState(c, props.byId)}
                  selected={props.selected === c.id}
                  onOpen={props.onOpen}
                />
              ))}
              {cards.length === 0 && (
                <div
                  className={cx(
                    "flex flex-1 items-center justify-center rounded-lg border-2 border-dashed text-xs font-medium transition-colors",
                    isOver ? "border-accent text-accent" : "border-line-strong text-ink-faint",
                  )}
                >
                  {v ? MOVE_LABEL[v.kind](column) : `Drop in ${COLUMN_LABEL[column]}`}
                </div>
              )}
            </div>
          </SortableContext>
        </>
      )}
    </section>
  );
}

type LatestRun = LatestRuns[number];

// Memoized: each card gets only its own latest run and derived flags, so an
// update to one card or run re-renders only that card.
const SortableCard = memo(function SortableCard({
  card,
  run,
  gate,
  blocked,
  selected,
  onOpen,
}: {
  card: Card;
  run?: LatestRun;
  gate?: Gate;
  blocked: BlockState;
  selected: boolean;
  onOpen: (id: number) => void;
}) {
  // A card waiting on its spec check can't be moved until the check is done.
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({ id: card.id, disabled: isSpecPending(card) });
  return (
    <div
      ref={setNodeRef}
      id={`card-${card.id}`}
      className="rounded-lg outline-none focus-visible:ring-2 focus-visible:ring-accent"
      style={{ transform: CSS.Translate.toString(transform), transition, opacity: isDragging ? 0.35 : 1 }}
      {...attributes}
      {...listeners}
      onClick={() => onOpen(card.id)}
      onKeyDown={(e) => {
        if (e.key === "Enter" && !isDragging) onOpen(card.id);
        else listeners?.onKeyDown?.(e);
      }}
    >
      <CardChip card={card} run={run} gate={gate} blocked={blocked} selected={selected} />
    </div>
  );
});

export const CardChip = memo(function CardChip({
  card,
  run,
  gate,
  blocked,
  selected,
  overlay,
}: {
  card: Card;
  run?: LatestRun;
  gate?: Gate;
  blocked: BlockState;
  selected?: boolean;
  overlay?: boolean;
}) {
  const running = card.run_state === "running";
  const pending = isSpecPending(card);
  return (
    <article
      className={cx(
        "group cursor-pointer rounded-lg border bg-surface p-3 shadow-card transition-[border-color,box-shadow] hover:border-line-strong",
        selected ? "border-accent ring-2 ring-accent/20" : "border-line",
        overlay && "rotate-[1.5deg] shadow-pop",
        card.is_draft && "border-dashed opacity-75",
        pending && "cursor-default border-dashed border-info/40",
      )}
    >
      <div className="flex items-center gap-1.5">
        <span className="font-mono text-[11px] font-medium text-ink-faint">{card.key}</span>
        {card.type !== "feature" && <span className="text-[11px] text-ink-faint">· {card.type}</span>}
        <span className="flex-1" />
        <TierBadge tier={card.risk_tier} compact />
      </div>
      <div className="mt-1.5 text-[13px] leading-snug font-medium text-ink">{card.title}</div>

      {gate ? (
        <div className="mt-2.5 flex items-start gap-1.5 rounded-md bg-err-soft px-2 py-1.5 text-[12px] text-err">
          <IconAlert size={13} className="mt-px shrink-0" />
          <span className="min-w-0">
            <b className="font-semibold">{GATE_LABEL[gate.kind]}</b>
            {gate.summary && <span className="line-clamp-2 text-ink-muted">{gateReason(gate.summary, 110)}</span>}
          </span>
        </div>
      ) : pending ? (
        <div className="mt-2.5 flex items-center gap-1.5 text-[12px] text-info" title="Moves into Ready when the Spec Checker passes">
          {running ? <Spinner className="size-3 border-info/25 border-t-info" /> : <span className="size-1.5 rounded-full bg-info animate-pulse-dot" />}
          <span className="font-medium">{running ? "Checking spec…" : "Spec check queued"}</span>
        </div>
      ) : running ? (
        <div className="mt-2.5 flex items-center gap-1.5 text-[12px] text-accent">
          <Spinner className="size-3" />
          <span className="truncate font-medium">{run ? humanize(run.role) : "Running"}</span>
          {run && <span className="truncate text-ink-faint">on {run.backend}</span>}
        </div>
      ) : null}

      {(blocked || card.held_for || card.is_draft || card.merged || awaitsMerge(card) || card.kind !== "normal" || card.labels.length > 0) && (
        <div className="mt-2.5 flex flex-wrap items-center gap-1">
          {blocked === "card" && (
            <Badge tone="warn" title="Waiting on a card that is not Done">
              Blocked
            </Badge>
          )}
          {blocked === "merge" && (
            <Badge tone="info" title="The cards it waits on are Done. It starts once you merge their branches (checked every 5 minutes, or use Check for merges). If a merge is not detected, use Mark merged in that card's menu.">
              Waits for merge
            </Badge>
          )}
          {card.held_for && (
            <Badge tone="info" title="Column is manual: drag the card on to start the stage">
              Waiting for {COLUMN_LABEL[card.held_for as Column] ?? card.held_for}
            </Badge>
          )}
          {card.is_draft && <Badge>Draft</Badge>}
          {card.merged && <Badge tone="ok">Merged</Badge>}
          {awaitsMerge(card) &&
            (card.auto_merge ? (
              <Badge tone="info" title="The factory merges its pull request once GitHub's checks pass.">
                Merging
              </Badge>
            ) : (
              <Badge tone="warn" title="Pushed. Open and merge its pull request; cards waiting on it start after that. If the merge is not detected, or you closed the pull request, use Mark merged in the card's menu.">
                Not merged
              </Badge>
            ))}
          {card.kind !== "normal" && <Badge tone="accent">{card.kind}</Badge>}
          {card.labels.map((l) => (
            <span key={l} className="text-[11px] text-ink-faint">
              #{l}
            </span>
          ))}
        </div>
      )}
    </article>
  );
});
