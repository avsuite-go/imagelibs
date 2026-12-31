#!/usr/bin/env bash
# Build the C versions of HarfBuzz and FriBidi and the programs that the tests compare the module with.
#
# Usage: harfbuzz/reference.sh OUTPUT_DIR
#
# OUTPUT_DIR receives:
#   bin/oracle  shapes text with HarfBuzz
#   bin/bidi    puts text in the visual order with FriBidi
#   data        fonts and texts from the tests of HarfBuzz
set -euo pipefail

readonly HARFBUZZ=12.3.2 FRIBIDI=1.0.16
# -ffp-contract=off prevents fused operations, which give different results on ARM.
readonly FLAGS="-O2 -DNDEBUG -ffp-contract=off -fsigned-char"

output=${1:?usage: reference.sh OUTPUT_DIR}
output=$(cd "$output" && pwd)
source=$(cd "$(dirname "$0")" && pwd)/reference
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Download a source archive, check it and extract it.
#
# Parameters:
#   $1: the name of the directory for the source, in the working directory.
#   $2: the SHA-256 checksum.
#   $3...: the addresses. The next one is for a failure of the previous one.
download() {
    local name=$1 checksum=$2 url
    shift 2
    mkdir -p "$work/$name"
    for url in "$@"; do
        if curl --fail --silent --show-error --location --retry 5 --output "$work/$name.tar.xz" "$url" &&
            echo "$checksum  $work/$name.tar.xz" | sha256sum --check --quiet; then
            tar -xJf "$work/$name.tar.xz" -C "$work/$name" --strip-components 1
            return
        fi
    done
    return 1
}

download harfbuzz 6f6db164359a2da5a84ef826615b448b33e6306067ad829d85d5b0bf936f1bb8 \
    "https://github.com/harfbuzz/harfbuzz/releases/download/$HARFBUZZ/harfbuzz-$HARFBUZZ.tar.xz" \
    "https://deb.debian.org/debian/pool/main/h/harfbuzz/harfbuzz_$HARFBUZZ.orig.tar.xz"
download fribidi 1b1cde5b235d40479e91be2f0e88a309e3214c8ab470ec8a2744d82a5a9ea05c \
    "https://github.com/fribidi/fribidi/releases/download/v$FRIBIDI/fribidi-$FRIBIDI.tar.xz" \
    "https://deb.debian.org/debian/pool/main/f/fribidi/fribidi_$FRIBIDI.orig.tar.xz"

mkdir -p "$output/bin" "$output/data"
for group in aots in-house text-rendering-tests; do
    mkdir "$output/data/$group"
    cp -R "$work/harfbuzz/test/shape/data/$group/"{fonts,tests} "$output/data/$group"
done

# The compilation of HarfBuzz is slow, thus FriBidi has its own process.
(
    cd "$work/fribidi"
    ./configure --prefix="$work/install" --disable-shared --enable-static CFLAGS="$FLAGS"
    make -C lib -j2
    make -C lib install
) > "$work/log" 2>&1 &
c++ -std=c++11 $FLAGS -DHB_NO_MT -fno-exceptions -fno-rtti -c "$work/harfbuzz/src/harfbuzz.cc" -o "$work/harfbuzz.o"
wait $! || { tail -50 "$work/log" >&2; exit 1; }

cc $FLAGS -Wall -I"$work/harfbuzz/src" "$source/oracle.c" "$work/harfbuzz.o" -lm -o "$output/bin/oracle"
cc $FLAGS -Wall -I"$work/install/include/fribidi" "$source/bidi.c" "$work/install/lib/libfribidi.a" -o "$output/bin/bidi"
