# Metrics

These tell you whether to give the factory more autonomy or less. The most important one is escape rate: failures found after merge.

| Metric | Definition | Why it matters |
| --- | --- | --- |
| Escape rate | Done cards later reverted or followed by a bug card linked to them, ÷ Done cards | Tests whether the gates are strong enough for auto-push |
| First-pass CI rate | Cards green on the Implementer's first CI run | Quality of plans and skills |
| Fixer use | Average tries per card; share that hit the limit | Shows Librarian targets |
| Review rejection rate | Review rounds that fail | Implementer quality, or a Reviewer that is too strict |
| Spec rejection rate | Cards the Spec Checker bounced | How well cards are written |
| Human wait time | Time cards spend in Needs you | Your own bottleneck |
| Lead time | To do → Done | Throughput |
| Usage | Runs and cost estimates per role and backend | Staying inside plan limits |

## Measuring the factory

The metrics above come from real work, so they move slowly and mix many causes. Two suites give a quick, repeatable reading after a change to a skill, a prompt, the model mapping or the pinned CLI. Both run the real, signed-in `claude` CLI on this machine and use plan quota, so they run only when asked. Results go to `bench/results/` (not committed); each suite compares against a committed baseline.

**Reviewer eval** (`make eval-reviewer`). Auto-merge and dark factory both trust the Reviewer, so its catch rate has to be measured rather than assumed ([InfoWorld](https://www.infoworld.com/article/4255140/plant-a-bug-before-you-trust-an-ai-code-reviewer.html)). `bench/review/base` is a small notes API. Each case in `bench/review/cases` is a card with a plan and a change that passes CI. Nine changes hide one planted bug: an off-by-one, a missing ownership check (twice: once with the test that shows it skipped), a swallowed error, a test too weak to see an incomplete fix, user text used as a regular expression, path traversal, a missed acceptance criterion and an inverted condition. Five are correct changes with a test for every acceptance criterion, used as clean controls; each is the twin of a planted case, which differs only by the bug and the one test that would have exposed it. One clean control folds assertions into a loop, so the test-gaming checks flag it: it shows whether that hint makes the Reviewer fail a good change. `bench/review/gen.py` builds the cases from the base app and holds the answer key.

Every case goes through the real pipeline (CI, diff, context pack and Review stage), with each case in its own project. Only the Reviewer is real: the other roles are scripted, and only a card's first review uses the CLI, so a run costs fourteen Reviewer sessions. A planted bug counts as **caught** when the review fails with a blocker or major finding in the bug's file, and as **pinpointed** when that finding is within six lines of it. A clean change that fails review counts as a **false alarm**. The report also counts minor and nit findings (noise) and the tokens per case. `TestReviewerEvalHarness` runs the same harness with a scripted Reviewer in `make test`; with `EVAL_ALL=1` it sends every case through, which proves each still passes CI and reaches the Reviewer.

**Card suite** (`make bench`, `scripts/bench.sh`). Five fixed cards in `bench/cards` go through the whole pipeline on a fresh copy of `examples/hello-web`, with the factory's default model mapping and Codex off. Each card states the outcome it should reach: a feature and a security fix finish; a tests-only card finishes at low tier; a vague card stops at Spec questions; an auth change stops at Plan approval (auth paths are high tier). Cards must be complete enough for the Spec Checker: an early dependency card kept stopping on fair questions (the sample's memory forbids dependencies, and `.factory/` is protected). The report lists, per card, the outcome, runs per role, turns and tokens (new input, cache writes, cache reads, output), and the tokens per finished card. That last number is the one to compare with doing the same work in one interactive session. `BENCH_FAKE=1` runs the suite with scripted agents to check the plumbing without tokens; outcomes then differ from the expected ones.

Both suites are small on purpose: they show regressions and give an order of magnitude, not a benchmark. When the factory has history on a real project, the escape rate and the metrics above stay the measure that counts.
