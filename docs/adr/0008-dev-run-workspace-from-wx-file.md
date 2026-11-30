# ADR-0008: `dev run` reads workspace context from the `.wx` file, not the standard chain

Every other command resolves `(tenant, project)` via the standard priority chain: flag → env var → `.westyx/config` workspace block → global config. `dev run` diverges: it reads workspace context exclusively from the profile's `.wx` file.

**Reason:** `dev run` loads the `.wx` file as its offline fallback regardless of connectivity. That file is already bound to a specific `(tenant, project)` by `dev pull`. Using the `.wx` workspace ensures the online refresh fetches exactly the same project the injected values came from. Allowing `--tenant`/`--project` flag overrides would let users inject values from project A while refreshing from project B — a silent mismatch.

**Consequence:** `--tenant` and `--project` flags are unused by `dev run`. Users who want to run against a different project use a different profile (a separate `.wx` file pulled for that project).
