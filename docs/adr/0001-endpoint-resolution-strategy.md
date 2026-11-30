# Endpoint resolution: hardcoded constants behind a `Resolve()` seam

The CLI needs three endpoint values at runtime: the Nexus API base URL, the Keycloak issuer URL, and the OAuth client ID. For v0.1.0 these are hardcoded constants in the binary, but all callers reach them through `internal/endpoint.Resolve()` rather than referencing the constants directly. This is so a future migration to server-driven discovery (a `/.well-known/westyx-config` endpoint) becomes a single-function change instead of an audit of every call site.

## Considered options

- **Model 1 — Hardcoded constants, exposed directly.** Simplest, but every reference becomes a touchpoint when self-hosting or client-ID rotation lands.
- **Model 2 — Hardcoded base URL + subdomain convention.** Derive `auth.westyx.dev` from `api.westyx.dev` by string rewriting. Bakes deployment topology into the binary; breaks for any self-hoster with non-conventional DNS.
- **Model 3 — Discovery via `/.well-known/westyx-config`.** RFC-style, future-proof, but requires the server-side endpoint to exist and pulls discovery logic into v0.1.0 scope.

## Chosen approach

Model 1 hidden behind `Resolve()`. `Resolve()` is a one-liner today that returns a `Config{APIBase, KeycloakIssuer, OAuthClientID}` struct. Self-hosting is not a v0.1.0 concern per the spec, so we don't pay for Model 3's complexity now — but the seam means we can swap the body of `Resolve()` to do discovery later without touching auth, api, or any command code.

## Consequences

- Readers of v0.1.0 will see a function that appears to wrap constants for no reason — this ADR is the answer.
- Migration to Model 3 is contained: rewrite `Resolve()`, add a cache field to the global config, ship the server-side well-known endpoint. Callers don't change.
- The Keycloak realm name (`westyx`) and client ID (`westyx-cli`) being hardcoded today means a Keycloak admin can't rotate either without a CLI release — accepted limitation, resolved by Model 3 later.
