---
name: factory-principle-guard-the-context-window
description: "Apply when context is filling up: large outputs, long files, repeated reads, fan-out planning. Route bulk to subagents; keep summaries in the main thread, not raw payloads."
disable-model-invocation: true
---
<!-- Vendored from cursor/plugins @ c6a1d764ee9eb0308ee099e17c04e566c76128b9, path pstack/skills/principle-guard-the-context-window, MIT, (c) Lauren Tan. Renamed for thefactory; content unchanged. -->

# Guard the Context Window

**Why:** Context overflow degrades reasoning quality, creates compression artifacts, and halts progress.

**Pattern:**
- **Size phases and cap scope.** Limit files per phase, set turn budgets, account for mechanism costs.
