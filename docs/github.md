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
5. **A check failed**, the branch conflicts (`dirty`), is behind a base that must be up to date (`behind`), or branch protection still blocks it (`blocked`, for example a required review) → Needs you with the reason.
6. Otherwise → merge with the pushed commit as the expected head, so GitHub refuses if anything moved.

The factory never force-merges, never uses admin bypass and never changes branch protection. From the **Merge blocked** gate the user can try the merge again (after fixing the cause on GitHub) or take the merge over, which turns auto-merge off for that card.

For every card with a PR, auto-merge or not, the merge check (every 5 minutes, and **Check for merges**) asks GitHub which of the project's PRs merged, in one list of its recently closed PRs, not one call per card. That also catches squash merges, which git ancestry cannot see. A PR that is not among the last 300 closed counts as not merged; git ancestry still finds a merge commit, and the user can mark the card merged.

### Keeping GitHub calls down

GitHub allows 5,000 API calls an hour per token, and the watcher runs for hours per card, so gitd spends calls carefully:

- **Conditional reads.** gitd keeps the last answer to each read with its ETag and asks again with `If-None-Match`. An unchanged answer comes back as 304, which GitHub does not count. While checks run, most polls are 304s.
- **Checks only when they matter.** A PR that is closed, a draft, in conflict (`dirty`), or `clean` (mergeable with every check passed) needs no check reads.
- **Hidden check runs are remembered.** When the token may not read check runs (a fine-grained token), gitd stops asking for an hour.
- **Create first.** Opening a PR creates it straight away and looks for the open one only when GitHub answers that it exists (a re-push).
- **Test** on a GitHub remote with a token reads the repository once, for its default branch and the push right, instead of also listing the remote with git.

## Dark factory mode

**Project setup › Merging › Dark factory** runs the project without the human gates. Turning it on asks for confirmation and says we don't recommend it: nobody reviews medium- or high-risk changes before they reach the default branch.

While it is on:

- **No plan approval** for high tier and **no push approval** for medium and high. Both pass with a note on the card.
- **Every tier auto-merges**, by the rules above. It needs a GitHub remote and the token; without them, pushes still happen (into the folder, for a folder project) and the card says nothing was merged.
- **Questions from the Spec Checker, Test Author, Implementer and Fixer** go to the Answerer, a read-only agent on the strong model tier (see [Roles](roles.md)). It answers from the card, the thread, the plan, memory and the code, and the card continues as if the human had answered. If it cannot answer, or a card has already used three Answerer runs, the questions come to the human as usual.
- **Still for the human:** Planner questions, the Librarian's memory proposals, the idea chat with the Ticket Writer, Review rounds exhausted, Fixer exhausted, failed guards, push failures, Merge blocked and the setup approval.

In the code these rules are two tables, `darkFactorySkips` and `darkFactoryAnswers` (internal/engine/engine.go). A skipped gate and an Answerer's answer take the same path as the human's approval (`applyDecision`). Gates already open when the mode changes stay as they are. The mode is per project and kept in SQLite, not in `factory.yaml`, so no change an agent commits can turn it on.
