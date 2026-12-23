#!/bin/sh
set -eu
cd "$(git rev-parse --show-toplevel)"
if git config --get core.hooksPath >/dev/null; then
    printf '%s\n' 'core.hooksPath is already configured. Integrate scripts/pre-commit into the existing hook setup.' >&2
    exit 1
fi
hook=$(git rev-parse --git-path hooks/pre-commit)
if [ -e "$hook" ] || [ -L "$hook" ]; then
    printf '%s\n' "An existing pre-commit hook was preserved at $hook." >&2
    exit 1
fi
mkdir -p "$(dirname "$hook")"
(set -C; cat scripts/pre-commit > "$hook")
chmod +x "$hook"
printf '%s\n' "Installed $hook."
