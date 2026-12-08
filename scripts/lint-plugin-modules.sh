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
entry='^[[:space:]]*(-[[:space:]]+)?path:[[:space:]]*("\./([A-Za-z0-9._/-]+)"|'\''\./([A-Za-z0-9._/-]+)'\''|\./([A-Za-z0-9._/-]+))([[:space:]]+#.*)?[[:space:]]*$'

dirs=()
in_plugins=0
in_item=0
item_modules=0
item_paths=0

finish_item() {
    if (( in_item == 0 )); then
        return
    fi
    if (( item_modules != 1 || item_paths != 1 )); then
        echo "$config: each plugin item needs one module and one local path: ./<dir> (found $item_modules module, $item_paths path)." >&2
        exit 1
    fi
    in_item=0
    item_modules=0
    item_paths=0
}

while IFS= read -r line || [[ -n "$line" ]]; do
    if [[ "$line" =~ ^[[:space:]]*(#.*)?$ ]]; then
        continue
    fi
    if [[ "$line" =~ ^plugins:([[:space:]]+#.*)?[[:space:]]*$ ]]; then
        finish_item
        in_plugins=1
        continue
    fi
    if [[ "$line" =~ ^[^[:space:]] ]]; then
        finish_item
        in_plugins=0
        continue
    fi
    if (( in_plugins == 0 )); then
        continue
    fi
    if [[ "$line" =~ ^[[:space:]]*-([[:space:]]|$) ]]; then
        finish_item
        in_item=1
    fi
    if [[ "$line" =~ ^[[:space:]]*(-[[:space:]]+)?module: ]]; then
        if (( in_item == 0 )); then
            echo "$config: unexpected module entry outside a plugin item: $line" >&2
            exit 1
        fi
        item_modules=$((item_modules + 1))
    elif [[ "$line" =~ ^[[:space:]]*(-[[:space:]]+)?path: ]]; then
        if (( in_item == 0 )); then
            echo "$config: unexpected path entry outside a plugin item: $line" >&2
            exit 1
        fi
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
        item_paths=$((item_paths + 1))
    fi
done < "$config"

finish_item

if [[ "${#dirs[@]}" -eq 0 ]]; then
    echo "$config: found 0 local plugin paths; each plugin needs path: ./<dir>." >&2
    exit 1
fi
printf '%s\n' "${dirs[@]}"
