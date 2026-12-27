#!/usr/bin/env bash
# Build the C version of WebP and the program that the tests compare the module with.
#
# Usage: webp/reference.sh OUTPUT_DIR
#
# OUTPUT_DIR receives bin/oracle.
set -euo pipefail

readonly WEBP_COMMIT=4fa21912338357f89e4fd51cf2368325b59e9bd9 # Version 1.6.0
readonly WEBP_URL=https://github.com/webmproject/libwebp
# -ffp-contract=off prevents fused operations, which give different results on ARM. HAVE_CONFIG_H with an empty
# config.h selects the plain C code, because the vector code is different on each processor. NDEBUG
# removes the assertions, which damaged files can break.
readonly FLAGS=(-O2 -DNDEBUG -ffp-contract=off -DHAVE_CONFIG_H)

output=${1:?usage: reference.sh OUTPUT_DIR}
output=$(cd "$output" && pwd)
source=$(cd "$(dirname "$0")" && pwd)/reference
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The commit identifies the contents, thus a checksum is not necessary.
git init --quiet "$work/webp"
for attempt in 1 2 3; do
    git -C "$work/webp" fetch --quiet --depth 1 "$WEBP_URL" "$WEBP_COMMIT" && break
    sleep $((5 * attempt))
done
git -C "$work/webp" checkout --quiet "$WEBP_COMMIT"
: > "$work/webp/src/webp/config.h"

mkdir -p "$output/bin" "$work/objects"
cd "$work/objects"
printf '%s\n' "$work"/webp/src/{dec,demux,dsp,enc,mux,utils}/*.c "$work"/webp/sharpyuv/*.c |
    xargs -P "$(nproc)" -n 8 cc "${FLAGS[@]}" -I"$work/webp" -I"$work/webp/src" -c
cc "${FLAGS[@]}" -I"$work/webp" -I"$work/webp/src" "$source/oracle.c" ./*.o -lm -o "$output/bin/oracle"
