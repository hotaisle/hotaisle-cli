#!/usr/bin/env bash
set -euo pipefail

test_dir="$(mktemp -d)"
export GNUPGHOME="$test_dir/gnupg"
trap 'gpgconf --kill gpg-agent; rm -rf "$test_dir"' EXIT
mkdir -m 700 "$GNUPGHOME"
mkdir -p "$test_dir/previous" "$test_dir/scan" "$test_dir/package/DEBIAN"

gpg --batch --pinentry-mode loopback --passphrase '' --quick-generate-key \
  'Hot Aisle APT Test <tests@example.invalid>' ed25519 sign 60d
gpg --batch --export > "$test_dir/test-key.gpg"
signing_key="$(gpg --batch --armor --export-secret-keys)"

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
  dest=previous
  if [[ "$version" == 3 ]]; then
    dest=scan
  fi
  dpkg-deb --root-owner-group --build "$test_dir/package" "$test_dir/$dest/$version.deb"
done

build_repo() {
  TMPDIR="$test_dir" GITHUB_OUTPUT="$1/output" \
    REPO_NAME=apt-smoke CODENAME=stable LIMIT=2 NFPM=nfpm \
    SIGNING_KEY="$signing_key" SCAN_DIR="$1" IMPORT_DIR="${2:-}" \
    .apt-repo-action/bin/repo.sh
  repo="$(sed -n 's/^dir=//p' "$1/output")"
}

# Import a signed repository's pool, including the builder's keyring package.
build_repo "$test_dir/previous"
build_repo "$test_dir/scan" "$repo/pool"

dist="$repo/dists/stable"
gpgv --keyring "$test_dir/test-key.gpg" "$dist/InRelease"
gpgv --keyring "$test_dir/test-key.gpg" "$dist/Release.gpg" "$dist/Release"

versions="$(awk '
  /^Package: / { smoke = ($2 == "hotaisle-apt-smoke") }
  smoke && /^Version: / { print $2 }
' "$dist/main/binary-amd64/Packages" | sort -V)"
if [[ "$versions" != $'0.0.2\n0.0.3' ]]; then
  printf 'Expected the two newest package versions, got:\n%s\n' "$versions" >&2
  exit 1
fi
echo 'APT signatures verified and the two newest package versions retained.'
