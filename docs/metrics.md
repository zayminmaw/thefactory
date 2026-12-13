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
