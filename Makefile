# Salvanza for Proxmox Backup Server - build system
# Builds the command line (salvanza-cli), the app (salvanza-gui) and the service (salvanza-svc)

.PHONY: all cli gui deb pkgarch pkgfedora service-archive service-archive-macos stage-source msi msi-win7 msi-win7-x86 clonezilla clonezilla-x86 clonezilla-i686 clean test help install-deps

# Version from git tag (exact match) or git short SHA
# Falls back to wails.json if not in a git repo
VERSION := $(shell bash scripts/get-version.sh 2>/dev/null || grep '"productVersion"' gui/wails.json | cut -d'"' -f4)

# Wails CLI version. Pinned deliberately, never @latest: a floating tag can
# require a newer Go than the toolchain in use (wails v2.17+ needs Go 1.26).
# installer/wix/build_msi_linux.sh pins the same version for the Docker build.
WAILS_VERSION ?= v2.13.0

# Build directories
BUILD_DIR := dist
CLI_DIR := cmd
GUI_DIR := gui

# Binary names. The command line is one program with subcommands
# (backup-folder, backup-disk, attach-nbd); the tools' earlier names
# (proxmoxbackup-directory, -machine, -nbd) are links to it in the packages.
CLI_BIN := salvanza-cli
SERVICE_BIN := salvanza-svc
GUI_BIN := salvanza-gui

# Go build flags (security hardening)
GO_FLAGS := -trimpath -buildmode=pie

# Wails desktop frontend tags.
# The "production" tag links the real webkit/gtk cgo backend instead of the
# stub used by `wails dev`. On Linux, "webkit2_41" selects webkit2gtk-4.1,
# which is what modern distros ship; wails otherwise defaults to the EOL
# webkit2gtk-4.0 (and fails to link where 4.0 has been dropped).
# Ignored on Windows/macOS, which use WebView2/WKWebView instead.
WAILS_TAGS := production
ifeq ($(shell go env GOOS),linux)
  ifeq ($(shell pkg-config --exists webkit2gtk-4.1 2>/dev/null && echo yes),yes)
    WAILS_TAGS := $(WAILS_TAGS),webkit2_41
  else
    $(warning webkit2gtk-4.1 not found: building the GUI against webkit2gtk-4.0 (EOL). Install libwebkit2gtk-4.1-dev / webkit2gtk4.1-devel.)
  endif
endif

# Default target
all: cli gui service

help:
	@echo "Salvanza build system"
	@echo "====================="
	@echo ""
	@echo "Targets:"
	@echo "  all          - Build everything (CLI + GUI + Service)"
	@echo "  cli          - Build the command line (salvanza-cli)"
	@echo "  gui          - Build GUI application"
	@echo "  service      - Build the background service (salvanza-svc)"
	@echo "  deb          - Build the Debian package (salvanza, Linux)"
	@echo "  pkgarch      - Build the Arch package (salvanza, on Arch)"
	@echo "  pkgfedora    - Build the Fedora RPM (docker fedora:44)"
	@echo "  service-archive - Service + command line for Linux without a package (Slackware, Alpine)"
	@echo "  service-archive-macos - Service + command line for macOS (x64 and arm64, launchd)"
	@echo "  stage-source - Stage the source tarball used by pkgarch"
	@echo "  msi          - Build the Windows MSI installers on Linux (docker + wine): <Brand>-<version>-windows-x64.msi"
	@echo "  msi-win7     - Optional Windows 7 installers: <Brand>-<version>-windows7-x64.msi"
	@echo "  msi-win7-x86 - Optional 32-bit Windows 7 to 10 installers: <Brand>-<version>-windows7-x86.msi"
	@echo "  clonezilla   - Download + patch the Clonezilla live ISO: Salvanza-BMR-<version>-x64.iso (not in 'all')"
	@echo "  clonezilla-x86 - The same for 32-bit PCs, on Clonezilla 3.2.0-5: Salvanza-BMR-<version>-x86.iso (not in 'all')"
	@echo "  test         - Run all tests"
	@echo "  clean        - Remove build artifacts"
	@echo "  install-deps - Install build dependencies"
	@echo ""
	@echo "Version: $(VERSION)"

# Install build dependencies
install-deps:
	@echo "📦 Installing dependencies..."
	go install github.com/wailsapp/wails/v2/cmd/wails@$(WAILS_VERSION)
	cd gui/frontend && npm install

# The command line: one program, salvanza-cli (attach-nbd works on Linux only).
cli:
	@echo "🔨 Building the command line ($(CLI_BIN))..."
	@mkdir -p $(BUILD_DIR)
	# Pure Go (CGO_ENABLED=0), like the deb, rpm and Arch packages: a static
	# program that runs on any Linux and any x86-64 CPU. Linked with the C
	# toolchain of a new build machine (2.0.0 on GitHub's ubuntu-latest), it
	# would not start on a CPU without AVX ("Illegal instruction").
	cd cli && GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" \
		-o ../$(BUILD_DIR)/$(CLI_BIN)$(shell go env GOEXE) .
	@echo "✅ Built: $(BUILD_DIR)/$(CLI_BIN)"

# Service Build (systemd service on Linux, Windows Service on Windows)
#
# The default target OS is windows: gui/build/bin/salvanza-svc.exe is
# what the MSI packages, and a Linux ELF there cannot be started by the Windows
# SCM (error 193 / service timeout 1053). Override with `SERVICE_GOOS=linux
# make service` when a local systemd binary is wanted (the deb/rpm/arch
# packaging scripts build their own).
SERVICE_GOOS ?= windows
SERVICE_GOEXE := $(if $(filter windows,$(SERVICE_GOOS)),.exe,)
ifneq ($(SERVICE_GOOS),$(shell go env GOOS))
SERVICE_BUILD_ENV := GOOS=$(SERVICE_GOOS) GOARCH=amd64 CGO_ENABLED=0
endif

service:
	@echo "🔧 Building Backup Service ($(SERVICE_GOOS))..."
	@mkdir -p $(BUILD_DIR)
	@mkdir -p gui/build/bin
	# Build from gui/ with -tags service (gui/ IS the service package)
	cd gui && GOWORK=off $(SERVICE_BUILD_ENV) go build -tags service $(GO_FLAGS) -ldflags="-s -w -X main.appVersion=$(VERSION)" \
		-o build/bin/$(SERVICE_BIN)$(SERVICE_GOEXE) .
	@cp gui/build/bin/$(SERVICE_BIN)$(SERVICE_GOEXE) $(BUILD_DIR)/ || true
	@echo "✅ Built: gui/build/bin/$(SERVICE_BIN)$(SERVICE_GOEXE) (for MSI / systemd)"
	@echo "✅ Built: $(BUILD_DIR)/$(SERVICE_BIN)$(SERVICE_GOEXE)"

# Debian package (Linux)
deb:
	@sh packaging/debian/build-deb.sh $(BUILD_DIR)

# Arch Linux package (run on Arch, see packaging/arch/PKGBUILD).
# Stages salvanza-<version>.tar.gz from the CURRENT working tree first, so the
# package contains the source it was built from (not a GitHub commit).
# pkgver is the app's version (gui/wails.json), which the PKGBUILD checks: an
# untagged tree's "dev-<sha>" is no pkgver (no hyphens) and not that version.
pkgarch:
	@VERSION=$$(sed -n 's/.*"productVersion"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' gui/wails.json) && \
	 sed -i "s/^pkgver=.*/pkgver=$${VERSION}/" packaging/arch/PKGBUILD && \
	 PBS_VERSION=$${VERSION} sh packaging/stage-source.sh packaging/arch && \
	 cd packaging/arch && makepkg -f -d

# The service and the command line for Linux computers without a Salvanza
# package (Slackware, Alpine...): salvanza-service-<version>-linux-x64.tar.gz
# with install.sh and the init scripts. SERVICE_ARCH=arm64 for 64-bit ARM
# (salvanza-service-<version>-linux-arm64.tar.gz).
SERVICE_ARCH ?= amd64
service-archive:
	@sh packaging/linux/service/build-service-archive.sh $(BUILD_DIR) $(SERVICE_ARCH)

# The service and the command line for macOS, both processors:
# salvanza-service-<version>-macos-x64.tar.gz (Intel) and -macos-arm64.tar.gz
# (Apple silicon), with the launchd install.sh. Cross-built without cgo, so
# any computer with Go builds them.
service-archive-macos:
	@sh packaging/macos/build-service-archive.sh $(BUILD_DIR) amd64
	@sh packaging/macos/build-service-archive.sh $(BUILD_DIR) arm64

# Source tarball the distro packages are built from (uncommitted changes incl.)
stage-source:
	@sh packaging/stage-source.sh

# Fedora RPM (built in a fedora:44 Docker container)
pkgfedora:
	@sh packaging/fedora/build-rpm.sh $(BUILD_DIR)

# Windows MSI installers built on Linux (Docker + Wine + WiX), one per brand:
# <Brand>-<version>-windows-x64.msi. Needs Docker; see
# installer/wix/build_msi_linux.sh.
msi:
	@echo "🪟 Building MSI installers (version $(VERSION))..."
	@bash installer/wix/build_msi_linux.sh $(BUILD_DIR)

# The separate Windows 7 installers (<Brand>-<version>-windows7-x64.msi) and the
# command line on its own (salvanza-cli-<version>-windows7-x64.zip), built with
# go-legacy-win7 (pinned, checksum checked). Best effort: see the GUI manual,
# "Windows 7". The regular installers above stay on the official Go.
msi-win7:
	@echo "🪟 Building the Windows 7 MSI installers (version $(VERSION))..."
	@WIN7=1 bash installer/wix/build_msi_linux.sh $(BUILD_DIR)

# The same as 32-bit installers (<Brand>-<version>-windows7-x86.msi and
# salvanza-cli-<version>-windows7-x86.zip) for 32-bit Windows 7, 8, 8.1 and 10;
# 64-bit Windows refuses them. Optional, like msi-win7.
msi-win7-x86:
	@echo "🪟 Building the 32-bit Windows MSI installers (version $(VERSION))..."
	@WIN7=1 ARCH=386 bash installer/wix/build_msi_linux.sh $(BUILD_DIR)

# Download a stock Clonezilla live ISO, inject the PBS-NBD scripts and apply
# clonezilla-patch/patches/*.patch, producing a bootable recovery ISO.
#
# Deliberately NOT part of `all`: it needs network access plus
# 7z/xorriso/squashfs-tools/fakeroot/patch and takes several minutes.
#
#   make clonezilla                       # Salvanza-BMR-<version>-x64.iso, on stable 3.3.3-37 (what the patches target)
#   CLONEZILLA_VER=3.3.4-6 make clonezilla
#   CLONEZILLA_MIRROR=<url> make clonezilla
#   make clonezilla-x86                   # the 32-bit ISO, for PCs without 64-bit support
#                                         # (clonezilla-i686 is the same target, its earlier name)
#
# The 32-bit ISO: Clonezilla's last 32-bit release is 3.2.0-5 (October 2024;
# from 3.2.0-8 on it is amd64 only, as Debian dropped the i386 kernel), so
# CLONEZILLA_ARCH=i686 (Clonezilla's name for it) builds on that, with 32-bit
# (GOARCH=386) helpers, into Salvanza-BMR-<version>-x86.iso. It is the plain i686 build, not i686-pae,
# so it also starts on processors without PAE. It starts with BIOS (it also
# has Clonezilla's 32-bit UEFI loader, which is untested here).
CLONEZILLA_ARCH ?= amd64
ifeq ($(CLONEZILLA_ARCH),amd64)
CLONEZILLA_VER ?= 3.3.3-37
CLONEZILLA_GOARCH   := amd64
CLONEZILLA_SUFFIX   := -x64
CLONEZILLA_CACHE    := $(BUILD_DIR)/clonezilla
else ifeq ($(CLONEZILLA_ARCH),i686)
CLONEZILLA_VER ?= 3.2.0-5
CLONEZILLA_GOARCH   := 386
CLONEZILLA_SUFFIX   := -x86
CLONEZILLA_CACHE    := $(BUILD_DIR)/clonezilla/i686
# SHA-256 of clonezilla-live-3.2.0-5-i686.iso (387,973,120 bytes). The release
# publishes no checksum file; this download matched SourceForge's own MD5 for
# it, 6816a78cab30f2b4a0c3000a8ce9c5ab, from the folder's RSS feed.
CLONEZILLA_SHA256_FIXED ?= $(if $(filter 3.2.0-5,$(CLONEZILLA_VER)),6361384bf0d6a71341b53e106f2b3247b57abcfab6b5b0a8eea33a34c5927113)
else
$(error CLONEZILLA_ARCH must be amd64 or i686, not $(CLONEZILLA_ARCH))
endif
# SourceForge mirrors the official releases (osdn.net, the upstream default,
# is frequently unreachable). The path layout is <mirror>/<ver>/<iso>.
CLONEZILLA_MIRROR ?= https://downloads.sourceforge.net/project/clonezilla/clonezilla_live_stable
# Optional: URL of a sha256sum file to verify the downloaded ISO against.
# Empty = skip verification (SourceForge does not publish one).
CLONEZILLA_SHA256 ?=

CLONEZILLA_STOCK    := $(CLONEZILLA_CACHE)/clonezilla-live-$(CLONEZILLA_VER)-$(CLONEZILLA_ARCH).iso
CLONEZILLA_OUT      := $(BUILD_DIR)/Salvanza-BMR-$(VERSION)$(CLONEZILLA_SUFFIX).iso
CLONEZILLA_PBSNBD   := $(CLONEZILLA_CACHE)/pbsnbd
CLONEZILLA_CLI      := $(CLONEZILLA_CACHE)/salvanza-cli
CLONEZILLA_SCRIPTS  := clonezilla-patch/ocs-pbs-nbd clonezilla-patch/ocs-pbs-bare-metal-restore clonezilla-patch/pbs-shrink-restore \
                       clonezilla-patch/ocs-pbs-full-computer-backup clonezilla-patch/pbs-server-details.sh
CLONEZILLA_PATCHES  := $(wildcard clonezilla-patch/patches/*.patch)
CLONEZILLA_DEPS     := patch-clonezilla.sh $(CLONEZILLA_PATCHES) $(CLONEZILLA_SCRIPTS)

clonezilla: $(CLONEZILLA_OUT)
	@echo "✅ Built: $(CLONEZILLA_OUT)"

clonezilla-x86:
	$(MAKE) clonezilla CLONEZILLA_ARCH=i686

# The earlier name of clonezilla-x86, kept so existing scripts still work.
clonezilla-i686: clonezilla-x86

# Static binary, same flags as .github/workflows/build-clonezilla-iso.yml so
# it runs on any live environment regardless of the host libc.
$(CLONEZILLA_PBSNBD): $(shell find nbd -name '*.go' -o -name go.mod -o -name go.sum 2>/dev/null)
	@echo "🔨 Building pbsnbd (static linux/$(CLONEZILLA_GOARCH))..."
	@mkdir -p $(CLONEZILLA_CACHE)
	cd nbd && CGO_ENABLED=0 GOOS=linux GOARCH=$(CLONEZILLA_GOARCH) go build -trimpath -ldflags="-s -w" \
		-o $(abspath $(CLONEZILLA_PBSNBD)) ./cmd/pbsnbd

# The command line, static like pbsnbd: the backup wizard runs its
# backup-disk, and both wizards its server-details.
$(CLONEZILLA_CLI): $(shell find cli clientcommon directorybackup machinebackup machinebackuplib pbscommon snapshot nbd tui gui/api gui/imagefs pkg/retry pkg/security -name '*.go' -o -name go.mod -o -name go.sum 2>/dev/null)
	@echo "🔨 Building salvanza-cli (static linux/$(CLONEZILLA_GOARCH))..."
	@mkdir -p $(CLONEZILLA_CACHE)
	cd cli && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=$(CLONEZILLA_GOARCH) go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" \
		-o $(abspath $(CLONEZILLA_CLI)) .

# Stock ISO, downloaded once and cached in dist/clonezilla/.
$(CLONEZILLA_STOCK):
	@echo "⬇️  Downloading Clonezilla live $(CLONEZILLA_VER)-$(CLONEZILLA_ARCH)..."
	@mkdir -p $(CLONEZILLA_CACHE)
	@set -eu; \
	  url="$(CLONEZILLA_MIRROR)/$(CLONEZILLA_VER)/clonezilla-live-$(CLONEZILLA_VER)-$(CLONEZILLA_ARCH).iso"; \
	  echo "   $$url"; \
	  curl -fL --retry 3 -o "$@.tmp" "$$url"; \
	  if [ -n "$(CLONEZILLA_SHA256_FIXED)" ]; then \
	    echo "   verifying sha256"; \
	    echo "$(CLONEZILLA_SHA256_FIXED)  $@.tmp" | sha256sum -c -; \
	  elif [ -n "$(CLONEZILLA_SHA256)" ]; then \
	    echo "   verifying sha256"; \
	    curl -fL --retry 3 -o "$(CLONEZILLA_CACHE)/sha256sum.txt" "$(CLONEZILLA_SHA256)"; \
	    grep "clonezilla-live-$(CLONEZILLA_VER)-$(CLONEZILLA_ARCH).iso" "$(CLONEZILLA_CACHE)/sha256sum.txt" | (cd "$(CLONEZILLA_CACHE)" && sha256sum -c -); \
	  else \
	    echo "   warning: CLONEZILLA_SHA256 not set, skipping checksum verification"; \
	  fi; \
	  mv "$@.tmp" "$@"

$(CLONEZILLA_OUT): $(CLONEZILLA_STOCK) $(CLONEZILLA_PBSNBD) $(CLONEZILLA_CLI) $(CLONEZILLA_DEPS)
	@command -v 7z >/dev/null || { echo "error: 7z not installed (apt install 7zip p7zip-full)" >&2; exit 1; }
	@command -v xorriso >/dev/null || { echo "error: xorriso not installed (apt install xorriso)" >&2; exit 1; }
	@command -v unsquashfs >/dev/null || { echo "error: unsquashfs not installed (apt install squashfs-tools)" >&2; exit 1; }
	@command -v fakeroot >/dev/null || { echo "error: fakeroot not installed (apt install fakeroot)" >&2; exit 1; }
	@test -f /usr/lib/ISOLINUX/isohdpfx.bin || test -f /usr/lib/syslinux/bios/isohdpfx.bin || { echo "error: isohybrid MBR not found (apt install isolinux or syslinux-common)" >&2; exit 1; }
	@echo "🧩 Patching Clonezilla ISO (PBS NBD scripts + main/first-boot menus)..."
	PATCH_DIR="$(abspath clonezilla-patch/patches)" ISO_SQFS=/live/filesystem.squashfs \
		./patch-clonezilla.sh -o "$@" "$(CLONEZILLA_STOCK)" \
		"$(CLONEZILLA_PBSNBD)" "$(CLONEZILLA_CLI)" $(CLONEZILLA_SCRIPTS)
	@echo "✅ Built: $@"

# GUI Build
gui:
	@echo "🎨 Building GUI application (version $(VERSION))..."
	cd gui && wails build -clean -platform $(shell go env GOOS)/$(shell go env GOARCH) \
		-tags "$(WAILS_TAGS)" \
		-ldflags "-X main.appVersion=$(VERSION)"
	@mkdir -p $(BUILD_DIR)
	@cp gui/build/bin/$(GUI_BIN)$(shell go env GOEXE) $(BUILD_DIR)/
	@echo "✅ Built: $(BUILD_DIR)/$(GUI_BIN)"

# GUI Development mode
gui-dev:
	@echo "🚀 Starting GUI in development mode..."
	cd gui && wails dev -tags "$(WAILS_TAGS)"

# Every module that contains Go code and therefore unit tests.
#
# go.work only lists a subset of them: directorybackup, pkg/retry and
# pkg/security are standalone modules and MUST be built with GOWORK=off,
# otherwise the go tool refuses to run ("directory prefix . does not contain
# modules listed in go.work").
WORKSPACE_MODULES  := pbscommon clientcommon machinebackuplib machinebackup snapshot nbd gui gui/api gui/imagefs cli tui
STANDALONE_MODULES := directorybackup pkg/retry pkg/security

# Tests
#
# Coverage is only collected for modules that really contain test files: for a
# package WITHOUT tests `go test -coverprofile` still instruments it and shells
# out to $GOTOOLDIR/covdata, a tool the Go 1.25+ toolchain archives no longer
# ship prebuilt. That would fail the run of a module that has nothing to
# measure (machinebackup). Such modules are still compiled and vetted.
test:
	@echo "🧪 Running tests..."
	@rc=0; \
	run_module_tests() { \
		m="$$1"; gowork="$$2"; \
		if find "$$m" -name '*_test.go' -not -path '*/vendor/*' | grep -q .; then \
			echo "==> $$m"; \
			( cd "$$m" && GOWORK="$$gowork" go test -race -covermode=atomic -coverprofile=coverage.out ./... ) || rc=1; \
		else \
			echo "==> $$m (no test files: compile check only)"; \
			rm -f "$$m/coverage.out"; \
			( cd "$$m" && GOWORK="$$gowork" go test -race ./... ) || rc=1; \
		fi; \
	}; \
	for m in $(WORKSPACE_MODULES); do \
		run_module_tests "$$m" auto; \
	done; \
	for m in $(STANDALONE_MODULES); do \
		run_module_tests "$$m" off; \
	done; \
	echo "📊 Coverage:"; \
	for m in $(WORKSPACE_MODULES); do \
		[ -f $$m/coverage.out ] || continue; \
		printf '  %-22s %s\n' "$$m" "$$( cd $$m && go tool cover -func=coverage.out 2>/dev/null | tail -n1 | tr -s ' \t' ' ' )"; \
	done; \
	for m in $(STANDALONE_MODULES); do \
		[ -f $$m/coverage.out ] || continue; \
		printf '  %-22s %s\n' "$$m" "$$( cd $$m && GOWORK=off go tool cover -func=coverage.out 2>/dev/null | tail -n1 | tr -s ' \t' ' ' )"; \
	done; \
	exit $$rc

test-coverage:
	go tool cover -html=coverage.out -o coverage.html
	@echo "📊 Coverage report generated: coverage.html"

# End-to-end tests: backs up with our CLIs against a real PBS in Docker and
# restores with the official proxmox-backup-client. Needs Docker; see
# testing/e2e/README.md.
test-e2e:
	@echo "🧪 Running end-to-end tests against PBS..."
	./testing/e2e/run.sh

.PHONY: test-e2e

# Security checks
security-check:
	@echo "🔒 Running security checks..."
	@which gosec || go install github.com/securego/gosec/v2/cmd/gosec@latest
	gosec -severity high -confidence high ./...

# Linting
lint:
	@echo "🔍 Running linters..."
	@command -v golangci-lint >/dev/null 2>&1 || go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
	@lint_bin=$$(command -v golangci-lint || echo "$$HOME/go/bin/golangci-lint"); \
	rc=0; \
	for m in $(WORKSPACE_MODULES); do \
		echo "==> $$m"; \
		( cd "$$m" && GOWORK=auto "$$lint_bin" run ./... ) || rc=1; \
	done; \
	for m in $(STANDALONE_MODULES); do \
		echo "==> $$m"; \
		( cd "$$m" && GOWORK=off "$$lint_bin" run ./... ) || rc=1; \
	done; \
	exit $$rc

# Clean build artifacts
clean:
	@echo "🧹 Cleaning build artifacts..."
	rm -rf $(BUILD_DIR)
	rm -rf gui/build
	rm -rf gui/frontend/dist
	rm -f coverage.out coverage.html
	@echo "✅ Clean complete"

# Cross-compile for all platforms
cross-compile: cross-cli-windows cross-cli-linux cross-cli-macos cross-gui-windows
	@echo "✅ All cross-compilation complete"

cross-cli-windows:
	@echo "🪟 Cross-compiling the command line for Windows..."
	@mkdir -p $(BUILD_DIR)/windows
	cd cli && GOWORK=off GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" \
		-o ../$(BUILD_DIR)/windows/$(CLI_BIN).exe .

cross-cli-linux:
	@echo "🐧 Cross-compiling the command line for Linux..."
	@mkdir -p $(BUILD_DIR)/linux
	cd cli && GOWORK=off GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" \
		-o ../$(BUILD_DIR)/linux/$(CLI_BIN) .

cross-cli-macos:
	@echo "🍎 Cross-compiling the command line for macOS..."
	@mkdir -p $(BUILD_DIR)/macos
	cd cli && GOWORK=off GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" \
		-o ../$(BUILD_DIR)/macos/$(CLI_BIN) .
	cd cli && GOWORK=off GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" \
		-o ../$(BUILD_DIR)/macos/$(CLI_BIN)-arm64 .

cross-gui-windows:
	@echo "🪟🎨 Cross-compiling GUI for Windows..."
	cd gui && wails build -clean -platform windows/amd64
	@mkdir -p $(BUILD_DIR)/windows
	@cp gui/build/bin/$(GUI_BIN).exe $(BUILD_DIR)/windows/

# Release preparation
release: clean security-check lint test cross-compile
	@echo "📦 Preparing release v$(VERSION)..."
	@mkdir -p $(BUILD_DIR)/release
	cd $(BUILD_DIR)/linux && tar -czf ../release/salvanza-cli-$(VERSION)-linux-x64.tar.gz $(CLI_BIN)
	cd $(BUILD_DIR)/windows && zip ../release/salvanza-cli-$(VERSION)-windows-x64.zip $(CLI_BIN).exe
	cd $(BUILD_DIR)/macos && tar -czf ../release/salvanza-cli-$(VERSION)-macos-x64.tar.gz $(CLI_BIN)
	mkdir -p $(BUILD_DIR)/macos-arm64 && cp $(BUILD_DIR)/macos/$(CLI_BIN)-arm64 $(BUILD_DIR)/macos-arm64/$(CLI_BIN)
	cd $(BUILD_DIR)/macos-arm64 && tar -czf ../release/salvanza-cli-$(VERSION)-macos-arm64.tar.gz $(CLI_BIN)
	@echo "✅ Release packages ready in $(BUILD_DIR)/release/"
	@ls -lh $(BUILD_DIR)/release/

# Development setup
dev-setup: install-deps
	@echo "🔧 Setting up development environment..."
	go mod download
	cd gui/frontend && npm install
	@echo "✅ Development environment ready"

.PHONY: gui-dev cross-compile cross-cli-windows cross-cli-linux cross-cli-macos cross-gui-windows release dev-setup security-check lint test-coverage
