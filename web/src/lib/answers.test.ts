import { describe, expect, it } from "vitest";
import { composeAnswers, gateQuestions, questionLabel } from "./answers";

describe("gateQuestions", () => {
  it("returns the string questions of a payload", () => {
    expect(gateQuestions({ questions: ["a?", " ", "b?"], role: "spec_checker" })).toEqual(["a?", "b?"]);
  });
  it("ignores missing or malformed questions", () => {
    expect(gateQuestions(undefined)).toEqual([]);
    expect(gateQuestions({ questions: "a?" })).toEqual([]);
    expect(gateQuestions({ questions: [1, 2] })).toEqual([]);
  });
});

describe("questionLabel", () => {
  it("splits blocking labels", () => {
    expect(questionLabel("BLOCKING: which page?")).toEqual({ blocking: true, text: "which page?" });
    expect(questionLabel("NON-BLOCKING, assuming main: ok?")).toEqual({ blocking: false, text: "ok?" });
    expect(questionLabel("plain?")).toEqual({ text: "plain?" });
  });
});

describe("composeAnswers", () => {
  const qs = ["Which route?", "Which heading?", "Dark mode too?"];
  it("pairs each answered question with its answer and skips blanks", () => {
    expect(composeAnswers(qs, ["/about", "  ", "no"], "")).toBe("Q1: Which route?\nA: /about\n\nQ3: Dark mode too?\nA: no");
  });
  it("appends the extra note", () => {
    expect(composeAnswers(qs, ["/about"], " keep it short ")).toBe("Q1: Which route?\nA: /about\n\nkeep it short");
  });
  it("is just the note when nothing is answered", () => {
    expect(composeAnswers(qs, [], "see the thread")).toBe("see the thread");
    expect(composeAnswers(qs, [], "")).toBe("");
  });
});
