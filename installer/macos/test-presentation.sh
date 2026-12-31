#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../.."
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
/usr/bin/swiftc -swift-version 5 -parse-as-library installer/macos/Models/InstallEvent.swift installer/macos/Models/InstallerStep.swift installer/macos/Tests/InstallerStepTests.swift -o "$TMP/installer-presentation-tests"
"$TMP/installer-presentation-tests"
