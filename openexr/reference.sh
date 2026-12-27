#!/usr/bin/env bash
# Build the C and C++ version of OpenEXR and the program that the tests compare the module with.
#
# Usage: openexr/reference.sh OUTPUT_DIR
#
# OUTPUT_DIR receives bin/oracle, which reads and writes files with the C library.
set -euo pipefail

readonly VERSION=3.5.5
readonly CHECKSUM=c31d62f76cec06f738d4521f4062b51977e3cf6fb2644a1d505de3d291d78e2d
readonly URL=https://github.com/AcademySoftwareFoundation/openexr/archive/refs/tags/v$VERSION.tar.gz
# OpenEXR needs the library Imath, which has the type half.
readonly IMATH_VERSION=3.2.3
readonly IMATH_CHECKSUM=e10c12b3f21f45bf08e09d4215d9c7691368d747beebd840de0b6fefed2df9f8
readonly IMATH_URL=https://github.com/AcademySoftwareFoundation/Imath/archive/refs/tags/v$IMATH_VERSION.tar.gz
# -ffp-contract=off prevents fused operations, which give different results on ARM.
readonly FLAGS="-O2 -DNDEBUG -ffp-contract=off -fsigned-char"

output=${1:?usage: reference.sh OUTPUT_DIR}
output=$(cd "$output" && pwd)
source=$(cd "$(dirname "$0")" && pwd)/reference
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# build downloads a library and installs it.
#
# Parameters: the name, the checksum, the address, and more options for cmake.
build() {
    local name=$1 checksum=$2 url=$3
    shift 3
    curl --fail --silent --show-error --location --retry 5 --output "$work/$name.tar.gz" "$url"
    echo "$checksum  $work/$name.tar.gz" | sha256sum --check --quiet
    mkdir "$work/$name"
    tar -xzf "$work/$name.tar.gz" -C "$work/$name" --strip-components 1
    cmake -S "$work/$name" -B "$work/$name-build" -DCMAKE_BUILD_TYPE=None -DBUILD_SHARED_LIBS=OFF -DBUILD_TESTING=OFF \
        -DCMAKE_C_FLAGS="$FLAGS" -DCMAKE_CXX_FLAGS="$FLAGS" -DCMAKE_PREFIX_PATH="$work/install" \
        -DCMAKE_INSTALL_PREFIX="$work/install" -DCMAKE_INSTALL_LIBDIR=lib "$@" > "$work/log"
    cmake --build "$work/$name-build" --parallel "$(nproc)" --target install >> "$work/log"
}

build imath "$IMATH_CHECKSUM" "$IMATH_URL"
# The copies of the other libraries in OpenEXR make sure that the result does not depend on the installed packages.
build openexr "$CHECKSUM" "$URL" -DOPENEXR_BUILD_TOOLS=OFF -DOPENEXR_BUILD_EXAMPLES=OFF -DOPENEXR_INSTALL_TOOLS=OFF \
    -DOPENEXR_FORCE_INTERNAL_DEFLATE=ON -DOPENEXR_FORCE_INTERNAL_OPENJPH=ON -DOPENEXR_FORCE_INTERNAL_ZSTD=ON

mkdir -p "$output/bin"
# A linker group is necessary because the libraries use each other.
c++ -std=c++17 $FLAGS -Wall -I"$work/install/include" -I"$work/install/include/OpenEXR" -I"$work/install/include/Imath" \
    "$source/oracle.cpp" -Wl,--start-group "$work"/install/lib/*.a -Wl,--end-group -lm -lpthread -o "$output/bin/oracle"
