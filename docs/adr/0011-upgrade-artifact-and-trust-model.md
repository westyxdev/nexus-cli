# Upgrade downloads the archive, verifies the archive checksum, and trusts TLS

`westyx upgrade` (v0.6.0) downloads the **release archive** named in the version
manifest's `download_url` (`westyx-<os>-<arch>.tar.gz`, `.zip` on Windows),
verifies its SHA256 against the manifest's `checksum_sha256`, extracts the single
`westyx`/`westyx.exe` entry in memory, and hands that binary to
`minio/selfupdate.Apply` for the atomic swap.

The spec's prose ("verify the downloaded binary's checksum") is not literally
achievable: the pipeline only ever publishes an **archive** checksum
(`scripts/generate-manifest.py` reads goreleaser's `checksums.txt`, which is
computed over the archive files), never a bare-binary checksum. So the archive
checksum is the integrity gate and extraction happens after verification.

**Trust root is TLS to `get.westyx.dev`.** Both the manifest `.sha256`
companion and the archive checksum originate from the same release pipeline over
the same channel, so they guard against corruption, not a malicious origin -
consistent with the spec's "checksum mismatch → silent skip." GPG verification
of the already-published, already-signed `checksums.txt` (public key at
`cli/westyx.gpg`) is a deferred hardening step; it is additive and does not
change this contract.
