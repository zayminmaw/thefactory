#!/usr/bin/env bash
# End-to-end run with the REAL, signed-in claude and codex CLIs on this
# machine (no container): copies examples/hello-web into a temp git repo,
# starts the server, sends one card through the pipeline and prints where it
# ended up. Uses some of your plan. Models: small=haiku, mid/strong=sonnet.
#
#   scripts/live-e2e.sh            # keep the temp dir on exit for inspection
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
port="${PORT:-7788}"
work="$(mktemp -d "${TMPDIR:-/tmp}/factory-live.XXXXXX")"
echo "work dir: $work"

mkdir -p "$work/src" "$work/data"
cp -R "$root/examples/hello-web/." "$work/src/"
smoke="$root/smoke/smoke.cjs"
if ! node -e 'require("playwright")' >/dev/null 2>&1; then
  echo "playwright is not installed for node on this machine: skipping E2E and smoke (the image has it)"
  sed -i.bak '/^  e2e:/d' "$work/src/.factory/factory.yaml" && rm "$work/src/.factory/factory.yaml.bak"
  smoke=/nonexistent
fi
(cd "$work/src" && git init -q -b main && git add -A && git -c user.name=you -c user.email=you@localhost commit -q -m init)
cat > "$work/data/settings.yaml" <<EOF
port: $port
concurrency: {per_backend: 2, build: 2}
models:
  claude: {small: haiku, mid: sonnet, strong: sonnet}
  codex: {}
stall_minutes: 10
network: {listen: "127.0.0.1:$port"}
retention: {runs_days: 90, events_days: 30, signatures_days: 180, worktree_hours: 24}
preview_ports: {from: 4100, to: 4199}
cancel_grace_seconds: 20
EOF

(cd "$root" && go build -o "$work/factory" ./cmd/factory)
"$work/factory" serve -data "$work/data" -skills "$root/factory-skills" -web "$root/web/dist" -smoke "$smoke" \
  -listen "127.0.0.1:$port" > "$work/server.log" 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null; echo "server log: $work/server.log"' EXIT
for _ in $(seq 1 50); do curl -fsS "http://127.0.0.1:$port/api/health" >/dev/null 2>&1 && break; sleep 0.2; done

api() { local m="$1" p="$2"; shift 2; curl -fsS -X "$m" -H 'Content-Type: application/json' "http://127.0.0.1:$port$p" "$@"; }

pid_json=$(api POST /api/projects -d "{\"name\":\"hello-web\",\"source_path\":\"$work/src\"}")
project=$(echo "$pid_json" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
for _ in $(seq 1 120); do
  st=$(api GET "/api/projects/$project" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["status"], d["settings"]["baseline_green"])')
  [[ "$st" == ready* ]] && break; sleep 1
done
echo "project: $st"

card=$(api POST "/api/projects/$project/cards" -d '{
  "title": "Add a /health endpoint",
  "type": "feature",
  "description": "Monitoring needs a cheap endpoint that says the app is up.",
  "acceptance_criteria": [
    {"given": "the app is running", "when": "I GET /health", "then": "it answers 200 with the JSON body {\"ok\": true}"},
    {"given": "the app is running", "when": "I GET /", "then": "the greeting still shows"}
  ]}' | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["id"], d["key"])')
id=${card% *}; key=${card#* }
echo "card $key"
api POST "/api/cards/$id/move" -d '{"to_column":"ready"}' >/dev/null

last=""
for _ in $(seq 1 1800); do
  col=$(api GET "/api/cards/$id" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["column"], d["run_state"], d["risk_tier"], d["held_for"])')
  [[ "$col" != "$last" ]] && { echo "$(date +%T) $col"; last="$col"; }
  case "$col" in done*|needs_you*) break;; esac
  sleep 2
done

echo "--- runs"
api GET "/api/cards/$id/runs" | python3 -c '
import json,sys
for r in json.load(sys.stdin):
    print("%-14s %-7s %-22s %-10s turns=%-3d $%.3f %s" % (r["role"], r["backend"], r["model"], r["status"], r["num_turns"], r["cost_estimate_usd"], r["error"][:80]))'
echo "--- gates"
api GET "/api/gates?project_id=$project" | python3 -c '
import json,sys
for g in json.load(sys.stdin): print(g["kind"], "-", g["summary"])'
echo "--- branch in source repo"
git -C "$work/src" log --oneline "factory/$key" -- 2>/dev/null | head -10 || echo "(not pushed)"
