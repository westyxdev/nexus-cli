# Westyx CLI - Full Product Specification

**Versions covered:** v0.1.0 through v0.9.0  
**Language:** Go 1.26.1  
**Related specs:** Developer WIF Spec, Nexus Developer Environments Spec  

| Version | Theme | Status |
|---------|-------|--------|
| v0.1.0 | Auth & Context | shipped 2026-05-29 |
| v0.2.0 | Analyze & Push | shipped 2026-05-29 |
| v0.3.0 | Developer WIF & Pull | shipped 2026-05-29 |
| v0.4.0 | Process Runner | shipped 2026-05-29 |
| v0.5.0 | Granular Operations | shipped 2026-06-04 |
| v0.6.0 | Self-Upgrade | shipped 2026-09-02 |
| v0.7.0 | Snapshots | shipped 2026-09-08 |
| v0.8.0 | Service & Environment Discovery | shipped 2026-09-08 |
| v0.9.0 | Service Lifecycle (Create & Delete) | shipped 2026-09-09 |

> **⚠ Breaking change (2026-05-27):** The Nexus API URL pattern changed. Service SDK endpoints: old `https://<slug>.nexus.westyx.*` → new `https://<slug>.westyx.*`. CLI/admin API endpoint: old `https://nexus.westyx.*` → new `https://api.westyx.*`. All paths changed from `/api/v1/…` to `/v1/…`. CLI default endpoint updated accordingly.

---

## 1. Overview

The `westyx` CLI is the command-line interface for Westyx Nexus (secrets, configs, feature flags) - a developer companion, without ever renaming the binary.

**Command name:** `westyx` (the platform umbrella, not a product abbreviation)  
**No product-specific binaries:** one binary.  
**Flat command structure:** no product namespace needed - `westyx secret get X` is unambiguous on its own.

---

## 2. Technical Architecture

### 2.1 Language & toolchain

- **Language:** Go 1.26.1
- **CLI framework:** `github.com/spf13/cobra`
- **OAuth2:** `golang.org/x/oauth2`
- **Config storage:** stdlib `encoding/json` (global config at `os.UserConfigDir()/westyx/config.json`, `0600` - single file holding both OAuth tokens and active-context preferences)
- **Table output:** stdlib `text/tabwriter`
- **`.wx` / `.westyx/config` parser:** hand-rolled (custom block format - no HCL library)

`github.com/spf13/viper` is explicitly **not used** - env var priority and config file reads are handled directly with `os.Getenv` and `encoding/json`. No external HCL library is used; the `.wx` block format is a small fixed grammar parsed with a purpose-built recursive-descent parser.

### 2.2 Build targets

| OS | Arch | Binary |
|---|---|---|
| Linux | amd64 | `westyx` |
| Linux | arm64 | `westyx` |
| macOS | amd64 | `westyx` |
| macOS | arm64 | `westyx` |
| Windows | amd64 | `westyx.exe` |
| Windows | arm64 | `westyx.exe` |

Embed version string at build time: `-ldflags "-X main.version=${VERSION}"`.

### 2.3 Linux package formats

| Format | Target distros | Tool |
|---|---|---|
| `.deb` | Debian, Ubuntu, Mint, Pop!_OS | `nfpm` |
| `.rpm` | RHEL, Fedora, CentOS, Rocky, Alma | `nfpm` |
| `.apk` | Alpine Linux | `nfpm` |
| AUR `PKGBUILD` | Arch Linux, Manjaro | maintained separately |

macOS and Windows: direct binary download only in v0.1.0–v0.4.0.

---

## 3. Project Folder: `.westyx/`

Every project that uses the Westyx CLI has a `.westyx/` folder in the repository root. This folder is **committed to git** - it contains no secrets, only metadata and workflow configuration.

```
.westyx/
  config              ← committed - workspace + run scripts
  example.wx          ← committed - structure template, no real values (like .env.example)
  .wx                 ← gitignored - default, pulled from Nexus (like .env)
  sajat.wx            ← gitignored - personal variant
  other-dev.wx        ← gitignored - named variant
```

The first `westyx analyze` run automatically adds the following to `.gitignore` (creating it if needed):
```
# Westyx - local dev values, never commit
*.wx
!.westyx/example.wx
```

The `example.wx` exception allows committing a structure template (with empty or placeholder values) so new team members understand the expected shape of the project's config without having real secret values in the repository.

### 3.1 `.westyx/config` format

Uses the same block syntax as `.wx` files. Committed to git.

```hcl
workspace {
  tenant  = "acme-digital"
  project = "backend"
}

run {
  default_script = "start"
}

script "start" {
  command = "go run main.go"
  # no profile = uses .wx (default)
}

script "test" {
  command = "go test ./..."
}

script "dev" {
  command = "air"
}

script "start-other-dev" {
  profile = "other-dev"    # uses .westyx/other-dev.wx
  command = "go run main.go"
}

script "test-other-dev" {
  profile = "other-dev"
  command = "go test ./..."
}
```

Fields in `run {}`:
- `default_script`: which script to run when `westyx dev run` is called without a script name

Fields in `script {}`:
- `command` (required): the shell command to execute
- `profile` (optional): name of the `.wx` file in `.westyx/` to use (without extension); defaults to `.wx` (the dot-prefixed default file)

---

## 4. The `.wx` File Format

`.wx` files are the local representation of Nexus resources. They are **persistent** (not deleted after use), **gitignored** (contain plaintext secret values), and **human-editable**.

### 4.1 Block types

**`workspace` block** (no label, appears once):
```hcl
workspace {
  tenant  = "acme-digital"
  project = "backend"
}
```

**`defaults` block** (no label, appears once):
```hcl
defaults {
  on_conflict = "keep"   # keep | overwrite | ask - applies to all resources
}
```

**`service` block** (label = service name):
```hcl
service "my-backend-api" {
  id   = "c3d4e5f6-a7b8-9012-cdef-123456789012"   # UUID; empty string for new services
  type = "backend"                                  # backend | frontend | mobile | umbrella
}
```

**`secret` block** (label = key name):
```hcl
secret "db_password" {
  service     = "my-backend-api"   # references a service block label
  value       = "s3cr3t123"
  on_conflict = "overwrite"        # optional, overrides defaults block
}
```

**`config` block** (label = key name):
```hcl
config "max_retries" {
  service = "my-backend-api"
  value   = "3"
}
```

**`flag` block** (label = key name):
```hcl
flag "new_checkout" {
  service = "my-backend-api"
  value   = true    # boolean, not quoted
}
```

### 4.2 `on_conflict` values

| Value | Behavior |
|---|---|
| `keep` | Skip if key already exists in Nexus (default) |
| `overwrite` | Overwrite if key already exists |
| `ask` | Prompt interactively; auto-overwrite if `on_conflict = "overwrite"` on the block |

`ask` in non-interactive mode (no TTY) falls back to `keep` with a warning.

### 4.3 Comments

Lines starting with `#` are comments. `westyx analyze` preserves comments from the original `.env` file.

### 4.4 Example: full project pull output

```hcl
# Generated by: westyx dev pull
# Project: backend · Tenant: acme-digital
# Pulled at: 2026-05-17T10:02:00Z

workspace {
  tenant  = "acme-digital"
  project = "backend"
}

defaults {
  on_conflict = "keep"
}

# ── shared umbrella ─────────────────────────────────────────────
service "shared" {
  id   = "a1b2c3d4-e5f6-7890-abcd-ef1234567890"
  type = "umbrella"
}

config "db_host" {
  service = "shared"
  value   = "db.internal"
}

config "log_level" {
  service = "shared"
  value   = "info"
}

# ── payments service ────────────────────────────────────────────
service "payments" {
  id   = "b2c3d4e5-f6a7-8901-bcde-f12345678901"
  type = "backend"
}

secret "stripe_api_key" {
  service = "payments"
  value   = "sk_live_abc123"
}

flag "new_checkout" {
  service = "payments"
  value   = false
}

# ── auth service ────────────────────────────────────────────────
service "auth" {
  id   = "c3d4e5f6-a7b8-9012-cdef-123456789012"
  type = "backend"
}

secret "jwt_secret" {
  service = "auth"
  value   = "supersecretjwtkey"
}
```

---

## 5. Authentication

### 5.1 Primary flow - Authorization Code + PKCE

Used when a browser is available. Follows RFC 8252 (OAuth 2.0 for Native Apps).

1. CLI generates PKCE code verifier + challenge.
2. CLI binds a TCP listener on an ephemeral port via `net.Listen("tcp", "127.0.0.1:0")` and reads back the assigned port.
3. Opens browser to Keycloak authorization URL with `redirect_uri=http://127.0.0.1:<port>/callback`.
4. User authenticates in browser.
5. Keycloak redirects to the CLI's local server. Callback validates the `state` param and serves a small "Login successful - you can close this tab." HTML page.
6. CLI exchanges code for tokens, shuts down server.
7. Tokens stored in config file.

**Keycloak client configuration prerequisite:** the `westyx-cli` client must have `http://127.0.0.1:*/callback` registered as a valid redirect URI (port wildcard for loopback addresses, per RFC 8252 §7.3). This is registered once, server-side, and works for every ephemeral port the CLI picks. Use `127.0.0.1` over `localhost` to avoid IPv4/IPv6 resolution surprises.

No hole-punching required - the browser redirect is local.

### 5.2 Fallback - Device Authorization Grant

Used automatically when no browser is available (SSH, headless, Docker). Follows RFC 8628.

1. CLI calls Keycloak device authorization endpoint. Response includes `verification_uri`, `user_code`, `interval` (polling cadence, default 5s if absent), and `expires_in` (total validity, typical 600s).
2. Prints URL + user code:
   ```
   Open https://auth.westyx.dev/realms/westyx/device
   Enter code: WSTX-K7MN
   Waiting for browser authentication...
   ```
3. CLI polls the token endpoint at the server-supplied `interval`.
   - On `error=authorization_pending` → keep polling.
   - On `error=slow_down` → add 5s to the current interval and keep polling (RFC 8628 §3.5).
   - On `error=expired_token` (or `now - start ≥ expires_in - 5s`) → exit 3: `✗ Device code expired. Run 'westyx login' to start over.`
   - On three consecutive network errors → exit 1: `✗ Unreachable: auth.westyx.dev`.
4. Tokens stored on success. Then the post-OAuth steps from `westyx login` (§v0.1.0) run.

**User cancel** (Ctrl-C / `SIGINT`): exit 1 with `✗ Login cancelled.` - no stack trace, listener cleanly shut down.

### 5.3 Non-interactive detection

Detection is a short-circuit chain. Device-flow rules are checked first as overrides; browser rules are the fallback. The chain:

1. `--no-browser` OR `$WESTYX_NO_BROWSER` set → **device**
2. `$SSH_TTY` set → **device**
3. `os.Stdin` is not a TTY → **device**
4. `$DISPLAY` or `$WAYLAND_DISPLAY` set → **browser**
5. macOS (`runtime.GOOS == "darwin"`) or Windows (`runtime.GOOS == "windows"`) → **browser**
6. Else → **device** (safe default - device flow on a graphical box is mildly annoying; browser flow on a headless box hangs silently)

Rationale: "can the user see a browser on *this* machine right now?" SSH'ing into a macOS box means the user is at their laptop, not the remote machine - `$SSH_TTY` must beat `macOS`. `--no-browser` is the user's always-wins escape hatch.

### 5.4 CI/CD - token bypass

```bash
WESTYX_TOKEN=<access_token> westyx tenant list
```

**Strict bypass semantics.** When `WESTYX_TOKEN` is set, the CLI treats the entire OAuth state machine as replaced by this variable for the duration of the invocation:

- The global config file (`config.json`) is **not read and not written**. Tokens and cached active context are ignored.
- Active tenant/project must come from `WESTYX_TENANT`/`WESTYX_PROJECT` or `--tenant`/`--project`. Commands that need a tenant/project but find neither set fail with exit code 2.
- The token is **never refreshed** - there's no associated refresh token. Expired token → auth error (exit 3). The CI caller is responsible for providing a fresh token.
- `westyx login` and `westyx logout` are **disabled** in this mode - both fail with exit 2 and a message telling the user to unset `WESTYX_TOKEN`.
- The "Logged in as X" display line (where applicable) is suppressed unless the JWT's `email` claim can be decoded; the local `user_email` cache is not used.

The token must be a valid Keycloak access token.

### 5.5 Token storage & refresh

**Location:** `os.UserConfigDir()/westyx/config.json`
**Permissions:** `0600` (set on creation; warn if looser).

**Refresh strategy - eager, before each authenticated call:**

The CLI's HTTP client uses a custom `http.RoundTripper` that, on every request:
1. Reads tokens from the global config.
2. If `expires_at - now < 60s`: calls Keycloak's token endpoint with `grant_type=refresh_token`.
3. **Persists the new tokens immediately** (Keycloak rotates the refresh token on each use - failure to persist the rotated `refresh_token` invalidates subsequent commands).
4. Attaches `Authorization: Bearer <access_token>` to the outgoing request.

**Refresh failure** (refresh token expired, revoked, or Keycloak returns 400/401):
- Surfaces as auth error (exit code 3).
- Message: `✗ Your session has expired or been revoked. Run 'westyx login' to authenticate.`
- No silent re-prompt for credentials.

---

## 6. Global Flags & Environment Variables

### 6.1 Global flags (available on all commands)

| Flag | Description |
|---|---|
| `--tenant <id\|name>` | Override active tenant for this command |
| `--project <id\|name>` | Override active project for this command |
| `--format <format>` | `table` (default) · `json` · `plain` |
| `--quiet` / `-q` | Suppress non-essential output (see §6.1.1) |
| `--endpoint <url>` | Override API endpoint |
| `--no-browser` | Force Device Flow |
| `--help` / `-h` | Show help |

### 6.1.1 `--quiet` / `-q` semantics

`--quiet` suppresses only *non-essential* stdout chatter - confirmations, echoes, and prompts. It never silences command result data, warnings, errors, or output required to complete a flow.

| Output type | Without `-q` | With `-q` |
|---|---|---|
| Command result data (table/JSON/plain) | stdout | stdout (unchanged) |
| Success affirmations (`✓ Logged in as ...`) | stdout | suppressed |
| Context echo after action (e.g. `Active tenant: X` after login) | stdout | suppressed |
| Interactive prompts (`Overwrite? [y/N]`, `Update .westyx/config? [Y/n]`) | TTY prompt | use safe default; if the default is destructive → exit 2 |
| Warnings (`⚠ ...`) | stderr | stderr (kept) |
| Errors (`✗ ...`) | stderr, non-zero exit | stderr, non-zero exit |
| Device-flow URL + code display | stdout | stdout (required to complete the flow) |

`-q` is for "I'm scripting and don't care about chatty success messages" - not "I want to fly blind." `--format` is unaffected by `-q`; the two flags compose orthogonally.

### 6.2 Environment variables

Priority: **explicit flag > env var > `.westyx/config` workspace > global config > default**

When `WESTYX_TOKEN` is set, the global-config and default layers are skipped - only flags and env vars (and `.westyx/config`, if present) are consulted.

| Variable | Equivalent flag | Notes |
|---|---|---|
| `WESTYX_TOKEN` | - | Access token bypass for CI/CD |
| `WESTYX_TENANT` | `--tenant` | |
| `WESTYX_PROJECT` | `--project` | |
| `WESTYX_ENDPOINT` | `--endpoint` | |
| `WESTYX_NO_BROWSER` | `--no-browser` | |

### 6.3 ID vs name resolution

Argument disambiguation uses `uuid.Parse`:
- Parses as UUID → looked up by `id` against the user's tenant/project list.
- Doesn't parse → case-insensitive exact-match lookup against `name`.

`set` commands and `--tenant`/`--project` flags share one resolution path that fetches the list from the API at use-time:
- Zero matches → exit 2: `✗ No <tenant|project> matching '<arg>'. Run 'westyx <tenant|project> list' to see options.`
- Exactly one match → resolved.
- Multiple matches (only possible by name) → exit 2: `✗ Multiple <tenant|project>s match '<arg>'. Use the UUID to disambiguate.`

Side effect: `set` commands require auth (they hit the API to validate). Unauthenticated → exit 3.

Degenerate case: a tenant whose name is a literal UUID string. Documented behavior: pass the actual UUID to disambiguate. Not expected to occur in practice.

---

## 7. Output & Exit Codes

### 7.1 Output format

- Errors → stderr. Output → stdout. Safe for piping.
- `table`: aligned columns with headers (default for list commands).
- `json`: compact, stable, parseable.
- `plain`: newline-separated raw values for `grep`/`awk`/`xargs`.

**`plain` on list commands:** prints the primary human-readable identifier (the `name` column) one per line, no header, no padding, no other fields. Rationale: `plain` is for stream-of-values pipelines (`for t in $(westyx tenant list --format=plain); do ...`). Use `json` when scripts need IDs or multiple fields.

**`plain` on single-value commands (v0.5.0+):** prints the bare value with a trailing newline. No quoting, no prefix.

### 7.2 Exit codes

| Code | Meaning | Trigger |
|---|---|---|
| `0` | Success | Command completed as requested. |
| `1` | General/system error | Network failures, filesystem errors, unexpected 5xx, programming errors. Beyond the user's control in this invocation. |
| `2` | Usage error | Invalid flags, wrong arg count, unknown command, unresolved name (zero or ambiguous match), incompatible state (e.g., `WESTYX_TOKEN` set + `login`). User can fix by changing args/flags/env. |
| `3` | Auth / authz error | No tokens, refresh failed, 401/403 from Keycloak or Nexus. User can fix by re-authenticating or with admin help. |
| `4` | Partial success | `dev push` (v0.2.0+) when some entries succeed and others fail. Not used in v0.1.0. |

**Dividing question:**
- "Could the user have prevented this with different args/flags/env?" → 2
- "Could the user fix this by re-authenticating?" → 3
- "Beyond the user's control in this invocation?" → 1

**Implementation:** a `CLIError{Code, Msg}` sentinel error type carried through `cobra` `RunE` returns. Top-level `main` checks for `*CLIError` and exits with `Code`; any other non-nil error exits 1.

---

## 8. Version Roadmap

---

## v0.1.0 - Auth & Context

**Goal:** foundational auth and project navigation. First version shipped to beta testers for auth flow validation.

### Commands

#### `westyx login [--no-browser] [--force]`

Authenticate and store credentials. Detects browser availability automatically.

**After OAuth succeeds, the CLI:**
1. Stores tokens (`access_token`, `refresh_token`, `expires_at`) in the global config.
2. Calls `GET /v1/admin/tenants` to fetch the user's tenant list.
3. **Active tenant resolution (preserve-or-auto-pick):**
   - If a prior `context.tenant.id` is set AND still present in the list → preserve it (refresh cached name).
   - Otherwise → auto-pick the alphabetically-first tenant (case-insensitive by name).
   - Zero tenants → warn and succeed without setting active context.
4. Calls `GET /v1/admin/tenants/{id}/projects` for the chosen tenant. Same preserve-or-auto-pick rule for `context.project`. Zero projects → leave empty.
5. Caches `user_email` from the OAuth user info.

**Success output (typical):**
```
✓ Logged in as user@company.com
  Active tenant: Acme Digital (a1b2c3d4-...)
  Active project: backend-api (c3d4e5f6-...)
```

**Zero-tenant warning:**
```
✓ Logged in as user@company.com
  ⚠ You don't belong to any tenant yet. Contact your admin or visit https://app.westyx.dev to create one.
```

**Already logged in:** if `auth.access_token` or `auth.refresh_token` is set in the global config, prompts:
```
You're currently logged in as user@company.com.
  Active tenant: Acme Digital
  Active project: backend-api
Continue and overwrite? [y/N]
```
- Default is `N` (Enter cancels). Cancel exits 0.
- `--force` skips the prompt and proceeds.
- Non-interactive stdin (piped input, no TTY): fails with exit 2 - `✗ login requires confirmation in interactive mode, or pass --force`. Avoids accidental credential overwrites in CI/scripts that pipe into the binary.
- "Valid" is not probed against the server - the check is purely local file state. A stored-but-revoked token still triggers the prompt; after confirmation, a fresh login proceeds normally.

#### `westyx logout`

Clears the `auth:` section of the global config (`access_token`, `refresh_token`, `expires_at`, `user_email`). Preserves `context:` (active tenant/project cache) and `endpoint:` - logout is an identity operation, not a preferences reset.

Idempotent: succeeds with exit 0 even if the file is missing or `auth:` is already empty.

```
✓ Logged out.
```

Disabled when `WESTYX_TOKEN` is set (exits 2 with a message to unset the env var).

#### `westyx version`

```
westyx v0.1.0 (linux/amd64)
```

Also available as `westyx --version`.

#### `westyx tenant list`

```
  ID                                    NAME              ROLE      ACTIVE
  a1b2c3d4-e5f6-7890-abcd-ef1234567890  Acme Digital      owner     *
  b2c3d4e5-f6a7-8901-bcde-f12345678901  Startup Inc       member
```

#### `westyx tenant set <id|name>`

```
✓ Active tenant set to: Acme Digital (a1b2c3d4-...)
```

Stored in the global config (`os.UserConfigDir()/westyx/config.json`).

#### `westyx project list [--tenant <id|name>]`

```
  ID                                    NAME           TIER   ACTIVE
  c3d4e5f6-a7b8-9012-cdef-123456789012  backend-api    s      *
  d4e5f6a7-b8c9-0123-def0-234567890123  data-pipeline  m
```

#### `westyx project set <id|name> [--tenant <id|name>]`

```
✓ Active project set to: backend-api (c3d4e5f6-...)
```

If `--tenant` differs from the active tenant, both are updated.

### `.westyx/config` - workspace only

At this version, `.westyx/config` stores only the workspace block. Script and run blocks are added in v0.4.0.

```hcl
workspace {
  tenant  = "acme-digital"
  project = "backend"
}
```

The `westyx tenant set` and `westyx project set` commands offer to write or update `.westyx/config` in the current directory if one is found:
```
✓ Active project set to: backend-api
  Update .westyx/config? [Y/n]
```

### Backend prerequisite

**Service UUID migration:** all `services` table records must have a UUID column populated. This is required for service references in `.wx` files. See Nexus Developer Environments Spec §6.5.

---

## v0.2.0 - Analyze & Push

**Goal:** first "real" feature. Teams can migrate from `.env` files to Nexus. Establishes the `.wx` format.

### Commands

#### `westyx analyze [path] [flags]`

Reads a `.env` file, classifies each entry, and writes a `.wx` file for review.

**Flags:**

| Flag | Description | Default |
|---|---|---|
| `[path]` | Path to `.env` file | `.env` in current directory |
| `--service=<id\|name>` | Existing service - fetches metadata from API | Required API call if provided |
| `--monorepo` / `--multi-service` | Explicit multi-service mode (aliases) | Off |
| `--output <path>` | Output path for `.wx` file | `.westyx/.wx` if `.westyx/` exists, else `./.wx` |

**Auto-classification heuristics (applied in priority order):**

| Priority | Rule | Result |
|---|---|---|
| 1 | Value is `true` or `false` (case-insensitive) | `flag` |
| 2 | Key contains (case-insensitive): `password`, `passwd`, `pwd`, `pw`, `secret`, `token`, `api_key`, `apikey`, `private_key`, `credential`, `auth`, `signing` | `secret` |
| 3 | Value matches embedded credential URL pattern: `://[^:]+:[^@]+@` | `secret` |
| 4 | Value contains (case-insensitive): `password=`, `passwd=`, `secret=` | `secret` |
| 5 | Everything else | `config` |

**`--service` provided (service exists in Nexus):**
- Fetches service name, type, UUID from API.
- Populates the `service` block in the `.wx` output.
- Requires authentication (`westyx login`).

**`--service` not provided (new or unknown service):**
- Generates a template service block:
  ```hcl
  # Fill in to create a new service, or re-run with --service=<id|name>
  service "" {
    # id = ""   # assigned by server on creation - leave empty for new services
    type = ""   # backend | frontend | mobile | umbrella
  }
  ```

**`--monorepo` / `--multi-service` mode:**
- Skips monorepo detection heuristics (trusts the user).
- Analyzes key prefixes to group entries by implied service (`PAYMENTS_*` → payments, `AUTH_*` → auth).
- Scans for service topology hints: `docker-compose.yml` service names, subdirectory `go.mod`/`package.json` names, `services/` or `apps/` folder structure.
- Generates multiple `service` blocks with associated resource blocks in one `.wx` file.
- Suggests an umbrella service for keys shared across 2+ services.

**`--monorepo` and `--multi-service` are identical in behavior** - two names for the same flag, serving developers who prefer different terminology.

**Auto-gitignore:**
On first run, if a `.gitignore` is found (or creatable):
```
✓ Added *.wx to .gitignore
```

**Output:**
```
✓ Analyzed 18 entries → .westyx/.wx

  secret   7
  config   9
  flag     2

  ⚠ 3 entries may benefit from an umbrella service:
    config  db_host      (appears in payments, auth, notifications)
    config  log_level    (appears in payments, auth, notifications)
    secret  sentry_dsn   (appears in payments, auth, notifications)

Review .westyx/.wx, then run:
  westyx dev push
```

#### `westyx dev push [file] [flags]`

Pushes a `.wx` file to the developer's personal Nexus environment.

```
westyx dev push [path-to-.wx] [flags]
```

**Flags:**

| Flag | Description | Default |
|---|---|---|
| `[path]` | `.wx` file to push | `.westyx/.wx` |
| `--tenant <id\|name>` | Override tenant | From `.wx` workspace or active context |
| `--project <id\|name>` | Override project | From `.wx` workspace or active context |
| `--overwrite` | Force-overwrite all existing keys | Off |
| `--ask` | Prompt on conflict | Off |

**Conflict resolution matrix:**

| Situation | Default | `--overwrite` | `--ask` |
|---|---|---|---|
| Key does not exist | CREATED | CREATED | CREATED |
| Key exists, `on_conflict = "keep"` | SKIPPED | UPDATED | Prompt |
| Key exists, `on_conflict = "overwrite"` | UPDATED | UPDATED | UPDATED (no prompt) |
| Key exists, `on_conflict = "ask"` | SKIPPED | UPDATED | Prompt |

**`--ask` in non-interactive mode:** falls back to `keep` with warning.

**Per-entry output:**
```
  CREATED  secret  db_password
  CREATED  secret  stripe_api_key
  SKIPPED  config  max_retries       (exists - on_conflict: keep)
  UPDATED  config  conn_string       (on_conflict: overwrite)
  FAILED   config  conn string       (invalid key name: spaces not allowed)
  FAILED   secret  jwt_secret        (frontend services cannot store secrets - move to a backend service)
  CREATED  flag    new_checkout
```

**Summary:**
```
Push complete: 4 created · 1 updated · 1 skipped · 1 failed
```

**On partial failure:** `.wx` file is NOT modified. Already-pushed entries will be SKIPPED on retry (idempotent). Summary message states: `.wx` file retained - fix failed entries and re-run.

**Service creation:** if a `service` block has an empty `id`, the CLI creates the service via API before pushing its resources, then writes the assigned UUID back into the `.wx` file.

**The `.wx` file is never auto-deleted.** It is a persistent desired-state file. Security is handled by `.gitignore`.

---

## v0.3.0 - Developer WIF & Pull

**Goal:** seamless local development. Developer authenticates once; their local app behaves identically to a production WIF-enabled deployment.

*See also: Developer WIF Spec (separate document) and Nexus Developer Environments Spec.*

### Commands

#### `westyx dev setup --service=<id|name> [flags]`

Configures Developer WIF credentials for a service on the local machine.

**Flags:**

| Flag | Description | Default |
|---|---|---|
| `--service=<id\|name>` | Target service | Required |
| `--tenant <id\|name>` | Override tenant | Active context |
| `--project <id\|name>` | Override project | Active context |
| `--ttl <duration>` | Requested session lifetime | Server default (8h) |

**Flow:**
1. Verifies user is logged in.
2. Resolves service.
3. Calls `POST /v1/auth/token-exchange` with `provider: "developer"` and Keycloak JWT.
4. Writes session token to `os.UserConfigDir()/westyx/dev-credentials.json` (`0600`).

**Output:**
```
✓ Developer WIF configured for: my-backend-api

  Session expires:      2026-05-18 06:14 (8h)
  Environments:         develop, test
  Credentials written:  <os.UserConfigDir()>/westyx/dev-credentials.json

The Nexus SDK will auto-detect these credentials automatically.
Set the SDK's baseUrl to https://swift-ocean-a5rx7.westyx.dev in your app.
```

**Tier-based environment scope:**

| Tier | Environments accessible |
|---|---|
| `free` | `develop` (personal dev environment) |
| `s`, `m`, `l` | `develop`, `test` |

Production environments (`staging`, `qa`, `prod`, `prod-blue`, `prod-green`) are **never** accessible via Developer WIF.

#### `westyx dev pull [flags]`

Downloads the entire project's current resource state to a single `.wx` file.

```
westyx dev pull [flags]
```

**Flags:**

| Flag | Description | Default |
|---|---|---|
| `--tenant <id\|name>` | Override tenant | From `.westyx/config` or active context |
| `--project <id\|name>` | Override project | From `.westyx/config` or active context |
| `--output <path>` | Output path | `.westyx/.wx` |
| `--service=<id\|name>` | Pull one service only | All services in project |

Downloads all services the developer has access to (their personal dev environment + accessible shared environments), organized into a single `.wx` file with one `service` block per service. Secrets are returned decrypted.

If `.westyx/.wx` already exists: overwrites it. Warns the user:
```
⚠ .westyx/.wx exists and will be overwritten. Continue? [Y/n]
```

The `workspace`, `defaults`, and `service` blocks are regenerated from server data. User-edited `on_conflict` values in existing blocks are **not** preserved (this is a fresh pull).

**Output:**
```
✓ Pulled 3 services · 24 resources → .westyx/.wx

  shared     3 configs   0 secrets  0 flags
  payments   1 config    2 secrets  1 flag
  auth       0 configs   1 secret   0 flags
```

#### `westyx dev status`

Shows current Developer WIF credential state.

```
  SERVICE           ENDPOINT                                EXPIRES     STATUS
  my-backend-api    https://swift-ocean-a5rx7.westyx.dev    in 6h 42m   ✓ valid
  payments          https://bold-river-9xk2m.westyx.dev     expired      ✗ expired
```

#### `westyx dev teardown [flags]`

Removes Developer WIF credentials.

| Flag | Description |
|---|---|
| `--service=<id\|name>` | Remove credentials for one service |
| `--all` | Remove all Developer WIF credentials |

### SDK changes (v0.3.0)

All backend SDKs (Go, .NET, Spring Boot, Node.js, Python) gain a 5th provider in the WIF auto-detect chain:

```
1. kubernetes  - service account token file present
2. aws         - AWS_ROLE_ARN or IMDS reachable
3. gcp         - GOOGLE_APPLICATION_CREDENTIALS or GCP metadata reachable
4. azure       - Azure IMDS reachable
5. developer   - os.UserConfigDir()/westyx/dev-credentials.json present with matching endpoint
                 OR WESTYX_DEV_TOKEN env var set
```

`WESTYX_DEV_TOKEN` can be used to pass a session token directly (useful for debugging or scripting without the credentials file).

---

## v0.4.0 - Process Runner

**Goal:** `westyx dev run` replaces `make`, `npm run`, and `docker-compose` as the daily project start command. This is the developer lock-in layer - once a team uses `westyx dev run`, the `.westyx/config` becomes the authoritative project workflow.

### Commands

#### `westyx dev run [script-name] [-- command]`

Starts a process with Nexus values injected as environment variables. Scripts are defined in `.westyx/config` and may reference a specific `.wx` profile.

**Syntax variants:**

| Invocation | Script used | Profile (`.wx` file) | Command |
|---|---|---|---|
| `westyx dev run` | `default_script` from config | from script (or `.wx`) | from script |
| `westyx dev run start` | `start` | `.wx` (default) | from script |
| `westyx dev run start-other-dev` | `start-other-dev` | `other-dev.wx` | from script |
| `westyx dev run test` | `test` | `.wx` (default) | from script |
| `westyx dev run -- go run main.go` | `default_script` | `.wx` (default) | explicit override |
| `westyx dev run start-other-dev -- dlv debug .` | `start-other-dev` | `other-dev.wx` | explicit override |

**Script naming convention:** use hyphens (`start-other-dev`, not `start other dev`). Spaces in script names are supported but require shell quoting and are discouraged.

**Startup sequence:**
1. Resolve the script from `script-name` argument, or `default_script` from `run {}` block.
   - If not found: error with list of available script names.
2. Resolve the profile from the script's `profile` field (defaults to `.wx`).
   - Locate `.westyx/<profile>.wx` or `.westyx/.wx` for the default.
   - If not found: `✗ Profile ".wx" not found. Run 'westyx dev pull' first.`
3. Resolve the command from `-- command` override or the script's `command` field.
4. Attempt to reach Nexus API (2-second timeout).
   - **Online:** fetch current values from Nexus (always fresh; `.wx` acts as offline fallback only).
   - **Offline:** use values from the `.wx` file. `⚠ Nexus unreachable - using cached values from .westyx/.wx`
5. Inject values as env vars and execute the command.

**If no `.wx` file exists and Nexus is unreachable:**
```
✗ Nexus unreachable and no .wx cache found.

  Cache your project values first:
    westyx dev pull

  Or ensure connectivity to:
    https://swift-ocean-a5rx7.westyx.dev
```

**Environment injection:**
- Configs and secrets → injected as-is.
- Flags → injected as `"true"` or `"false"` strings.
- Key names uppercased, dots/hyphens → underscores: `max.retries` → `MAX_RETRIES`.

**Script definitions in `.westyx/config`:**
```hcl
run {
  default_script = "start"
}

script "start" {
  command = "go run main.go"
  # no profile → uses .wx (default)
}

script "test" {
  command = "go test ./..."
}

script "dev" {
  command = "air"
}

script "start-other-dev" {
  profile = "other-dev"       # uses .westyx/other-dev.wx
  command = "go run main.go"
}

script "test-other-dev" {
  profile = "other-dev"
  command = "go test ./..."
}

script "debug" {
  command = "dlv debug main.go"
}
```

---

## v0.5.0 - Granular Operations *(shipped 2026-06-04)*

**Goal:** the CLI becomes a full alternative to the web dashboard for day-to-day operations. Power users and CI pipelines can read and write individual values without opening a browser.

All commands support the global flags `--tenant`, `--project`, `--format` (table/json/plain), and `--quiet`.

### `--service` and `--env` flags

| Flag | Applies to | Behaviour |
|------|-----------|-----------|
| `--service=<id\|name>` | all | Filter/target by service. Optional on `get`/`list`; **required on `set`** (exit 2 if missing). UUID matched directly; name matched case-insensitively via `ResolveArg` (exit 2 on 0 or 2+ matches). |
| `--env=<env>` | all | Narrows service resolution to one environment. Priority: flag > `$WESTYX_ENV` > empty (every environment). A service belongs to exactly one environment, so `--env` is what disambiguates a same-named service that exists once per environment (e.g. `public-site` in both `develop` and `prod`) - it has no effect on the resource itself, since secrets/configs/flags have no environment of their own. |

### `westyx secret get/set/list`

```
westyx secret get <key>  [--service=<id|name>] [--env=<env>]
westyx secret set <key> <value>  --service=<id|name> [--env=<env>]
westyx secret list  [--service=<id|name>] [--env=<env>]
```

- **`get`** without `--service`: fans out across all non-umbrella services; exits 2 if the key exists in 2+ services with a disambiguation message.
- **`set`**: always creates a new version (secrets are versioned; no conflict possible). Success line: `✓ secret "key" set (new version)`.
- **Table output**: VALUE column is masked (`***`). Full value is shown in `json` and `plain` output only.

### `westyx config get/set/list`

```
westyx config get <key>  [--service=<id|name>] [--env=<env>]
westyx config set <key> <value>  --service=<id|name> [--env=<env>]
westyx config list  [--service=<id|name>] [--env=<env>]
```

- **`set`**: client-side upsert - tries `PATCH` first; on 404 falls back to `POST`. Success: `✓ config "key" updated` or `✓ config "key" created`.

### `westyx flag get/set/list`

```
westyx flag get <key>  [--service=<id|name>] [--env=<env>]
westyx flag set <key> <value>  --service=<id|name> [--env=<env>]
westyx flag list  [--service=<id|name>] [--env=<env>]
```

- **`set`**: value must be `true`, `false`, `1`, or `0` (case-insensitive; exit 2 otherwise). Upsert via list-then-POST pattern (no direct PATCH endpoint for flags). Success: `✓ flag "key" created` or `✓ flag "key" updated`.

### Exit codes

| Scenario | Exit |
|----------|------|
| Key not found in any service | 1 |
| `set` missing `--service` | 2 |
| Ambiguous service name / key in multiple services | 2 |
| Invalid flag value | 2 |
| Auth / 401 / 403 | 3 |

### Not yet implemented in v0.5.0

- `westyx flag eval <key> --user-id=<id>` - A/B test evaluation against the server-side rules engine. Requires the AB Testing addon. Needs a dedicated spec before implementation.
- `westyx analyze --service` - API integration to pre-fill the service block header. Currently a no-op stub.

---

---

## v0.6.0 - Self-Upgrade *(shipped 2026-09-02)*

**Goal:** The CLI can upgrade itself without requiring users to re-download or use a package manager. Includes a background update check on every invocation and a styled `westyx version` banner.

### `westyx upgrade`

```
westyx upgrade [--check] [--force] [--version <version>] [--channel <channel>]
```

| Flag | Description |
|------|-------------|
| `--check` | Print latest version and exit without upgrading. Safe for scripts. |
| `--force` | Bypass the managed-path heuristic and attempt upgrade regardless of install location. Does not bypass OS file permissions. |
| `--version <version>` | Target version. Two forms: exact (`v0.4.0`) or major.minor constraint (`v1.2`). See below. |
| `--channel <channel>` | Release channel: `stable` (default), `beta`, `dev`. Composes with `--version`. |

**`--version` + `--channel` composition:**

`--version` accepts two forms:

| Form | Example | Behaviour |
|------|---------|-----------|
| Exact `vX.Y.Z` | `--version v0.4.0` | Fetches `cli/0.4.0/manifest.json` directly. `--channel` is ignored - the manifest's own `channel` field is informational only. If the target is older than the running binary, a downgrade prompt is shown. |
| Major.minor `vX.Y` | `--version v1.2` | Fetches the latest manifest for the selected `--channel` and checks whether its version starts with `1.2.`. If yes, installs it. If the latest in that channel is already at `v1.3.x`, exits 1: `✗ No v1.2.x available in beta channel. Latest beta: v1.3.0-beta.2.` |

Major.minor form never triggers a downgrade prompt - it always resolves to the latest in the channel.

**`--channel` alone (no `--version`):**

Fetches the latest manifest for the channel and installs it if newer than the running binary. For `stable` (default), reads the root `cli/manifest.json`. For `beta` and `dev`, reads `cli/channels/<channel>/manifest.json`.

The startup background update check always uses the `stable` channel - there is no channel persistence. `--channel` is always an explicit, per-invocation flag.

**Downgrade behaviour (exact `--version vX.Y.Z` only):**

The CLI fetches `get.westyx.dev/cli/<version>/manifest.json`. If the target is older than the running binary:

```
You are about to DOWNGRADE westyx: v0.7.0 → v0.4.0.
This may break features that depend on newer API versions.
Continue? [y/N]
```

- Default is `N`. `--force` skips the prompt.
- Non-interactive stdin: exits 2 unless `--force` is provided.
- If the per-version manifest does not exist (version never released): exits 1 with `✗ Version v0.4.0 not found.`

**Command name rationale:** `upgrade` not `update`. Modern CLI convention (`deno upgrade`, `bun upgrade`, `fly version upgrade`). `update` is reserved for future data/content operations.

**Library:** `github.com/minio/selfupdate` (maintained successor to `go-update`). Handles atomic replacement and rollback across all three platforms.

### Version manifest

Manifests are published to `get.westyx.dev/cli` on every release. Each manifest has a companion `.sha256` file verified by the CLI before parsing.

| Path | Updated by | Purpose |
|------|-----------|---------|
| `get.westyx.dev/cli/manifest.json` | stable tags | Latest stable - background update checker + `--channel=stable` default |
| `get.westyx.dev/cli/channels/beta/manifest.json` | beta tags | `--channel=beta` |
| `get.westyx.dev/cli/channels/dev/manifest.json` | dev tags | `--channel=dev` |
| `get.westyx.dev/cli/<version>/manifest.json` | every tag | Immutable per-version - `--version` flag |

The per-version manifest is never overwritten after publish. The manifest schema includes a `channel` field (`stable`, `beta`, `dev`) set by the release pipeline.

```json
{
  "manifest_version": 1,
  "version": "0.6.0",
  "released_at": "2026-06-05T00:00:00Z",
  "release_notes": "https://docs.westyx.dev/cli/changelog#v0-6-0",
  "deprecated_below": "0.3.0",
  "platforms": [
    { "os": "linux",   "arch": "amd64", "download_url": "https://get.westyx.dev/cli/0.6.0/westyx-linux-amd64.tar.gz",   "checksum_sha256": "<sha256>" },
    { "os": "linux",   "arch": "arm64", "download_url": "https://get.westyx.dev/cli/0.6.0/westyx-linux-arm64.tar.gz",   "checksum_sha256": "<sha256>" },
    { "os": "darwin",  "arch": "amd64", "download_url": "https://get.westyx.dev/cli/0.6.0/westyx-darwin-amd64.tar.gz",  "checksum_sha256": "<sha256>" },
    { "os": "darwin",  "arch": "arm64", "download_url": "https://get.westyx.dev/cli/0.6.0/westyx-darwin-arm64.tar.gz",  "checksum_sha256": "<sha256>" },
    { "os": "windows", "arch": "amd64", "download_url": "https://get.westyx.dev/cli/0.6.0/westyx-windows-amd64.zip",    "checksum_sha256": "<sha256>" },
    { "os": "windows", "arch": "arm64", "download_url": "https://get.westyx.dev/cli/0.6.0/westyx-windows-arm64.zip",    "checksum_sha256": "<sha256>" }
  ]
}
```

**Empty string convention:** if `version` or `download_url` for the running platform is `""`, the updater treats it as "no update available" and exits silently. This allows the bucket file to exist before any release is cut.

**Manifest integrity:** a companion `manifest.json.sha256` file is published alongside the manifest. The CLI fetches both, verifies the manifest SHA256 before parsing. On mismatch: silent skip (same as fetch failure - never break the normal command).

`deprecated_below`: versions below this show an unconditional warning on every invocation. Leave `""` until deprecation policy is needed.

**Deprecation warning text** (printed to stderr before command output; `-q` / `--quiet` does NOT suppress it):
```
⚠ westyx X.Y.x is no longer supported. Please upgrade: westyx upgrade
```

### Startup background update check

Runs async on every invocation; uses a 24h local cache to avoid noise and latency.

**Flow:**

1. Read `~/.westyx/cache/version-check.json` if present and < 24h old. Schema: `{"checked_at": "<RFC3339>", "latest_version": "<semver>"}`. The notify command (e.g. `brew upgrade westyx`) is computed locally at display time from install location - not cached.
2. Otherwise fetch `get.westyx.dev/cli/manifest.json` with a 2s timeout; update cache.
3. Compare `version` against running binary version.
4. If newer: print a single line to **stderr** after normal output:
   ```
   ✦ westyx 0.6.0 is available (you have 0.5.0). Run: westyx upgrade
   ```
5. Action text adapts to install location: `brew upgrade westyx`, `sudo apt upgrade westyx`, etc.

**First run (no cache file yet):** fetch immediately with 2s timeout. On failure (network error, timeout, manifest mismatch): silently skip - no output, no effect on the command. The update check must never slow down or break normal operation. Cache is only written on successful fetch.

**Opt-out:**
- `WESTYX_NO_UPDATE_CHECK=1` - explicit disable.
- Auto-disabled when stdout is not a TTY (CI / piped output).

**No beta channel in v0.6.0.** The manifest `beta` field is reserved for future use.

**Background update check implementation notes:**
- Runs as a goroutine launched at command start; the main command calls `wg.Wait()` with a 2-second timeout at exit to guarantee the banner prints before the shell prompt.
- Progress bar library: `github.com/schollz/progressbar/v3`.
- Auto-disabled when stdout is not a TTY (CI / piped output). Explicit opt-out: `WESTYX_NO_UPDATE_CHECK=1`.

### Install location detection

Use `os.Executable()` + `filepath.EvalSymlinks()` to resolve the real binary path, then apply a path-based heuristic:

| Platform | Assumed-managed paths |
|----------|-----------------------|
| macOS | `*/Cellar/*` (Homebrew) |
| Linux | `/usr/bin/*`, `/usr/local/bin/*` (when not user-writable per `syscall.Access`), `/opt/*` |
| Windows | `C:\Program Files\*`, `C:\Program Files (x86)\*` |

All other locations (user home, `~/.local/bin`, `~/.westyx/bin`) are treated as self-managed.

**Writability check:** for paths matching the Linux heuristic, `syscall.Access(path, syscall.W_OK)` determines whether the location is actually writable by the current user. If writable, treat as self-managed regardless of path. On Windows, use `os.OpenFile` with write flag to test writability.

When in an assumed-managed path, refuse and print:
```
westyx is installed in a system location. Please upgrade via your package manager
(e.g. brew upgrade westyx, apt upgrade westyx).

To upgrade in place anyway: sudo westyx upgrade --force
```

### Platform-specific upgrade mechanics

| Platform | Mechanism |
|----------|-----------|
| Linux | Replace file in place - kernel keeps running inode alive. |
| macOS | Same as Linux. Strip `com.apple.quarantine` xattr after download to avoid Gatekeeper prompt. |
| Windows | Rename `westyx.exe` → `westyx.exe.old`; write new binary; delete `.old` on next launch. |

SHA256 checksum of the downloaded binary must be verified before the swap.

**Windows `.old` cleanup:** on every launch, `main()` calls `os.Remove(executable + ".old")` unconditionally (before any command runs). Errors are silently ignored - the file may not exist. This is a no-op on Linux/macOS.

### `westyx upgrade` UX

**Success flow:**
```
Downloading westyx v0.6.0 for linux/amd64...
████████████████████ 12.4 MB / 12.4 MB  ·  4.2 MB/s
Verifying checksum... ✓
Installing... ✓

westyx upgraded: 0.5.0 → 0.6.0
```

**Failure - network error:**
```
Downloading westyx v0.6.0 for linux/amd64...
████████████▌        8.1 MB / 12.4 MB  ·  1.2 MB/s
✗ Download failed: connection reset by peer

The currently installed version (0.5.0) was not modified.
Run westyx upgrade to try again.
```

**Failure - checksum mismatch:**
```
✗ Checksum verification failed - binary may be corrupted.
The download has been discarded. Run westyx upgrade to try again.
```

On any failure, `minio/selfupdate`'s atomic swap ensures the old binary is never left in a broken state. Exit code: 1.

### `westyx version` banner

Default output (TTY):
```
    ██╗    ██╗███████╗███████╗████████╗██╗   ██╗██╗  ██╗
    ██║    ██║██╔════╝██╔════╝╚══██╔══╝╚██╗ ██╔╝╚██╗██╔╝
    ██║ █╗ ██║█████╗  ███████╗   ██║    ╚████╔╝  ╚███╔╝
    ██║███╗██║██╔══╝  ╚════██║   ██║     ╚██╔╝   ██╔██╗
    ╚███╔███╔╝███████╗███████║   ██║      ██║   ██╔╝ ██╗
     ╚══╝╚══╝ ╚══════╝╚══════╝   ╚═╝      ╚═╝   ╚═╝  ╚═╝
      Westyx CLI  v0.5.0  ·  linux/amd64
      Secrets, configs, flags. One platform.  ·  westyx.dev
```

Colors (TTY only): banner blocks cyan, shadow dim cyan, version bold white, tagline dim grey. Library: `github.com/fatih/color`.

Tagline is fixed: `Secrets, configs, flags. One platform.`

Plain output (non-TTY or `--no-banner` / `--short`):
```
westyx 0.5.0 linux/amd64
```

---

## v0.7.0 - Snapshots *(shipped 2026-09-08)*

**Goal:** Project-level point-in-time snapshots accessible from the CLI.

### Commands

```
westyx snapshot list [--env=<env>]
westyx snapshot create --env=<env> [--name=<name>] [--auto-delete-days=<n|never>]
westyx snapshot delete <id> [--yes]
westyx snapshot diff <id>
westyx snapshot restore <id> [--service-ids=<uuid,...>] [--save-before] [--yes]
```

### `westyx snapshot list`

Table output columns: `ID`, `NAME` (`-` if unnamed), `ENV`, `CREATED` (humanized timestamp), `AUTO-DELETE` (`in N days` / `keep`), `SERVICES` (count of services in the snapshot).

**Implementation:** calls `GET /v1/admin/projects/:id/snapshots` which returns all snapshots. `--env` filtering is client-side - the full list is fetched and filtered locally before display. The `AUTO-DELETE` column is computed from `auto_delete_at` (`*time.Time`): nil → `keep`; otherwise `in N days` rounded to nearest day.

```
ID              NAME            ENV      CREATED              AUTO-DELETE    SERVICES
snap_01jx...    before-deploy   prod     2026-06-05 14:23     in 6 days      3
snap_01jw...    -               staging  2026-06-04 09:11     keep           5
```

### `westyx snapshot create`

**Synchronous** - waits for the backend to complete and prints the result immediately.

```
✓ Snapshot created: snap_01jx... "before-deploy"
  Environment:  prod
  Services:     3
  Auto-delete:  in 7 days
```

Default auto-delete: 7 days (matches platform default). `--auto-delete-days=never` sets `auto_delete_at = null` (pinned - never auto-deleted).

`--auto-delete-days` validation is enforced by the API. The CLI surfaces the error message from the API without duplicating tier-limit logic. Example error: `✗ auto_delete_days exceeds tier maximum (tier "s" allows at most 14 days).`

### `westyx snapshot delete`

Requires `admin`+ role. Prompts for confirmation unless `--yes`. Returns `204 No Content` on success.

### `westyx snapshot diff`

Shows what changed between the snapshot and the current environment state. The level of detail depends on resource type:

- **Secrets**: only `changed` / `unchanged` - values are never shown
- **Configs**: actual values shown (snapshot value → current value)
- **Flags**: enabled state shown (snapshot → current)

```
SERVICE          KIND      KEY                 SNAPSHOT     CURRENT
auth-service     secret    JWT_SECRET          changed      -
auth-service     config    SESSION_TTL         300          600
payments         flag      new-checkout        false        true
```

Services that existed in the snapshot but have since been deleted are listed with `STATUS: deleted_since`. Services added after the snapshot are listed with `STATUS: added_since`.

### `westyx snapshot restore`

**Restore is atomic** - the backend applies all services in a single database transaction. Either all succeed or nothing is changed.

Without `--yes`: prints the diff summary and prompts interactively before restoring.

`--save-before` creates a backup snapshot of the current state before restoring. The backup snapshot is created first; if it fails (e.g. `409 snapshot_cap_exceeded`), the restore is aborted and no changes are applied.

`--service-ids` accepts comma-separated service UUIDs for selective restore. Service names are not accepted - use UUIDs from `westyx snapshot list` or `westyx snapshot diff` output.

**Success output:**
```
Restoring snapshot snap_01jx... (before-deploy) to prod...
  Services: auth-service, payments (2 of 3)

✓ Restored successfully.
```

**Failure output:**
```
Restoring snapshot snap_01jx... (before-deploy) to prod...
  Services: auth-service, payments, notifications (3 of 3)

✗ Restore failed: 503 Service Unavailable
  No changes were applied.
```

### Cap enforcement

`409 snapshot_cap_exceeded` from the API is surfaced as a clear error with current/max counts.

---

## v0.8.0 - Service & Environment Discovery *(shipped 2026-09-08)*

**Goal:** Direct discovery commands for services and environments. Today a
service can only be found indirectly (reading the `SERVICE` column off
`secret/config/flag list`), and there is no way to see which environments a
project is allowed to use, or to set a default the way `tenant set` /
`project set` already do for tenant and project. Both backend endpoints this
relies on already exist and are already used internally by the CLI (service
resolution for every `--service` flag) or by the admin console (the
environment dropdown) - this version only adds the commands.

### Commands

```
westyx service list [--env=<env>]
westyx service get <id|name> [--env=<env>]
westyx environment list
westyx environment set <name|all>
```

### `westyx service list`

**Implementation:** wraps the existing `GET /v1/admin/services?project_id=<id>&env=<env>` - the same call every resource command already makes internally to resolve `--service`. `--env` filters server-side (no client-side filtering needed, unlike `snapshot list --env`).

Table output columns: `ID`, `NAME`, `KIND`, `ENV`, `ENDPOINT`, `UMBRELLA` (`✓` / `-`).

```
ID              NAME            KIND       ENV      ENDPOINT                          UMBRELLA
svc_01jx...     payments        backend    prod     https://payments.westyx.dev       -
svc_01jw...     public-site     frontend   prod     https://public.westyx.dev         -
svc_01jv...     acme-umbrella   backend    prod     -                                 ✓
```

### `westyx service get <id|name>`

**Implementation:** wraps the existing `GetService` resolution already used internally: a UUID resolves directly; a name is resolved by listing and matching, and `--env` disambiguates a same-named service across environments (the exact rule every `--service` flag already follows - see `ResolveArg` / `resource.go`). Renders through the exact same row type and header as `service list`, just with one row - table/json/plain all behave identically to list, there is no separate detail format.

```
ID              NAME       KIND       ENV      ENDPOINT                      UMBRELLA
svc_01jx...     payments   backend    prod     https://payments.westyx.dev   -
```

### `westyx environment list`

**Implementation:** calls `GET /v1/admin/projects/:id/environments` (existing endpoint; today consumed only by the admin console's environment dropdown). Returns the project's tier and its allowed environment names - not the environments that happen to have services in them. The `TIER:` line is a table-only preface (omitted in `--format json`/`plain`, where `tier` is instead a field on every row, so the value isn't lost - see `secret list`'s `SERVICE`/`ENVIRONMENT` columns for the same denormalization pattern).

```
TIER: m

NAME       ACTIVE
develop
test
staging
prod       *
```

`ACTIVE` marks whichever environment is currently active for this invocation - from any resolution tier, not only a persisted default. The point of this command is showing the full picture, including a transient `WESTYX_ENV` override if one happens to be set.

### `westyx environment set <name|all>`

Validates `<name>` against `westyx environment list`'s output first - an environment not allowed for the project's tier is a usage error (exit 2), not a silent no-op. On success, persists it as the new default using the same two-tier write `project set` already does: the global config store, and - with the existing confirmation prompt - the `.westyx/config` workspace block's new `environment` field.

`all` (case-insensitive) clears the persisted default instead of setting one - functionally identical to never having run `environment set` (see the resolution chain below), but named and confirmed explicitly so there's a direct, discoverable way to undo a previous `set`.

```
✓ Active environment set to: prod
```
```
✓ Active environment cleared - commands default to every environment unless --env is given
```

### Environment resolution priority (extends existing behaviour, no breaking change)

Every command that takes a local `--env` flag (`secret/config/flag get|set|list`, `snapshot list|create`, `service list|get`) now resolves it through one shared chain, with two new tiers inserted between `WESTYX_ENV` and the empty/server-default fallback:

1. `--env` flag
2. `WESTYX_ENV` environment variable
3. **`.westyx/config` workspace `environment` field (new)**
4. **Global config's persisted default environment (new - set via `environment set`)**
5. `""` - server resolves the caller's personal dev environment, or (for a `list`-shaped command) shows every environment

A project that never runs `environment set` sees no behaviour change at all - the new tiers simply never match. `snapshot create --env` was previously a hard-required flag; it now falls back through this same chain and only errors (exit 2) if the result is still empty.

**A persisted default (tier 3 or 4) silently narrowing every command's scope would be a footgun, so it never stays silent:** whenever the resolved environment came from `.westyx/config` or the global config - never from an explicit `--env` or `WESTYX_ENV`, which the user already sees in what they typed or exported - the command prints one line to stderr before doing anything else:

```
using default environment "prod" (run 'westyx environment set all' to clear)
```

Suppressed by `--quiet`, like every other non-essential line.

### `.westyx/config` format change

The `workspace {}` block gains an optional `environment` field, written by `environment set` (when confirmed) and read by every environment-resolving command:

```
workspace {
  tenant      = "acme-digital"
  project     = "backend"
  environment = "prod"
}
```

### Not in scope for v0.8.0

`service create` / `service delete` (full service CRUD) move to v0.9.0 below - this version is discovery only, matching how `snapshot` shipped read+write together but `service` starts read-only since create/delete carry real destructive weight (tier limits, key rotation, dependent resources) that deserves its own design pass.

---

## v0.9.0 - Service Lifecycle (Create & Delete) *(shipped 2026-09-09)*

**Goal:** Complete the `service` command family into a fully usable one. v0.8.0 shipped discovery only (`list`/`get`); this version adds the two operations that were deliberately deferred. Both backend endpoints already exist (`POST /v1/admin/services`, `DELETE /v1/admin/services/:id`) - `POST` is already wrapped narrowly by the CLI (`dev push` auto-creates a service via a request shape that only carries `project_id`/`name`/`kind`/`is_umbrella`) - this version exposes both as first-class commands and extends the client-side request struct with the fields `dev push` never needed.

### Commands

```
westyx service create --name=<name> --env=<env> [--kind=backend|frontend|mobile|shared] [--description=<text>] [--umbrella] [--auth-mode=api_key|wif]
westyx service delete <id|name> [--env=<env>] [--yes]
```

### `westyx service create`

**Implementation:** extends `internal/api.CreateService`'s request struct with `description` and `auth_mode` (both already accepted by the backend, unused by the CLI's only current caller). `--env` is required and resolves through the same chain as every other environment-taking command (round 4's `resourceEnv`/`env.Environment`) - a service must belong to exactly one environment, so (unlike `snapshot create`) there is no "show everything" empty-string meaning to preserve here.

`--kind` defaults to `backend` server-side when omitted; `--auth-mode` defaults to `api_key`. The CLI never pre-checks WIF prerequisites itself - the server's message is surfaced verbatim, the same "never re-derive tier/business logic" rule `snapshot create` already follows.

```
✓ Service created: svc_01jx... "payments"
  Kind:      backend
  Env:       prod
  Umbrella:  no
```

**Errors surfaced verbatim from the API, never re-derived client-side:**
- `412 security_addon_required` / `412 trust_policies_required` - `--auth-mode=wif` without the project's Security add-on active, or without at least one trust policy
- `400 frontend_cannot_use_wif` / `400 mobile_cannot_use_wif` - `--kind=frontend --auth-mode=wif` or `--kind=mobile --auth-mode=wif`
- `400` - a `--description` over 500 characters, or an `--env` the project's tier does not allow
- `403 insufficient_project_role` - the caller holds no create-capable role on the project (owner, admin, and member are accepted)
- `403 quota_exceeded` - the project tier's per-env or umbrella service cap
- `404 project_not_found` - also returned when the project belongs to another tenant
- `409 service_name_exists` - that name is already taken in that environment

### `westyx service delete <id|name>`

**Implementation:** wraps `DELETE /v1/admin/services/:id`, gated by the existing `Gate()`/`--yes` confirmation helper - the same pattern `snapshot delete` already uses. `<id|name>` resolves through the same rule every `--service` flag uses, with `--env` disambiguating a name that exists in several environments, so the confirmation prompt names the service rather than echoing what was typed. Deletes the service and everything scoped to it (secrets, configs, flags, keys); there is no partial/selective delete the way `snapshot restore` has `--service-ids`. Requires project owner or admin, enforced server-side.

**Errors surfaced verbatim:**
- `404` - unknown ID, or the service is already deleted
- `409` - the service is an umbrella that still has services linked to it; unlink them first

```
✓ Service payments deleted.
```

### Not in scope for v0.9.0

`service update` (rename, change kind/description) has no backend endpoint yet - there is no `PATCH /services/:id`, only per-resource-type PATCHes (secrets/configs/flags). Umbrella linking (`POST /services/:id/umbrellas`, `DELETE /services/:id/umbrellas/:umbrellaId`) is a separate endpoint pair, unrelated to create/delete, and stays in Future Scope.

---

## 9. `westyx dev` Command Summary

The `westyx dev` namespace owns all local development workflow commands.

| Command | Version | Description |
|---|---|---|
| `westyx dev setup` | v0.3.0 | Configure Developer WIF for a service |
| `westyx dev pull` | v0.3.0 | Download entire project to `.wx` file |
| `westyx dev push [file]` | v0.2.0 | Push `.wx` file to personal Nexus dev environment |
| `westyx dev run [profile] [-- cmd]` | v0.4.0 | Start app with injected Nexus env vars |
| `westyx dev status` | v0.3.0 | Show Developer WIF credential state |
| `westyx dev teardown` | v0.3.0 | Remove Developer WIF credentials |

---

## 10. The Developer Workflow

### New project setup (first time)
```bash
westyx login
westyx tenant set acme-digital
westyx project set backend
westyx analyze .env --service=my-api
# review .westyx/.wx
westyx dev push
westyx dev setup --service=my-api
westyx dev run
```

### New machine (project already configured)
```bash
git clone <repo>
westyx login
westyx dev pull
westyx dev setup --service=my-api
westyx dev run
```

### Daily development
```bash
westyx dev run              # starts default script with fresh Nexus values
westyx dev run dev          # hot reload (air) - defined in .westyx/config
westyx dev run test         # run tests
westyx dev run start-other-dev  # use other-dev.wx profile
```

### Ad-hoc command override
```bash
westyx dev run -- dlv debug main.go          # debug with default .wx
westyx dev run start-other-dev -- dlv debug . # debug with other-dev.wx
```

### Offline development
```bash
# Nexus unreachable - automatic fallback to .westyx/.wx
westyx dev run
# ⚠ Nexus unreachable - using cached values from .westyx/.wx
```

---

## 11. Future Scope (beyond v0.9.0)

Recorded here to prevent design decisions in v0.1.0–v0.9.0 from blocking these:

**Nexus CLI extensions:**
- `westyx flag eval <key> --user-id=<id>` - A/B test evaluation (AB Testing addon required)
- `westyx analyze --service` - API-backed service resolution during analyze
- `westyx snapshot restore` interactive TUI diff - checkbox-style selective restore instead of `--services` flag
- `westyx environment diff <env1> <env2>` - cross-environment comparison (e.g. prod vs staging)
- `westyx deploy` - trigger snapshot + notify external deployment webhook
- `westyx audit [--limit] [--since]` - stream audit log entries to terminal
- `westyx service update` - rename/change kind/description (no backend endpoint yet)
- `westyx service umbrella link / unlink` - the `/services/:id/umbrellas` endpoint pair
- `westyx member list / invite / remove` - project member management from CLI
- `westyx push <file> --env=test` - CI/CD push to non-developer environments

**Distribution & DX:**
- Platform keychain storage (macOS Keychain, Windows Credential Manager, Linux Secret Service)
- Homebrew tap for macOS
- Shell completions (`bash`, `zsh`, `fish`, `powershell`)
- Git pre-commit hook integration - scan staged code for hard-coded secrets

