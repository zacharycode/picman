#!/usr/bin/env bash
# Regenerates resources/icon.png and resources/icon.icns from resources/icon.svg.
# Needs: Xcode command line tools (swiftc, iconutil) and python3 with Pillow.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/../.." && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

swiftc -O "$ROOT_DIR/scripts/icon/render.swift" -o "$WORK/render"
"$WORK/render" "$ROOT_DIR/resources/icon.svg" "$WORK/body.png" 1024

python3 - "$WORK" "$ROOT_DIR/resources" <<'PY'
import os, sys
from PIL import Image, ImageDraw, ImageFilter
work, res = sys.argv[1], sys.argv[2]
body = Image.open(os.path.join(work, "body.png")).convert("RGBA")
# Soft macOS-style shadow under the 824px squircle (100px margin on a 1024 canvas).
mask = Image.new("L", (1024, 1024), 0)
ImageDraw.Draw(mask).rounded_rectangle((100, 112, 924, 936), radius=186, fill=110)
shadow = Image.new("RGBA", (1024, 1024), (0, 0, 0, 0))
shadow.putalpha(mask.filter(ImageFilter.GaussianBlur(18)))
icon = Image.alpha_composite(shadow, body)
icon.save(os.path.join(res, "icon.png"))
iconset = os.path.join(work, "icon.iconset")
os.makedirs(iconset)
for s in (16, 32, 128, 256, 512):
    icon.resize((s, s), Image.LANCZOS).save(os.path.join(iconset, f"icon_{s}x{s}.png"))
    icon.resize((s * 2, s * 2), Image.LANCZOS).save(os.path.join(iconset, f"icon_{s}x{s}@2x.png"))
PY

iconutil -c icns "$WORK/icon.iconset" -o "$ROOT_DIR/resources/icon.icns"
echo "Wrote resources/icon.png and resources/icon.icns"
