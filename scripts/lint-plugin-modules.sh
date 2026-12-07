#!/usr/bin/env bash
# Prints the directory of each module plugin in .custom-gcl.yml, one per line, relative to the
# repository root. scripts/golangci-lint-custom.sh and the plugin test recipes in justfile use it,
# so a plugin added to .custom-gcl.yml is fingerprinted and tested without further changes.

set -euo pipefail
unset CDPATH

cd "$(dirname "${BASH_SOURCE[0]}")/.."

dirs="$(sed -nE 's/^[[:space:]]+path:[[:space:]]*["'\'']?\.\/([^"'\''[:space:]]+)["'\'']?[[:space:]]*$/\1/p' .custom-gcl.yml)"
if [[ -z "$dirs" ]]; then
    echo "No local plugin path in .custom-gcl.yml." >&2
    exit 1
fi
while IFS= read -r dir; do
    if [[ ! -f "$dir/go.mod" ]]; then
        echo "Plugin path $dir in .custom-gcl.yml has no go.mod." >&2
        exit 1
    fi
done <<< "$dirs"
printf '%s\n' "$dirs"
