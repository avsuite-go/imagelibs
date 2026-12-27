#!/usr/bin/env bash
# Build the C version of FreeType and the programs that the tests compare the module with.
#
# Usage: freetype/reference.sh OUTPUT_DIR
#
# OUTPUT_DIR receives:
#   bin/oracle  opens fonts and draws glyphs with the C library
#   bin/tables  writes the tables of the C library as Go files
#   fonts       fonts for the comparison
set -euo pipefail

readonly VERSION=2.14.3
# -ffp-contract=off prevents fused operations, which give different results on ARM.
readonly FLAGS="-O2 -DNDEBUG -ffp-contract=off -fsigned-char"

output=${1:?usage: reference.sh OUTPUT_DIR}
output=$(cd "$output" && pwd)
source=$(cd "$(dirname "$0")" && pwd)/reference
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Download a file and check it.
#
# Parameters:
#   $1: the name of the file in the working directory.
#   $2: the SHA-256 checksum.
#   $3...: the addresses. The next one is for a failure of the previous one.
download() {
    local file=$work/$1 checksum=$2 url
    shift 2
    for url in "$@"; do
        if curl --fail --silent --show-error --location --retry 5 --output "$file" "$url" &&
            echo "$checksum  $file" | sha256sum --check --quiet; then
            return
        fi
    done
    return 1
}

download source.tar.xz 36bc4f1cc413335368ee656c42afca65c5a3987e8768cc28cf11ba775e785a5f \
    "https://download.savannah.gnu.org/releases/freetype/freetype-$VERSION.tar.xz" \
    "https://downloads.sourceforge.net/project/freetype/freetype2/$VERSION/freetype-$VERSION.tar.xz"
download dejavu.tar.bz2 fa9ca4d13871dd122f61258a80d01751d603b4d3ee14095d65453b4e846e17d7 \
    https://github.com/dejavu-fonts/dejavu-fonts/releases/download/version_2_37/dejavu-fonts-ttf-2.37.tar.bz2
download bitstream.tar.xz de2f238b4cd72db4228a0ba67829d76a2b7c039e22993d66a722ee385248c628 \
    https://www.x.org/releases/individual/font/font-bitstream-type1-1.0.4.tar.xz \
    https://xorg.freedesktop.org/archive/individual/font/font-bitstream-type1-1.0.4.tar.xz
readonly SOURCE_SANS=https://github.com/adobe-fonts/source-sans/releases/download/3.052R
download variable.zip d8e2ac355e06e6a0f0e0a0b1ac0c2451afa707584d7bb9d6b11ef9e4b749904c \
    $SOURCE_SANS/VF-source-sans-3.052R.zip
download static.zip a4ebbdea20b08ccbd7bf3665a9462454eefdd01d9a6307129d3b3d4672981074 \
    $SOURCE_SANS/OTF-source-sans-3.052R.zip

mkdir -p "$output/bin" "$output/fonts" "$work/source" "$work/fonts"
tar -xJf "$work/source.tar.xz" -C "$work/source" --strip-components 1
tar -xjf "$work/dejavu.tar.bz2" -C "$work/fonts"
tar -xJf "$work/bitstream.tar.xz" -C "$work/fonts"
unzip -q "$work/variable.zip" -d "$work/fonts"
unzip -q "$work/static.zip" -d "$work/fonts"
for name in DejaVuSans.ttf DejaVuSerif-Bold.ttf DejaVuSansMono-Oblique.ttf SourceSans3-Regular.otf \
    'SourceSans3VF-Upright.?tf' '*.pfb' '*.afm'; do
    find "$work/fonts" -name "$name" -exec cp {} "$output/fonts" \;
done

cd "$work/source"
{
    ./configure --prefix="$work/install" --disable-shared --with-zlib=yes --with-bzip2=no --with-png=no \
        --with-harfbuzz=no --with-brotli=no CFLAGS="$FLAGS"
    make -j"$(nproc)"
    make install
} > "$work/log" 2>&1 || { tail -50 "$work/log" >&2; exit 1; }

cc $FLAGS -Wall -I"$work/install/include/freetype2" "$source/oracle.c" "$work/install/lib/libfreetype.a" -lz -lm \
    -o "$output/bin/oracle"
cc $FLAGS -w -I"$work/source/include" -I"$work/source/src/autofit" "$source/tables.c" \
    "$work/install/lib/libfreetype.a" -lz -lm -o "$output/bin/tables"
