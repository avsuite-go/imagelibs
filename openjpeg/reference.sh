#!/usr/bin/env bash
# Build the C version of OpenJPEG and the program that the tests compare the module with.
#
# Usage: openjpeg/reference.sh OUTPUT_DIR
#
# OUTPUT_DIR receives bin/oracle, which encodes and decodes pictures with the C library.
set -euo pipefail

readonly VERSION=2.5.4
readonly CHECKSUM=a695fbe19c0165f295a8531b1e4e855cd94d0875d2f88ec4b61080677e27188a
readonly URL=https://github.com/uclouvain/openjpeg/archive/refs/tags/v$VERSION.tar.gz
# -ffp-contract=off prevents fused operations, which give different results on ARM. The type "Release" of the C library
# is not used because it has the option -ffast-math. Then the compiler changes the order of floating-point operations.
# -fsigned-char is necessary on ARM, where the type char has no sign. Without it, the C encoder reads negative samples
# of 8 bits or less incorrectly if the picture has tiles.
readonly FLAGS="-O2 -DNDEBUG -ffp-contract=off -fsigned-char"

output=${1:?usage: reference.sh OUTPUT_DIR}
output=$(cd "$output" && pwd)
source=$(cd "$(dirname "$0")" && pwd)/reference
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

curl --fail --silent --show-error --location --retry 5 --output "$work/source.tar.gz" "$URL"
echo "$CHECKSUM  $work/source.tar.gz" | sha256sum --check --quiet
mkdir "$work/source"
tar -xzf "$work/source.tar.gz" -C "$work/source" --strip-components 1

cmake -S "$work/source" -B "$work/build" -DCMAKE_BUILD_TYPE=None -DBUILD_SHARED_LIBS=OFF -DBUILD_CODEC=OFF \
    -DCMAKE_C_FLAGS="$FLAGS" -DCMAKE_INSTALL_PREFIX="$work/install" -DCMAKE_INSTALL_LIBDIR=lib > "$work/log"
cmake --build "$work/build" --parallel "$(nproc)" --target install >> "$work/log"

mkdir -p "$output/bin"
cc $FLAGS -Wall -I"$work/install/include/openjpeg-${VERSION%.*}" "$source/oracle.c" \
    "$work/install/lib/libopenjp2.a" -lm -lpthread -o "$output/bin/oracle"
