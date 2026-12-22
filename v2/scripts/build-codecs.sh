#!/usr/bin/env bash
# Builds Picman's native codec libraries into build/codecs (or $1) from the
# pinned static libraries of scripts/build-deps.sh:
#   libpicman_jpegdec.dylib  libjpeg-turbo  JPEG decoding (thumbnails, originals)
#   libpicman_jxl.dylib      libjxl         JPEG XL encode/decode/transcode
#   libpicman_webp.dylib     libwebp        WebP encoding (lossless screenshots)
#   libpicman_jpegli.dylib   jpegli         JPEG encoding (export / sharing)
# Each statically links its library and exports only picman_* symbols, so the
# two libjpeg implementations never clash. Picman loads them with purego from
# Contents/Frameworks; without them it falls back to ImageIO where it can.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
OUT="${1:-$ROOT_DIR/build/codecs}"
DEPS="$("$ROOT_DIR/scripts/build-deps.sh")"
mkdir -p "$OUT"
N="$ROOT_DIR/native"
FLAGS=(-O2 -arch arm64 -mmacosx-version-min=13.0 -fvisibility=hidden -dynamiclib -Wall
  -Wl,-exported_symbol,_picman_* -Wl,-dead_strip)
link() { # NAME SOURCE INCLUDES... -- LIBS...
  local name="$1" src="$2"; shift 2
  local cc=clang; [[ "$src" == *.cc ]] && cc="clang++ -std=c++17"
  $cc "${FLAGS[@]}" "$@" -install_name "@rpath/lib$name.dylib" -o "$OUT/lib$name.dylib" "$src" 2>&1 \
    | grep -v "was built for newer" || true
  test -f "$OUT/lib$name.dylib"
}
T="$DEPS/libjpeg-turbo/install" J="$DEPS/libjxl/install" W="$DEPS/libwebp/install" L="$DEPS/jpegli"
link picman_jpegdec "$N/jpegdec.c" -I"$T/include" "$T/lib/libturbojpeg.a"
link picman_jxl "$N/jxl.c" -I"$J/include" "$J/lib/libjxl.a" "$J/lib/libjxl_cms.a" "$J/lib/libjxl_threads.a" \
  "$J/lib/libhwy.a" "$J/lib/libbrotlienc.a" "$J/lib/libbrotlidec.a" "$J/lib/libbrotlicommon.a" -lc++
link picman_webp "$N/webp.c" -I"$W/include" "$W/lib/libwebpmux.a" "$W/lib/libwebp.a" "$W/lib/libsharpyuv.a"
link picman_jpegli "$N/jpegli.cc" -I"$L/src" -I"$L/src/lib" -I"$L/build/lib/include" -I"$L/build/lib/include/jpegli" \
  "$L/install/lib/libjpegli-static.a" "$L/install/lib/libhwy.a" -lc++
# Licence and patent-grant texts travel with the binaries (BSD-style, MIT
# and Apache-2.0; libjxl, libwebp and jpegli add royalty-free patent grants).
cp "$T/../src/LICENSE.md" "$OUT/libjpeg-turbo.LICENSE.md"
cp "$T/../src/README.ijg" "$OUT/libjpeg-turbo.README.ijg"
cp "$J/../src/LICENSE" "$OUT/libjxl.LICENSE"
cp "$W/../src/COPYING" "$OUT/libwebp.COPYING"
cp "$L/src/LICENSE" "$OUT/jpegli.LICENSE"
cp "$J/../src/PATENTS" "$OUT/libjxl.PATENTS"
cp "$W/../src/PATENTS" "$OUT/libwebp.PATENTS"
cp "$L/src/PATENTS" "$OUT/jpegli.PATENTS"
TP="$J/../src/third_party"
cp "$TP/brotli/LICENSE" "$OUT/brotli.LICENSE"
cp "$TP/highway/LICENSE" "$OUT/highway.LICENSE"
cp "$TP/highway/LICENSE-BSD3" "$OUT/highway.LICENSE-BSD3"
cp "$TP/skcms/LICENSE" "$OUT/skcms.LICENSE"
echo "$OUT"
