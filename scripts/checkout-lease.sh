#!/bin/sh
# Checkout lease — one agent session per checkout (see AGENTS.md).
#
# Usage (run from the checkout root):
#   scripts/checkout-lease.sh claim <agent-id>
#   scripts/checkout-lease.sh release <agent-id>
#   scripts/checkout-lease.sh status
#
# The lease lives in the gitignored tmp/ directory, so it never enters the
# index and survives branch switches in this checkout. `mkdir` is atomic:
# two simultaneous claims cannot both succeed, so a second session is
# deterministically refused instead of racing the first.
set -eu

cd "$(git rev-parse --show-toplevel)"
LEASE_DIR="tmp/.checkout-lease"

claim() {
    agent=$1
    if [ -d "$LEASE_DIR" ]; then
        printf 'Checkout lease already held by %s since %s\n' \
            "$(cat "$LEASE_DIR/agent" 2>/dev/null || true)" \
            "$(cat "$LEASE_DIR/since" 2>/dev/null || true)" >&2
        printf '%s\n' 'One session per checkout: cut a fresh worktree from the default branch instead.' >&2
        exit 1
    fi
    mkdir -p tmp
    if ! mkdir "$LEASE_DIR" 2>/dev/null; then
        printf '%s\n' 'Checkout lease race: another session claimed it first.' >&2
        exit 1
    fi
    printf '%s\n' "$agent" >"$LEASE_DIR/agent"
    printf '%s\n' "$(date -u +%FT%TZ)" >"$LEASE_DIR/since"
    printf 'Checkout lease claimed by %s.\n' "$agent"
}

release() {
    agent=$1
    if [ ! -d "$LEASE_DIR" ]; then
        printf '%s\n' 'No checkout lease held.'
        exit 0
    fi
    holder=$(cat "$LEASE_DIR/agent" 2>/dev/null || true)
    if [ "$holder" != "$agent" ]; then
        printf 'Lease is held by %s, not %s; refusing to release.\n' "$holder" "$agent" >&2
        exit 1
    fi
    rm -rf "$LEASE_DIR"
    printf 'Checkout lease released by %s.\n' "$agent"
}

status() {
    if [ -d "$LEASE_DIR" ]; then
        printf 'held by %s since %s\n' \
            "$(cat "$LEASE_DIR/agent" 2>/dev/null || true)" \
            "$(cat "$LEASE_DIR/since" 2>/dev/null || true)"
    else
        printf '%s\n' 'free'
    fi
}

case "${1:-}" in
    claim) shift; claim "${1:?agent id required}";;
    release) shift; release "${1:?agent id required}";;
    status) status;;
    *) printf 'usage: %s claim|release|status <agent-id>\n' "$0" >&2; exit 2;;
esac
