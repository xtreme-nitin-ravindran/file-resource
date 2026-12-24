#!/bin/sh
# PR-range Gitleaks scan — the CI-agnostic form of the baseline secret scan.
#
# Downloads the pinned Gitleaks release, verifies its SHA-256, and scans the
# given commit range with redacted output. Any CI invokes this script the
# same way (the generated check.yml passes the PR range; a Concourse gate
# can call it identically), so retiring one CI surface never loses the scan.
#
# Usage: scripts/scan-commits.sh <range>    e.g. "$BASE_SHA..$HEAD_SHA"
#        scripts/scan-commits.sh            defaults to origin/main..HEAD
#
# GITLEAKS_BIN, when set, skips the download and runs that binary instead
# (a test seam; production uses the pinned release).
set -eu

range=${1:-"origin/main..HEAD"}

if [ -n "${GITLEAKS_BIN:-}" ]; then
    exec "$GITLEAKS_BIN" git --redact=100 --log-opts="$range"
fi

archive_url="https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_linux_x64.tar.gz"
sha256="551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb"

scan_dir=$(mktemp -d)
trap 'rm -rf "$scan_dir"' EXIT
archive="$scan_dir/gitleaks.tar.gz"
curl --fail --silent --show-error --location "$archive_url" --output "$archive"
printf '%s  %s\n' "$sha256" "$archive" | sha256sum -c -
tar -xzf "$archive" -C "$scan_dir" gitleaks
"$scan_dir/gitleaks" git --redact=100 --log-opts="$range"
