#!/bin/sh
# build-service-archive.sh - builds salvanza-service-<version>-macos-<processor>.tar.gz
# (x64 for Intel Macs, arm64 for Apple silicon): the background service and
# the command line for macOS, with install.sh, which installs the service as a
# launchd daemon.
#
# The service is built with cgo on a Mac (either processor, with clang's
# -arch): its web interface checks the Mac's own accounts through PAM, which
# needs cgo (gui/webui/auth_system_darwin.go). The command line needs no cgo.
# Elsewhere (Linux) the service can only be built without cgo, and then its
# web interface refuses the Mac's accounts: that is allowed for a test build
# only, with PBS_MACOS_NOCGO=1. Go and the linker sign an arm64 program ad
# hoc, which Apple silicon needs to run it.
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
    amd64) FILE_ARCH=x64; CLANG_ARCH=x86_64 ;;
    arm64) FILE_ARCH=arm64; CLANG_ARCH=arm64 ;;
    *) echo "error: macOS is amd64 or arm64, not $ARCH" >&2; exit 2 ;;
esac

if [ "$(uname -s)" = Darwin ]; then
    SVC_CGO=1
    SVC_CC="clang -arch $CLANG_ARCH"
elif [ "${PBS_MACOS_NOCGO:-}" = 1 ]; then
    SVC_CGO=0
    SVC_CC=cc
    echo "==> note: salvanza-svc built without cgo (test build): its web interface cannot check the Mac's accounts"
else
    echo "error: the macOS service is built on a Mac (cgo, for PAM sign-in); PBS_MACOS_NOCGO=1 makes a test build without it" >&2
    exit 2
fi

NAME=salvanza
DIR=$NAME-service-$VERSION-macos-$FILE_ARCH
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT INT TERM
mkdir -p "$WORK/$DIR" "$OUT"

echo "==> building salvanza-svc (cgo $SVC_CGO) and salvanza-cli (darwin/$ARCH)"
(cd "$ROOT/gui" && CGO_ENABLED=$SVC_CGO CC="$SVC_CC" GOOS=darwin GOARCH="$ARCH" go build -trimpath -tags service \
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
