### Intent

What the user gets when this card is done, in one or two sentences. The definition of done per AC as a falsifiable check.

### Current state

How the code works today on the paths this card touches. Cite `file:line` for each claim.

### Design

- Core types and data shapes, with their owners and access patterns.
- Interfaces and seams: what changes at each, and what callers must know.
- Chosen shape, and the rejected alternative in one line with the reason.
- Code to remove first, if any.

### Safety fact

The one fact the change is safe because of. Where it is shown (`file:line`). Proven or unproven, and the cheapest check that proves it.

### Risks

- Remaining: how it breaks, `file:line`, likelihood and cost, how to check.
- Cleared: what was checked and why it is fine.

### Assumptions

Reversible choices made without asking, each with the reason.

### Out of scope

Adjacent work this card must not do.

### Verified facts

What you checked so the implementer need not check it again: dependency versions, commands and what they print, paths and APIs that exist. One line each, with its source (`file:line` or URL). Leave out anything you did not check yourself.

### Notes for the implementer

Gotchas from memory, conventions to follow, commands to run.
