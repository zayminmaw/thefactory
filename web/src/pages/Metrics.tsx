import { useMetrics } from "../api/queries";
import type { Metrics } from "../api/types";
import { IconChart } from "../components/icons";
import { cx, EmptyState, ErrorNote, Loading, Page, PageHeader, Panel } from "../components/ui";
import { useProjectId } from "../hooks";
import { num, pct, humanize } from "../lib/format";
import { formatCost, formatTokens } from "../lib/runEvents";

type Week = Metrics["weeks"][number];

interface Kpi {
  label: string;
  get: (w: Week) => number;
  fmt: (n: number) => string;
  /** Whether a rise is good news; undefined = neutral (no colour on the delta). */
  upIsGood?: boolean;
  hint: string;
}

const KPIS: Kpi[] = [
  { label: "Cards done", get: (w) => w.done, fmt: (n) => String(n), upIsGood: true, hint: "Cards that reached Done" },
  { label: "Escape rate", get: (w) => w.escape_rate, fmt: pct, upIsGood: false, hint: "Done cards later reverted or followed by a linked bug card" },
  { label: "First-pass CI", get: (w) => w.first_pass_ci_rate, fmt: pct, upIsGood: true, hint: "Cards green on the Implementer's first CI run" },
  { label: "Lead time", get: (w) => w.lead_time_hours, fmt: (n) => `${num(n)}h`, upIsGood: false, hint: "To do to Done" },
  { label: "Human wait", get: (w) => w.human_wait_hours, fmt: (n) => `${num(n)}h`, upIsGood: false, hint: "Time cards spent in Needs you" },
  { label: "Cost", get: (w) => w.cost_usd, fmt: formatCost, hint: "Estimated agent cost" },
];

export function MetricsPage() {
  const pid = useProjectId()!;
  const m = useMetrics(pid);
  if (m.isPending) return <Loading what="metrics" />;
  if (m.error) return <ErrorNote error={m.error} />;
  const asc = [...m.data.weeks].sort((a, b) => a.week.localeCompare(b.week));
  const weeks = [...asc].reverse();
  const usage = [...m.data.usage].sort((a, b) => b.runs - a.runs || b.cost_usd - a.cost_usd);
  const maxRuns = Math.max(1, ...usage.map((u) => u.runs));

  return (
    <Page wide>
      <PageHeader
        title="Metrics"
        description="Escape rate matters most: Done cards later reverted or followed by a linked bug card. Use these numbers to give the factory more autonomy or less."
      />
      {weeks.length === 0 ? (
        <EmptyState icon={<IconChart size={18} />} title="No data yet">
          Numbers appear once cards start moving through the pipeline.
        </EmptyState>
      ) : (
        <>
          <section aria-label="This week" className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
            {KPIS.map((k) => (
              <StatTile key={k.label} kpi={k} weeks={asc} />
            ))}
          </section>

          <Panel title="Per week" description="Most recent first. Hover a heading for its definition." bodyClassName="p-0">
            <div className="overflow-x-auto">
              <table className="w-full text-[13px]">
                <thead className="text-left text-xs text-ink-muted">
                  <tr className="border-b border-line">
                    <Th>Week</Th>
                    <Th n title="Cards that reached Done">Done</Th>
                    <Th n title="Done cards later reverted or followed by a linked bug card">Escape rate</Th>
                    <Th n title="Cards green on the Implementer's first CI run">First-pass CI</Th>
                    <Th n title="Average Fixer tries per card">Fixer tries</Th>
                    <Th n title="Share of cards that used every Fixer try">Fixer limit</Th>
                    <Th n title="Review rounds that failed">Review rejections</Th>
                    <Th n title="Cards the Spec Checker bounced">Spec rejections</Th>
                    <Th n title="Time cards spent in Needs you">Human wait</Th>
                    <Th n title="To do to Done">Lead time</Th>
                    <Th n>Runs</Th>
                    <Th n>Cost</Th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line tabular-nums">
                  {weeks.map((w) => (
                    <tr key={w.week} className="hover:bg-subtle">
                      <td className="px-4 py-2.5 font-mono text-xs whitespace-nowrap">{w.week}</td>
                      <Td>{w.done}</Td>
                      <Td className={w.escape_rate > 0 ? "font-semibold text-warn" : ""}>{pct(w.escape_rate)}</Td>
                      <Td>{pct(w.first_pass_ci_rate)}</Td>
                      <Td>{num(w.avg_fixer_tries)}</Td>
                      <Td>{pct(w.fixer_limit_share)}</Td>
                      <Td>{pct(w.review_rejection_rate)}</Td>
                      <Td>{pct(w.spec_rejection_rate)}</Td>
                      <Td>{num(w.human_wait_hours)}h</Td>
                      <Td>{num(w.lead_time_hours)}h</Td>
                      <Td>{w.runs}</Td>
                      <Td>{formatCost(w.cost_usd)}</Td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>

          <Panel title="Usage by role and backend" description="Runs, tokens and estimated cost, all weeks." bodyClassName="p-0">
            {usage.length === 0 ? (
              <p className="p-4 text-[13px] text-ink-faint">No runs yet.</p>
            ) : (
              <table className="w-full text-[13px]">
                <thead className="text-left text-xs text-ink-muted">
                  <tr className="border-b border-line">
                    <Th>Role</Th>
                    <Th>Backend</Th>
                    <Th>Runs</Th>
                    <Th n>Prompt tokens</Th>
                    <Th n>Peak context (avg)</Th>
                    <Th n>Cost (estimate)</Th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {usage.map((u) => (
                    <tr key={`${u.role}-${u.backend}`} className="hover:bg-subtle">
                      <td className="px-4 py-2.5 font-medium">{humanize(u.role)}</td>
                      <td className="px-4 py-2.5 font-mono text-xs text-ink-muted">{u.backend}</td>
                      <td className="w-1/2 px-4 py-2.5">
                        <div className="flex items-center gap-3" title={`${u.runs} runs`}>
                          <div className="h-2 flex-1 rounded-full bg-accent-soft">
                            <div className="h-2 rounded-full bg-accent" style={{ width: `${(u.runs / maxRuns) * 100}%` }} />
                          </div>
                          <span className="w-8 text-right tabular-nums">{u.runs}</span>
                        </div>
                      </td>
                      <Td>{formatTokens(u.prompt_tokens)}</Td>
                      <Td>{formatTokens(u.avg_peak_context)}</Td>
                      <Td>{formatCost(u.cost_usd)}</Td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </Panel>
        </>
      )}
    </Page>
  );
}

function Th({ children, n, title }: { children: React.ReactNode; n?: boolean; title?: string }) {
  return (
    <th title={title} className={cx("px-4 py-2.5 font-medium whitespace-nowrap", n && "text-right", title && "cursor-help")}>
      {children}
    </th>
  );
}

function Td({ children, className }: { children: React.ReactNode; className?: string }) {
  return <td className={cx("px-4 py-2.5 text-right", className)}>{children}</td>;
}

/** Latest week's value, change vs the week before, and a 12-week sparkline. */
function StatTile({ kpi, weeks }: { kpi: Kpi; weeks: Week[] }) {
  const series = weeks.slice(-12).map(kpi.get);
  const cur = series[series.length - 1] ?? 0;
  const prev = series.length > 1 ? series[series.length - 2] : undefined;
  const diff = prev === undefined ? undefined : cur - prev;
  const good = diff === undefined || diff === 0 || kpi.upIsGood === undefined ? undefined : diff > 0 === kpi.upIsGood;
  return (
    <div className="flex flex-col gap-1 rounded-xl border border-line bg-surface p-4 shadow-card" title={kpi.hint}>
      <span className="text-xs font-medium text-ink-muted">{kpi.label}</span>
      <span className="text-2xl font-semibold tracking-tight">{kpi.fmt(cur)}</span>
      <div className="flex items-end justify-between gap-2">
        <span className={cx("text-xs", good === undefined ? "text-ink-faint" : good ? "text-ok" : "text-err")}>
          {diff === undefined ? "first week" : diff === 0 ? "no change vs last week" : `${diff > 0 ? "▲" : "▼"} ${kpi.fmt(Math.abs(diff))} vs last week`}
        </span>
        {series.length > 1 && <Sparkline values={series} fmt={kpi.fmt} />}
      </div>
    </div>
  );
}

function Sparkline({ values, fmt }: { values: number[]; fmt: (n: number) => string }) {
  const w = 64;
  const h = 22;
  const max = Math.max(...values);
  const min = Math.min(...values);
  const span = max - min || 1;
  const pts = values.map((v, i) => [(i / (values.length - 1)) * (w - 4) + 2, h - 3 - ((v - min) / span) * (h - 6)] as const);
  const last = pts[pts.length - 1];
  return (
    <svg width={w} height={h} className="shrink-0 overflow-visible" role="img" aria-label={`Trend: ${values.map(fmt).join(", ")}`}>
      <polyline
        points={pts.map(([x, y]) => `${x},${y}`).join(" ")}
        fill="none"
        stroke="var(--color-ink-faint)"
        strokeWidth={1.5}
        strokeLinejoin="round"
        strokeLinecap="round"
      />
      <circle cx={last[0]} cy={last[1]} r={3} fill="var(--color-accent)" stroke="var(--color-surface)" strokeWidth={1.5}>
        <title>{fmt(values[values.length - 1])}</title>
      </circle>
    </svg>
  );
}
