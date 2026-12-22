#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
REPO_ROOT="$(cd "$ROOT_DIR/.." && pwd)"
mkdir -p "$ROOT_DIR/build"
BUILD_DIR="$(mktemp -d "$ROOT_DIR/build/native.XXXXXXXX")"
APP_DIR="$BUILD_DIR/Picman.app"
BIN_PATH="$APP_DIR/Contents/MacOS/Picman"
RES_DIR="$APP_DIR/Contents/Resources"
DMG_STAGE="$BUILD_DIR/dmg-stage"
# VERSION is the one place the version lives. The build number is the commit
# count, so every build from a newer commit sorts after the ones before it.
VERSION="$(tr -d '[:space:]' < "$ROOT_DIR/VERSION")"
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "VERSION must look like 2.1.0, got '$VERSION'" >&2; exit 1; }
BUILD_NUMBER="$(git -C "$ROOT_DIR" rev-list --count HEAD)"
COMMIT="$(git -C "$ROOT_DIR" rev-parse --short HEAD)"
if [[ -n "$(git -C "$ROOT_DIR" status --porcelain -- .)" ]]; then
  COMMIT="$COMMIT-dirty"
fi
DMG_PATH="$BUILD_DIR/Picman-$VERSION-arm64.dmg"

# Only the temporary staging folder from this build is disposable.
trap 'python3 -c "import shutil,sys; shutil.rmtree(sys.argv[1],ignore_errors=True)" "$DMG_STAGE"' EXIT
mkdir -p "$APP_DIR/Contents/MacOS" "$RES_DIR" "$DMG_STAGE"

LDFLAGS="-s -w -X github.com/egoist/mygo.production=1 -X picman.Build=$BUILD_NUMBER -X picman.Commit=$COMMIT"

if [[ -n "${PICMAN_UPDATE_FEED:-}" || -n "${PICMAN_UPDATE_KEY:-}" ]]; then
  : "${PICMAN_UPDATE_FEED:?Missing update feed URL}" "${PICMAN_UPDATE_KEY:?Missing update verification key}"
  LDFLAGS="$LDFLAGS -X github.com/egoist/mygo.packageUpdateFeed=$PICMAN_UPDATE_FEED -X github.com/egoist/mygo.packageUpdateKey=$PICMAN_UPDATE_KEY"
fi

echo "Building Picman $VERSION (build $BUILD_NUMBER, $COMMIT) Apple Silicon arm64 (GOARM64=v8.2,lse, CGO_ENABLED=0)..."
(
  cd "$ROOT_DIR"
  CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 GOARM64=v8.2,lse go build \
    -trimpath -tags mygo_noinspector -ldflags "$LDFLAGS" \
    -o "$BIN_PATH" ./cmd/picman
)
chmod 755 "$BIN_PATH"

FW_DIR="$APP_DIR/Contents/Frameworks"
mkdir -p "$FW_DIR"
"$ROOT_DIR/scripts/build-codecs.sh" "$BUILD_DIR/codecs" >/dev/null
# Native codecs (libjpeg-turbo, libjxl, libwebp, jpegli), loaded via purego.
cp "$BUILD_DIR"/codecs/libpicman_*.dylib "$FW_DIR/"
mkdir -p "$RES_DIR/licenses"
for f in "$BUILD_DIR"/codecs/*; do
  case "$f" in *.dylib) ;; *) cp "$f" "$RES_DIR/licenses/" ;; esac
done

# Screen recorder: the MyGo native module internal/screenrec (Swift:
# ScreenCaptureKit + VideoToolbox + AVAssetWriter). MyGo loads it from
# Contents/Frameworks; without it the recorder reports itself unavailable.
echo "Building screen recorder (Swift, release)..."
swift build -c release --arch arm64 --package-path "$ROOT_DIR/internal/screenrec/swift" \
  --scratch-path "$BUILD_DIR/screenrec" >/dev/null
cp "$BUILD_DIR/screenrec/release/libScreenrec.dylib" "$FW_DIR/"

if [ -f "$ROOT_DIR/resources/icon.icns" ]; then
  cp "$ROOT_DIR/resources/icon.icns" "$RES_DIR/icon.icns"
elif [ -f "$REPO_ROOT/src-tauri/icons/icon.icns" ]; then
  cp "$REPO_ROOT/src-tauri/icons/icon.icns" "$RES_DIR/icon.icns"
fi

cp "$ROOT_DIR/internal/uiapp/lucide.LICENSE" "$RES_DIR/lucide.LICENSE"
cat > "$APP_DIR/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key>
  <string>zh_CN</string>
  <key>CFBundleDisplayName</key>
  <string>Picman</string>
  <key>CFBundleExecutable</key>
  <string>Picman</string>
  <key>CFBundleIconFile</key>
  <string>icon.icns</string>
  <key>CFBundleIdentifier</key>
  <string>app.picman.desktop</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundleName</key>
  <string>Picman</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>$VERSION</string>
  <key>CFBundleVersion</key>
  <string>$BUILD_NUMBER</string>
  <key>LSMinimumSystemVersion</key>
  <string>13.0</string>
  <key>NSMicrophoneUsageDescription</key>
  <string>录屏时录下你的讲解。</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>NSSupportsAutomaticGraphicsSwitching</key>
  <true/>
</dict>
</plist>
EOF

xattr -cr "$APP_DIR" 2>/dev/null || true
# Sign with a lasting identity. macOS ties privacy grants (screen recording,
# microphone) to the signature's designated requirement: an ad-hoc signature's
# is the build's own hash, so every new build counted as a new app and lost the
# screen recording grant, while System Settings still showed Picman allowed.
# A certificate's requirement (bundle id + certificate) stays the same from
# build to build. PICMAN_SIGN_IDENTITY picks one ("-" forces ad-hoc);
# otherwise the first Developer ID Application, else Apple Development,
# identity in the keychain.
SIGN_ID="${PICMAN_SIGN_IDENTITY:-}"
if [[ -z "$SIGN_ID" ]]; then
  IDS="$(security find-identity -v -p codesigning 2>/dev/null || true)"
  SIGN_ID="$(grep '"Developer ID Application:' <<<"$IDS" | head -1 | awk '{print $2}')"
  [[ -n "$SIGN_ID" ]] || SIGN_ID="$(grep '"Apple Development:' <<<"$IDS" | head -1 | awk '{print $2}')"
fi
if [[ -z "$SIGN_ID" || "$SIGN_ID" == "-" ]]; then
  echo "warning: ad-hoc signing: each build will need screen recording permission again" >&2
  SIGN_ID="-"
fi
codesign --force --deep --timestamp=none --sign "$SIGN_ID" "$APP_DIR"
echo "Signed: $(codesign -dr - "$APP_DIR" 2>&1 | grep designated | cut -c1-160)"
codesign --verify --deep --strict "$APP_DIR"

cp -R "$APP_DIR" "$DMG_STAGE/Picman.app"
ln -s /Applications "$DMG_STAGE/Applications"
hdiutil create -volname "Picman $VERSION" -srcfolder "$DMG_STAGE" -format UDZO "$DMG_PATH" >/dev/null
hdiutil verify "$DMG_PATH" >/dev/null

echo "Built Apple Silicon App & DMG:"
file "$BIN_PATH"
ls -lh "$DMG_PATH"
du -sh "$APP_DIR"
echo "$BUILD_DIR"
