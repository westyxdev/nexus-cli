#!/usr/bin/env bash
set -euo pipefail

# Sign .rpm packages and build/update a GPG-signed static RPM repository using createrepo_c.
# Usage: build-rpm-repo.sh <repo-dir> <rpm-dir> <gpg-key-id> <gpg-public-key-file>

if [ "$#" -ne 4 ]; then
  echo "Usage: $0 <repo-dir> <rpm-dir> <gpg-key-id> <gpg-public-key-file>" >&2
  exit 1
fi

REPO_DIR="$1"
RPM_DIR="$2"
GPG_KEY_ID="$3"
GPG_PUBLIC_KEY="$4"

mkdir -p "${REPO_DIR}/packages"

shopt -s nullglob
RPMS=("${RPM_DIR}"/westyx*.rpm)
if [ "${#RPMS[@]}" -eq 0 ]; then
  echo "ERROR: No westyx*.rpm packages found in ${RPM_DIR}" >&2
  exit 1
fi

for rpm_file in "${RPMS[@]}"; do
  dest="${REPO_DIR}/packages/$(basename "$rpm_file")"
  # Skip already-signed RPMs on workflow re-runs so package checksums stay stable.
  if [ -f "$dest" ]; then
    echo "==> Skipping already-present RPM: $(basename "$rpm_file")"
    continue
  fi
  cp "$rpm_file" "$dest"
  rpmsign --addsign \
    --define "_gpg_name ${GPG_KEY_ID}" \
    --define "__gpg_sign_cmd %{__gpg} gpg --batch --no-verbose --no-armor --pinentry-mode loopback --digest-algo sha256 -u %{_gpg_name} -sbo %{__signature_filename} %{__plaintext_filename}" \
    "$dest"
done

createrepo_c --update "${REPO_DIR}"

gpg --batch --yes --pinentry-mode loopback \
  --local-user "${GPG_KEY_ID}" \
  --detach-sign --armor \
  --output "${REPO_DIR}/repodata/repomd.xml.asc" \
  "${REPO_DIR}/repodata/repomd.xml"

cp "${GPG_PUBLIC_KEY}" "${REPO_DIR}/westyx.gpg"
cp "${GPG_PUBLIC_KEY}" "${REPO_DIR}/westyx.asc"
echo "==> Built signed RPM repository in ${REPO_DIR} (${#RPMS[@]} packages)"
