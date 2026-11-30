# Developer WIF credentials: JSON encoding, superseding the YAML of ADR-0004

ADR-0004 chose the *structure* of the developer credentials file: one file, a top-level `version`, and a `credentials` list whose entries are matched on `endpoint`. That structure is unchanged and still right. This ADR revisits only the *encoding*, which ADR-0004 settled as YAML without weighing a constraint that was not visible then: this file is read by eleven SDKs in eight languages, not only by the CLI that writes it.

## What surfaced

Writing the per-SDK plans for the Developer WIF provider produced seven different answers to one question - how to read this file without taking on a YAML dependency. Five SDKs would have hand-written a YAML reader; PHP would have made `symfony/yaml` a `suggest`; Python would have added an optional extra; the Spring Boot starter would have hidden an optional SnakeYAML behind a `Class.forName` guard. Two of those languages forbid the dependency outright: the Go SDK's core module ships an empty `go.sum` and CI fails if it is not empty, and the Node.js core package asserts zero runtime dependencies.

Three concrete problems followed from the encoding rather than from any library being poor:

- **We would have written five parsers.** Reproducing a YAML subset means reproducing an emitter's choices. Writing the Go plan required reverse-engineering when `gopkg.in/yaml.v3` emits a double-quoted scalar, a single-quoted one, a plain one, or a block scalar for a service name containing a newline. The bugs would have been ours.
- **`expires_at` had no agreed type.** `yaml.v3` writes the timestamp unquoted. PyYAML returns a `datetime`, `symfony/yaml` returns an integer Unix timestamp by default, and a hand-written reader sees a string. Three languages, three types, one byte sequence.
- **Implicit typing has a long tail.** In YAML 1.1, still implemented by several parsers, an unquoted `no` is boolean false and `1.20` loses its trailing zero. Nothing in the current entry shape triggers it, but every future field would have to be audited for it.

A smaller, real point: YAML deserializers have historically constructed arbitrary types from tags, which is why every plan specified `safe_load` or a `SafeConstructor`. The file lives on the developer's own machine, so the practical risk is low - but it is a class of risk with no JSON equivalent.

## Considered options

- **Keep YAML, and let each SDK solve it.** Honest about per-language differences, and consistent with the rule that SDKs should be idiomatic rather than uniform. But this is not a language difference - it is the same accidental problem eight times, and the "idiomatic" answer in five of them is a hand-written parser, which is idiomatic nowhere.
- **Write both a YAML and a JSON file.** No migration for anyone. Rejected: two files holding one secret is two files to keep in sync, to permission correctly, and to delete on teardown.
- **Write JSON only.** Every language in the set decodes it with its standard library or a dependency it already has: `encoding/json`, `serde_json` (already a Rust SDK dependency), `System.Text.Json`, `json_decode`, the `json` module, `JSON.parse`, kotlinx.serialization, and the starter's own codec.

## Decision

**JSON only**, at `dev-credentials.json`. The entry shape, the `version` field, `(service_id, endpoint)` identity, the atomic temp-file-plus-rename write, and mode `0600` are all unchanged from ADR-0004.

`encoding/json` renders `expires_at` as a quoted RFC 3339 string, which removes the type ambiguity above without any per-SDK handling.

This does not weaken the rule that each SDK should follow its own language's conventions. That rule is about how an SDK expresses a contract; this is the contract. A machine-written, machine-read credential file is a serialisation format, and picking the one every language already parses is not homogenisation for its own sake.

## Consequences

- **A pre-existing `dev-credentials.yaml` is not migrated.** `Load` detects it and returns `ErrLegacyFormat`, whose message names `westyx dev setup`. The token it holds expires in hours, so re-issuing is the whole migration and no YAML parser has to survive for it. `Save` deletes the file once the JSON one is in place.
- **The CLI no longer parses YAML.** `gopkg.in/yaml.v3` is a direct dependency no more; it remains in the module graph only because testify pulls it in.
- **The on-disk key names are now pinned by a test.** They are a cross-repo contract, and the previous round-trip tests could not catch a rename because they renamed both sides. `TestSave_OnDiskKeysAreTheCrossRepoContract` and `TestSave_ExpiresAtIsAQuotedRFC3339String` assert the bytes.
- **Human readability is slightly reduced.** Accepted: nothing edits this file by hand, and `westyx dev status` is the supported way to read it.
