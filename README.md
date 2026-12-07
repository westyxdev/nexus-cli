# Westyx CLI (`westyx`)

Official CLI for [Westyx Nexus](https://westyx.dev) - secrets, configs, and feature flags.

**Documentation:** [docs.westyx.dev/cli](https://docs.westyx.dev/cli)

## Installation

### Homebrew (macOS / Linux)

```bash
brew install westyxdev/cli/westyx
```

### Direct download / install script

Prebuilt archives (`.tar.gz`, `.zip`), `.deb`, `.rpm`, and GPG-signed checksums are published on [GitHub Releases](https://github.com/westyxdev/nexus-cli/releases) and `https://get.westyx.dev/cli/`.

## Quick start

```bash
westyx login
westyx dev setup
westyx dev run -- npm run dev
```

## Common commands

```bash
# Secrets, configs, and feature flags (including delete with --yes for CI)
westyx secret set DB_PASS s3cr3t --service api --env staging
westyx secret delete DB_PASS --service api --env staging --yes
westyx config delete APP_PORT --service api --env staging --yes
westyx flag delete checkout_v2 --service web --env prod --yes

# Service umbrella linking
westyx service umbrella list api --env staging
westyx service umbrella link api shared-backend --env staging
westyx service umbrella unlink api shared-backend --env staging --yes

# API keys (raw key is printed once on create; -f plain emits the raw key)
westyx key list
westyx key create --scope service --service api --env staging --key-scope read --name ci-ro -f plain
westyx key revoke ci-ro --yes
```

## Building from source

```bash
go test ./...
go build -o bin/westyx .
```
