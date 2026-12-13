# Third-party notices

thefactory's agent skills in `factory-skills/` include material from the two MIT-licensed projects below. Each derived `SKILL.md` names its sources in an HTML comment right after its frontmatter.

- **Vendored** folders are copies with the skill renamed to `factory-<original-name>` (folder name and frontmatter `name`) and one attribution comment added. Every other byte is unchanged.
- **Adapted** folders are new non-interactive, single-shot role skills written for thefactory from the method, checklists and heuristics of the listed source skills.

## mattpocock/skills

- Source: https://github.com/mattpocock/skills
- Commit: `8497ce434abe59d36dc159ef47d46b4f84912c4f`
- License: MIT, Copyright (c) 2026 Matt Pocock

Vendored:

- `factory-skills/factory-tdd/` (with `tests.md`, `mocking.md`, `agents/openai.yaml`) from `skills/engineering/tdd/`

Adapted:

- `factory-skills/factory-spec-check/` from `skills/engineering/triage/` (SKILL.md, AGENT-BRIEF.md), `skills/productivity/grilling/`, `skills/productivity/grill-me/`, `skills/productivity/to-questionnaire/`
- `factory-skills/factory-plan/` from `skills/engineering/to-spec/`, `skills/engineering/codebase-design/`, `skills/engineering/wayfinder/`
- `factory-skills/factory-implement/` from `skills/engineering/implement/`, `skills/engineering/implement-spec/`, `skills/engineering/tdd/`
- `factory-skills/factory-fix-ci/` from `skills/engineering/diagnosing-bugs/`
- `factory-skills/factory-review/` from `skills/engineering/code-review/`
- `factory-skills/factory-author-tests/` from `skills/engineering/tdd/` (SKILL.md, tests.md, mocking.md)
- `factory-skills/factory-write-tickets/` from `skills/engineering/to-tickets/`, `skills/productivity/grilling/`, `skills/engineering/to-spec/`, `skills/engineering/triage/AGENT-BRIEF.md`
- `factory-skills/factory-librarian/` from `skills/productivity/writing-for-agents/`, `skills/engineering/domain-modeling/` (SKILL.md, ADR-FORMAT.md, GLOSSARY-FORMAT.md)
- `factory-skills/factory-onboard/` from `skills/engineering/setup-matt-pocock-skills/`, `skills/engineering/domain-modeling/` (SKILL.md, GLOSSARY-FORMAT.md)

### License

```text
MIT License

Copyright (c) 2026 Matt Pocock

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

## pstack (cursor/plugins)

- Source: https://github.com/cursor/plugins, folder `pstack/` (pstack by Lauren Tan)
- Commit: `c6a1d764ee9eb0308ee099e17c04e566c76128b9`
- License: MIT, Copyright (c) 2026 Lauren Tan (`pstack/LICENSE`)

Vendored:

- `factory-skills/factory-principle-attack-the-premise/` from `pstack/skills/principle-attack-the-premise/`
- `factory-skills/factory-principle-boundary-discipline/` from `pstack/skills/principle-boundary-discipline/`
- `factory-skills/factory-principle-build-the-lever/` from `pstack/skills/principle-build-the-lever/`
- `factory-skills/factory-principle-encode-lessons-in-structure/` from `pstack/skills/principle-encode-lessons-in-structure/`
- `factory-skills/factory-principle-exhaust-the-design-space/` from `pstack/skills/principle-exhaust-the-design-space/`
- `factory-skills/factory-principle-experience-first/` from `pstack/skills/principle-experience-first/`
- `factory-skills/factory-principle-explain-the-number/` from `pstack/skills/principle-explain-the-number/`
- `factory-skills/factory-principle-fix-root-causes/` from `pstack/skills/principle-fix-root-causes/`
- `factory-skills/factory-principle-foundational-thinking/` from `pstack/skills/principle-foundational-thinking/`
- `factory-skills/factory-principle-guard-the-context-window/` from `pstack/skills/principle-guard-the-context-window/`
- `factory-skills/factory-principle-laziness-protocol/` from `pstack/skills/principle-laziness-protocol/`
- `factory-skills/factory-principle-make-operations-idempotent/` from `pstack/skills/principle-make-operations-idempotent/`
- `factory-skills/factory-principle-migrate-callers-then-delete-legacy-apis/` from `pstack/skills/principle-migrate-callers-then-delete-legacy-apis/`
- `factory-skills/factory-principle-minimize-reader-load/` from `pstack/skills/principle-minimize-reader-load/`
- `factory-skills/factory-principle-model-the-domain/` from `pstack/skills/principle-model-the-domain/`
- `factory-skills/factory-principle-never-block-on-the-human/` from `pstack/skills/principle-never-block-on-the-human/`
- `factory-skills/factory-principle-outcome-oriented-execution/` from `pstack/skills/principle-outcome-oriented-execution/`
- `factory-skills/factory-principle-prove-it-works/` from `pstack/skills/principle-prove-it-works/`
- `factory-skills/factory-principle-redesign-from-first-principles/` from `pstack/skills/principle-redesign-from-first-principles/`
- `factory-skills/factory-principle-separate-before-serializing-shared-state/` from `pstack/skills/principle-separate-before-serializing-shared-state/`
- `factory-skills/factory-principle-sequence-verifiable-units/` from `pstack/skills/principle-sequence-verifiable-units/`
- `factory-skills/factory-principle-subtract-before-you-add/` from `pstack/skills/principle-subtract-before-you-add/`
- `factory-skills/factory-principle-test-behavior-not-implementation/` from `pstack/skills/principle-test-behavior-not-implementation/`
- `factory-skills/factory-principle-type-system-discipline/` from `pstack/skills/principle-type-system-discipline/`

Adapted:

- `factory-skills/factory-spec-check/` from `pstack/skills/interrogate/`, `pstack/skills/sharpen/`
- `factory-skills/factory-plan/` from `pstack/skills/architect/`, `pstack/skills/figure-it-out/`, `pstack/skills/blast-radius/`, `pstack/skills/principle-foundational-thinking/`
- `factory-skills/factory-implement/` from `pstack/skills/principle-subtract-before-you-add/`, `pstack/skills/principle-laziness-protocol/`, `pstack/skills/principle-prove-it-works/`, `pstack/skills/no-comments/` (with `pstack/agents/comment-sicko.md`), `pstack/skills/typescript-best-practices/` (general rules only)
- `factory-skills/factory-fix-ci/` from `pstack/skills/principle-fix-root-causes/`, `pstack/skills/principle-attack-the-premise/`, `pstack/skills/principle-explain-the-number/`
- `factory-skills/factory-review/` from `pstack/skills/interrogate/`, `pstack/skills/blast-radius/`, `pstack/skills/principle-test-behavior-not-implementation/`, `pstack/skills/principle-minimize-reader-load/`
- `factory-skills/factory-author-tests/` from `pstack/skills/tdd/`, `pstack/skills/principle-test-behavior-not-implementation/`, `pstack/skills/create-verification-skill/` (ideas only)
- `factory-skills/factory-librarian/` from `pstack/skills/reflect/`, `pstack/skills/correct/`, `pstack/skills/principle-encode-lessons-in-structure/`, `pstack/skills/no-prose/`
- `factory-skills/factory-release/` from `pstack/skills/unslop/`, `pstack/skills/technical-writing/` (sentence rules)
- `factory-skills/factory-onboard/` from `pstack/skills/how/`

### License

```text
MIT License

Copyright (c) 2026 Lauren Tan

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

## Not derived from third-party skills

`factory-skills/factory-plan/templates/plan.md` and `factory-skills/factory-review/schema/review.json` are thefactory's own. The review schema is copied from `internal/engine/roles.go`.
