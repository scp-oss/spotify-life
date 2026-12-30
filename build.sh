#!/bin/sh
# Builds Windows and Linux programs on any system; macOS ones need a Mac (the menu bar icon uses Cocoa).
set -e
V=${1:-dev}; mkdir -p dist
b() { GOOS=$1 GOARCH=$2 CGO_ENABLED=$3 go build -trimpath -ldflags "-s -w -X main.version=$V $4" -o "dist/spotify-life-$1-$2$5" .; echo "dist/spotify-life-$1-$2$5"; }
if [ "$(uname)" = Darwin ]; then
  export MACOSX_DEPLOYMENT_TARGET=13.0
  b darwin arm64 1; b darwin amd64 1
else
  # icon, version and manifest for the Windows files
  go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64,arm64 --icon icon.png --manifest gui --product-name "Spotify Life" \
    --file-description "Spotify Life" --original-filename spotify-life.exe --copyright "MIT license" --product-version "$V.0" --file-version "$V.0"
  b windows amd64 0 "-H=windowsgui" .exe; b windows arm64 0 "-H=windowsgui" .exe; b linux amd64 0; b linux arm64 0
  cp dist/spotify-life-windows-amd64.exe dist/Spotify-Life-Setup.exe
fi
