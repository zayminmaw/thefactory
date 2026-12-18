# UI

The board is the home screen; everything else opens from a card. Built in React with Vite, Tailwind CSS (v4, tokens in `web/src/styles.css`), TanStack Query and dnd-kit. Shared primitives (buttons, badges, panels, tabs, menus) live in `web/src/components/ui.tsx`; icons are inline SVGs in `web/src/components/icons.tsx`.

## Layout

A left sidebar holds everything that is not the page itself:

- **Project switcher** at the top (one instance holds several projects; the backend limits are shared across them), with "New project" in its menu. New project lists the repos in the mounted source folder to pick from, with cloning from a URL as the secondary path (see [Workspace](workspace.md#adding-a-project)).
- **Project pages:** Board, Needs you (with a red count when gates are open), Ideas, Run, Metrics, Project setup.
- **Factory:** Agents and settings. Pages outside a project keep the last project's navigation.
- **Footer:** each backend's state and running count, the desktop-alerts switch, and the live-update status.

A banner under the page shows when the project is cloning, onboarding or in error.

## Screens

| Screen | What it shows | Main actions |
| --- | --- | --- |
| Board | The 8 columns. Empty columns fold to narrow rails (still drop targets). Needs you is pinned to the right edge so it is never scrolled off. Card chips show key, tier, title, what is happening now (the running role and backend, or the gate and its reason for Needs you cards), and badges for blocked, waits for merge, held, spec check, draft, not merged, merged and labels | Drag cards, filter by tier or label, toggle a column's auto/manual mode, `n` new card, Check for merges (shown while a pushed card is not merged) |
| Card drawer | Header with key, tier, preview link and an actions menu (edit, retry stage, cancel run, unlock tests, mark merged for a pushed card not seen merged, delete); a pipeline stepper; a "Needs you" callout with a Decide button when a gate is open. Tabs: Overview (current run, description, images, acceptance criteria, details), Thread (read-only once the card is Done with no open gate, since no agent reads it again; the API refuses the post too), Plan, Changes (diff), Checks (review, CI, Playwright and smoke), Runs (one row per agent session, newest first: role, backend and model, status, when, duration, turns, tokens and cost; a row opens to its token breakdown and live log; then card history) | Edit card, add or remove images (⌘V anywhere while the editor is open, drop, or pick a file; a paste that carries text, as from Excel or Word, stays text), answer questions, cancel a run, retry a stage, mark merged |
| Needs you inbox | A queue of open gates, oldest first: kind, card key and title, and a one-line reason (headline plus the telling error line; the full log is folded). The detail shows the decision bar (note and buttons) above the evidence for that gate. A gate whose payload carries questions (spec questions, agent escalations) shows one answer box per question above the bar; the answered ones go back as the note, `Qn: question` / `A: answer` (the shape the Answerer posts), followed by anything else typed in the note | Answer questions, approve, reject with a note, hand a hint back (`j/k`, `a`) |
| Ideas | A chat with the Ticket Writer, with example prompts when empty; messages show the images sent with them; draft cards appear in a side panel as they are written | Attach images (⌘V anywhere on the page, drop or pick), edit drafts, send to To do |
| Project setup | Tabs (in the URL as `?tab=`): Overview (repository facts, Remote (where pushes go, connect to GitHub), Merging (auto-merge for low tier, automatic rework on PR feedback, dark factory mode), baseline CI result and log, a danger zone), Setup files (editable; the tab marks unsaved edits), Hooks and MCP (the count turns amber until confirmed), Onboarding scan | Save, run baseline again, approve setup, test and connect the remote, turn auto-merge or dark factory on (dark factory asks for confirmation and says we don't recommend it), remove the project (type its name to confirm) |
| Agents and settings | Tabs (in the URL as `?tab=`): Agents (a card per backend (state, version, running, account picker, the sign-in command for the active account with a copy button, on/off switch; the fallback sign-in terminal), Models (the tier table: model and effort per backend), Limits (concurrency, stall time), GitHub (the token: login, expiry; the how-to folds away while the token works), Server (read-only facts). Agent switches, accounts and the token save at once; models and limits share a save bar that appears only with unsaved changes, names the tabs that have them, and keeps them across tab switches | Copy the sign-in command, open the terminal, add or switch an account, run check, turn a backend on or off, save or remove the GitHub token, save settings |
| Run | A picker (default branch, or a card that has a worktree), Run/Restart and Stop, the state, branch and commit, the error when a run fails, a chip per service (state, port, `app` badge, an "open" link for services with a `ready_url`), and a log panel with an All tab (lines from every service by time, with the service's name in colour) and a tab per service plus `setup`; follows new output until the user scrolls up. See [verification.md](verification.md#run-kit-the-boards-run-page) | Run, restart, stop, open a service |
| Metrics | This week's headline numbers with change vs last week and a 12-week sparkline, the per-week table, and runs per role and backend | — |

Design notes:

- Light and dark follow the system (`prefers-color-scheme`); colours are semantic tokens (`bg-surface`, `text-ink-muted`, `border-line`, ...).
- Dragging a card shows where it can go: columns that accept it open up and say what dropping does (e.g. "Send back to To do"); the rest fold and dim, and the card carries a label naming the target or why it is refused. The board refuses illegal moves locally (lib/moves.ts mirrors the server's rules); the server stays the authority.
- A card dragged from To do to Ready stays in To do on the server until the Spec Checker passes. The board draws it in Ready right away, dashed and not draggable, marked "Spec check queued" or "Checking spec…" (`boardColumn` in lib/moves.ts). If the check raises questions it moves to Needs you; if it fails it returns to To do.
- Live updates come from one SSE stream; the board never polls.
- Run logs render the stream as readable steps (tool calls folded, text shown), not raw JSON.
- Gate summaries can carry a CI log tail; the UI shows `gateReason` (headline plus error line) and folds the rest. The gate detail does not repeat a reason that only restates its heading, and hides internal ids from the payload.
- Errors read as a plain sentence with the next step when there is one, and the raw message underneath in small monospace (`describeError` in lib/errors.ts, shown by `ErrorNote`, `ErrorText` and error toasts). The server keeps its messages short and factual; the board does the wording.
- Keyboard: `n` new card, `j/k` move between cards, `a` approve in the inbox.
- Browser notifications (opt-in) when a card enters Needs you. See [Metrics](metrics.md) for what the Metrics page measures.
