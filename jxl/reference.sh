#!/usr/bin/env bash
# Build libjxl and the program jxlref, which the comparison tests run.
#
# Usage: jxl/reference.sh DIRECTORY
#
# The argument is the directory where the script installs jxlref.
set -euo pipefail
output=$(realpath "$1")
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Download an archive from GitHub, check it and extract it.
#
# Arguments: the repository, the tag or commit, the SHA-256 checksum, the directory for the files.
fetch() {
    local archive="$work/$(basename "$4").tar.gz"
    curl --fail --silent --show-error --location --retry 5 --output "$archive" "https://github.com/$1/archive/$2.tar.gz"
    echo "$3  $archive" | sha256sum --check --quiet
    mkdir -p "$4"
    tar --extract --gzip --file "$archive" --directory "$4" --strip-components 1
}

source="$work/libjxl"
# The commits of the libraries are those in the file deps.sh of libjxl.
fetch libjxl/libjxl refs/tags/v0.13.0 \
    24d18c9af2d1f5a17730b3f8d3f70a5c16e5ac303f5d9d5fe9dc00cf7ca82af2 "$source"
fetch google/brotli db24a98aed38a16de78cc05ca15cdd8dc2a0d92d \
    113b9685dfc14dd2f3360d077283266eec2fbdfb0fe3e5600f11be151da0d68e "$source/third_party/brotli"
fetch google/highway 457c891775a7397bdb0376bb1031e6e027af1c48 \
    5124b0501c98d9930dbb065bfa1a5bbbd59ce0f12facb7e1e33aaef01a5f1f1a "$source/third_party/highway"
fetch google/skcms 96d9171c94b937a1b5f0293de7309ac16311b722 \
    9bb4b5bba0b7c04f6c2bce9ff713d61e23c9a20c4945161ae16290498ad74627 "$source/third_party/skcms"

flags="-ffp-contract=off"
cmake -S "$source" -B "$work/build" -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF -DBUILD_TESTING=OFF \
    -DCMAKE_C_COMPILER="${CC:-clang}" -DCMAKE_CXX_COMPILER="${CXX:-clang++}" \
    -DCMAKE_C_FLAGS="$flags" -DCMAKE_CXX_FLAGS="$flags" \
    -DJPEGXL_ENABLE_TOOLS=OFF -DJPEGXL_ENABLE_BENCHMARK=OFF -DJPEGXL_ENABLE_EXAMPLES=OFF \
    -DJPEGXL_ENABLE_DOXYGEN=OFF -DJPEGXL_ENABLE_MANPAGES=OFF -DJPEGXL_ENABLE_JNI=OFF \
    -DJPEGXL_ENABLE_SJPEG=OFF -DJPEGXL_ENABLE_OPENEXR=OFF > "$work/cmake.log" || { cat "$work/cmake.log"; exit 1; }
cmake --build "$work/build" --parallel "$(nproc)" --target jxl jxl_cms jxl_threads > "$work/build.log" ||
    { tail -n 100 "$work/build.log"; exit 1; }

"${CC:-clang}" -O2 -Wall -Werror -I "$work/build/lib/include" -I "$source/lib/include" -c "$here/reference/jxlref.c" -o "$work/jxlref.o"
"${CXX:-clang++}" "$work/jxlref.o" -o "$output/jxlref" \
    "$work"/build/lib/lib{jxl_threads,jxl,jxl_cms}.a \
    "$work"/build/third_party/brotli/libbrotli{enc,dec,common}.a "$work/build/third_party/highway/libhwy.a" \
    -lpthread -lm
cp "$source/LICENSE" "$output/LICENSE"
