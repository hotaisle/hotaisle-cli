#!/usr/bin/env bash
set -euo pipefail

test_dir="$(mktemp -d)"
trap 'rm -rf "$test_dir"' EXIT
mkdir -p "$test_dir/import" "$test_dir/scan" "$test_dir/package/DEBIAN"

for version in 1 2 3; do
  cat > "$test_dir/package/DEBIAN/control" <<EOF
Package: hotaisle-apt-smoke
Version: 0.0.$version
Architecture: amd64
Section: utils
Priority: optional
Maintainer: Hot Aisle Tests <tests@example.invalid>
Description: Verify APT repository version retention
EOF
  dest=import
  if [[ "$version" == 3 ]]; then
    dest=scan
  fi
  dpkg-deb --root-owner-group --build "$test_dir/package" "$test_dir/$dest/$version.deb"
done

TMPDIR="$test_dir" GITHUB_OUTPUT="$test_dir/output" \
  REPO_NAME=apt-smoke CODENAME=stable LIMIT=2 ALLOW_UNSIGNED=true \
  IMPORT_DIR="$test_dir/import" SCAN_DIR="$test_dir/scan" \
  .apt-repo-action/bin/repo.sh

repo="$(sed -n 's/^dir=//p' "$test_dir/output")"
versions="$(awk '/^Version: / {print $2}' "$repo/dists/stable/main/binary-amd64/Packages" | sort -V)"
if [[ "$versions" != $'0.0.2\n0.0.3' ]]; then
  printf 'Expected the two newest package versions, got:\n%s\n' "$versions" >&2
  exit 1
fi
echo 'APT tooling retains the configured number of package versions.'
