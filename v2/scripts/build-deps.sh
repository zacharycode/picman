#!/usr/bin/env bash
# Fetches and builds Picman's codec libraries from pinned upstream sources as
# static libraries (arm64, macOS 13+), into build/deps/<name>/install.
# scripts/build-codecs.sh links them into the small libpicman_* dylibs.
#
#   libjpeg-turbo  JPEG decoding (SIMD), thumbnails and originals
#   jpegli         JPEG encoding (Google, perceptual / adaptive quantisation)
#   libjxl         JPEG XL encode/decode, lossless JPEG transcode, colour (skcms)
#   libwebp        WebP lossless encoding (screenshots and graphics)
#
# Needs: git, cmake, ninja, clang. Re-running only builds what is missing.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
DEPS="${PICMAN_DEPS_DIR:-$ROOT_DIR/build/deps}"
mkdir -p "$DEPS"
# A go.mod keeps the fetched sources (some ship .go files) out of Picman's module.
[ -f "$DEPS/go.mod" ] || printf 'module picman-deps\n' > "$DEPS/go.mod"

TURBO_TAG=3.2.2
JPEGLI_REV=c7d342c25d3587ac0110c915989ad94f414b6c8d
JXL_TAG=v0.13.0
WEBP_TAG=v1.6.0

export MACOSX_DEPLOYMENT_TARGET=13.0
COMMON=(-G Ninja -DCMAKE_BUILD_TYPE=Release -DCMAKE_OSX_ARCHITECTURES=arm64
  -DCMAKE_OSX_DEPLOYMENT_TARGET=13.0 -DBUILD_SHARED_LIBS=OFF -DBUILD_TESTING=OFF
  -DCMAKE_POSITION_INDEPENDENT_CODE=ON)

# fetch NAME URL REF: shallow clone at a tag or commit, with submodules.
fetch() {
  local dir="$DEPS/$1/src"
  [ -d "$dir/.git" ] && return
  mkdir -p "$dir"
  git -C "$dir" init -q
  git -C "$dir" remote add origin "$2"
  git -C "$dir" fetch -q --depth 1 origin "$3"
  git -C "$dir" checkout -q FETCH_HEAD
  git -C "$dir" submodule update -q --init --recursive --depth 1
}

# build NAME CMAKE_ARGS...: configure, build and install once.
build() {
  local name="$1"; shift
  [ -f "$DEPS/$name/install/.done" ] && return
  cmake -S "$DEPS/$name/src" -B "$DEPS/$name/build" "${COMMON[@]}" \
    -DCMAKE_INSTALL_PREFIX="$DEPS/$name/install" "$@" >/dev/null
  ninja -C "$DEPS/$name/build" install >/dev/null
  touch "$DEPS/$name/install/.done"
}

fetch libjpeg-turbo https://github.com/libjpeg-turbo/libjpeg-turbo.git "$TURBO_TAG"
build libjpeg-turbo -DENABLE_SHARED=OFF -DENABLE_STATIC=ON -DWITH_TURBOJPEG=ON -DWITH_TOOLS=OFF

fetch jpegli https://github.com/google/jpegli.git "$JPEGLI_REV"
build jpegli -DJPEGLI_ENABLE_TOOLS=OFF -DJPEGXL_ENABLE_TOOLS=OFF -DJPEGXL_ENABLE_BENCHMARK=OFF \
  -DJPEGXL_ENABLE_DOXYGEN=OFF -DJPEGXL_ENABLE_MANPAGES=OFF
# jpegli's static archive is neither built by default nor installed.
ninja -C "$DEPS/jpegli/build" jpegli-static >/dev/null
mkdir -p "$DEPS/jpegli/install/lib" "$DEPS/jpegli/install/include"
cp "$DEPS/jpegli/build/lib/libjpegli-static.a" "$DEPS/jpegli/install/lib/"
cp "$DEPS"/jpegli/build/lib/include/jpegli/*.h "$DEPS/jpegli/install/include/"

fetch libjxl https://github.com/libjxl/libjxl.git "$JXL_TAG"
build libjxl -DJPEGXL_ENABLE_TOOLS=OFF -DJPEGXL_ENABLE_BENCHMARK=OFF -DJPEGXL_ENABLE_EXAMPLES=OFF \
  -DJPEGXL_ENABLE_DOXYGEN=OFF -DJPEGXL_ENABLE_MANPAGES=OFF -DJPEGXL_ENABLE_JNI=OFF \
  -DJPEGXL_ENABLE_SJPEG=OFF -DJPEGXL_ENABLE_OPENEXR=OFF -DJPEGXL_ENABLE_JPEGLI=OFF \
  -DJPEGXL_ENABLE_SKCMS=ON -DJPEGXL_BUNDLE_SKCMS=ON -DJPEGXL_ENABLE_PLUGINS=OFF \
  -DJPEGXL_FORCE_SYSTEM_BROTLI=OFF -DJPEGXL_FORCE_SYSTEM_HWY=OFF -DJPEGXL_STATIC=OFF

fetch libwebp https://github.com/webmproject/libwebp.git "$WEBP_TAG"
build libwebp -DWEBP_BUILD_ANIM_UTILS=OFF -DWEBP_BUILD_CWEBP=OFF -DWEBP_BUILD_DWEBP=OFF \
  -DWEBP_BUILD_GIF2WEBP=OFF -DWEBP_BUILD_IMG2WEBP=OFF -DWEBP_BUILD_VWEBP=OFF \
  -DWEBP_BUILD_WEBPINFO=OFF -DWEBP_BUILD_WEBPMUX=OFF -DWEBP_BUILD_EXTRAS=OFF -DWEBP_BUILD_LIBWEBPMUX=ON

echo "$DEPS"
