import { useMetrics } from "../api/queries";
import { ErrorNote, Loading } from "../components/Evidence";
import { useProjectId } from "../hooks";
import { num, pct } from "../lib/format";
import { formatCost } from "../lib/runEvents";

export function MetricsPage() {
  const pid = useProjectId()!;
  const m = useMetrics(pid);
  if (m.isPending) return <Loading what="metrics" />;
  if (m.error) return <ErrorNote error={m.error} />;
  const weeks = [...m.data.weeks].sort((a, b) => b.week.localeCompare(a.week));
  const usage = [...m.data.usage].sort((a, b) => b.cost_usd - a.cost_usd);
  return (
    <div className="metrics page">
      <h2>Metrics</h2>
      <p className="muted small">
        Escape rate matters most: Done cards later reverted or followed by a linked bug card. Use these numbers to give the factory
        more autonomy or less.
      </p>
      <section>
        <h3>Per week</h3>
        {weeks.length === 0 ? (
          <p className="muted">No data yet.</p>
        ) : (
          <div className="table-scroll">
            <table className="table numeric">
              <thead>
                <tr>
                  <th>Week</th>
                  <th title="Cards that reached Done">Done</th>
                  <th title="Done cards later reverted or followed by a linked bug card">Escape rate</th>
                  <th title="Cards green on the Implementer's first CI run">First-pass CI</th>
                  <th title="Average Fixer tries per card">Fixer tries</th>
                  <th title="Share of cards that used every Fixer try">Fixer limit</th>
                  <th title="Review rounds that failed">Review rejections</th>
                  <th title="Cards the Spec Checker bounced">Spec rejections</th>
                  <th title="Time cards spent in Needs you">Human wait (h)</th>
                  <th title="To do to Done">Lead time (h)</th>
                  <th>Runs</th>
                  <th>Cost</th>
                </tr>
              </thead>
              <tbody>
                {weeks.map((w) => (
                  <tr key={w.week}>
                    <td className="mono">{w.week}</td>
                    <td>{w.done}</td>
                    <td className={w.escape_rate > 0 ? "warn-text" : ""}>{pct(w.escape_rate)}</td>
                    <td>{pct(w.first_pass_ci_rate)}</td>
                    <td>{num(w.avg_fixer_tries)}</td>
                    <td>{pct(w.fixer_limit_share)}</td>
                    <td>{pct(w.review_rejection_rate)}</td>
                    <td>{pct(w.spec_rejection_rate)}</td>
                    <td>{num(w.human_wait_hours)}</td>
                    <td>{num(w.lead_time_hours)}</td>
                    <td>{w.runs}</td>
                    <td>{formatCost(w.cost_usd)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      <section>
        <h3>Usage by role and backend</h3>
        {usage.length === 0 ? (
          <p className="muted">No runs yet.</p>
        ) : (
          <table className="table numeric">
            <thead>
              <tr>
                <th>Role</th>
                <th>Backend</th>
                <th>Runs</th>
                <th>Cost (estimate)</th>
              </tr>
            </thead>
            <tbody>
              {usage.map((u) => (
                <tr key={`${u.role}-${u.backend}`}>
                  <td>{u.role}</td>
                  <td>{u.backend}</td>
                  <td>{u.runs}</td>
                  <td>{formatCost(u.cost_usd)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </div>
  );
}
