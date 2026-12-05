#!/bin/sh
# install.sh - installs the Salvanza background service and command line on
# macOS from this archive. Run as root (sudo):
#
#   sudo sh install.sh            install (or update) and start the service
#   sudo sh install.sh remove     stop the service and remove it
#
# Puts salvanza-svc in /usr/local/libexec/salvanza and salvanza-cli in
# /usr/local/bin, then has the service write its launchd job,
# /Library/LaunchDaemons/net.salvanza.service.plist, and loads it: launchd
# starts the service now and every time the Mac starts, as root. The
# settings, Backup Sets and keys live in /Library/Application Support/Salvanza
# and are kept when the service is removed; the logs are in
# /Library/Logs/Salvanza.
set -eu

NAME=salvanza
LABEL=net.$NAME.service
HERE=$(cd "$(dirname "$0")" && pwd)
LIBEXEC=/usr/local/libexec/$NAME
EXE=$LIBEXEC/salvanza-svc
CLI=/usr/local/bin/salvanza-cli
PLIST=/Library/LaunchDaemons/$LABEL.plist
LOGS=/Library/Logs/Salvanza
SETTINGS="/Library/Application Support/Salvanza"

die() { echo "install.sh: $*" >&2; exit 1; }
[ "$(uname -s)" = Darwin ] || die "this archive is for macOS; Linux has its own service archive and packages"
[ "$(id -u)" = 0 ] || die "run this as root: sudo sh install.sh"

running() { launchctl print "system/$LABEL" 2>/dev/null | grep -q 'state = running'; }

service_stop() {
    if launchctl print "system/$LABEL" >/dev/null 2>&1; then
        launchctl bootout "system/$LABEL" 2>/dev/null || true
        # bootout waits for the job to end; a backup has 90 seconds to stop.
        i=0
        while launchctl print "system/$LABEL" >/dev/null 2>&1 && [ $i -lt 100 ]; do sleep 1; i=$((i + 1)); done
    fi
}

# Copies a program into place: owned by root, and without the quarantine mark
# a web browser puts on a download (Gatekeeper would refuse to start an
# unsigned program with that mark, and launchd would then fail to start it).
put() { # from to
    cp "$1" "$2.new"
    chown root:wheel "$2.new"
    chmod 0755 "$2.new"
    xattr -d com.apple.quarantine "$2.new" 2>/dev/null || true
    mv -f "$2.new" "$2"
}

install() {
    [ -f "$HERE/salvanza-svc" ] || die "salvanza-svc is not beside install.sh"
    [ -f "$HERE/salvanza-cli" ] || die "salvanza-cli is not beside install.sh"
    service_stop
    mkdir -p "$LIBEXEC" /usr/local/bin
    put "$HERE/salvanza-svc" "$EXE"
    put "$HERE/salvanza-cli" "$CLI"
    mkdir -p "$LOGS"
    chmod 0700 "$LOGS"
    # The job is written by the service program itself, so it is the same
    # whether this script or "salvanza-svc -service install" makes it.
    rm -f "$PLIST"
    "$EXE" -service install >/dev/null 2>&1 || die "the service could not write $PLIST"
    chown root:wheel "$PLIST"
    chmod 0644 "$PLIST"
    launchctl enable "system/$LABEL" 2>/dev/null || true
    launchctl bootstrap system "$PLIST" || die "launchctl could not load $PLIST"
    i=0
    while ! running && [ $i -lt 30 ]; do sleep 1; i=$((i + 1)); done
    running || die "the service did not start: see $LOGS"
    echo "The service runs (launchd, $LABEL). Use sudo salvanza-cli tui to set up servers and Backup Sets."
    echo "Settings: $SETTINGS   Logs: $LOGS"
}

remove() {
    service_stop
    rm -f "$PLIST" "$EXE" "$CLI"
    rmdir "$LIBEXEC" 2>/dev/null || true
    echo "The service is removed. Its settings, Backup Sets and keys are kept in $SETTINGS, its logs in $LOGS."
}

case "${1:-install}" in
    install) install ;;
    remove) remove ;;
    *) die "usage: sudo sh install.sh [install|remove]" ;;
esac
