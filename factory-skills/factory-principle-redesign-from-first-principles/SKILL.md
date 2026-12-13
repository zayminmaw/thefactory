---
name: factory-principle-redesign-from-first-principles
description: "Apply when integrating a new requirement into an existing design."
disable-model-invocation: true
---
<!-- Vendored from cursor/plugins @ c6a1d764ee9eb0308ee099e17c04e566c76128b9, path pstack/skills/principle-redesign-from-first-principles, MIT, (c) Lauren Tan. Renamed for thefactory; content unchanged. -->

# Redesign From First Principles

When integrating a change, don't bolt it onto the existing design. Redesign as if the requirement had been a foundational assumption from the start.

- Read all affected files and understand the current design
- Ask: "if we were writing this from scratch with this new requirement, what would we build?"
- Propagate the change through every reference: types, docs, examples, rationale sections
- Think about the whole redesign, then deliver it incrementally

This is the method for preserving option value when integrating changes into an existing design.
