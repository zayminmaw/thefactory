import { ApiError } from "../api/client";

/** An error as the board shows it: a plain sentence, an optional next step, and the raw text kept for details. */
export interface FriendlyError {
  title: string;
  hint?: string;
  /** The original message, set only when it says more than the title. */
  raw?: string;
}

type Rule = [RegExp, (m: RegExpMatchArray) => { title: string; hint?: string }];

const SIGN_IN_HINT = "Open Agents and settings, then use Sign in.";
const LOGS_HINT = "The raw message below has the details; the container logs have more.";

// First match wins, so specific patterns come before general ones.
const RULES: Rule[] = [
  // Reaching the server
  [/failed to fetch|networkerror|load failed|network request failed/i, () => ({ title: "Can't reach the factory server.", hint: "Check that the container is running. The board reconnects by itself." })],
  [/password required/i, () => ({ title: "The board needs its password.", hint: "Reload the page and sign in." })],
  [/host not allowed/i, () => ({ title: "The board can't be opened from this address.", hint: "Set network.exposed and network.allow_hosts in /data/settings.yaml." })],
  [/cross-origin request refused/i, () => ({ title: "The request came from another site, so the server refused it." })],

  // Agent CLIs
  [/not logged in|please run \/login|not signed in|signed out|login required/i, () => ({ title: "The agent isn't signed in.", hint: SIGN_IN_HINT })],
  [/invalid api key|authentication_error|401 unauthorized|oauth token (has )?expired|token expired/i, () => ({ title: "The agent's sign-in was rejected.", hint: "Sign in again on Agents and settings." })],
  [/rate.?limit|usage limit|too many requests|\b429\b|overloaded/i, () => ({ title: "The agent hit its usage limit.", hint: "Cards wait and pick up again when the limit resets." })],
  [/no result event|turn did not complete|^no result$/i, () => ({ title: "The agent stopped without giving an answer.", hint: LOGS_HINT })],
  [/not valid json|invalid json/i, () => ({ title: "The agent's answer wasn't in the expected format.", hint: "Retrying usually fixes this." })],
  [/max(imum)? turns|error_max_turns/i, () => ({ title: "The agent ran out of turns before finishing.", hint: "Raise max_turns for this role in factory.yaml, or split the card." })],
  [/context deadline exceeded|timed? ?out|signal: killed/i, () => ({ title: "This took too long and was stopped." })],
  [/a sign-in terminal is already open/i, () => ({ title: "A sign-in terminal is already open.", hint: "Close it before opening another." })],

  // Git
  [/permission denied \(publickey\)|could not read from remote repository/i, () => ({ title: "Your git host refused the factory's key.", hint: "Add the deploy key from Project setup to the repo, with write access." })],
  [/repository .* not found|does not appear to be a git repository/i, () => ({ title: "The repo couldn't be found.", hint: "Check the URL, and that the deploy key can see the repo." })],
  [/could not resolve host/i, () => ({ title: "The git host couldn't be reached.", hint: "Check the URL and the container's network." })],
  [/non-fast-forward|\[rejected\]|failed to push/i, () => ({ title: "The push was rejected because the branch moved on the remote." })],
  [/merge conflict|conflict \(content\)/i, () => ({ title: "The branch has merge conflicts." })],

  // Projects
  [/source_path (\S+) is not a mounted directory/i, (m) => ({ title: `${m[1]} isn't a folder the factory can see.`, hint: "Put the repo in your FACTORY_SOURCE folder (./sources by default), then pick it from the list." })],
  [/source_path (\S+) is not a git repository/i, (m) => ({ title: `${m[1]} isn't a git repository.`, hint: "Run git init and make a first commit in it." })],
  [/a project named (\S+) exists/i, (m) => ({ title: `There's already a project called ${m[1]}.` })],
  [/name must be lowercase/i, () => ({ title: "Project names can use only lowercase letters, digits, dots, dashes and underscores." })],
  [/give either repo_url or source_path/i, () => ({ title: "Add a repo URL or a mounted folder." })],
  [/bad branch name/i, () => ({ title: "That isn't a valid branch name." })],

  // Cards and gates
  [/title is required/i, () => ({ title: "Add a title." })],
  [/card is running/i, () => ({ title: "This card is running right now.", hint: "Wait for the run to finish, or cancel it first." })],
  [/card waits on gate/i, () => ({ title: "This card is waiting on your decision.", hint: "Answer it in Needs you." })],
  [/^gate is (\w+)$/i, (m) => ({ title: `This decision is already ${m[1]}.`, hint: "Refresh to see the current state." })],
  [/risk tier can only be raised/i, () => ({ title: "The risk tier can only go up, never down." })],
  [/a card cannot block itself/i, () => ({ title: "A card can't block itself." })],
  [/a Librarian card \((\S+)\) is already open/i, (m) => ({ title: `A Librarian card (${m[1]}) is already open.`, hint: "Finish or close it first." })],
  [/the Ticket Writer is still answering/i, () => ({ title: "The Ticket Writer is still answering.", hint: "Wait for its reply, then send yours." })],
  [/run is not running/i, () => ({ title: "That run has already stopped." })],
  [/card has no locked contract tests/i, () => ({ title: "This card has no locked contract tests yet." })],
  [/plan is empty/i, () => ({ title: "The plan is empty." })],
  [/empty message/i, () => ({ title: "Write a message first." })],

  // Settings
  [/concurrency must be 1-8/i, () => ({ title: "Concurrency must be between 1 and 8." })],
  [/stall_minutes must be at least 1/i, () => ({ title: "The stall timeout must be at least 1 minute." })],
  [/unknown backend "?([\w-]+)"?/i, (m) => ({ title: `There's no agent called ${m[1]}.` })],

  // Plain HTTP failures
  [/^not found$/i, () => ({ title: "That item no longer exists.", hint: "It may have been deleted. Refresh the page." })],
  [/^board not built$/i, () => ({ title: "The board hasn't been built.", hint: "Run make web, then restart the server." })],
];

/** Removes noise the CLIs put in front of the real message, e.g. claude's "success: " subtype. */
function tidy(s: string): string {
  let t = s.trim().replace(/^(success|error|fatal|err):\s*/i, "");
  t = t.charAt(0).toUpperCase() + t.slice(1);
  if (t && !/[.!?…)]$/.test(t) && !t.includes("\n")) t += ".";
  return t;
}

function rawText(e: unknown): string {
  if (e instanceof Error) return e.message;
  if (typeof e === "string") return e;
  return String(e);
}

/** Turns any error into a short sentence for people, keeping the original as raw detail. */
export function describeError(e: unknown, agent?: string): FriendlyError {
  const f = describe(e);
  // Name the agent when the caller knows which one failed: "claude isn't signed in."
  if (agent) {
    f.title = f.title.replace(/^The agent('s)?\b/, (_m, s: string | undefined) => agent + (s ?? ""));
    if (!f.title.startsWith(agent)) f.title = `${agent}: ${f.title}`;
  }
  return f;
}

function describe(e: unknown): FriendlyError {
  const raw = rawText(e).trim();
  if (!raw) return { title: "Something went wrong." };
  for (const [re, make] of RULES) {
    const m = raw.match(re);
    if (m) return { ...make(m), raw };
  }
  if (e instanceof ApiError && e.status >= 500) return { title: "Something went wrong on the server.", hint: LOGS_HINT, raw };
  const status = raw.match(/^(\d{3})\b/);
  if (status) return { title: Number(status[1]) >= 500 ? "Something went wrong on the server." : "The server refused the request.", raw };
  // Unknown messages: show them, tidied; long or multi-line ones move to the raw block.
  const first = raw.split("\n")[0];
  if (raw.includes("\n") || raw.length > 160) return { title: tidy(first.length > 160 ? `${first.slice(0, 157).trimEnd()}…` : first), raw };
  const title = tidy(raw);
  const same = (x: string) => x.toLowerCase().replace(/\.$/, "");
  return same(title) === same(raw) ? { title } : { title, raw };
}
