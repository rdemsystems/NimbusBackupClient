#!/bin/sh
# build-service-archive.sh - builds salvanza-service-<version>-macos-<processor>.tar.gz
# (x64 for Intel Macs, arm64 for Apple silicon): the background service and
# the command line for macOS, with install.sh, which installs the service as a
# launchd daemon. Both programs are built without cgo, so any Linux or macOS
# computer with Go builds both processors; Go signs an arm64 program ad hoc
# itself, which Apple silicon needs to run it.
#
# Usage: packaging/macos/build-service-archive.sh [out-dir] [goarch]
# (default out-dir <repo>/dist, goarch amd64; PBS_VERSION overrides the
# version read from gui/wails.json). It prints the archive's SHA-256; the
# release lists every file's in SHA256SUMS.txt.
set -eu

HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
OUT=${1:-$ROOT/dist}
ARCH=${2:-amd64}
VERSION=${PBS_VERSION:-$(sed -n 's/.*"productVersion"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$ROOT/gui/wails.json" | head -n1)}
[ -n "$VERSION" ] || { echo "error: no version" >&2; exit 1; }

case "$ARCH" in
    amd64) FILE_ARCH=x64 ;;
    arm64) FILE_ARCH=arm64 ;;
    *) echo "error: macOS is amd64 or arm64, not $ARCH" >&2; exit 2 ;;
esac

NAME=salvanza
DIR=$NAME-service-$VERSION-macos-$FILE_ARCH
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT INT TERM
mkdir -p "$WORK/$DIR" "$OUT"

echo "==> building salvanza-svc and salvanza-cli (darwin/$ARCH)"
(cd "$ROOT/gui" && CGO_ENABLED=0 GOOS=darwin GOARCH="$ARCH" go build -trimpath -tags service \
    -ldflags "-s -w -X main.appVersion=$VERSION" -o "$WORK/$DIR/salvanza-svc" .)
(cd "$ROOT" && CGO_ENABLED=0 GOOS=darwin GOARCH="$ARCH" go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" -o "$WORK/$DIR/salvanza-cli" ./cli)

cp "$HERE/install.sh" "$WORK/$DIR/install.sh"
cp "$HERE/README.txt" "$WORK/$DIR/README.txt"
chmod 0755 "$WORK/$DIR/salvanza-svc" "$WORK/$DIR/salvanza-cli" "$WORK/$DIR/install.sh"
chmod 0644 "$WORK/$DIR/README.txt"

# Owned by root in the archive: GNU tar (Linux) and bsdtar (macOS) say it differently.
if tar --version 2>/dev/null | grep -q GNU; then
    tar -C "$WORK" --owner=0 --group=0 -czf "$OUT/$DIR.tar.gz" "$DIR"
else
    tar -C "$WORK" --uid 0 --gid 0 -czf "$OUT/$DIR.tar.gz" "$DIR"
fi
echo "==> done: $OUT/$DIR.tar.gz"
(cd "$OUT" && sha256sum "$DIR.tar.gz" 2>/dev/null || shasum -a 256 "$DIR.tar.gz")
