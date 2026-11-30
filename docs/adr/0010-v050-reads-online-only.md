# v0.5.0 `get`/`list` are online-only — no `.wx` cache fallback

`CONTEXT.md`'s "Live read" entry, written during the `dev run` (v0.4.0) grill, recorded an intent: *"`secret/config/flag get` (v0.5.0) reuse the same read."* The Live read (`internal/nexusread`) prefers live Nexus but falls back **atomically** to the `.wx` cached snapshot on any non-auth fetch error, so a process can still start when offline. The v0.5.0 grill revisited that promise and reversed it.

## Why the inherited intent breaks

The `--env` dimension (see ADR-0009) is incompatible with the cache:

- The `.wx` snapshot is **single-environment** — `dev pull` dumps only the developer's personal dev environment. It holds no `test`/`staging`/`prod` values.
- So `secret get FOO --env=prod` *cannot* be served from cache: the cache structurally lacks that environment. A fallback would either error confusingly or silently return the wrong environment's value.
- v0.5.0 is positioned as the dashboard alternative for power users and CI. CI frequently has no `.wx` and no project working directory at all.

## Considered options

- **Option 1 — Reuse the Live read (honour the inherited intent).** `get`/`list` call `nexusread.Resolve` with the cache fallback. Resilient when offline, consistent with `dev run`. But it only works for the default (personal-dev) environment, silently returns stale values, and conflates "the value in Nexus right now" with "the value last pulled" — exactly what a CRUD reader must not do.
- **Option 2 — Online-only.** `get`/`list` call `ListServices`/`ListResources` (with the `environment` param) directly via `env.Client`, never touch `.wx`, and surface a normal error (exit 1) if Nexus is unreachable. The Live-read/cache-fallback machinery stays exclusive to `dev run`.

## Decision

**Option 2.** An explicit CRUD read must return either the live truth or a clean failure — never a silent stale fallback. The resilience trade-off that justifies cache fallback in `dev run` (a process is starting; a slightly-stale value beats a failed launch) is exactly wrong for `secret get`, where a wrong-but-plausible value is a footgun. `CONTEXT.md`'s "Live read" entry is amended to scope the fallback to `dev run` only.

## Consequences

- `get`/`list` do not require a project working directory or a `.wx` file — they work from any directory given a resolved tenant/project (flags or `WESTYX_*`), which is what CI needs.
- Offline `get`/`list` fail (exit 1) rather than degrading to cached values. This is the intended behaviour, not a gap; a reader must not "fix" it by wiring `get` into `nexusread`.
- `nexusread` gains no new caller and stays `dev run`-specific. Its `Source` (`online`/`cached`) reporting remains meaningful only there.
- The two reads now have visibly different contracts (resilient-cached vs. truth-or-fail). The split is intentional and is the reason this ADR exists.
