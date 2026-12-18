# GitHub: token, pull requests and merging

A project can push to a local folder, to any git remote, or to GitHub. With a GitHub token the factory also opens a pull request for every pushed card and can merge the small ones itself. Without a token nothing here applies: the card shows a pre-filled "Open pull request" link instead, and the user opens and merges every PR.

## The token

One fine-grained personal access token serves every project. The user creates it on GitHub with access to the chosen repositories only, and these repository permissions:

| Permission | Level | Used for |
| --- | --- | --- |
| Contents | Read and write | fetch, push `factory/*` branches, merge |
| Pull requests | Read and write | open, read and merge PRs |
| Commit statuses | Read | wait for CI before merging |
| Metadata | Read | required by GitHub, which adds it automatically |

Fine-grained tokens have no Checks permission, so GitHub refuses (403) to show them check runs, which is how GitHub Actions reports. When that happens the merge watcher counts the commit statuses and relies on the PR's merge state (`mergeable_state`), which GitHub computes from every check: `clean` means all checks passed, `unstable` means a check is failing or still running. The names of the check runs are then not known. A classic token with the `repo` scope can read check runs, but it reaches every repository the account can.

The user pastes it on **Agents and settings › GitHub**. The server passes it once over the gitd socket and keeps no copy. `factory gitd` checks it (`GET /user`), stores it at `/data/gitd/auth/github-token` (directory 0700, owned by `factory-git`) and from then on reports only the account login and the expiry date GitHub sends with each answer. The server, the agents and the logs never see the token. Git gets it through an `http.extraHeader` set in git's environment, never in a URL or on a command line. Removing the token deletes the file.

## Connecting a project to GitHub

A project added from the source folder pushes into that folder. **Project setup › Remote** reads the folder's `origin` (from its `.git/config`, without running git) and offers to connect it. HTTPS is used, so `git@github.com:owner/repo.git` becomes `https://github.com/owner/repo.git`. **Test** asks gitd to list the remote's branches with the token and to read the repository's permissions. **Connect** saves the URL as the project's `repo_url`. Cards, runs and history stay; from the next sync the factory fetches from GitHub and pushes card branches there. The user's folder is no longer touched. Clearing the URL goes back to the folder.

## Pull requests

After a push to a GitHub remote with a token, gitd opens a PR from `factory/<card>` to the default branch, or finds the open one for that branch after a re-push. Fixed code writes the title (`<KEY>: <card title>`) and the body: the card description, the acceptance criteria, the risk tier and its reasons, the Reviewer's summary and the checks that ran. The card stores the PR number and URL and links to it.

Without a token, or for a remote that is not GitHub, the card's **Open pull request** button links to GitHub's compare page with the same title and body filled in (`/compare/<base>...<branch>?quick_pull=1`). For a local-folder project the link uses the folder's `origin` and works once the user has pushed the branch. GitHub limits the link's length, so a long body is cut and ends with a pointer to the card.

## Auto-merge (low tier)

Off by default; **Project setup › Merging** turns it on. A card pushed while it is on, whose final tier is low, is merged by the factory. The method comes from `factory.yaml` `merge.method` (default `squash`). The decision is taken at push time and stored on the card, so changing the setting later affects only new pushes.

The factory merges only on GitHub with a token. Until the project pushes to GitHub (a folder project connected under **Remote**) and a working token is set, both **Merging** switches can only be turned off: the server refuses to turn one on, and the remote view gives the reason (`can_merge`, `cant_merge`). A switch left on after the token or remote goes away stays on, and a card pushed then gets a note that nothing was merged and why.

The merge watcher polls each auto-merge card's PR about once a minute:

1. **GitHub cannot be read.** A temporary failure (network, a 5xx, a rate limit) → wait. A failure retrying cannot fix (no token, a 401, a 403 other than a rate limit, a 404) → Needs you with GitHub's answer.
2. **Merged or closed on GitHub** → the card is marked merged, or gets a note that the PR was closed.
3. **Head is not the pushed commit** → the branch changed outside the factory. Needs you; never merged.
4. **Checks still running** (or, when the token cannot read check runs, a merge state of `unstable`), or GitHub still computing mergeability → wait. After 6 hours of waiting → Needs you.
5. **The branch conflicts** (`dirty`) or is behind a base that must be up to date (`behind`) → the factory rebases it (see Keeping the branch current).
6. **A check failed**, or branch protection still blocks it (`blocked`, for example a required review) → Needs you with the reason.
7. **The default branch moved since the push** (the clone's `origin/<default>` is not in the pushed branch) → the factory rebases and tests it again first, so it never merges a change tested only against an older default branch.
8. Otherwise → merge with the pushed commit as the expected head, so GitHub refuses if anything moved.

The factory never force-merges, never uses admin bypass and never changes branch protection. From the **Merge blocked** gate the user can try the merge again (after fixing the cause on GitHub; this also lets the factory rebase it again) or take the merge over, which turns auto-merge off for that card.

For every card with a PR, auto-merge or not, the merge check (every 5 minutes, and **Check for merges**) asks GitHub which of the project's PRs merged, in one list of its recently closed PRs, not one call per card. That also catches squash merges, which git ancestry cannot see. A PR that is not among the last 300 closed counts as not merged; git ancestry still finds a merge commit, and the user can mark the card merged.

### Keeping GitHub calls down

GitHub allows 5,000 API calls an hour per token, and the watcher runs for hours per card, so gitd spends calls carefully:

- **Conditional reads.** gitd keeps the last answer to each read with its ETag and asks again with `If-None-Match`. An unchanged answer comes back as 304, which GitHub does not count. While checks run, most polls are 304s.
- **Checks only when they matter.** A PR that is closed, a draft, in conflict (`dirty`), or `clean` (mergeable with every check passed) needs no check reads.
- **Hidden check runs are remembered.** When the token may not read check runs (a fine-grained token), gitd stops asking for an hour.
- **Create first.** Opening a PR creates it straight away and looks for the open one only when GitHub answers that it exists (a re-push).
- **Feedback reads are conditional too**, once per open PR per merge check: unchanged reviews and comments come back as 304s.
- **Test** on a GitHub remote with a token reads the repository once, for its default branch and the push right, instead of also listing the remote with git.

## Keeping the branch current

A pushed card's branch falls behind as other work lands. The factory rebases it without an agent (`internal/engine/prfeedback.go`): it resets the card's worktree to the pushed commit, rebuilding the worktree if it was cleaned up, rebases onto `origin/<default>` and runs the full CI suite.

- **A conflict only in `CHANGELOG.md`** → fixed code keeps the default branch's changelog and writes the card's entry back, as in Verifying; it then goes on as a clean rebase.
- **Clean and green** → it pushes the branch again (gitd force-pushes `factory/*` branches only). The PR shows the new head; the card stays in Done, with a note, and the merge watcher waits for GitHub's checks on the new head.
- **Conflicts, or CI fails on the new base** → the card goes back to Verifying. There the Implementer resolves the conflicts (one try), and then the card goes through Review again, because resolved conflicts are new code; the Fixer takes failing CI. The push then follows the usual gates for the card's tier.
- **Already current** → a note says so.

The merge watcher starts a rebase on its own for an auto-merge card (steps 5 and 7 above), at most twice per card. A third time, the card comes to Needs you as Merge blocked; **Try merge again** resets the count. For any pushed, unmerged card, the card menu's **Rebase onto default branch** starts one by hand; those do not count.

## Pull request feedback

Reviews and comments people leave on a factory PR reach the card. The merge check (every 5 minutes, and **Check for merges**) reads, for each open PR, what was written since the last look: reviews that request changes or comment with text, inline review comments, and conversation comments (`GET /pulls/{n}/reviews`, `/pulls/{n}/comments`, `/issues/{n}/comments`, conditional reads like the others; the token's Pull requests read permission covers them). Approvals, pending and dismissed reviews and empty bodies are not feedback. The card keeps the time of the newest feedback handled (`feedback_seen_at`), starting when its PR opens.

**Project setup › Merging › Rework cards on pull request feedback automatically** chooses what new feedback does (`pr_feedback` in the project's settings, in SQLite, so no committed change can turn it on):

- **Off (default, `ask`)** → the card goes to Needs you with a **PR feedback** gate, and the feedback is posted on its thread. **Send to the factory** reworks it (with the user's note added); **Ignore** leaves it in Done.
- **On (`auto`)** → the card goes straight back to Building. After three such reworks of one card the next feedback comes to the gate instead, so a bot that comments on every push cannot loop. Anyone who can comment on the repository can then make agents run and spend the plan.

A rework sends the card back to Building with the feedback as its hint: who wrote each point, where, and the text. The hint says the text was written on GitHub, possibly by other people or bots, and is a request about this change, never an instruction about anything else. The card then goes through CI, Review and Verifying as usual, and the push updates the same PR: on a re-push the factory reads the PR it opened and keeps it while it is open, so it opens a new one only after the old one closed. Whether the factory merges it is decided again at that push. Failing GitHub Actions logs are not read (the token has no Actions permission); a failed check still sends an auto-merge card to Needs you.

## Dark factory mode

**Project setup › Merging › Dark factory** runs the project without the human gates. Turning it on asks for confirmation and says we don't recommend it: nobody reviews medium- or high-risk changes before they reach the default branch.

While it is on:

- **No plan approval** for high tier and **no push approval** for medium and high. Both pass with a note on the card.
- **Every tier auto-merges**, by the rules above. It needs a GitHub remote and the token; without them, pushes still happen (into the folder, for a folder project) and the card says nothing was merged.
- **Questions from the Spec Checker, Test Author, Implementer and Fixer** go to the Answerer, a read-only agent on the strong model tier (see [Roles](roles.md)). It answers from the card, the thread, the plan, memory and the code, and the card continues as if the human had answered. If it cannot answer, or a card has already used three Answerer runs, the questions come to the human as usual.
- **Still for the human:** Planner questions, the Librarian's memory proposals, the idea chat with the Ticket Writer, Review rounds exhausted, Fixer exhausted, failed guards, push failures, Merge blocked and the setup approval.

In the code these rules are two tables, `darkFactorySkips` and `darkFactoryAnswers` (internal/engine/engine.go). A skipped gate and an Answerer's answer take the same path as the human's approval (`applyDecision`). Gates already open when the mode changes stay as they are. The mode is per project and kept in SQLite, not in `factory.yaml`, so no change an agent commits can turn it on.
