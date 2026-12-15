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
DMG_PATH="$BUILD_DIR/Picman-2.0.0-arm64.dmg"

# Only the temporary staging folder from this build is disposable.
trap 'python3 -c "import shutil,sys; shutil.rmtree(sys.argv[1],ignore_errors=True)" "$DMG_STAGE"' EXIT
mkdir -p "$APP_DIR/Contents/MacOS" "$RES_DIR" "$DMG_STAGE"

LDFLAGS="-s -w -X github.com/egoist/mygo.production=1"

if [[ -n "${PICMAN_UPDATE_FEED:-}" || -n "${PICMAN_UPDATE_KEY:-}" ]]; then
  : "${PICMAN_UPDATE_FEED:?Missing update feed URL}" "${PICMAN_UPDATE_KEY:?Missing update verification key}"
  LDFLAGS="$LDFLAGS -X github.com/egoist/mygo.packageUpdateFeed=$PICMAN_UPDATE_FEED -X github.com/egoist/mygo.packageUpdateKey=$PICMAN_UPDATE_KEY"
fi

echo "Building Picman v2 Apple Silicon arm64 (GOARM64=v8.2,lse, CGO_ENABLED=0)..."
(
  cd "$ROOT_DIR"
  CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 GOARM64=v8.2,lse go build \
    -trimpath -tags mygo_noinspector -ldflags "$LDFLAGS" \
    -o "$BIN_PATH" ./cmd/picman
)
chmod 755 "$BIN_PATH"

if [ -f "$ROOT_DIR/resources/icon.icns" ]; then
  cp "$ROOT_DIR/resources/icon.icns" "$RES_DIR/icon.icns"
elif [ -f "$REPO_ROOT/src-tauri/icons/icon.icns" ]; then
  cp "$REPO_ROOT/src-tauri/icons/icon.icns" "$RES_DIR/icon.icns"
fi

cp "$ROOT_DIR/internal/uiapp/lucide.LICENSE" "$RES_DIR/lucide.LICENSE"
cat > "$APP_DIR/Contents/Info.plist" <<'EOF'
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
  <string>2.0.0</string>
  <key>CFBundleVersion</key>
  <string>200</string>
  <key>LSMinimumSystemVersion</key>
  <string>13.0</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>NSSupportsAutomaticGraphicsSwitching</key>
  <true/>
</dict>
</plist>
EOF

xattr -cr "$APP_DIR" 2>/dev/null || true
codesign --force --deep --sign - "$APP_DIR"
codesign --verify --deep --strict "$APP_DIR"

cp -R "$APP_DIR" "$DMG_STAGE/Picman.app"
ln -s /Applications "$DMG_STAGE/Applications"
hdiutil create -volname "Picman 2.0" -srcfolder "$DMG_STAGE" -format UDZO "$DMG_PATH" >/dev/null
hdiutil verify "$DMG_PATH" >/dev/null

echo "Built Apple Silicon App & DMG:"
file "$BIN_PATH"
ls -lh "$DMG_PATH"
du -sh "$APP_DIR"
echo "$BUILD_DIR"
