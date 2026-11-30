# Developer WIF credentials: single versioned file with per-entry endpoint

> **Amended by ADR-0012.** The structure decided here - one file, a top-level `version`, a
> `credentials` list matched on `endpoint`, `(service_id, endpoint)` identity - is unchanged and
> still current. Only the encoding moved: the file is `dev-credentials.json`, not
> `dev-credentials.yaml`. Read ADR-0012 for why. References to YAML below are historical.

`westyx dev setup` mints a Developer WIF session token and persists it to disk so the runtime SDK can find it later. The file structure has two non-obvious constraints: a developer can hold credentials for multiple services concurrently (each with its own data-plane endpoint), and the SDK locates the right entry by matching `WESTYX_ENDPOINT` against the stored endpoint — not the service ID.

## Considered options

- **Option 1 — One file per service** (`os.UserConfigDir()/westyx/dev-credentials/<service-id>.yaml`). Cleanest isolation, easy teardown (delete the file). But the SDK has to scan a directory to find a matching endpoint, and `dev status` has to enumerate and parse N files for a listing.
- **Option 2 — Top-level map keyed by endpoint URL** (`credentials: { "https://...": {...} }`). Fastest SDK lookup. But URLs as YAML map keys are ugly to read, awkward to mutate, and break if a service ever migrates endpoints (re-keying instead of replacing a value).
- **Option 3 — Single file, versioned list of entries.** One `dev-credentials.yaml`, top-level `version: 1`, top-level `credentials: []` list. Each entry is a flat object with `service_id`, `service_name`, `tenant_id`, `project_id`, `endpoint`, `token`, `expires_at`, `environments`. The SDK linearly scans the list and matches on `endpoint`. The CLI matches on `service_id` or `service_name` for teardown.

## Decision

**Option 3.** One file is the simplest thing the SDK can read; the linear scan is a no-op at the list sizes a single developer realistically maintains (dozens at most). The `version` field gives us a clean upgrade path if the schema needs to change. Entry identity is `(service_id, endpoint)` — re-running `dev setup` for the same service overwrites the existing entry rather than appending.

A non-obvious constraint shaped this: the `POST /v1/auth/token-exchange` response does **not** include the service's endpoint URL. The endpoint is a computed field on the `Service` record returned by the standard services API. So `dev setup` makes two API calls (resolve service → learn endpoint; exchange token → get session credential) and persists both pieces of information together. Future readers should not expect to find the endpoint in the token-exchange payload.

## Consequences

- The single file is read-modify-written on every `dev setup` invocation. Concurrent runs are handled with atomic temp-file + rename — no file lock. The race window is small enough that "last writer wins, possibly losing one of two simultaneous setups" is acceptable.
- Expired entries are not auto-purged. `dev status` displays them as `✗ expired`; the user removes them with `dev teardown`. The file is an honest log of what `dev setup` did.
- Teardown that empties the list leaves the file in place with `credentials: []` rather than deleting it, avoiding "did teardown actually work?" confusion.
- If the backend ever decides to return the endpoint in the token-exchange response, `dev setup` can drop the separate service-resolution call. No file-format change required.
