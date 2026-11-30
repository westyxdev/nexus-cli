#!/usr/bin/env python3
"""Generate version manifest JSON for westyx CLI releases."""

import argparse
import hashlib
import json
import sys
from datetime import datetime, timezone

TAR_GZ = "tar.gz"

PLATFORMS = [
    ("linux",   "amd64", TAR_GZ),
    ("linux",   "arm64", TAR_GZ),
    ("darwin",  "amd64", TAR_GZ),
    ("darwin",  "arm64", TAR_GZ),
    ("windows", "amd64", "zip"),
    ("windows", "arm64", "zip"),
]


def detect_channel(version):
    if "-dev." in version:
        return "dev"
    if "-beta." in version:
        return "beta"
    return "stable"


def load_checksums(path):
    checksums = {}
    with open(path) as f:
        for line in f:
            line = line.strip()
            if not line:
                continue
            parts = line.split(None, 1)
            if len(parts) == 2:
                checksum, filename = parts
                checksums[filename.lstrip("*")] = checksum
    return checksums


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--version", required=True)
    parser.add_argument("--checksums", required=True)
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--output", required=True)
    args = parser.parse_args()

    checksums = load_checksums(args.checksums)
    channel = detect_channel(args.version)
    platforms = []

    for os_name, arch, ext in PLATFORMS:
        filename = f"westyx-{os_name}-{arch}.{ext}"
        checksum = checksums.get(filename, "")
        if not checksum:
            print(f"WARNING: no checksum for {filename}", file=sys.stderr)
        platforms.append({
            "os": os_name,
            "arch": arch,
            "download_url": f"{args.base_url}/{filename}",
            "checksum_sha256": checksum,
        })

    anchor = "v" + args.version.replace(".", "-")
    manifest = {
        "manifest_version": 1,
        "channel": channel,
        "version": args.version,
        "released_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "release_notes": f"https://docs.westyx.dev/cli/changelog#{anchor}",
        "deprecated_below": "",
        "platforms": platforms,
    }

    manifest_json = json.dumps(manifest, indent=2) + "\n"

    with open(args.output, "w") as f:
        f.write(manifest_json)

    sha256 = hashlib.sha256(manifest_json.encode()).hexdigest()
    with open(args.output + ".sha256", "w") as f:
        f.write(sha256 + "\n")

    print(f"manifest: {args.output}  (channel={channel})")
    print(f"sha256:   {args.output}.sha256  ({sha256[:16]}...)")


if __name__ == "__main__":
    main()
