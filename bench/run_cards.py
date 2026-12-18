#!/usr/bin/env python3
"""Drive the fixed card suite through a running factory and report each card's
outcome, runs and tokens. Called by scripts/bench.sh; see docs/metrics.md ›
Measuring the factory.

  run_cards.py --api URL --template DIR --work DIR --cards DIR --out FILE
               [--baseline FILE] [--write-baseline] [--only a,b] [--timeout-min N]

Each card gets its own project, a fresh git repo copied from --template:
cards in one project whose plans touch the same files wait for each other
to be merged, which never happens here.
"""
import argparse
import datetime
import json
import os
import shutil
import subprocess
import sys
import time
import urllib.request

TOKEN_FIELDS = ("input_tokens", "cache_write_tokens", "cache_read_tokens", "output_tokens")


def api(base, method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(base + path, data=data, method=method, headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=30) as r:
        raw = r.read()
    return json.loads(raw) if raw else None


def load_cards(folder, only):
    cards = []
    for name in sorted(os.listdir(folder)):
        if not name.endswith(".json") or name == "baseline.json":
            continue
        key = name[:-5]
        if only and key not in only:
            continue
        with open(os.path.join(folder, name)) as f:
            cards.append((key, json.load(f)))
    if not cards:
        sys.exit(f"no cards in {folder}")
    return cards


def new_project(base, template, work, key, i):
    src = os.path.join(work, "src-" + key)
    shutil.copytree(template, src)
    git = ["git", "-c", "user.name=you", "-c", "user.email=you@localhost"]
    subprocess.run(["git", "init", "-q", "-b", "main"], cwd=src, check=True)
    subprocess.run(["git", "add", "-A"], cwd=src, check=True)
    subprocess.run(git + ["commit", "-q", "-m", "init"], cwd=src, check=True)
    p = api(base, "POST", "/api/projects", {"name": "hw-" + key, "key_prefix": "B" + chr(ord("A") + i), "source_path": src})
    for _ in range(240):
        st = api(base, "GET", f"/api/projects/{p['id']}")
        if st["status"] == "ready":
            return p["id"]
        if st["status"] == "error":
            sys.exit(f"project for {key}: {st['status_detail']}")
        time.sleep(0.5)
    sys.exit(f"project for {key} not ready: {st['status']}")


def outcome(base, project, card):
    """done, needs_you:<gate kind>, or None while the card is still moving."""
    if card["column"] == "done":
        return "done"
    if card["column"] != "needs_you":
        return None
    for g in api(base, "GET", f"/api/gates?project_id={project}"):
        if g.get("card_id") == card["id"]:
            return "needs_you:" + g["kind"]
    return "needs_you"


def summarize_runs(runs):
    roles = {}
    total = {k: 0 for k in TOKEN_FIELDS}
    turns, cost = 0, 0.0
    for r in runs:
        roles[r["role"]] = roles.get(r["role"], 0) + 1
        for k in TOKEN_FIELDS:
            total[k] += r.get(k) or 0
        turns += r.get("num_turns") or 0
        cost += r.get("cost_estimate_usd") or 0
    total["tokens"] = sum(total[k] for k in TOKEN_FIELDS)
    return {"runs": len(runs), "runs_by_role": roles, "turns": turns, "cost_estimate_usd": round(cost, 4), **total}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--api", required=True)
    ap.add_argument("--template", required=True)
    ap.add_argument("--work", required=True)
    ap.add_argument("--cards", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--baseline")
    ap.add_argument("--write-baseline", action="store_true")
    ap.add_argument("--only", default="")
    ap.add_argument("--timeout-min", type=float, default=90)
    a = ap.parse_args()

    only = [s for s in a.only.split(",") if s]
    started = time.time()
    ids = {}
    for i, (key, spec) in enumerate(load_cards(a.cards, only)):
        project = new_project(a.api, a.template, a.work, key, i)
        body = {k: spec[k] for k in ("title", "type", "description", "acceptance_criteria")}
        c = api(a.api, "POST", f"/api/projects/{project}/cards", body)
        api(a.api, "POST", f"/api/cards/{c['id']}/move", {"to_column": "ready"})
        ids[c["id"]] = (key, spec, c["key"], project)
        print(f"{key}: card {c['key']}", flush=True)

    results, last = {}, {}
    deadline = started + a.timeout_min * 60
    while len(results) < len(ids) and time.time() < deadline:
        for cid, (key, spec, ckey, project) in ids.items():
            if cid in results:
                continue
            card = api(a.api, "GET", f"/api/cards/{cid}")
            state = f"{card['column']} {card['run_state']} {card['risk_tier']}"
            if last.get(cid) != state:
                print(f"{time.strftime('%H:%M:%S')} {key}: {state}", flush=True)
                last[cid] = state
            if any(r["status"] == "rate_limited" for r in api(a.api, "GET", f"/api/cards/{cid}/runs")):
                print(f"{key}: usage limit reached, stopping with what finished", flush=True)
                deadline = 0
            out = outcome(a.api, project, card)
            if out:
                results[cid] = {"card": key, "key": ckey, "outcome": out, "expected": spec["expect"],
                                "ok": out in spec["expect"], "risk_tier": card["risk_tier"],
                                "minutes": round((time.time() - started) / 60, 1)}
        time.sleep(5)

    report = {"when": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds"), "cards": []}
    for cid, (key, spec, ckey, _) in ids.items():
        r = results.get(cid) or {"card": key, "key": ckey, "outcome": "unfinished", "expected": spec["expect"], "ok": False}
        r.update(summarize_runs(api(a.api, "GET", f"/api/cards/{cid}/runs")))
        report["cards"].append(r)
    report["cards"].sort(key=lambda r: r["card"])
    cs = report["cards"]
    done = [r for r in cs if r["outcome"] in ("done", "needs_you:push_approval")]
    report["summary"] = {
        "cards": len(cs), "as_expected": sum(r["ok"] for r in cs),
        "tokens_total": sum(r["tokens"] for r in cs), "output_tokens_total": sum(r["output_tokens"] for r in cs),
        "cost_estimate_usd_total": round(sum(r["cost_estimate_usd"] for r in cs), 4),
        "runs_total": sum(r["runs"] for r in cs),
        "tokens_per_finished_card": round(sum(r["tokens"] for r in done) / len(done)) if done else 0,
    }

    print()
    print(f"{'card':<18} {'outcome':<26} {'ok':<3} {'runs':>4} {'turns':>5} {'tokens':>9} {'output':>7}")
    for r in cs:
        print(f"{r['card']:<18} {r['outcome']:<26} {'yes' if r['ok'] else 'NO':<3} {r['runs']:>4} {r['turns']:>5} {r['tokens']:>9} {r['output_tokens']:>7}")
    s = report["summary"]
    print(f"\n{s['as_expected']}/{s['cards']} as expected, {s['runs_total']} runs, {s['tokens_total']} tokens "
          f"({s['output_tokens_total']} output), {s['tokens_per_finished_card']} tokens per finished card")

    if a.baseline and os.path.exists(a.baseline):
        with open(a.baseline) as f:
            b = json.load(f)["summary"]
        print(f"vs baseline: as expected {b['as_expected']}/{b['cards']} -> {s['as_expected']}/{s['cards']}, "
              f"tokens per finished card {b['tokens_per_finished_card']} -> {s['tokens_per_finished_card']}, "
              f"tokens {b['tokens_total']} -> {s['tokens_total']}")
    os.makedirs(os.path.dirname(a.out), exist_ok=True)
    for path in [a.out] + ([a.baseline] if a.write_baseline and a.baseline else []):
        with open(path, "w") as f:
            json.dump(report, f, indent=2)
            f.write("\n")
        print("wrote", path)
    return 0 if s["as_expected"] == s["cards"] else 1


if __name__ == "__main__":
    sys.exit(main())
