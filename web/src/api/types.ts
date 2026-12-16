// Aliases over the generated schema. Do not hand-write API shapes here:
// everything below is derived from src/api/schema.d.ts (pnpm gen).
import type { components } from "./schema";

type S = components["schemas"];

export type Project = S["Project"];
export type ProjectPatch = S["ProjectPatch"];
export type NewProject = S["NewProject"];
export type Source = S["Source"];
export type SourceList = S["SourceList"];
export type Card = S["Card"];
export type CardPatch = S["CardPatch"];
export type CardType = S["CardType"];
export type Column = S["Column"];
export type Tier = S["Tier"];
export type ACInput = S["ACInput"];
export type ThreadMessage = S["ThreadMessage"];
export type Run = S["Run"];
export type RunEvent = S["RunEvent"];
export type AgentEvent = S["AgentEvent"];
export type Artifact = S["Artifact"];
export type Attachment = S["Attachment"];
export type Diff = S["Diff"];
export type Gate = S["Gate"];
export type GateKind = Gate["kind"];
export type GateDecision = S["GateDecision"];
export type GateAction = NonNullable<GateDecision["action"]>;
export type Backend = S["Backend"];
export type BackendState = Backend["state"];
export type Settings = S["Settings"];
export type SettingsPatch = S["SettingsPatch"];
export type Setup = S["Setup"];
export type RemoteView = S["RemoteView"];
export type RemoteCheck = S["RemoteCheck"];
export type TokenStatus = S["TokenStatus"];
export type CardPR = S["CardPR"];
export type IdeaMessage = S["IdeaMessage"];
export type Metrics = S["Metrics"];
export type RunKit = S["RunKit"];
export type RunKitService = S["RunKitService"];
export type RunKitLogs = S["RunKitLogs"];
export type RunKitLine = S["RunKitLine"];
export type StreamEvent = S["StreamEvent"];

// StreamEvent.data is untyped ({}) in openapi.yaml. These describe what the
// server publishes for each type, built from the generated schemas. They are
// read defensively in live/stream.ts.
export interface LiveRunEvent {
  run_id: number;
  card_id: number | null;
  seq: number;
  event: AgentEvent;
}
export interface LiveIdeaUpdate {
  session: { id: number; project_id: number; messages?: IdeaMessage[] };
  busy: boolean;
}
export interface LiveCardDeleted {
  id: number;
}

/** The review artifact's JSON (artifact kind "review"); not in openapi.yaml. */
export interface ReviewVerdict {
  verdict: "pass" | "fail" | string;
  summary: string;
  findings: {
    file: string;
    line: number;
    severity: "blocker" | "major" | "minor" | "nit" | string;
    ac: string;
    title: string;
    detail: string;
  }[];
  ac_results: { ac: string; status: "met" | "not_met" | "unclear" | string; evidence: string }[];
}

export const COLUMNS: Column[] = [
  "todo",
  "ready",
  "planning",
  "building",
  "review",
  "verifying",
  "done",
  "needs_you",
];

/** Columns with an auto/manual switch (board.Modal on the server). */
export const MODAL_COLUMNS: Column[] = ["planning", "building", "review", "verifying", "done"];

export const COLUMN_LABEL: Record<Column, string> = {
  todo: "To do",
  ready: "Ready",
  planning: "Planning",
  building: "Building",
  review: "Review",
  verifying: "Verifying",
  done: "Done",
  needs_you: "Needs you",
};
