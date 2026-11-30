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

## Building from source

```bash
go test ./...
go build -o bin/westyx .
```
