#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

if [ "$(uname -s)" != Darwin ]; then
  echo 'AgentView Desktop requires macOS and the Xcode command line tools.' >&2
  exit 1
fi

# The browser, observer and CLI remain independent of the desktop toolchain.
app=bin/AgentView.app
mac="$app/Contents/MacOS"
resources="$app/Contents/Resources"
mkdir -p "$mac" "$resources"
work=$(mktemp -d "${TMPDIR:-/tmp}/agentview-menu.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
target="$(uname -m)-apple-macosx13.0"
cp desktop/macos/Info.plist "$app/Contents/Info.plist"
plutil -lint "$app/Contents/Info.plist"
mkdir "$work/AppIcon.iconset"
xcrun swift desktop/macos/assets/icon.swift "$work/AppIcon.iconset"
iconutil -c icns -o "$resources/AppIcon.icns" "$work/AppIcon.iconset"

CGO_ENABLED=0 go build -trimpath -o "$mac/agentview" ./cmd/agentview
xcrun swiftc -target "$target" -swift-version 5 -O desktop/macos/*.swift -o "$mac/AgentViewMenu"
codesign --force --sign - --timestamp=none "$mac/agentview"
codesign --force --sign - --timestamp=none "$app"
codesign --verify --deep --strict "$app"

if [ "${1:-}" = --test ]; then
  xcrun swiftc -target "$target" -swift-version 5 -D AGENTVIEW_TESTS desktop/macos/*.swift -o "$work/menu-tests"
  profile="$work/profile"
  mkdir "$profile"
  HOME="$profile" CODEX_HOME="$profile" CLAUDE_CONFIG_DIR="$profile" \
    "$work/menu-tests" "$PWD/$mac/agentview" "$profile"
fi
echo "Built $app"
