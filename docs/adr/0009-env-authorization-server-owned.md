# Environment authorization is server-owned; the CLI does no role/tier pre-checks

The v0.5.0 granular CRUD commands (`secret`/`config`/`flag` × `get`/`set`/`list`) are `--env`-scoped. The spec's placeholder section phrases the guards as client work: *"`flag set` checks if the project has feature-flag write capability for the target environment"* and *"developers cannot set values in `prod`, `staging`, or `test` — those require `manager` or higher role."* Read literally, that asks the CLI to inspect `Project.Tier` and `Tenant.Role` and reject locally before calling the API.

The CLI already carries the inputs to do that: `GetTenants` returns `tenant_role` and `GetProjects` returns `tier` (`api.go:65`, `api.go:81`) — but both are display-only today (rendered in `tenant list` / `project list`, never used as a gate).

## Considered options

- **Option 1 — Client-side pre-check.** Before any write, the CLI fetches role/tier and rejects forbidden `--env` targets locally (e.g. "developers cannot write to `prod`"). Snappy — no wasted round-trip — and the error fires before the network call. But it duplicates the server's policy in a second place that drifts: every change to the env taxonomy, tier matrix, or role rules now needs a coordinated CLI release, and a stale CLI either wrongly blocks a newly-permitted write or wrongly permits one the server then rejects anyway. The CLI also has to hardcode env names (`prod`/`staging`/…) it otherwise treats as opaque.
- **Option 2 — Server-owned, CLI passes through.** The CLI sends `--env` verbatim (omitted ⇒ server resolves the caller's personal dev environment), issues the write, and reacts to the server's verdict. The server returns a **structured reason** on rejection (an `error` code in the body, the same shape `mapTokenExchangeError` already consumes at `api.go:411`); the CLI maps known codes to friendly text and falls back to the raw message. `Role`/`Tier` stay display-only.

## Decision

**Option 2.** The server is the single source of truth for the environment taxonomy and for who may read/write each environment; the CLI treats environments as opaque strings. This keeps env/tier/role policy changes a backend-only concern and removes any hardcoded env-name list from the CLI.

This forces a change to `statusTransport` (`api.go:19`), which today collapses **both** 401 and 403 into `ErrAuth("not authorised — run 'westyx login' to authenticate")`. That message is correct for an expired/invalid token (401) but actively misleading for a 403, where the user is authenticated fine and re-logging-in grants nothing:

- **401 → `ErrAuth`** unchanged ("run login", exit 3).
- **403 → a distinct authorization error** carrying the server's structured reason (e.g. `role_insufficient`, `tier_excludes_flag_writes`, `addon_required`), rendered as e.g. `✗ forbidden: developers cannot write to 'prod' (requires manager role)`. Exit code stays **3** — it is still auth-class per the exit-code table (§7.2), which defines no separate "forbidden" code, and inventing one would destabilise the table for marginal value.

## Consequences

- A reader who sees `Tenant.Role` / `Project.Tier` populated but never gating a write should not treat that as an oversight — it is deliberate. The gate lives on the server.
- `statusTransport` can no longer be a blanket 401/403 → `ErrAuth` mapping. It must distinguish the two; the 403 path needs access to the response body to extract the structured reason, so the transport (or the call sites) must read it before discarding. This is a behaviour change to a shared seam — every existing command that can receive a 403 will now get the forbidden message instead of "run login."
- Learning you are forbidden costs one round-trip. Accepted: writes to restricted environments are rare for the developer persona, and the alternative (a duplicated, drifting policy table) is worse.
- Adding a new restricted environment or changing the tier matrix is a backend-only change; no CLI release is required for the guard to track it.
- The `flag eval` A/B-testing addon guard (spec §v0.5.0) is out of scope for this milestone but, when built, follows the same rule: the server returns `addon_required`, the CLI surfaces it.
