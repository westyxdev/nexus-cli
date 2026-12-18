# CONTEXT.md - Westyx CLI Glossary

Single source of truth for domain terms. Implementation details live in the spec (`westyx-cli-spec.md`) and ADRs (`docs/adr/`).

---

## Core domain terms

**westyx** - the CLI binary name. Never renamed, never product-namespaced.

**Nexus** - the Westyx secrets/configs/feature flags product. The CLI's target.

**Tenant** - top-level organizational unit. A user belongs to one or more tenants. Resolved by UUID (direct) or case-insensitive name (lookup).

**Project** - belongs to a tenant. Contains services and their resources. Resolved by UUID or name.

**Service** - a deployable unit within a project (backend, frontend, mobile, umbrella). Identified by UUID. The umbrella type groups shared resources that span multiple services.

**Resource** - a secret, config, or feature flag owned by a service.

**Secret** - a sensitive resource. Displayed masked (`***`) in table output; full value only in `json`/`plain`.

**Config** - a non-sensitive string resource.

**Flag** - a boolean feature flag resource. Stored as `true`/`false` in `.wx` files; injected as `"true"`/`"false"` strings as env vars.

**.wx file** - local representation of a project's Nexus resources. Always bound to a single `(tenant, project)` - mixing services across workspaces is rejected. Gitignored (contains plaintext secrets). Persistent - never auto-deleted. The default file is `.westyx/.wx`. Serialised from plain structs (not an AST); write-back does not preserve original formatting or comments. See ADR-0002.

**Classification** - the process by which `westyx analyze` assigns a resource type (`secret`, `config`, or `flag`) to each `.env` entry. Applied in priority order: boolean value → secret keyword match → credential URL pattern → credential query-string pattern → default config. Keyword matching is word-boundary (segment-based on `_`/`-`), not substring. See ADR-0003.

**Granular CRUD** - the v0.5.0 command family: `secret`/`config`/`flag` × `get`/`set`/`list` (9 commands). Control-plane operations over `env.Client` (OAuth), the CLI as a dashboard alternative for power users and CI. All are `--env`-scoped (see [[Environment]]). Reads are online-only; writes are a [[Blind upsert]]. Sliced for implementation by verb (one slice lands all three kinds).

**Blind upsert** - the write semantics of `secret/config/flag set`: the user named one key and one value, so the write just happens - no `on_conflict` policy, no prompt, even interactively (that machinery is bulk-`dev push`-only). Secret `set` always creates a new version; config `set` is POST-then-PATCH-on-409; flag `set` is a direct upsert. Outcome (`created`/`updated`/`new version`) is reported but the value is never echoed.

**Conflict resolution** - the per-resource behaviour of `dev push` when a key already exists in Nexus. Governed by the `on_conflict` field on each resource block (or the `defaults` block). `keep` skips, `overwrite` updates, `ask` skips with a hint unless `--ask` is passed. `--overwrite` and `--ask` flags are mutually exclusive (exit 2 if both provided).

**.westyx/config** - committed project metadata file. Contains `workspace {}`, `run {}`, and `script "name" {}` blocks. No secrets.

**Profile** - a named `.wx` file variant (e.g. `other-dev.wx`). Referenced in script blocks as `profile = "other-dev"`. The default profile is the unnamed `.wx`.

**Developer WIF** - Workload Identity Federation credentials for local development. Stored at `os.UserConfigDir()/westyx/dev-credentials.json` (`0600`) as a versioned list of per-service entries keyed by `(service_id, endpoint)`. Each entry holds the session token, expiry, and allowed environments returned by the server. Lets local apps authenticate to Nexus the same way production workloads do. See ADR-0004.

**Surgical merge** - the file-rewrite behaviour of `dev pull --service=<X>`: parse the existing `.wx`, replace only the blocks belonging to service `X`, leave every other service untouched. The default no-flag `dev pull` is a full replace; `--service` is additive/refreshing. Aborts on workspace mismatch (file bound to a different `(tenant, project)` than the requested one). See ADR-0005.

**Service slug** - backend-generated `<adjective>-<noun>-<5char>` identifier for a service (e.g. `swift-ocean-a5rx7`). Globally unique. Drives subdomain routing.

**Service endpoint** - the full data-plane URL for a service, `https://<slug>.nexus.westyx.dev` (computed by the backend, returned on every service read). What the application's SDK calls at runtime, and the key the SDK uses to match a credential entry in `dev-credentials.json`. Distinct from the CLI's control-plane API base (per ADR-0001). Umbrella services have no endpoint.

**Global config** - user-level CLI config storing OAuth tokens and active-context preferences (active tenant, active project). JSON, `0600`. Single file, machine-written. Distinct from `.westyx/config` (per-project, committed).

**Active context** - the tenant + project the CLI currently operates against. Persisted in the global config as `{id, name}` pairs (ID is authoritative for API calls; name is a display cache). Resolved per-command from the priority chain: explicit flag → env var → `.westyx/config` workspace block → global config → none.

**Environment** - a named deployment scope a resource value belongs to (`develop`, `test`, `staging`, `qa`, `prod`, …). A single `(service, key)` can hold a different value per environment. Selected on v0.5.0 CRUD commands via `--env`. The CLI treats the environment taxonomy as opaque: when `--env` is omitted it sends no environment field and the **server resolves the caller's personal dev environment**; when given, the server owns all defaulting, role, and tier authorization (the CLI never hardcodes env names or pre-checks access).

**Personal dev environment** - the developer's isolated Nexus environment (`develop`). Accessible via Developer WIF. Never shares with `staging`, `qa`, or `prod`. The default target when `--env` is omitted (resolved server-side).

**Script** - a named workflow entry in `.westyx/config`'s `script "name" {}` block. Has a required `command` field (shell string) and an optional `profile` field. Resolved by name during `dev run`. If the name is not found, `dev run` exits 2 and lists available script names.

**run block** - the `run {}` block in `.westyx/config`. Holds `default_script` - the script name used when `westyx dev run` is invoked without a script-name argument. Absence of `default_script` when no argument is given is a usage error (exit 2).

**Live read** - reading resource values for injection, preferring live Nexus over the cached `.wx` snapshot. Performed under a caller-supplied deadline. **Atomic fallback**: if any service's fetch fails (non-auth), the entire read falls back to the cached snapshot - never a mix of fresh and stale values across services. An expired/missing credential (auth error) is fatal, not a fallback. The read reports its **source** (`online` or `cached`); `dev run` warns on stderr only when it attempted a live read and got `cached`. Exclusive to `dev run`: v0.5.0 `get`/`list` are **online-only** (no `.wx`, no cache fallback) because the `.wx` snapshot holds only the personal dev environment and cannot serve `--env`-scoped reads.

---

## Self-upgrade terms (v0.6.0)

**Distribution origin** - the public, unauthenticated host serving CLI releases: `https://get.westyx.dev/cli`. Distinct from the control-plane API base (per ADR-0001) and the [[Service endpoint]] data plane. Upgrade and the background update check hit this origin over TLS; no OAuth involved. Overridable for QA/mirrors via the `WESTYX_UPDATE_URL` env var only (never via `--endpoint`, which is the API host); injected into the download/check functions as a parameter so they are testable against an `httptest` server.

**Version manifest** - the JSON document describing one release: `{manifest_version, channel, version, released_at, release_notes, deprecated_below, platforms[]}`. Each `platforms[]` entry carries `os`, `arch`, `download_url` (the **archive**, not a bare binary), and `checksum_sha256` (the **archive's** checksum). Published per-version at `cli/<version>/manifest.json` (immutable) and as channel pointers (`cli/manifest.json` for stable, `cli/channels/<channel>/manifest.json` for beta/dev), each with a `.sha256` companion. `version` carries no `v` prefix. See ADR-0011.

**Release channel** - `stable` (`vX.Y.Z`), `beta` (`vX.Y.Z-beta.N`), or `dev` (`vX.Y.Z-dev.N`). Detected from the tag by the pipeline and stamped into the manifest's `channel` field. The CLI selects a channel per-invocation via `--channel`; there is no channel persistence, and the background update check always uses `stable`.

**Background update check** - the once-per-invocation, best-effort goroutine that fetches the stable [[Version manifest]] (24h cache at `os.UserConfigDir()/westyx/cache/version-check.json`, schema `{checked_at, latest_version, deprecated_below}`) and prints an `✦ … available` nag to **stderr**. Network fetch is gated: skipped on non-TTY stdout, `WESTYX_NO_UPDATE_CHECK`, `WESTYX_TOKEN`, and the `upgrade`/`version`/`--check` commands. The **deprecation warning** (`deprecated_below`) is evaluated locally from the cache on every invocation - not TTY-gated, not `-q`-suppressible - so it is network-free in CI and best-effort there (only fires if a prior interactive run populated the cache).

**Managed install** - a CLI binary owned by a package manager, where `upgrade` refuses to self-replace and points the user at their package manager (override: `--force`). Detected from the real binary path (`os.Executable` + `EvalSymlinks`): macOS = path contains `/Caskroom/` (we ship a Homebrew **cask**, not a formula - so the path key is `/Caskroom/`, never `/Cellar/`); Linux = `/usr/bin`, `/usr/local/bin`, `/opt` **only when not user-writable** (`syscall.Access(W_OK)`); Windows = `Program Files` / `Program Files (x86)`. Everything else (incl. a writable system path) is a self-managed install.

---

## Auth terms

**PKCE flow** - Authorization Code + PKCE. Used when a browser is available (macOS, Windows, `$DISPLAY`/`$WAYLAND_DISPLAY` set, recognized `$TERM_PROGRAM`).

**Device flow** - Device Authorization Grant. Used when no browser is available (SSH, headless, Docker), or `--no-browser` / `$WESTYX_NO_BROWSER` is set.

**Token bypass** - `WESTYX_TOKEN=<access_token>` skips all OAuth flows. For CI/CD.

---

## Output terms

**table** - default `--format` value. Aligned columns via `text/tabwriter`. Masks secrets.

**json** - compact, stable, parseable. Full secret values included.

**plain** - newline-separated raw values. For `grep`/`awk`/`xargs`. Full secret values included.

