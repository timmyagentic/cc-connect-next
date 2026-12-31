#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../.."
TAG="${1:?exact release tag required}"
OUT="${2:?staging directory required}"
MANIFEST="${3:-}"
ARM_DIGEST=""; INTEL_DIGEST=""
if [[ -n "$MANIFEST" ]]; then
  ARM_DIGEST=$(awk -v f="codex-on-lark-$TAG-darwin-arm64.tar.gz" '$2==f {print $1}' "$MANIFEST")
  INTEL_DIGEST=$(awk -v f="codex-on-lark-$TAG-darwin-amd64.tar.gz" '$2==f {print $1}' "$MANIFEST")
  [[ "$ARM_DIGEST" =~ ^[a-f0-9]{64}$ && "$INTEL_DIGEST" =~ ^[a-f0-9]{64}$ ]] || { echo "Invalid runtime manifest" >&2; exit 1; }
fi
if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-(beta|rc)\.[0-9]+)?$ ]]; then echo 'Invalid release tag' >&2; exit 2; fi
if [[ -e "$OUT/Codex on Lark Installer.app" ]]; then echo 'Output app already exists' >&2; exit 2; fi
installer/macos/test-presentation.sh
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
APP="$OUT/Codex on Lark Installer.app"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Helpers" "$APP/Contents/Resources"
for pair in 'arm64 arm64' 'amd64 x86_64'; do
 read -r GOARCH SWIFTARCH <<< "$pair"
 CGO_ENABLED=0 GOOS=darwin GOARCH="$GOARCH" go build -trimpath -ldflags "-X main.version=$TAG -X main.armDigest=$ARM_DIGEST -X main.intelDigest=$INTEL_DIGEST" -o "$TMP/helper-$GOARCH" ./cmd/macinstaller
 /usr/bin/swiftc -swift-version 5 -target "$SWIFTARCH-apple-macos13.0" -O -parse-as-library installer/macos/App/*.swift installer/macos/Views/*.swift installer/macos/Models/*.swift installer/macos/Services/*.swift -o "$TMP/ui-$GOARCH"
done
/usr/bin/lipo -create "$TMP/helper-arm64" "$TMP/helper-amd64" -output "$APP/Contents/Helpers/col-installer"
/usr/bin/lipo -create "$TMP/ui-arm64" "$TMP/ui-amd64" -output "$APP/Contents/MacOS/Installer"
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.timmyagentic.codex-on-lark.installer</string>
<key>CFBundleName</key><string>Codex on Lark Installer</string>
<key>CFBundleDisplayName</key><string>Codex on Lark Installer</string>
<key>CFBundleExecutable</key><string>Installer</string>
<key>CFBundleIconFile</key><string>AppIcon</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>$(printf %s "${TAG#v}" | cut -d- -f1)</string>
<key>CFBundleVersion</key><string>1</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
cp internal/macpermissions/a7.png "$APP/Contents/Resources/Brand.png"
mkdir "$TMP/AppIcon.iconset"
for size in 16 32 128 256 512; do
  /usr/bin/sips -z "$size" "$size" internal/macpermissions/a7.png --out "$TMP/AppIcon.iconset/icon_${size}x${size}.png" >/dev/null
  /usr/bin/sips -z "$((size*2))" "$((size*2))" internal/macpermissions/a7.png --out "$TMP/AppIcon.iconset/icon_${size}x${size}@2x.png" >/dev/null
done
/usr/bin/iconutil -c icns "$TMP/AppIcon.iconset" -o "$APP/Contents/Resources/AppIcon.icns"
/usr/bin/plutil -lint "$APP/Contents/Info.plist"
/usr/bin/lipo "$APP/Contents/MacOS/Installer" -verify_arch arm64 x86_64
/usr/bin/lipo -archs "$APP/Contents/MacOS/Installer"
/usr/bin/lipo "$APP/Contents/Helpers/col-installer" -verify_arch arm64 x86_64
/usr/bin/lipo -archs "$APP/Contents/Helpers/col-installer"
printf 'Built unsigned development app: %s\n' "$APP"
