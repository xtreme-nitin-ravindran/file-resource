#!/bin/sh
# PR-range Gitleaks scan — the CI-agnostic form of the baseline secret scan.
#
# Downloads the pinned Gitleaks release for this platform (linux/darwin,
# x64/arm64), verifies its SHA-256 (sha256sum or shasum), and scans the given
# commit range with redacted output. Any CI invokes this script the same way
# (the generated check.yml passes the PR range; a Concourse gate can call it
# identically), so retiring one CI surface never loses the scan.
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

case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) printf 'scan-commits: unsupported OS: %s\n' "$(uname -s)" >&2; exit 2 ;;
esac
case "$(uname -m)" in
    x86_64|amd64) arch=x64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) printf 'scan-commits: unsupported architecture: %s\n' "$(uname -m)" >&2; exit 2 ;;
esac

# pinned v8.30.1 release assets (per platform) + their SHA-256
case "${os}_${arch}" in
    linux_x64)
        sha256="551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb"
        ;;
    linux_arm64)
        sha256="e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080"
        ;;
    darwin_x64)
        sha256="dfe101a4db2255fc85120ac7f3d25e4342c3c20cf749f2c20a18081af1952709"
        ;;
    darwin_arm64)
        sha256="b40ab0ae55c505963e365f271a8d3846efbc170aa17f2607f13df610a9aeb6a5"
        ;;
    *)
        printf 'scan-commits: unsupported platform: %s\n' "${os}_${arch}" >&2
        exit 2
        ;;
esac
archive_url="https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_${os}_${arch}.tar.gz"

scan_dir=$(mktemp -d)
trap 'rm -rf "$scan_dir"' EXIT
archive="$scan_dir/gitleaks.tar.gz"
curl --fail --silent --show-error --location "$archive_url" --output "$archive"
if command -v sha256sum >/dev/null 2>&1; then
    printf '%s  %s\n' "$sha256" "$archive" | sha256sum -c -
elif command -v shasum >/dev/null 2>&1; then
    printf '%s  %s\n' "$sha256" "$archive" | shasum -a 256 -c -
else
    printf 'scan-commits: no SHA-256 tool found (need sha256sum or shasum)\n' >&2
    exit 2
fi
tar -xzf "$archive" -C "$scan_dir" gitleaks
"$scan_dir/gitleaks" git --redact=100 --log-opts="$range"
