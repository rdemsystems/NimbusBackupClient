#!/bin/bash
# check-32bit.sh - checks that Salvanza still builds, vets and tests as a
# 32-bit program: the optional 32-bit Windows installer (make msi-win7-x86),
# the 32-bit recovery ISO (make clonezilla-x86) and 32-bit Linux and Arm. Most
# 32-bit breakage compiles fine on 64-bit (an int64 field that is int32 on
# 386, a constant above 2^31, a Windows struct laid out for 64-bit only), so
# this builds the 32-bit targets themselves on every change.
#
#   bash scripts/check-32bit.sh
#
# Needs Go only (pure Go, CGO_ENABLED=0); run it on Linux x86-64, where 386
# test binaries run natively. GitHub runs it in Build and Release (job
# "32-bit builds"); the local CI's ci lane runs it too. It prints PASS or FAIL
# for each step and exits with the number of failed steps.
set -u
cd "$(dirname "$0")/.." || exit 1
export CGO_ENABLED=0
export GOFLAGS="${GOFLAGS:--buildvcs=false}"
fails=0
t_all=$(date +%s)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# step <name> <command...>: runs the command, prints PASS or FAIL with its output.
step() {
  local name=$1 t0 log
  shift
  t0=$(date +%s)
  log="$tmp/step.log"
  if ("$@") >"$log" 2>&1; then
    echo "PASS $name ($(($(date +%s) - t0)) s)"
  else
    echo "FAIL $name"
    sed 's/^/    /' "$log" | head -60
    fails=$((fails + 1))
  fi
}

# inmod <module dir> <GOWORK> <command...>: the command in that module. The
# workspace modules build with go.work (auto), the stand-alone ones and the
# command line with GOWORK=off, as the Makefile builds them.
inmod() {
  local m=$1 gw=$2
  shift 2
  (cd "$m" && export GOWORK="$gw" && "$@")
}

# 1. Windows 32-bit: go vet (which compiles each package and its tests) of the
#    app, the service, the command line and the backup code.
win386() { GOOS=windows GOARCH=386 "$@"; }
step "windows/386 vet gui (app)" inmod gui auto win386 go vet ./...
step "windows/386 vet gui (service)" inmod gui auto win386 go vet -tags service ./...
step "windows/386 vet cli" inmod cli off win386 go vet ./...
step "windows/386 vet machinebackup" inmod machinebackup auto win386 go vet ./...
step "windows/386 vet directorybackup" inmod directorybackup off win386 go vet ./...
step "windows/386 vet pbscommon" inmod pbscommon auto win386 go vet ./...

# 2. The Windows-only tests, compiled (not run) for 32-bit Windows, so tests
#    that check a Windows structure's 32-bit layout (gui/shellexecute_layout)
#    keep building.
mkdir -p "$tmp/gui-test" "$tmp/snapshot-test"
step "windows/386 test -c gui" inmod gui auto win386 go test -c -o "$tmp/gui-test/" ./...
step "windows/386 test -c snapshot" inmod snapshot auto win386 go test -c -o "$tmp/snapshot-test/" ./...

# 3. Linux 32-bit PC (386) and 32-bit Arm (Raspberry Pi OS, GOARM=7): the
#    command line, the service and the ISO's pbsnbd.
for t in 386 arm; do
  linux32() { GOOS=linux GOARCH=$t GOARM=7 "$@"; }
  step "linux/$t build cli" inmod cli off linux32 go build -o "$tmp/cli-$t" .
  step "linux/$t build service" inmod gui auto linux32 go build -tags service -o "$tmp/svc-$t" .
  step "linux/$t build pbsnbd" inmod nbd auto linux32 go build -o "$tmp/pbsnbd-$t" ./cmd/pbsnbd
done

# 4. The tests of the modules that test on Linux, as 32-bit programs (386 runs
#    natively on an x86-64 kernel), all modules at once, so together they take
#    about as long as pbscommon's alone. The app (gui) needs cgo on Linux and
#    the snapshot module is Windows-only: both are covered by step 2. The
#    text-mode window (tui) is vetted, which compiles it and its tests: its
#    tests drive the screens and take about 4 minutes, which would double this
#    check, and the screens hold little that depends on the word size.
step "linux/386 vet tui" inmod tui auto env GOARCH=386 go vet ./...
t4=$(date +%s)
for mg in pbscommon:auto clientcommon:auto machinebackuplib:auto machinebackup:auto nbd:auto gui/api:auto gui/imagefs:auto \
  cli:off directorybackup:off pkg/retry:off pkg/security:off; do
  m=${mg%%:*}
  (
    t0=$(date +%s)
    if inmod "$m" "${mg#*:}" env GOARCH=386 go test ./... >"$tmp/test-${m//\//-}.log" 2>&1; then
      echo "PASS linux/386 test $m ($(($(date +%s) - t0)) s)" >"$tmp/test-${m//\//-}.res"
    else
      echo "FAIL linux/386 test $m" >"$tmp/test-${m//\//-}.res"
    fi
  ) &
done
wait
for res in "$tmp"/test-*.res; do
  cat "$res"
  if grep -q '^FAIL' "$res"; then
    # The failing tests' own lines first: a chatty package's first 60 lines
    # are rarely the ones that failed.
    grep -E -- '--- FAIL|^FAIL|^panic:|_test\.go:[0-9]+:' "${res%.res}.log" | head -60 | sed 's/^/    /'
    echo "    ..."
    grep -vE '^\s*ok\s' "${res%.res}.log" | tail -30 | sed 's/^/    /'
    fails=$((fails + 1))
  fi
done
# CHECK32_LOG_DIR keeps every test log (the local CI keeps them with its own).
if [ -n "${CHECK32_LOG_DIR:-}" ] && mkdir -p "$CHECK32_LOG_DIR"; then
  cp "$tmp"/test-*.log "$CHECK32_LOG_DIR"/ 2>/dev/null
fi
echo "   (the tests above ran side by side in $(($(date +%s) - t4)) s)"

echo "32-bit check: $fails failed, $(($(date +%s) - t_all)) s"
exit "$fails"
