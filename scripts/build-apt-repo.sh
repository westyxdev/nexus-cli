#!/usr/bin/env bash
set -euo pipefail

# Build or update a GPG-signed static APT repository using reprepro.
# Usage: build-apt-repo.sh <repo-dir> <deb-dir> <gpg-key-id> <gpg-public-key-file>

if [ "$#" -ne 4 ]; then
  echo "Usage: $0 <repo-dir> <deb-dir> <gpg-key-id> <gpg-public-key-file>" >&2
  exit 1
fi

REPO_DIR="$1"
DEB_DIR="$2"
GPG_KEY_ID="$3"
GPG_PUBLIC_KEY="$4"

mkdir -p "${REPO_DIR}/conf"

cat > "${REPO_DIR}/conf/distributions" <<EOF
Origin: Westyx
Label: Westyx
Codename: stable
Architectures: amd64 arm64
Components: main
Description: Westyx Nexus CLI APT repository
SignWith: ${GPG_KEY_ID}
EOF

shopt -s nullglob
DEBS=("${DEB_DIR}"/westyx*.deb)
if [ "${#DEBS[@]}" -eq 0 ]; then
  echo "ERROR: No westyx*.deb packages found in ${DEB_DIR}" >&2
  exit 1
fi

for deb in "${DEBS[@]}"; do
  pkg_name=$(dpkg-deb -f "$deb" Package)
  pkg_ver=$(dpkg-deb -f "$deb" Version)
  pkg_arch=$(dpkg-deb -f "$deb" Architecture)
  # Remove any prior registration of the exact same version+arch so CI re-runs stay idempotent.
  reprepro -b "${REPO_DIR}" -A "${pkg_arch}" removefilter stable "Package (== ${pkg_name}), Version (== ${pkg_ver})" || true
  reprepro -b "${REPO_DIR}" includedeb stable "$deb"
done

# Publish both ASCII-armored (.asc) and binary dearmored (.gpg) keys for APT signed-by=.
cp "${GPG_PUBLIC_KEY}" "${REPO_DIR}/westyx.asc"
gpg --batch --yes --dearmor -o "${REPO_DIR}/westyx.gpg" "${GPG_PUBLIC_KEY}"
echo "==> Built signed APT repository in ${REPO_DIR} (${#DEBS[@]} packages)"
