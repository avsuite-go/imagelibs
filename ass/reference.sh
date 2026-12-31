#!/usr/bin/env bash
# Build the C version of libass and the programs that the tests compare the module with.
#
# Usage: ass/reference.sh OUTPUT_DIR
#
# OUTPUT_DIR receives:
#   bin/oracle  draws subtitles with libass
#   bin/breaks  finds line breaks with libunibreak
set -euo pipefail

readonly ASS=0.17.5 FREETYPE=2.14.3 FRIBIDI=1.0.16 HARFBUZZ=12.3.2 UNIBREAK=6.1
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
        if curl --fail --silent --show-error --location --retry 5 --output "$work/$name.tar" "$url" &&
            echo "$checksum  $work/$name.tar" | sha256sum --check --quiet; then
            tar -xf "$work/$name.tar" -C "$work/$name" --strip-components 1
            return
        fi
    done
    return 1
}

# Build and install a library that has a configure script.
#
# Parameters:
#   $1: the name of the directory with the source, in the working directory.
#   $2: the subdirectory that has the library.
#   $3...: the options for the configure script.
build() {
    local name=$1 part=$2
    shift 2
    cd "$work/$name"
    {
        ./configure --prefix="$work/install" --disable-shared --enable-static CFLAGS="$FLAGS" "$@"
        make -C "$part" -j2
        make -C "$part" install
    } > "$work/$name.log" 2>&1 || { tail -50 "$work/$name.log" >&2; return 1; }
}

download freetype 36bc4f1cc413335368ee656c42afca65c5a3987e8768cc28cf11ba775e785a5f \
    "https://download.savannah.gnu.org/releases/freetype/freetype-$FREETYPE.tar.xz" \
    "https://downloads.sourceforge.net/project/freetype/freetype2/$FREETYPE/freetype-$FREETYPE.tar.xz"
download harfbuzz 6f6db164359a2da5a84ef826615b448b33e6306067ad829d85d5b0bf936f1bb8 \
    "https://github.com/harfbuzz/harfbuzz/releases/download/$HARFBUZZ/harfbuzz-$HARFBUZZ.tar.xz" \
    "https://deb.debian.org/debian/pool/main/h/harfbuzz/harfbuzz_$HARFBUZZ.orig.tar.xz"
download fribidi 1b1cde5b235d40479e91be2f0e88a309e3214c8ab470ec8a2744d82a5a9ea05c \
    "https://github.com/fribidi/fribidi/releases/download/v$FRIBIDI/fribidi-$FRIBIDI.tar.xz" \
    "https://deb.debian.org/debian/pool/main/f/fribidi/fribidi_$FRIBIDI.orig.tar.xz"
download unibreak cc4de0099cf7ff05005ceabff4afed4c582a736abc38033e70fdac86335ce93f \
    "https://github.com/adah1972/libunibreak/releases/download/libunibreak_${UNIBREAK/./_}/libunibreak-$UNIBREAK.tar.gz"
download ass 2dca25c0e0c837ddf00b52011b3f82cac1e4ddd3ad018227806b0c2288864acc \
    "https://github.com/libass/libass/releases/download/$ASS/libass-$ASS.tar.xz"

# The libraries do not depend on each other, thus they have their own processes. The compilation of HarfBuzz is slow.
processes=()
(build freetype . --with-zlib=no --with-bzip2=no --with-png=no --with-harfbuzz=no --with-brotli=no) &
processes+=($!)
(build fribidi lib) &
processes+=($!)
(build unibreak .) &
processes+=($!)
mkdir -p "$work/install/lib" "$work/install/include/harfbuzz"
cp "$work"/harfbuzz/src/*.h "$work/install/include/harfbuzz"
c++ -std=c++11 $FLAGS -DHB_NO_MT -fno-exceptions -fno-rtti -c "$work/harfbuzz/src/harfbuzz.cc" -o "$work/harfbuzz.o"
ar rcs "$work/install/lib/libharfbuzz.a" "$work/harfbuzz.o"
for process in "${processes[@]}"; do
    wait "$process"
done

# The variables replace pkg-config, which is not necessary for these libraries.
include=$work/install/include
libraries="-L$work/install/lib"
export FREETYPE_CFLAGS="-I$include/freetype2" FREETYPE_LIBS="$libraries -lfreetype" \
    FRIBIDI_CFLAGS="-I$include/fribidi" FRIBIDI_LIBS="$libraries -lfribidi" \
    HARFBUZZ_CFLAGS="-I$include/harfbuzz" HARFBUZZ_LIBS="$libraries -lharfbuzz -lm" \
    LIBUNIBREAK_CFLAGS="-I$include" LIBUNIBREAK_LIBS="$libraries -lunibreak"
build ass . --disable-asm --disable-fontconfig --disable-require-system-font-provider --enable-libunibreak

mkdir -p "$output/bin"
cc $FLAGS -Wall -I"$include" "$source/oracle.c" "$libraries" -lass -lfreetype -lfribidi -lharfbuzz -lunibreak -lm \
    -o "$output/bin/oracle"
cc $FLAGS -Wall -I"$include" "$source/breaks.c" "$libraries" -lunibreak -o "$output/bin/breaks"
