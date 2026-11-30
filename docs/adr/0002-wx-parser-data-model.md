# .wx parser data model: struct model with deterministic serialisation

The `.wx` parser needs to support a write-back path: `dev push` assigns a server-generated UUID to any service block whose `id` field is empty, then writes that UUID back into the file. Two models were considered.

## Considered options

- **Model 1 — AST with position preservation.** Parse to a syntax tree that retains comments, blank lines, and token positions. Serialise by walking the AST, so the written file is byte-identical to the input except for the changed field. Preserves user formatting and inline comments across write-backs.
- **Model 2 — Struct model with deterministic serialisation.** Parse to plain Go structs. Serialise by regenerating the file from a canonical template. Comments and blank lines from the original are not preserved on write-back; the output is clean and predictable.

## Decision

**Model 2.** Comment preservation on write-back adds significant parser complexity for minimal practical benefit. The user already reviewed the `.wx` file before running `dev push`; a clean re-serialisation they can diff against the original is acceptable. The spec only guarantees comment preservation for `westyx analyze` output (`.env` → `.wx`, a one-way translation), not for `.wx` → `.wx` round-trips.
