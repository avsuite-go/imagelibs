#!/usr/bin/env bash
# Build the C version of Little CMS and the two programs that the tests compare the module with.
#
# Usage: lcms/reference.sh OUTPUT_DIR
#
# OUTPUT_DIR receives bin/oracle, which runs single functions, and bin/sweep, which runs many color transforms.
#
# The C math libraries round some results of pow, exp and log differently, so the results of Little CMS depend on the
# computer. The build uses these functions from Arm Optimized Routines, which the module has a port of.
set -euo pipefail

readonly LCMS_COMMIT=7717fce0d85447ef3b2df0cca2e99207c15eeecd # Version 2.20
readonly LCMS_URL=https://github.com/mm2/Little-CMS
readonly ROUTINES_COMMIT=864fb5e16e6fea44e74fd0f05bcd334e5d38c7ed # Version 24.01
readonly ROUTINES_URL=https://github.com/ARM-software/optimized-routines
# -ffp-contract=off prevents fused operations, which give different results on ARM. -fno-builtin makes the compiler
# call the math functions also for constant arguments.
readonly FLAGS=(-O2 -ffp-contract=off -fno-builtin-pow -fno-builtin-exp -fno-builtin-log)

output=${1:?usage: reference.sh OUTPUT_DIR}
output=$(cd "$output" && pwd)
source=$(cd "$(dirname "$0")" && pwd)/reference
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Get one commit. The commit identifies the contents, thus a checksum is not necessary.
#
# Arguments: the URL, the commit and the directory.
fetch() {
    git init --quiet "$3"
    for attempt in 1 2 3; do
        git -C "$3" fetch --quiet --depth 1 "$1" "$2" && break
        sleep $((5 * attempt))
    done
    git -C "$3" checkout --quiet "$2"
}

fetch "$LCMS_URL" "$LCMS_COMMIT" "$work/lcms"
fetch "$ROUTINES_URL" "$ROUTINES_COMMIT" "$work/routines"

mkdir -p "$output/bin" "$work/objects"
cd "$work/objects"
# HAVE_FAST_FMA=0 and HAVE_FAST_ROUND=0 select the same code on all processors.
math=()
for name in pow exp log pow_log_data exp_data log_data math_err; do
    math+=("$work/routines/math/$name.c")
done
cc "${FLAGS[@]}" -DHAVE_FAST_FMA=0 -DHAVE_FAST_ROUND=0 -DUSE_GLIBC_ABI=0 -I"$work/routines/math/include" -c "${math[@]}"
# The directory "plugins" has a different licence. The build does not use it.
printf '%s\n' "$work"/lcms/src/*.c | xargs -P "$(nproc)" -I{} cc "${FLAGS[@]}" -I"$work/lcms/include" -c {}
for program in oracle sweep; do
    cc "${FLAGS[@]}" -I"$work/lcms/include" -I"$work/lcms/src" "$source/$program.c" ./*.o -lm -o "$output/bin/$program"
done
