#!/usr/bin/env bash
# Build the C version of libjpeg-turbo and the program that the tests compare the module with.
#
# Usage: jpeg/reference.sh OUTPUT_DIR
#
# OUTPUT_DIR receives bin/reference.
set -euo pipefail

readonly VERSION=3.2.2
readonly URL=https://github.com/libjpeg-turbo/libjpeg-turbo/releases/download/$VERSION/libjpeg-turbo-$VERSION.tar.gz
readonly SHA256=6d47c2b56790451c118a7a5d6a905c7a0f0ca51ba7adeaf5321f576d95ed385a

output=${1:?usage: reference.sh OUTPUT_DIR}
output=$(cd "$output" && pwd)
source=$(cd "$(dirname "$0")" && pwd)/reference
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

curl --fail --silent --show-error --location --retry 3 --output "$work/jpeg.tar.gz" "$URL"
echo "$SHA256  $work/jpeg.tar.gz" | sha256sum --check --quiet
mkdir "$work/jpeg"
tar -xzf "$work/jpeg.tar.gz" -C "$work/jpeg" --strip-components=1

# -ffp-contract=off prevents fused operations, which give different results on ARM. WITH_SIMD=0 selects the plain C
# code, because the vector code is different on each processor for damaged files.
readonly FLAGS=-ffp-contract=off
cmake -S "$work/jpeg" -B "$work/build" -DCMAKE_BUILD_TYPE=Release -DCMAKE_C_FLAGS="$FLAGS" \
    -DCMAKE_INSTALL_PREFIX="$work/install" -DENABLE_SHARED=0 -DWITH_SIMD=0 -DWITH_TURBOJPEG=0 > /dev/null
cmake --build "$work/build" --target jpeg-static --parallel "$(nproc)" > /dev/null

mkdir -p "$output/bin"
cc -O2 $FLAGS -I"$work/build" -I"$work/jpeg/src" "$source/reference.c" "$work/build/libjpeg.a" -lm \
    -o "$output/bin/reference"
