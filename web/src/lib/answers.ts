/** The questions in a gate's payload, if it carries any (spec questions, agent escalations). */
export function gateQuestions(payload: Record<string, unknown> | undefined): string[] {
  const q = payload?.questions;
  return Array.isArray(q) && q.every((x) => typeof x === "string") ? q.filter((x) => x.trim() !== "") : [];
}

/** Splits a leading "BLOCKING:" or "NON-BLOCKING, …:" label off a question. */
export function questionLabel(text: string): { blocking?: boolean; text: string } {
  const m = /^(NON-BLOCKING|BLOCKING)\b[^:]{0,40}:\s*/.exec(text);
  return m ? { blocking: m[1] === "BLOCKING", text: text.slice(m[0].length) } : { text };
}

/**
 * Builds the decision note from per-question answers: each answered question as
 * "Qn: question" / "A: answer" (the shape the Answerer posts), then any extra note.
 * Unanswered questions are left out. The agent receives this note as the answer.
 */
export function composeAnswers(questions: string[], answers: string[], extra: string): string {
  const parts = questions.flatMap((q, i) => {
    const a = (answers[i] ?? "").trim();
    return a ? [`Q${i + 1}: ${q.trim()}\nA: ${a}`] : [];
  });
  if (extra.trim()) parts.push(extra.trim());
  return parts.join("\n\n");
}
