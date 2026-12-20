# Build Instructions

This builds Salvanza for Proxmox Backup Server: the GUI (`salvanza-gui`), the background service (`salvanza-svc`), the command line (`salvanza-cli`), the Windows installer (MSI), the Linux packages (.deb, .rpm and Arch, with `make deb`, `make pkgfedora` and `make pkgarch`) and the bare-metal recovery ISO (`make clonezilla`).

## Tools

| Tool | Version | Needed for |
|---|---|---|
| Go | 1.25 or later (the modules say `go 1.25`) | everything |
| Wails CLI | v2.13.0 (`go install github.com/wailsapp/wails/v2/cmd/wails@v2.13.0`) | the GUI on Windows |
| Node.js and npm | a current LTS | only to rebuild the frontend; the built frontend in `gui/frontend/dist` is committed |
| C compiler | MinGW-w64 gcc on Windows, gcc on Linux | the GUI (cgo) |
| GTK3 and WebKitGTK dev packages | `libgtk-3-dev`, `libwebkit2gtk-4.1-dev` (4.0 also works) | the GUI on Linux |
| WiX Toolset 3 | 3.14 (`wix314-binaries.zip` is enough) | the MSI |
| `dpkg-dev` | | the .deb |
| Docker | | the .rpm, and the optional Docker build of the Windows GUI |

On Windows, Go and MinGW can come from Chocolatey (in an elevated PowerShell):

```powershell
choco install go
choco install mingw
```

Then open a new, non-elevated shell and check `go version` and `gcc --version`.

## The workspace

`go.work` lists `gui`, `gui/api`, `gui/imagefs`, `cli`, `pbscommon`, `clientcommon`, `machinebackuplib`, `machinebackup`, `snapshot` and `nbd`. `directorybackup`, `pkg/retry` and `pkg/security` are separate modules and are not in it. `directorybackup`, `machinebackup` and `nbd` are libraries now: the program is `cli` (`salvanza-cli`), whose `go.mod` points at all of them, so it is built with `GOWORK=off` ([below](#command-line)).

## GUI and service (Windows)

From `gui/`:

```powershell
wails build -clean -ldflags "-X main.appVersion=2.0.0"
go build -tags service -trimpath -ldflags "-s -w -X main.appVersion=2.0.0" -o build\bin\salvanza-svc.exe
```

This gives `gui\build\bin\salvanza-gui.exe` (the app) and `gui\build\bin\salvanza-svc.exe` (the background service, which also takes `-list-sets`, `-undelete` and `-rollback`). Keep them in the same folder. The app finds its brand from its file name (`gui/brand.go`): `salvanza-gui.exe` is Salvanza, and a copy named `nimbusbackup-gui.exe` or `etitechbackup-gui.exe` (with the service as `nimbusbackup-svc.exe` or `etitechbackup-svc.exe`) is that brand, with its own folders. Use the version from `gui/wails.json` (`productVersion`).

The app's Help page shows the manuals from `gui/docs/`, copies of `docs/manual/GUI.md`, `WEB.md`, `CLI.md`, `BMR.md` and `docs/RESTORE_GUIDE.md`. No build step copies them: after editing a manual in `docs/`, copy it over the one in `gui/docs/` yourself. `TestEmbeddedManualsMatchDocs` (`gui/manuals_test.go`, part of `make test`) fails while the copies differ.

To build the Windows GUI on Linux, `./build_gui_windows_docker.sh` runs `wails build` in a `golang:1.25` container. It does not build the service.

## Command line

`salvanza-cli` is one program with the commands `backup-folder`, `backup-disk` and `attach-nbd` (Linux only). From `cli/`, with `GOOS` set to `windows` or `linux`:

```sh
GOWORK=off CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=2.0.0" -o ../dist/salvanza-cli .
```

Add `.exe` on Windows; for the MSI, write it to `gui\build\bin\salvanza-cli.exe`. `make cli` does the same for the host system. The earlier tool names ([CLI.md](docs/manual/CLI.md#earlier-names)) are not built any more: the Linux packages install `proxmoxbackup-directory`, `proxmoxbackup-machine` and `proxmoxbackup-nbd` as links to `salvanza-cli`, and the MSI installs `.cmd` files from `installer/wix/cli-aliases/`.

The bare-metal restore ISO has the nbd code on its own as `pbsnbd`, built from `nbd/cmd/pbsnbd` ([below](#bare-metal-recovery-iso)).

## Windows installer (MSI)

Build the app, the service and `salvanza-cli.exe` into `gui\build\bin` first (above), then:

```powershell
cd installer\wix
.\build-msi.ps1                       # version from gui\wails.json
.\build-msi.ps1 -Version 2.0.0 -WixDir C:\Dev\tools\wix314
```

The result is `installer\wix\out\Salvanza-<version>-windows-x64.msi`. The version must be three numbers (`x.y.z`). WiX is looked for in `-WixDir`, then on `PATH`.

On Linux, `make msi` (`installer/wix/build_msi_linux.sh`) builds the app, the service and `salvanza-cli` in a `golang:1.25` container and runs WiX under Wine in another container, so the host needs only Docker. It writes one MSI per brand (Salvanza, Nimbus Backup, Etitech Backup), `<Brand>-<version>-windows-x64.msi`, to `dist/`. Two legacy builds use the same script with go-legacy-win7 (pinned, checksum checked) and are in every release as best-effort support: `make msi-win7` for Windows 7, 8 and 8.1 (`<Brand>-<version>-windows7-x64.msi`, and the command line on its own as `salvanza-cli-<version>-windows7-x64.zip`), and `make msi-win7-x86` for 32-bit Windows 7 to 10 (`<Brand>-<version>-windows7-x86.msi`, a 32-bit package that 64-bit Windows refuses, and `salvanza-cli-<version>-windows7-x86.zip`).

GitHub builds the same two for every `v*` tag and puts them in the release; if their build fails, the release goes out without them and its notes say so. On a branch they are built on request, not on every push: in **Actions**, open **Build and Release**, click **Run workflow**, pick the branch (normally `develop`), tick **Also build the Windows 7 installers** and run it. The run's **Artifacts** then include `Salvanza-windows7-x64` and `Salvanza-windows7-x86`, each with the three brands' installers and the command line zip. From the command line: `gh workflow run build-and-release.yml --ref develop -f legacy_windows=true`. GitHub builds them on Windows, without Docker or Wine, with `installer\wix\build-msi-win7.ps1 -Arch amd64` (or `-Arch 386`), which gives the same files and also works on a Windows build machine with Git, Node.js and WiX 3; it fetches go-legacy-win7 itself.

## Release file names

Every file in a release is named `<name>-<version>-<system>-<processor>`, with the processor as Windows names it: `x64` (64-bit PC), `x86` (32-bit PC) or `arm64` (64-bit Arm). There is no `v` before the version.

| File | What it is |
|---|---|
| `Salvanza-<version>-windows-x64.msi` (and `NimbusBackup-`, `EtitechBackup-`) | Windows installer |
| `Salvanza-<version>-windows7-x64.msi`, `-windows7-x86.msi` | Windows 7, 8 and 8.1 and 32-bit Windows (legacy, best effort) |
| `Salvanza-BMR-<version>-x64.iso` | Bare-metal restore ISO |
| `Salvanza-BMR-<version>-x86.iso` | 32-bit ISO (legacy, best effort) |
| `salvanza-cli-<version>-<system>-<processor>.zip` / `.tar.gz` | Command line only: `windows-x64` (.zip), `linux-x64`, `linux-arm64`, `macos-x64`, `macos-arm64`, `freebsd-x64`, `openbsd-x64`, `netbsd-x64`, `solaris-x64`; legacy `windows7-x64` and `windows7-x86` (.zip) |
| `salvanza-service-<version>-linux-x64.tar.gz`, `-linux-arm64.tar.gz` | Service and command line for Linux without a package |
| `salvanza-service-<version>-macos-x64.tar.gz`, `-macos-arm64.tar.gz` | Service (launchd daemon) and command line for macOS: `make service-archive-macos` or `packaging/build-linux-package.sh macos-service` |
| `SHA256SUMS.txt` | Checksums of every file |

The .deb, .rpm and Arch packages keep the names their package tools give them: `salvanza_<version>_amd64.deb`, `salvanza-<version>-1.fc44.x86_64.rpm`, `salvanza-<version>-1-x86_64.pkg.tar.zst`, and the `arm64` / `aarch64` ones.

The command line archives are built by GoReleaser ([.goreleaser.yaml](.goreleaser.yaml)) in the **Command line archives** job of Build and Release, as a snapshot on every push; on a `v*` tag the release job publishes them with every other file under one `SHA256SUMS.txt`. Locally: `goreleaser release --snapshot --clean --skip=publish` writes them to `dist/`.

## Linux packages

```sh
packaging/debian/build-deb.sh [output-dir]     # .deb, on Debian, Ubuntu or Mint; default output dist/
packaging/fedora/build-rpm.sh [output-dir]     # .rpm, in a fedora:44 Docker container
```

Both take the version from `gui/wails.json`, or from `PBS_VERSION`. The .deb build host needs Go, `dpkg-dev` and the GTK3 and WebKitGTK dev packages. Build release .debs on Ubuntu 22.04 (a container is fine) with `libwebkit2gtk-4.1-dev`: the package then depends on WebKitGTK 4.1 and glibc 2.34, which Ubuntu 22.04 and 24.04, Mint 21 and Debian 12 and 13 all have. A .deb built against WebKitGTK 4.0 (Mint 21's dev package) does not install on Debian 13 or Ubuntu 24.04, and one built on a newer system needs a newer glibc than Mint 21 has; the .rpm build host needs only git and Docker. See [packaging/debian/README.md](packaging/debian/README.md) for what the packages install. `make deb` and `make pkgfedora` call the same scripts.

The Arch package is built on Arch with `make pkgarch`: it stages a source tarball from the working tree and runs `makepkg` on [packaging/arch/PKGBUILD](packaging/arch/PKGBUILD), which lists the build host's packages.

## Bare-metal recovery ISO

`make clonezilla` downloads the stock Clonezilla live ISO (version `CLONEZILLA_VER`, 3.3.3-37 by default, cached in `dist/clonezilla/`), builds `pbsnbd`, and patches it and the restore scripts into `dist/Salvanza-BMR-<version>-x64.iso`. It needs network access, `7z`, `xorriso`, `squashfs-tools`, `fakeroot`, `patch` and the isolinux MBR, and is not part of `make all`. See [PATCH-CLONEZILLA.md](PATCH-CLONEZILLA.md).

`make clonezilla-x86` (earlier name `clonezilla-i686`) builds the 32-bit ISO, `dist/Salvanza-BMR-<version>-x86.iso`, for computers whose processor cannot run 64-bit programs: the same scripts on Clonezilla live 3.2.0-5-i686, Clonezilla's last 32-bit release (checked against its known SHA-256, cached in `dist/clonezilla/i686/`), with `pbsnbd` and `salvanza-cli` built for 32-bit Linux (GOARCH=386). Build and Release builds it for every `v*` tag (job "Build Bare Metal Restore ISO (32-bit)") and puts it in the release, which goes out without it if that build fails; on a branch, tick **Also build the 32-bit restore ISO** in a run by hand, or run the "Build Bare Metal Restore ISO" workflow by hand with the processor x86 (artifact `Salvanza-BMR-x86`). See [the 32-bit ISO](docs/manual/BMR.md#12-the-32-bit-iso-for-computers-without-64-bit-support).

GitHub Actions builds the same ISO with the workflow **Build Bare Metal Restore ISO** (`.github/workflows/build-clonezilla-iso.yml`, which keeps the stock ISO in the Actions cache). **Build and Release** calls it on every `v*` tag, so the ISO is in the release with its checksum and build attestation like the other files, and on a branch push or pull request that changes something in the ISO (`clonezilla-patch/`, `nbd/`, `pbscommon/`, `pkg/retry/`, `patch-clonezilla.sh`, `go.work`, the `Makefile` or the ISO workflow); a development build is `Salvanza-BMR-<version>-dev-<commit>-x64.iso`, in the run's artifact `Salvanza-BMR-x64`. It can also be run by hand, and **Add the BMR ISO to a release** adds an ISO to an existing release.

## Tests

`make test` runs `go test -race` in every module (the separate modules with `GOWORK=off`). `make test-e2e` backs up with `salvanza-cli` against a real PBS in Docker and restores with the official client; see `testing/e2e/README.md`.

### 32-bit must keep compiling

The optional 32-bit builds (the 32-bit Windows installer, the 32-bit recovery ISO) and 32-bit Linux and Arm are built from the same code, so a change must keep compiling and passing as 32-bit too. Much 32-bit breakage builds fine on 64-bit: an `int64` field that is `int32` on 386 (`unix.Timespec`), a constant above 2^31 used as an `int`, a Windows structure padded for 64-bit only. Run the check before a push, on Linux x86-64 with Go:

```sh
bash scripts/check-32bit.sh
```

It vets the app, the service, the command line and the backup code for `windows/386`, compiles the Windows-only tests for `windows/386` (`gui`, `snapshot`), builds the command line, the service and `pbsnbd` for `linux/386` and `linux/arm` (GOARM=7), vets the text-mode window for `linux/386`, and runs the Linux tests of the other modules as 32-bit programs. It takes about 3.5 minutes on 4 CPUs with empty Go caches, and seconds when little has changed. It prints PASS or FAIL per step. GitHub runs it on every push and pull request (Build and Release, job **32-bit builds**), and a release waits for it.

## Makefile

On Linux (or with GNU make and a POSIX shell on Windows) the Makefile runs the same commands: `make cli` (`salvanza-cli` in `dist/`), `make gui`, then `make service` (in that order: `wails build -clean` empties `gui/build/bin`), `make all` for all three, `make deb`, `make pkgfedora`, `make pkgarch`, `make msi` (the Windows MSIs, built on Linux with Docker and Wine), `make clonezilla`, `make test`, `make test-e2e`, `make clean`. `make help` lists them. The version comes from `gui/wails.json`.
