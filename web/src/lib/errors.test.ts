import { describe, expect, it } from "vitest";
import { ApiError } from "../api/client";
import { describeError } from "./errors";

describe("describeError", () => {
  it("explains a sign-in failure and keeps the raw text", () => {
    const f = describeError("success: Not logged in · Please run /login");
    expect(f.title).toBe("The agent isn't signed in.");
    expect(f.hint).toMatch(/Sign in/);
    expect(f.raw).toBe("success: Not logged in · Please run /login");
  });

  it("names the agent when given", () => {
    expect(describeError("Not logged in · Please run /login", "claude").title).toBe("claude isn't signed in.");
    expect(describeError("final message is not valid JSON", "codex").title).toBe("codex's answer wasn't in the expected format.");
    expect(describeError("weird", "codex").title).toBe("codex: Weird.");
  });

  it("turns a network failure into a server message", () => {
    expect(describeError(new TypeError("Failed to fetch")).title).toBe("Can't reach the factory server.");
  });

  it("pulls values out of server messages", () => {
    expect(describeError("source_path /mnt/source/x is not a git repository").title).toBe("/mnt/source/x isn't a git repository.");
    expect(describeError("a project named demo exists").title).toBe("There's already a project called demo.");
  });

  it("maps git failures", () => {
    const f = describeError("git push origin factory/WEB-1: exit status 128: git@github.com: Permission denied (publickey).");
    expect(f.title).toBe("Your git host refused the factory's key.");
    expect(f.raw).toContain("exit status 128");
  });

  it("tidies an unknown short message without a redundant raw copy", () => {
    expect(describeError("something odd")).toEqual({ title: "Something odd." });
    expect(describeError("error: boom")).toEqual({ title: "Boom.", raw: "error: boom" });
  });

  it("moves long or multi-line messages into raw", () => {
    const f = describeError("first line\nsecond line");
    expect(f.title).toBe("First line.");
    expect(f.raw).toBe("first line\nsecond line");
  });

  it("treats a 5xx without a known pattern as a server error", () => {
    expect(describeError(new ApiError("disk I/O error", 500)).title).toBe("Something went wrong on the server.");
    expect(describeError("502 Bad Gateway").title).toBe("Something went wrong on the server.");
  });
});
