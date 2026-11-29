#!/bin/sh
# Generate a coverage badge SVG from a Go coverage profile.
#
# Usage: scripts/coverage-badge.sh <coverage.out> <output.svg>
#
# The badge reports total statement coverage across all packages, computed
# from the profile produced by `go test -coverprofile`. It is intentionally
# dependency-free (POSIX sh + awk) so it runs anywhere Go runs.
#
# Adapted from the signalto repository.

set -eu

profile="${1:-coverage.out}"
output="${2:-coverage.svg}"

if [ ! -f "$profile" ]; then
  echo "coverage profile not found: $profile" >&2
  exit 1
fi

# Sum the statement counts from the profile. Each data line looks like:
#   github.com/.../file.go:10.2,12.4 1 1
# where the first field identifies the source block, the second-to-last field
# is the number of statements, and the last field is the number of times they
# were executed.
#
# With -coverpkg the same block can appear once per test binary that covers
# it, so blocks are deduplicated by key, keeping the maximum execution count.
# This matches how `go tool cover` computes totals.
percent=$(awk '
  NR == 1 { next }              # skip the "mode:" header
  NF == 0 { next }
  {
    key = $1
    stmts = $(NF - 1)
    count = $NF
    if (!(key in seen)) {
      seen[key] = 1
      stmts_for[key] = stmts
    }
    if (count > max[key]) max[key] = count
  }
  END {
    for (key in seen) {
      total += stmts_for[key]
      if (max[key] > 0) covered += stmts_for[key]
    }
    if (total == 0) { print "0.0"; exit }
    printf "%.1f", (covered / total) * 100
  }
' "$profile")

# Pick a colour band for the badge.
colour=$(awk -v p="$percent" 'BEGIN {
  if (p >= 100) print "#4c1";
  else if (p >= 90) print "#97ca00";
  else if (p >= 75) print "#dfb317";
  else if (p >= 50) print "#fe7d37";
  else print "#e05d44";
}')

label="coverage"
value="${percent}%"

cat > "$output" <<EOF
<svg xmlns="http://www.w3.org/2000/svg" width="104" height="20" role="img" aria-label="${label}: ${value}">
  <title>${label}: ${value}</title>
  <linearGradient id="s" x2="0" y2="100%">
    <stop offset="0" stop-color="#bbb" stop-opacity=".1"/>
    <stop offset="1" stop-opacity=".1"/>
  </linearGradient>
  <clipPath id="r">
    <rect width="104" height="20" rx="3" fill="#fff"/>
  </clipPath>
  <g clip-path="url(#r)">
    <rect width="61" height="20" fill="#555"/>
    <rect x="61" width="43" height="20" fill="${colour}"/>
    <rect width="104" height="20" fill="url(#s)"/>
  </g>
  <g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" text-rendering="geometricPrecision" font-size="110">
    <text aria-hidden="true" x="315" y="150" fill="#010101" fill-opacity=".3" transform="scale(.1)" textLength="510">${label}</text>
    <text x="315" y="140" transform="scale(.1)" textLength="510">${label}</text>
    <text aria-hidden="true" x="815" y="150" fill="#010101" fill-opacity=".3" transform="scale(.1)" textLength="330">${value}</text>
    <text x="815" y="140" transform="scale(.1)" textLength="330">${value}</text>
  </g>
</svg>
EOF

echo "coverage: ${value} -> ${output}"
