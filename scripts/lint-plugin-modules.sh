#!/usr/bin/env bash
# Prints the directory of each module plugin in .custom-gcl.yml, one per line, relative to the
# repository root. scripts/golangci-lint-custom.sh and the plugin test recipes in justfile use it,
# so a plugin added to .custom-gcl.yml is fingerprinted and tested without further changes.
# It fails instead of printing a partial list: each plugin needs a local `path: ./<dir>` entry.

set -euo pipefail
unset CDPATH

cd "$(dirname "${BASH_SOURCE[0]}")/.."

config=.custom-gcl.yml
# Each quoting form has its own group: backreferences are not portable POSIX ERE (macOS rejects them).
entry='^[[:space:]]*(-[[:space:]]+)?path:[[:space:]]*("\./([A-Za-z0-9._/-]+)"|'\''\./([A-Za-z0-9._/-]+)'\''|\./([A-Za-z0-9._/-]+))[[:space:]]*(#.*)?$'

modules="$(grep -cE '^[[:space:]]*(-[[:space:]]+)?module:' "$config" || true)"
dirs=()
while IFS= read -r line; do
    if [[ ! "$line" =~ $entry ]]; then
        echo "$config: unsupported plugin path entry: $line" >&2
        exit 1
    fi
    dir="${BASH_REMATCH[3]}${BASH_REMATCH[4]}${BASH_REMATCH[5]}"
    dir="${dir%/}"
    if [[ ! -f "$dir/go.mod" ]]; then
        echo "$config: plugin path ./$dir has no go.mod." >&2
        exit 1
    fi
    dirs+=("$dir")
done < <(grep -E '^[[:space:]]*(-[[:space:]]+)?path:' "$config" || true)

if [[ "${#dirs[@]}" -eq 0 || "${#dirs[@]}" -ne "$modules" ]]; then
    echo "$config: found ${#dirs[@]} local plugin paths for $modules plugins; each plugin needs path: ./<dir>." >&2
    exit 1
fi
printf '%s\n' "${dirs[@]}"
