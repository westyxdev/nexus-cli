# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project overview

`westyx` is a Go CLI - a developer companion for Westyx Nexus (secrets, configs, feature flags). The full product spec is in `westyx-cli-spec.md`.

**Status:** Shipped through v0.6.4. The spec covers v0.1.0-v0.7.0.

## Technical stack

- **Language:** Go 1.26.1
- **CLI framework:** `github.com/spf13/cobra`
- **OAuth2:** `golang.org/x/oauth2`
- **Config storage:** stdlib `encoding/json` (global config - tokens + active context - at `os.UserConfigDir()/westyx/config.json`, `0600`)
- **Table output:** stdlib `text/tabwriter`
- **`.wx` / `.westyx/config` parser:** hand-rolled recursive-descent (no HCL library)
- **Packaging:** `nfpm` for `.deb`, `.rpm`, `.apk`

`viper` is not used - env var priority and config file I/O are handled directly with `os.Getenv` and `encoding/json`.

## Build

```bash
go build ./...
go build -ldflags "-X main.version=${VERSION}" -o westyx .
```

Build targets: Linux (amd64, arm64), macOS (amd64, arm64), Windows (amd64, arm64).

## CI/CD & release

GitHub Actions CI pipeline (on `feat/ci-pipeline`, merged to main): `test` → `package-check` (on MR) → `goreleaser` + `publish` (on tag). `.goreleaser.yaml` does the 6-platform build, `.deb`/`.rpm`, Homebrew tap, and GPG signing; `scripts/generate-manifest.py` emits a per-version manifest + sha256 with channel detection.

**Release channels:** `stable` (`vX.Y.Z`), `beta` (`vX.Y.Z-beta.N`), `dev` (`vX.Y.Z-dev.N`). Tag stable releases from `main`; dev/beta tags can be pushed from any branch for pipeline testing.

**R2 distribution layout:** `cli/manifest.json` (stable), `cli/channels/beta|dev/manifest.json`, `cli/<version>/`. Self-upgrade via `westyx upgrade --version <v>` / `--channel <c>` (spec v0.6.0), served from `get.westyx.dev/cli`.

## Command structure

The binary is always `westyx` - no product-specific binaries. Commands are versioned by milestone:

| Version | Commands |
|---|---|
| v0.1.0 | `login`, `logout`, `version`, `tenant list/set`, `project list/set` |
| v0.2.0 | `analyze`, `dev push` |
| v0.3.0 | `dev setup`, `dev pull`, `dev status`, `dev teardown` |
| v0.4.0 | `dev run` |
| v0.5.0 | `secret/config/flag get/set/list` |
| v0.6.0 | `upgrade` (self-upgrade: `--check`, `--version`, `--channel`), background update check on startup |

## Key file formats

### `.westyx/config` (committed to git)
HCL-like block syntax. Contains `workspace {}`, `run {}`, and `script "name" {}` blocks. Committed - no secrets.

### `.wx` files (gitignored)
The local representation of Nexus resources. Contains `workspace {}`, `defaults {}`, `service "name" {}`, `secret "key" {}`, `config "key" {}`, and `flag "key" {}` blocks. Never committed. See spec §4 for full format.

Default pull target: `.westyx/.wx`. The `example.wx` in `.westyx/` is the only `.wx` exception allowed in git (gitignore pattern: `*.wx` with `!.westyx/example.wx`).

## Auth architecture

Two flows, auto-detected:
- **Browser flow (PKCE):** starts local HTTP server on ephemeral port for redirect
- **Device flow:** for SSH/headless - polls Keycloak every 5 seconds

Detection order: browser if `$DISPLAY`/`$WAYLAND_DISPLAY` set, macOS/Windows, or `$TERM_PROGRAM` recognized. Device flow otherwise (also forced by `--no-browser` or `$WESTYX_NO_BROWSER`).

Token storage: `os.UserConfigDir()/westyx/config.json` at `0600`. Auto-refresh when token expires within 60 seconds.

CI/CD bypass: `WESTYX_TOKEN=<access_token>` skips all OAuth flows.

## Output conventions

- Errors → stderr; output → stdout (safe for piping)
- Formats: `table` (default), `json`, `plain`
- Exit codes: `0` success, `1` general error, `2` usage error, `3` auth error, `4` partial success

## Global flags (all commands)

`--tenant`, `--project`, `--output`, `--quiet` / `-q`, `--endpoint`, `--no-browser`

Priority: explicit flag > env var (`WESTYX_TENANT`, `WESTYX_PROJECT`, etc.) > config file > default.

## Developer WIF (v0.3.0+)

Developer WIF credentials live at `os.UserConfigDir()/westyx/dev-credentials.json` (`0600`; JSON since ADR-0012, so every SDK reads it with its standard library). The Nexus SDK auto-detects them as the 5th provider in the WIF chain (after kubernetes, aws, gcp, azure). Can also be passed via `WESTYX_DEV_TOKEN`.

## `westyx dev run` behavior (v0.4.0)

Startup sequence: resolve script → resolve `.wx` profile → attempt Nexus API (2s timeout) → inject env vars → exec. Falls back to `.wx` file when offline. Key injection: names uppercased, dots/hyphens → underscores. Flags injected as `"true"`/`"false"` strings.

## `.wx` conflict resolution

`on_conflict` values: `keep` (default - skip if exists), `overwrite`, `ask` (falls back to `keep` in non-interactive mode). Block-level `on_conflict` overrides the `defaults {}` block.

## Agent skills

### Issue tracker

Issues live in GitHub at `github.com/westyxdev/nexus-cli`. See `docs/agents/issue-tracker.md`.

### Triage labels

Five labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context repo: one `CONTEXT.md` at root + `docs/adr/`. See `docs/agents/domain.md`.

## Implementation workflow

Feature work follows a fixed skill sequence invoked as slash commands:

| Command | When |
|---|---|
| `/grill` | **Always first.** Stress-tests the plan, sharpens domain language, writes `CONTEXT.md` and ADRs. |
| `/prd` | After grilling. Synthesizes a structured PRD and publishes it to GitHub. |
| `/issues` | After PRD is approved. Breaks it into vertical-slice GitHub issues. |
| `/implement` | For each issue. TDD red-green-refactor loop, Go-adapted. |
| `/refactor` | Periodically (every 1–2 milestones). Finds deepening opportunities, produces HTML report. |
| `/handoff` | End of long sessions. Compacts context for the next session. |

`/prd` and `/issues` are skippable for small changes - go straight to `/implement`. `/refactor` and `/handoff` are on-demand.
