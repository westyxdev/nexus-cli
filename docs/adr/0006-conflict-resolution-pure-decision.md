# `dev push` conflict resolution as a pure decision module

`dev push` resolves a conflict (POST returns 409) by consulting two inputs: the per-resource `on_conflict` policy (with fallback to the `defaults` block, then `keep`) and the global `--overwrite` / `--ask` flags. The spec defines the precedence in a truth table (§5.2). Today the table is implemented as nested `if`s inside `pushConfig`, mixed with HTTP calls and the `bufio.Reader` prompt. Tests must mock the API client to exercise each row of the table.

The refactor extracts the table into `internal/conflict`, a pure module whose interface is a four-member `Action` enum (`Update`, `Prompt`, `SkipKept`, `SkipAskHint`), plus a fifth (`SkipDeclined`) returned by the caller after a `Prompt` answer of "no". HTTP and prompting stay in `cmd/dev_push.go`.

## Considered options

- **Option 1 — Orchestrator module.** `conflict.Push(ctx, client, prompter, res, policy, flags) → Result` owns the optimistic-create + 409 + Update + prompt flow end to end. The caller records the `Result` and renders the per-line output. Maximises locality — every conflict-related concern lives in one place — but couples the module to `api.Client` and a prompter interface, so testing the precedence rule still requires HTTP fakes.
- **Option 2 — Pure decision after 409.** `conflict.Resolve(policy, flags) → Action`. Caller does optimistic Create, on 409 calls `Resolve`, switches on the `Action`. Module is a leaf with no dependencies. Tests are a 9-row table over the reachable input space.
- **Option 3 — Two-phase decision.** `Plan(policy, flags) → {AlwaysCreate, CreateThenMaybeUpdate}` before the API call; `OnExists(policy, flags) → Action` after a 409. Mirrors the actual control flow but splits the precedence rule across two functions, so the truth table is no longer co-located.

## Decision

**Option 2.** The deepening goal is leverage at a small interface: `Resolve` is four `if`s capturing a precedence rule that today is implicit. Pure-function tests cover the entire reachable space (9 rows — the `{--overwrite, --ask}` combination is rejected upstream as mutually exclusive) without HTTP. The orchestrator alternative hides slightly more boilerplate but earns less depth, because the precedence rule is the interesting part and the HTTP scaffolding is one PATCH.

Scope is **configs only**. Per spec, `dev push` always creates secret versions (no policy applies) and always upserts flags (likewise). Widening the module to "all resource kinds" would force secret/flag through a decision that has only one reachable branch each, which is leverage without behaviour. `pushSecret` and `pushFlag` stay as-is.

The `Action` enum is **5 members**, not 4. `SkipDeclined` is returned by the caller after `Prompt` resolves to "no" — same downstream switch as the other `Skip*` variants, symmetric per-line output, no special case in `cmd/dev_push.go`.

`Policy` is a typed string (`type Policy string` with `Keep`, `Overwrite`, `Ask` constants). The `wxfile` parser stays string-typed; the boundary conversion happens at the call site and lets `wxfile.Parse` reject unknown values up-front, so `Resolve` only ever sees a valid `Policy`.

The refactor also closes a latent gap: today, `pushConfig` ignores `wxfile.File.Defaults.OnConflict` and falls straight from `res.OnConflict` to a hardcoded `"keep"`. The new `conflict.EffectivePolicy(res, defaults) → Policy` function honours the spec's resolution chain (resource → defaults block → `Keep`) and is the single argument source for `Resolve`.

## Consequences

- A reader seeing `conflict.Resolve` as a four-line function with no I/O should not assume it was under-built. The module's value is the truth-table test that proves the precedence rule, not the line count of the function body.
- Adding `--force` or a new policy value (`error-on-conflict`?) is a two-place change: extend `Action` and add a row to the test table. No HTTP code moves.
- The `--ask` non-TTY fallback (`falls back to keep with warning`, spec §5.2) stays in `RunDevPush` as a flag-normalisation step before `Resolve` is called. The module sees normalised flags.
- `wxfile.Parse` now rejects unknown `on_conflict` values with a parse error pointing at the offending line. Previously these silently behaved as `keep`; users with typos like `on_conflict = "overwrte"` now learn at parse time rather than seeing an unexplained `SKIPPED`.
- The defaults-block fix is a behaviour change worth calling out in the v0.3.0 release notes: projects that previously relied on `defaults { on_conflict = "overwrite" }` being ignored will now have it honoured.
- `cmd/dev_push.go` shrinks: `pushConfig`'s seven-parameter signature collapses, and the inline conflict logic moves to a `switch action` block.
