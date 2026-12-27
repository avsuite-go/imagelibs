#!/usr/bin/env bash
# Build the C libraries that the tests compare the modules with.
#
# Usage: scripts/reference.sh [MODULE...]
#
# Without arguments, the script builds the C library of each module that has a file reference.sh.
# Each file reference.sh gets one argument: the directory .reference/MODULE, where it installs the library.
# The script does nothing for a module if that directory is complete, and reference.sh and the files in the directory
# MODULE/reference did not change.
set -euo pipefail
cd "$(dirname "$0")/.."

modules=("$@")
if [[ $# -eq 0 ]]; then
    shopt -s nullglob
    for script in */reference.sh; do
        # The script in this directory is not a module.
        [[ "$script" == scripts/* ]] || modules+=("${script%/reference.sh}")
    done
fi

for module in "${modules[@]}"; do
    output="$PWD/.reference/$module"
    hash=$(find "$module/reference.sh" "$module/reference" -type f -print0 2>/dev/null | sort -z | xargs -0 sha256sum | sha256sum | cut -d ' ' -f 1)
    if [[ "$(cat "$output/complete" 2>/dev/null)" == "$hash" ]]; then
        echo "The C library of $module is already in $output"
        continue
    fi
    rm -rf "$output"
    mkdir -p "$output"
    bash "$module/reference.sh" "$output"
    echo "$hash" > "$output/complete"
done
