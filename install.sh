#!/bin/sh
# Installs Spotify Life for the current user on macOS or Linux. No administrator rights needed here.
set -e
URL=${SPOTIFY_LIFE_URL:-https://github.com/scp-oss/spotify-life/releases/latest/download}
case "$(uname -s)" in Darwin) os=darwin;; Linux) os=linux;; *) echo "macOS or Linux only"; exit 1;; esac
case "$(uname -m)" in x86_64|amd64) arch=amd64;; arm64|aarch64) arch=arm64;; *) echo "unsupported processor: $(uname -m)"; exit 1;; esac
f=spotify-life-$os-$arch
d=$(mktemp -d); trap 'rm -rf "$d"' EXIT
echo "Downloading $f"
curl -fsSL "$URL/$f" -o "$d/$f"
curl -fsSL "$URL/SHA256SUMS" -o "$d/sums"
want=$(awk -v f="$f" '$2==f{print $1}' "$d/sums")
if command -v sha256sum >/dev/null; then got=$(sha256sum "$d/$f"); else got=$(shasum -a 256 "$d/$f"); fi
[ -n "$want" ] && [ "${got%% *}" = "$want" ] || { echo "Checksum does not match, nothing installed"; exit 1; }
chmod +x "$d/$f"
"$d/$f"
