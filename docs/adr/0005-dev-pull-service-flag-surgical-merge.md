# `dev pull --service=X` performs a surgical merge, not a full file replace

`westyx dev pull` without flags fetches every service in the current project and writes a fresh `.westyx/.wx`. The `--service=<id|name>` flag asks for a single service. The spec's prose around overwriting was written assuming the no-flag case and didn't address what happens to the *other* services already in the file when `--service` is used against an existing multi-service `.wx`.

## Considered options

- **Option 1 — Full replace.** The new `.wx` contains only the targeted service's blocks. Other services already in the file are wiped. Simplest to implement (one code path for both no-flag and `--service` cases). Destructive — the user typed `--service=payments`, they did not ask to lose `auth` and `shared`.
- **Option 2 — Surgical merge.** Parse the existing file, fetch fresh state for the targeted service, remove the old blocks for that service (`service "X" {}` plus any `secret`/`config`/`flag` block with `service = "X"`), splice the new ones in. Other services preserved verbatim. If `--service` names a service not yet in the file, just append.

## Decision

**Option 2 — surgical merge.** The flag is `--service`, not `--only-service`. The natural reading is "fetch the latest for this one," not "rewrite the file around just this one." Wiping unrelated service blocks on a targeted pull violates least surprise; the operation is meant to be additive/refreshing for one service, not a project-wide reset.

The spec's "user-edited `on_conflict` values are not preserved (this is a fresh pull)" rule applies **only to the services being pulled**. With surgical merge, `on_conflict` values for non-target services survive because their blocks are untouched.

Workspace mismatch is a hard error: if the file's `workspace { tenant project }` block conflicts with the `--tenant` / `--project` flags or active context, the merge aborts with an error rather than silently rewriting the workspace or producing a mixed-tenant file. A `.wx` always represents a single (tenant, project).

## Consequences

- `dev pull` has two code paths: full-file write (no `--service`) and parse-modify-write (`--service`). The latter shares the `.wx` parser with `dev push`.
- The `--yes` flag and the non-TTY-aborts-on-prompt rule apply to both paths. The surgical-merge case prompts with per-service wording (`Replace blocks for "payments"?`) rather than the generic full-file warning.
- A future reader seeing the splice logic in `dev pull --service` should not assume it was over-engineered — the alternative was destroying unrelated services.
- This decision does not extend to `dev push`. `dev push` already operates per-resource based on `on_conflict`; the surgical-merge concept is specific to pull's file-rewrite behaviour.
