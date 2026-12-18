#!/usr/bin/env bash
# The fixed card suite (docs/metrics.md › Measuring the factory): sends the
# cards in bench/cards through a factory on this machine with the REAL,
# signed-in claude CLI (no container), each on a fresh copy of examples/hello-web,
# then reports each card's outcome, runs and tokens against
# bench/cards/baseline.json. Uses your plan quota.
#
#   scripts/bench.sh                         # all cards, factory default models
#   BENCH_ONLY=health,vague scripts/bench.sh # some cards
#   BENCH_SETTINGS=/path/settings.yaml ...   # your own model mapping
#   BENCH_WRITE_BASELINE=1 ...               # save the result as the baseline
#   BENCH_FAKE=1 ...                         # scripted agents: checks the plumbing, no tokens
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
port="${PORT:-7789}"
work="$(mktemp -d "${TMPDIR:-/tmp}/factory-bench.XXXXXX")"
echo "work dir: $work"

mkdir -p "$work/template" "$work/data"
cp -R "$root/examples/hello-web/." "$work/template/"
smoke="$root/smoke/smoke.cjs"
if ! node -e 'require("playwright")' >/dev/null 2>&1; then
  echo "playwright is not installed for node on this machine: skipping E2E and smoke (the image has it)"
  sed -i.bak '/^  e2e:/d' "$work/template/.factory/factory.yaml" && rm "$work/template/.factory/factory.yaml.bak"
  smoke=/nonexistent
fi

if [[ -n "${BENCH_SETTINGS:-}" ]]; then
  cp "$BENCH_SETTINGS" "$work/data/settings.yaml"
else
  # The factory's default model mapping; Codex off (Claude only).
  cat > "$work/data/settings.yaml" <<EOF
port: $port
concurrency: {per_backend: 2, build: 2}
models:
  claude: {small: haiku, mid: sonnet, strong: opus}
  codex: {}
disabled_backends: [codex]
stall_minutes: 10
retention: {runs_days: 90, events_days: 30, signatures_days: 180, worktree_hours: 24}
preview_ports: {from: 4100, to: 4199}
cancel_grace_seconds: 20
EOF
fi

fake=()
[[ "${BENCH_FAKE:-}" == 1 ]] && fake=(env FACTORY_FAKE_BACKENDS=1)
(cd "$root" && go build -o "$work/factory" ./cmd/factory)
${fake[@]+"${fake[@]}"} "$work/factory" serve -data "$work/data" -skills "$root/factory-skills" -web "$root/web/dist" -smoke "$smoke" \
  -listen "127.0.0.1:$port" > "$work/server.log" 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null; echo "server log: $work/server.log"' EXIT
for _ in $(seq 1 50); do curl -fsS "http://127.0.0.1:$port/api/health" >/dev/null 2>&1 && break; sleep 0.2; done

args=(--api "http://127.0.0.1:$port" --template "$work/template" --work "$work" --cards "$root/bench/cards"
  --out "$root/bench/results/cards-$(date +%Y%m%d-%H%M%S).json" --only "${BENCH_ONLY:-}")
if [[ "${BENCH_FAKE:-}" != 1 ]]; then
  args+=(--baseline "$root/bench/cards/baseline.json")
  [[ "${BENCH_WRITE_BASELINE:-}" == 1 ]] && args+=(--write-baseline)
fi
python3 -I "$root/bench/run_cards.py" "${args[@]}"
