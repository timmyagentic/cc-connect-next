#!/bin/bash
# Verify notarized public installer AND exercise exact signed runtime acquisition
# from local release archives in an isolated home. Never run Feishu setup.
set -euo pipefail
DMG="${1:?signed dmg required}"
DIST="${2:?verified release assets directory required}"
TAG="${3:?exact version required}"
DIST="$(cd "$DIST" && pwd)"
TMP="$(mktemp -d)"; MOUNT="$TMP/mount"; mkdir "$MOUNT" "$TMP/home"
cleanup() { hdiutil detach "$MOUNT" >/dev/null 2>&1 || true; rm -rf "$TMP"; }; trap cleanup EXIT
TEAM='certificate leaf[subject.OU] = "4356B4HF9R"'
/usr/bin/codesign --verify --strict -R="anchor apple generic and identifier \"com.timmyagentic.codex-on-lark.installer.dmg\" and $TEAM" "$DMG"
/usr/bin/xcrun stapler validate "$DMG"
/usr/sbin/spctl --assess --type open --context context:primary-signature "$DMG"
/usr/bin/hdiutil attach "$DMG" -readonly -nobrowse -mountpoint "$MOUNT" -quiet
APP="$MOUNT/Codex on Lark Installer.app"
HELPER="$APP/Contents/Helpers/col-installer"
/usr/bin/codesign --verify --deep --strict --all-architectures -R="anchor apple generic and identifier \"com.timmyagentic.codex-on-lark.installer\" and $TEAM" "$APP"
/usr/bin/codesign --verify --strict --all-architectures -R="anchor apple generic and $TEAM" "$HELPER"
/usr/bin/xcrun stapler validate "$APP"
/usr/sbin/spctl --assess --type execute "$APP"
/usr/bin/lipo "$APP/Contents/MacOS/Installer" -verify_arch arm64 x86_64
/usr/bin/lipo "$HELPER" -verify_arch arm64 x86_64
# Verify the signed helper matches the exact signed bridge archive from the
# candidate before publication, without needing the public release to exist yet.
env -u NVM_BIN -u NPM_CONFIG_PREFIX HOME="$TMP/home" PATH=/usr/bin:/bin:/usr/sbin:/sbin "$HELPER" --action install --asset-dir "$DIST" > "$TMP/events.jsonl"
node -e 'const f=require("fs"); const r=f.readFileSync(process.argv[1],"utf8").trim().split("\n").map(JSON.parse).at(-1); if(r.target_version!==process.argv[2] || r.reason!=="runtime_verified" || r.service_ready || r.reply_verified)process.exit(1);console.log(JSON.stringify(r))' "$TMP/events.jsonl" "$TAG"
ARCH=$(node -p 'JSON.parse(require("fs").readFileSync(process.argv[1],"utf8").trim().split("\n").at(-1)).architecture' "$TMP/events.jsonl")
RUNTIME="$TMP/home/Library/Application Support/Codex on Lark Installer/runtime/codex-on-lark"
NAME="codex-on-lark-$TAG-darwin-$ARCH"
tar -xOzf "$DIST/$NAME.tar.gz" "$NAME" > "$TMP/runtime.expected"
cmp "$RUNTIME" "$TMP/runtime.expected"
env -u NVM_BIN -u NPM_CONFIG_PREFIX HOME="$TMP/home" PATH=/usr/bin:/bin:/usr/sbin:/sbin "$HELPER" --action install --asset-dir "$DIST" > "$TMP/resume.jsonl"
node -e 'const r=JSON.parse(require("fs").readFileSync(process.argv[1],"utf8").trim().split("\n").at(-1));if(r.reason!=="runtime_verified")process.exit(1)' "$TMP/resume.jsonl"
printf 'Signed DMG and isolated matching runtime installation verified: %s\n' "$TAG"
