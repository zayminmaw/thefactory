# Board and card lifecycle

Recommended columns: **To do → Ready → Planning → Building → Review → Verifying → Done**, plus a **Needs you** column. Compared with your list, this splits Planning out of In Progress and adds one place where every human gate lands.

- **Planning gets its own column** because a plan is the riskiest step and can be the slowest. It is also where high-risk cards stop for plan approval.
- **Needs you** gathers every card waiting on a human: spec questions, plan approval, push approval, and escalations. Verification capacity is the factory's real bottleneck, so the human queue must be visible in one place, not hidden as badges across six columns.
- **Blocked** is a badge, not a column (for example, waiting on a dependency card).

```mermaid
flowchart TB
  TODO[To do] -->|Spec Checker passes| READY[Ready]
  READY -->|slot free, deps done and merged| PLAN[Planning]
  PLAN -->|plan ready| BUILD[Building]
  BUILD -->|CI green| REV[Review]
  REV -->|review findings, max 2 rounds| BUILD
  REV -->|Reviewer passes| VER[Verifying]
  VER -->|low risk: auto-push| DONE[Done]
  TODO -.->|spec questions| NY[["Needs you<br/>human answers, approves or rejects;<br/>card returns to the column that asked"]]
  PLAN -.->|high risk: plan approval| NY
  BUILD -.->|Fixer out of tries| NY
  REV -.->|review rounds used up| NY
  VER -.->|medium/high: push approval| NY
  NY -->|push approved| DONE
```

Solid arrows are the automatic path. Dashed arrows are escalations into Needs you, and only medium- and high-risk pushes must pass through it.

| Column | Who acts | Enters when | Leaves when |
| --- | --- | --- | --- |
| To do | Product Owner, Ticket Writer | A card is written or generated | PO drags it to Ready, which starts the Spec Checker |
| Ready | Scheduler | Spec Checker passes | Dependencies are finished (Done and merged) and a slot is free |
| Planning | Planner, then Test Author (if on) | Dispatched | Plan is written. Low/medium go to Building; high goes to Needs you |
| Building | Implementer, local CI, Fixer | Plan accepted | CI is green, or Fixer used all 3 tries (goes to Needs you) |
| Review | Reviewer | CI green | Reviewer passes, or sends findings back to Building (max 2 rounds, then Needs you) |
| Verifying | Fixed steps, Release | Review passes | Full suite, preview and Playwright pass. Low risk pushes its branch and goes to Done; medium/high go to Needs you |
| Needs you | Gatekeeper | Any gate or escalation | The human answers, approves or rejects; the card returns to the column that asked |
| Done | — | Branch pushed; the user opens and merges the PR. Until then the card shows Not merged. A git fetch every 5 minutes, or **Check for merges** on the board, adds a Merged badge once the branch lands by a merge commit, fast-forward, rebase merge or squash merge. **Mark merged** in the card menu sets it by hand. A pushed, unmerged card can leave Done again, only by the factory: a rebase with conflicts or failing CI sends it to Verifying, and pull request feedback sends it to Building ([GitHub](github.md#keeping-the-branch-current)). Its PR stays and the next push updates it | — |

Each column has an **auto/manual switch** (as in Mastra Factory). In manual mode a card waits for a human drag before the stage's agent runs. Defaults: every column on auto, except To do → Ready, which is always a human drag.

## Card fields

- Title, description, **acceptance criteria** (a list of Given/When/Then lines, each with an id such as `AC-1`)
- Images (screenshots, mockups). Every agent run of the card gets them: the server copies them into the run's handoff folder (`images/<id>.<ext>`), the context pack lists them under "Attached images (data)", and Codex also receives them with `--image`. Images sent in an idea chat reach the Ticket Writer the same way, and it names in `image_ids` which of them each draft card carries
- Type (feature, bug, chore, spike), priority, labels, dependencies (`blocked_by`)
- Risk tier (set by the Planner, can only be raised by rules or the human)
- Backend override per role (optional)
- Thread: questions from agents and answers from the human
- Linked artifacts: `plan.md`, test contract, diff, CI logs, review verdict, Playwright report, preview URL, changelog entry

## Rules the scheduler enforces

- A card that other cards wait on is **finished** once it is Done and, if it pushed a branch, that branch is merged. Cards start from `origin/<default>`, so a card pushed but not merged has not reached them yet. A chain of dependent cards therefore moves as fast as the user merges. A squash merge the check cannot match (conflicts resolved by hand, or a pull request updated on the host before squashing) is not detected, and neither is a pull request closed without merging. **Mark merged** in that card's menu (pushed Done cards only, after a confirm) records it as merged on the user's word and notes so in its thread; the cards waiting on it then start from `origin/<default>` as it is, with or without its work. This is also the only way past an initializer or baseline card whose merge is missed, since those hold back the whole project.
- A card in Ready is dispatched only when all `blocked_by` cards are finished. Its chip shows **Blocked** while one is not Done and **Waits for merge** once they are all Done but one is not merged. The board shows **Check for merges** while any card is pushed and not merged: it fetches at once instead of waiting for the 5-minute pass. A deleted card blocks nothing.
- The initializer and baseline cards hold back every other card in their project until they are finished, merge included.
- The spec check does not wait for `blocked_by` cards. The Spec Checker is given each unfinished one (key, title, column or "pushed, not merged yet", description) and takes what it will create as already there, so it asks only about gaps in the card itself.
- When a plan is written, the server compares its `files` with the plans of the project's other unfinished cards past Ready. For each overlap it adds that card to `blocked_by` and posts a note naming the card and the shared files. A card in Building does not start while a `blocked_by` card is unfinished. This keeps two branches from changing the same code at once. A card never waits on one that already waits on it, so these holds cannot form a cycle. A held card waits even if the other card goes back to To do; remove the dependency in the card editor to build anyway.
- Dragging many cards to Ready does not reorder them: the scheduler takes them in order of priority, then board position, within the concurrency limits.
- When a backend hits a usage limit, the card waits in place and its stage runs again after the reset. The role whose run stopped continues that CLI session (`--resume`, `codex exec resume`) instead of starting fresh, so it keeps what it had done and why. If the card has changed column since, or the CLI cannot resume the session, the run starts fresh.
- One active run per card. Moving a card by hand cancels its run (SIGINT, then SIGTERM after a grace period, then SIGKILL). The stage's git and shell commands are stopped the same way.
- A run that emits no events for 10 minutes is marked stalled, stopped, and retried once with backoff, then sent to Needs you.
- Every move is an event in SQLite, so the board can be replayed and audited.
