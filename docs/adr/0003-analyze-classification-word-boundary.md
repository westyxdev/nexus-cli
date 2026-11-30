# `analyze` secret classification uses word-boundary matching

`westyx analyze` classifies `.env` entries as `secret` when the key name contains a sensitive keyword (e.g. `pw`, `auth`, `token`). Two matching strategies were considered.

## Considered options

- **Option 1 — Substring matching.** A keyword matches anywhere it appears in the key name. Simple to implement, but `pw` matches `WORKFLOW_ID`, `NETWORK_SPEED`, `POWER_LIMIT`; `auth` matches `AUTHOR_NAME`, `AUTHORITY_URL`. High false-positive rate for common English words.
- **Option 2 — Word-boundary matching.** A keyword matches only when it appears as a complete word segment, where words are defined as runs of characters separated by `_` or `-`, or at the start/end of the string. `pw` matches `PW`, `DB_PW`, `PW_HASH` but not `WORKFLOW`. `auth` matches `AUTH`, `AUTH_TOKEN`, `DB_AUTH` but not `AUTHOR_NAME`.

## Decision

**Option 2 — word-boundary matching.** Env var naming conventions use `_` and `-` as word separators, making segment-based boundaries a natural fit. The false-positive risk of substring matching is real (`WORKFLOW`, `POWER`, `AUTHORITY` are common non-secret keys) and would produce `.wx` files that misclassify configs as secrets, requiring manual correction before push.
