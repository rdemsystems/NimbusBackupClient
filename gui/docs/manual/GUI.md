# Salvanza GUI: user manual

This manual covers the graphical client (the GUI) of Salvanza for Proxmox Backup Server, formerly Proxmox Backup Client, on Windows and Linux. It applies to version 2.1 (see the [changelog](../../CHANGELOG.md)).

For the command line, `salvanza-cli`, see [CLI.md](CLI.md). For restoring a whole machine onto bare metal see [BMR.md](BMR.md).

## Contents

1. [What the GUI does](#1-what-the-gui-does)
2. [Install and start](#2-install-and-start)
3. [The window](#3-the-window)
4. [Adding a PBS server](#4-adding-a-pbs-server)
5. [One-off backups](#5-one-off-backups)
6. [Backup Sets](#6-backup-sets)
7. [Incremental folder backups (change detection)](#7-incremental-folder-backups-change-detection)
8. [The backup progress card](#8-the-backup-progress-card)
9. [Restore](#9-restore)
10. [Undelete](#10-undelete)
11. [Roll back](#11-roll-back)
12. [Reports](#12-reports)
13. [Message Log and log files](#13-message-log-and-log-files)
14. [Preferences](#14-preferences)
15. [Background service, tray and closing the window](#15-background-service-tray-and-closing-the-window)
16. [Compatibility with the official Proxmox client](#16-compatibility-with-the-official-proxmox-client)
17. [Troubleshooting](#17-troubleshooting)
18. [Manage a server](#18-manage-a-server)

## 1. What the GUI does

The GUI backs up Windows and Linux computers to a Proxmox Backup Server (PBS) and restores from it.

* **Folder backups** store one or more folders as a file archive (pxar). You can browse them and restore single files.
* **Machine backups** store whole physical disks as images. You restore them onto bare metal with the Clonezilla ISO ([BMR.md](BMR.md)), or onto Proxmox VE if you stored them as a `vm` snapshot. You can also browse a machine backup in Restore and take single files out of it ([section 9.6](#96-files-from-a-machine-backup)).
* **Backup Sets** are named, saved jobs that run on their triggers: at set times, when something happens on the computer, when their server can be reached, or when you click Run Now. **One-off backups** run once and are not saved.
* **Change detection** (Metadata mode) makes repeat folder backups read only new and changed files. See [section 7](#7-incremental-folder-backups-change-detection).
* **Undelete** finds files that have gone from a Backup Set's folders and puts them back. **Roll back** returns a set's folders to how they were at a chosen backup, with a preview first and Undo afterwards. Both work for folder and machine sets.
* **Client-side encryption** encrypts every chunk before it leaves the machine, using a standard PBS key file.
* **A background service** (Windows and Linux) runs the Backup Sets on their triggers when nobody is signed in and the GUI is closed.

## 2. Install and start

### Windows

Each release on the [releases page](https://github.com/salvanza/salvanza_client/releases) has the installer, `Salvanza-<version>-windows-x64.msi` (a branded build has its own, such as `NimbusBackup-<version>-windows-x64.msi`). Check it against `SHA256SUMS.txt`:

```powershell
Get-FileHash .\<downloaded file> -Algorithm SHA256
```

The installer installs the app (`salvanza-gui.exe`), its background service (`salvanza-svc.exe`) and the command line (`salvanza-cli.exe`, [CLI.md](CLI.md)) under `C:\Program Files\Salvanza\`, adds that folder to the system `PATH`, installs the service as `salvanza-svc` (display name "Salvanza for Proxmox Backup Server Service") and starts it, and adds a Start menu entry and an entry in Programs and Features. Its **Start Salvanza for Proxmox Backup Server when a user signs in** tick box, after the installation folder, starts the app in the tray for every user who signs in; it is unticked unless you turned it on in an earlier install, and the service runs the Backup Sets either way. Running a newer MSI upgrades in place and keeps that choice. To remove it and choose whether to keep the settings (servers and tokens, Backup Sets, keys, reports and logs), use **Change** in Programs and Features (**Modify** in Windows 11 Settings > Apps), then **Remove**; plain **Uninstall** keeps them without asking.

**Upgrading from Proxmox Backup Client.** Salvanza is the new name of Proxmox Backup Client. Its installer removes an installed Proxmox Backup Client (or another brand's build, such as Nimbus Backup) as it would an older version of itself, closes its app and removes its service, `ProxmoxBackupClientSVC`. When the new service first starts, it moves the earlier settings, `C:\ProgramData\ProxmoxBackupClient`, to `C:\ProgramData\Salvanza`, so the PBS servers, keys, Backup Sets and history carry on, and keeps a copy of the settings files in `C:\ProgramData\Salvanza\pre-salvanza-<date>`. The app does the same for the folders of each user (`%APPDATA%\ProxmoxBackupClient`, `%LOCALAPPDATA%\ProxmoxBackupClient` and `%USERPROFILE%\.proxmox-backup-guardian`) the first time that user starts it. Nothing is moved when the new folder already has settings. The start-at-sign-in choice carries over too.

Start **Salvanza for Proxmox Backup Server** (`salvanza-gui.exe`). Without the service, start it with **Run as administrator**: administrator rights are needed for VSS (consistent snapshots of files that are open) and for machine backups. With the service running, backups go through the service, which has those rights, and the app asks for administrator rights once to connect to it ([section 15](#connecting-to-the-background-service)).

The builds are not code signed. Windows SmartScreen or Defender may warn about an unknown or machine-learning flagged program (`!ml`). This is a known false positive for unsigned Go programs. Verify the hash instead.

Only one copy of the GUI runs at a time on Windows. Starting it again brings the running copy forward.

#### Windows 7 (a separate build, best effort)

Go, which Salvanza is written in, stopped running on Windows 7, 8 and Server 2008 R2 and 2012 with Go 1.21. For those systems there is a separate build, `Salvanza-<version>-windows7-x64.msi` (and the command line alone, `salvanza-cli-<version>-windows7-x64.zip`), made from the same source with [go-legacy-win7](https://github.com/thongtech/go-legacy-win7), a community build of the same Go release with that support put back. Everything else is the regular installer: the app, the background service and the command line, installed the same way.

It is in every release from 2.1 on, under "Legacy systems", with the 32-bit build, `Salvanza-<version>-windows7-x86.msi`. For a development build, run **Build and Release** by hand in the project's GitHub **Actions** with **Also build the Windows 7 installers** ticked: the run's **Artifacts** then hold `Salvanza-windows7-x64` and `Salvanza-windows7-x86`. Or build it with `make msi-win7` ([BUILD.md](../../BUILD.md)). It comes with no warranty, including on performance, and may get Go's security fixes later than the regular installer.

* **Best effort.** It is tested on Windows 7 Professional SP1 (64-bit, with no updates beyond SP1): the installer, the background service, folder backups with shadow copies (VSS), encrypted backups and restores, Undelete, Roll back, the command line, the text-mode window and the app. It is not the main build: a problem that only shows there may wait for a later release. Windows 7 itself has had no security updates since January 2020 (2023 with the paid extended updates); keep such a computer off the open internet.
* **The app needs the WebView2 Runtime, version 109**, the last one for Windows 7, 8 and 8.1 (January 2023). Install it yourself before opening the app: see [Installing WebView2 109 on Windows 7, 8 and 8.1](#installing-webview2-109-on-windows-7-8-and-81), which also works on a computer with no internet. The installer warns when it is missing, then carries on (a silent install, `msiexec /quiet`, does not stop for it). The background service, the scheduled backups and the command line (with `salvanza-cli tui`, the text-mode window) work without it; only the app's window needs it.
* Install it only on Windows 7, 8 and 8.1, Server 2008 R2 and 2012 (R2). On Windows 10 and later use the regular installer, which follows Go's own security fixes first.
* **32-bit Windows** has its own installer from the same build, `Salvanza-<version>-windows7-x86.msi` (and `salvanza-cli-<version>-windows7-x86.zip`), for 32-bit Windows 7, 8, 8.1 and 10: the regular installers are 64-bit only. Like the 64-bit Windows 7 build it is best effort, and it is in every release from 2.1 on under "Legacy systems" (or build it with `make msi-win7-x86`, or the same GitHub run as above). It is tested on Windows 7 Ultimate SP1 (32-bit) and Windows 10 (32-bit): the installer and an upgrade, the background service, folder backups with shadow copies (VSS), a backup of the whole system disk, the text-mode window and the app. On 64-bit Windows it refuses to install and says to use the 64-bit installer: Windows makes shadow copies (VSS) only for 64-bit programs there, so a 32-bit copy could not back up open files. For the app, 32-bit Windows 7 needs the WebView2 Runtime 109 "for x86 based Editions" from the same catalog page.
* **The app draws its own icons**, so they show on Windows 7 as on any other system, without a font update. Only the text of a run's log, shown by **View log**, may still have a warning sign that Windows 7 draws as an empty box until it has Microsoft's update [KB2729094](https://www.catalog.update.microsoft.com/Search.aspx?q=KB2729094) (a newer Segoe UI Symbol font).

#### Installing WebView2 109 on Windows 7, 8 and 8.1

On Windows 7, 8 and 8.1 the app cannot download WebView2 itself: Microsoft's current WebView2 installer no longer runs there (error 0x8007007F), and on Windows 7 the download itself fails. So when WebView2 is missing, the Windows 7 installer shows a warning page (the install still completes), and the app, when started, says it needs WebView2 109 and offers to open these steps. Install version 109 by hand. It takes a few minutes, and the computer does not need an internet connection: only the download does.

1. On any computer with internet, open the [Microsoft Update Catalog](https://www.catalog.update.microsoft.com/Search.aspx?q=webview2%20109) and download "Microsoft Edge-WebView2 Runtime Version 109 Update for x64 based Editions (Build 109.0.1518.140)", or the "x86 based Editions" one for 32-bit Windows. It is one file of about 150 MB, named `microsoftedgestandaloneinstallerx64_<...>.exe` (or `x86`).
2. Copy it to the Windows 7, 8 or 8.1 computer, for example on a USB stick.
3. Open a command prompt as administrator (right-click Command Prompt, Run as administrator), go to the folder with the file, and run:
   ```
   microsoftedgestandaloneinstallerx64_<...>.exe /silent /install "appguid={F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}&appname=Microsoft%20Edge%20WebView2%20Runtime&needsadmin=true"
   ```
   It shows nothing and finishes in about a minute. It installs WebView2 for every account on the computer, not the Edge browser. Afterwards it may try to reach Microsoft's update service, which no longer serves Windows 7; that does no harm. The `appguid` part is needed: without it the installer stops with error 0x80040c01.
4. Check that "Microsoft Edge WebView2 Runtime 109.0.1518.140" is in Control Panel, Programs and Features, then open the app.

Another way, if the command in step 3 does not work for you (thanks to andrixnet in [#162](https://github.com/Salvanza/salvanza_client/issues/162)): open the downloaded file with [7-Zip](https://www.7-zip.org/), extract `MicrosoftEdge_X64_109.0.1518.140.exe.{0D50BFEC-CD6A-4F9A-964C-C7416E3ACB10}` (some 7-Zip versions show it only after you open the file a second time), rename it to `MicrosoftEdge_X64_109.0.1518.140.exe`, and run it from a command prompt opened as administrator:
```
MicrosoftEdge_X64_109.0.1518.140.exe --msedgewebview --system-level --verbose-logging --do-not-launch-msedge
```
The result is the same: WebView2 109 for every account, without the Edge browser. For 32-bit Windows the file names say `X86` instead of `X64`.

Both ways were tested on Windows 7 Professional SP1 (64-bit) with no internet connection.

### Linux

* **Packages**: `.deb` (Debian, Ubuntu, Mint), `.rpm` (Fedora), an Arch package (built from [packaging/arch/PKGBUILD](../../packaging/arch/PKGBUILD) with `make pkgarch`) and an Alpine package ([below](#alpine)), package name `salvanza`. They install the app in `/usr/lib/salvanza/` (started by `/usr/bin/salvanza-gui`), the command line `salvanza-cli` ([CLI.md](CLI.md)), the manuals, the background service (turned on by a fresh install) and one menu entry, **Salvanza for Proxmox Backup Server**, which starts the app as you. With the service it asks for your password once to connect to it ([section 15](#connecting-to-the-background-service)). For the few things that need the app itself as root (machine backups without the service, restoring into folders only root may write), the app offers **Restart as administrator**, which runs `salvanza-gui-root` (pkexec from the desktop, sudo from a terminal). The `salvanza` package replaces the earlier `proxmoxbackupclient` (and `pbsgo`) package; the service moves the earlier settings, `/var/lib/proxmoxbackupclient`, to `/var/lib/salvanza` the first time it starts, and the app moves each user's `~/.proxmox-backup-guardian` to `~/.salvanza`, keeping a copy of the settings files in a `pre-salvanza-<date>` folder there.

The app needs the WebKitGTK runtime that Wails programs use; most desktop distributions already have it. Folder backups run as a normal user. **Machine** backups need root. Linux has no VSS: a consistent snapshot of a mounted disk needs the `elastio-snap` (or `dattobd`) kernel module loaded and root rights. Installing the module is described below.

#### Alpine

Alpine Linux 3.22 and newer (x86_64 and aarch64) has its own package, `salvanza-<version>-r0-x86_64.apk` or `...-r0-aarch64.apk`: the app, the background service, the command line and the menu entry, as the other Linux packages. The app is built against musl and webkit2gtk-4.1. Tested on Alpine 3.23.

1. From the [releases page](https://github.com/salvanza/salvanza_client/releases), download the `.apk` and check it against `SHA256SUMS.txt`.
2. As root, install it. The project has no apk repository, so the package is signed with a throwaway key that apk does not know, and apk is told to accept it:
   ```
   apk add --allow-untrusted salvanza-<version>-r0-<x86_64 or aarch64>.apk
   ```
   apk fetches GTK 3, WebKitGTK 4.1 and polkit from Alpine's own repositories (the `main` and `community` ones must be enabled, as they are by default).
3. A fresh install adds the service to the default run level and starts it (`rc-service salvanza status`). The app needs a desktop session (X11 or Wayland) and, for the administrator password, a polkit agent (the one of your desktop). Without a desktop, use the [text-mode window](TUI.md): `salvanza-cli tui` as root.

`apk del salvanza` stops the service, takes it out of the run level and removes the program; the settings, Backup Sets and keys in `/var/lib/salvanza` are kept. An earlier install from the service archive below is taken over by the package (same files and same init script), so no `install.sh remove` is needed first. The snapshot module installer that the other packages bring does not know Alpine, so the package leaves it out.
#### Linux without a package (Slackware, Alpine and others)

Slackware, Gentoo, Void and other Linux systems have no Salvanza package (Alpine has [one](#alpine), which is the better choice there if you want the app). For them each release has the **service archive**: the background service and the command line, with a script that installs them. It has no app: you set up servers and Backup Sets in the [text-mode window](TUI.md), and the service runs them. Both programs are static, so the same archive works with glibc (Slackware) and musl (Alpine).

1. From the [releases page](https://github.com/salvanza/salvanza_client/releases), download `salvanza-service-<version>-linux-x64.tar.gz` (or `-linux-arm64.tar.gz` for 64-bit ARM) and check it against `SHA256SUMS.txt`:
   ```
   sha256sum salvanza-service-<version>-linux-x64.tar.gz
   ```
2. Unpack it and, as root, run its install script:
   ```
   tar xzf salvanza-service-<version>-linux-x64.tar.gz
   cd salvanza-service-<version>-linux-x64
   sh install.sh
   ```
   It puts the service in `/usr/libexec/salvanza/salvanza-svc` and the command line in `/usr/bin/salvanza-cli`, then sets the service up to start with the computer, for the service manager it finds, and starts it:

   | Service manager | Systems | What `install.sh` sets up |
   |---|---|---|
   | Slackware's rc.d | Slackware | `/etc/rc.d/rc.salvanza`, started from `/etc/rc.d/rc.local` and stopped from `/etc/rc.d/rc.local_shutdown` |
   | OpenRC | Alpine, Gentoo | `/etc/init.d/salvanza`, in the default run level |
   | SysV init | Devuan, Debian with sysvinit | `/etc/init.d/salvanza`, turned on with `update-rc.d`, `chkconfig` or links in `/etc/rcN.d` |
   | systemd | Most others | `/etc/systemd/system/salvanza.service` (where there is a package, use the package instead) |

   It ends by saying which one it used. On a computer with none of these it installs the command line only and says so.
3. As root, start the text-mode window and add your PBS server and Backup Sets:
   ```
   salvanza-cli tui
   ```

**Updating.** Download the new archive and run its `sh install.sh` the same way. It stops the service, replaces both programs and starts it again; the settings, Backup Sets and keys in `/var/lib/salvanza/` are kept. There is no package manager to tell you about a new version, so look at the releases page now and then.

**Removing.** Run `sh install.sh remove` as root, from the archive's folder. It stops the service, removes its start-up entries and both programs, and keeps `/var/lib/salvanza/`; delete that folder yourself to remove the settings.

**Controlling the service.** `/etc/rc.d/rc.salvanza start|stop|restart|status` on Slackware, `rc-service salvanza start|stop|status` on OpenRC, `/etc/init.d/salvanza start|stop|status` with SysV init. More in [Linux service](#linux-service).

Devuan does not need the archive: the `.deb` installs the app, the command line and the service, and uses SysV init there.

### Linux snapshots: installing elastio-snap or dattobd

A machine backup of a running Linux computer reads each mounted partition through a snapshot, as Windows does with VSS, so the image is consistent. Linux has nothing built in for this, so the app uses a kernel module: `elastio-snap` or `dattobd` (elastio-snap is a fork of dattobd). A folder backup uses the same snapshot when its Backup Set has **Use VSS (Windows Shadow Copy / Linux Snapshot)** ticked, and so needs the module and root too; unticked, it reads the folders as they are. Neither module can snapshot **btrfs**, the default file system of Fedora: there, untick it for folder sets, and a machine set needs **Use snapshots** off (with its acceptance box) for its btrfs partitions.

A machine backup needs three things:

1. **One of the modules loaded.** If both are loaded, the app uses elastio-snap.
2. **Root rights.** The background service has them. Without it, use **Restart as administrator**, or run `salvanza-cli backup-disk` with `sudo`.
3. **At least 10% of each snapshotted file system free.** The modules keep the snapshot's copy-on-write file on the file system they snapshot, and with less room taking the snapshot fails (or the file fills up during the backup). The run stops before it starts, saying which volume is too full, how much is free and how much more is needed. The same check applies to a folder backup that uses a snapshot, and to `salvanza-cli backup-folder` and `backup-disk`.

**Install the module through DKMS** (Dynamic Kernel Module Support). A kernel module is built for one kernel. DKMS builds it again for each new kernel when the kernel is updated, so the module keeps loading. A module built with plain `make install` is left behind by the next kernel update, and machine backups stop until it is built again.

**Load it at every start.** A backup run as root loads an installed module by itself, but the app in your own window cannot, so the machine backup screen says no module is loaded until something has loaded it. The steps below add a file in `/etc/modules-load.d/` for this.

#### Install it from the app

The easiest way, on Debian, Ubuntu, Linux Mint, Fedora, the RHEL family and Arch Linux: when no module is loaded, the machine backup screen's yellow box has **Install it for me**. It runs the installer the `.deb`, `.rpm` and Arch packages bring, in `/usr/share/salvanza/elastio-snap/`, which builds elastio-snap from the source packaged with it ([the project's script](#elastio-snap-with-the-projects-script), below), loads it, and loads it at every start. It asks for an administrator's password, installs the build tools and kernel headers with apt, dnf or pacman (a download of a few hundred MB, so it needs the internet), and takes a few minutes; its output shows as it runs. When it ends, the box says **Snapshot module loaded: elastio-snap**.

With **Secure Boot** on, the kernel loads the module only once its signing key is approved, which you do once, at the next restart. The app asks you first for a one-time password of 8 to 16 letters and digits, then:

1. Restart the computer.
2. A blue screen, **Perform MOK management**, appears: press a key within 10 seconds (if you miss it, the computer starts as usual with nothing enrolled; use **Install it for me** again to ask again).
3. Choose **Enroll MOK**, then **Continue**, then **Yes**.
4. Type the one-time password, then choose **Reboot**. The blue screen may read the keyboard as an American (US) one.

Until that restart the box gives these steps instead of the button. From a terminal, `sudo salvanza-cli install-snapshot-module` does the same ([CLI.md](CLI.md#installing-the-snapshot-module-linux)).

The approval screen is shim's, so this works on computers that start through shim, as Ubuntu, Debian, Linux Mint and Fedora do. Arch Linux with Secure Boot usually starts with the owner's own keys instead (`sbctl`): there the installer stops before building anything and says so. Sign the module with your own key, or turn Secure Boot off.

On Arch Linux, pacman installs only what is missing and does not refresh its package lists (Arch does not support that without updating the whole system). If it cannot find a package, or the computer runs a kernel an update has since replaced, the installer says so: update with `sudo pacman -Syu`, restart, and try again.

What to install by hand (tested in November 2026):

| Distribution | Install | Tested |
|---|---|---|
| Ubuntu, Linux Mint, Debian | dattobd from Datto's packages ([below](#dattobd-from-datto-packages-debian-ubuntu-mint)), or elastio-snap with the project's script ([below](#elastio-snap-with-the-projects-script)) | Both, on Linux Mint 21.3 (Ubuntu 22.04 base) with kernel 5.15: dattobd 0.12.2, and elastio-snap 0.12.11 by hand and with the script. An earlier test built and ran elastio-snap 0.12.11 on Debian 13 with kernel 6.12 |
| Fedora | elastio-snap with the project's script ([below](#elastio-snap-with-the-projects-script)) | Fedora 44 with kernel 7.2, the kernel it has after its updates: the script's patched build loads at every start and takes snapshots. Unpatched elastio-snap builds only on Fedora 44's release kernel, 6.19 ([kernel 7](#kernel-7)) |
| RHEL, AlmaLinux, Rocky Linux 8 to 10 | dattobd from Datto's packages, or elastio-snap with the project's script | Not tested |
| Arch Linux, Manjaro, EndeavourOS | elastio-snap with the project's script ([below](#elastio-snap-with-the-projects-script)) | Arch Linux with kernel 7.2: the script's patched build of elastio-snap 0.12.11, started from **Install it for me**, loads at every start and takes snapshots |

Elastio's own package repositories, named in elastio-snap's INSTALL.md, no longer answer, and no repository has an `elastio-snap-dkms` package (the app's .deb suggests Datto's `dattobd-dkms` instead). elastio-snap is built from source: the project's script does it, and the steps by hand follow it. Use the maintained fork, [Axcient/elastio-snap](https://github.com/Axcient/elastio-snap) (branch `develop`): the original `elastio/elastio-snap` is archived and does not build on current kernels.

#### elastio-snap with the project's script

The project's script, [packaging/linux/elastio-snap/install-elastio-snap.sh](../../packaging/linux/elastio-snap/install-elastio-snap.sh), installs elastio-snap on Debian, Ubuntu, Linux Mint, Fedora, the RHEL family and Arch Linux, also on kernel 7, which elastio-snap does not support yet ([kernel 7](#kernel-7)). It is what **Install it for me** runs. The `.deb`, `.rpm` and Arch packages install it in `/usr/share/salvanza/elastio-snap/`; without them, take it from the repository:

```bash
sudo /usr/share/salvanza/elastio-snap/install-elastio-snap.sh
# or, without the package:
git clone --depth 1 https://github.com/salvanza/salvanza_client.git
sudo salvanza_client/packaging/linux/elastio-snap/install-elastio-snap.sh
```

The script:

1. Takes the elastio-snap source in `source/` beside it: Axcient's code at the commit the project tested (0.12.11, branch `develop`, November 2026), unchanged, under its own licence (GPL-2.0).
2. Applies the project's kernel 7 patch, `kernel7-strscpy.patch` next to the script. The patched module also works on older kernels, and keeps building when a kernel 7 update arrives.
3. Installs the compiler, DKMS and the running kernel's headers with apt, dnf or pacman, and the headers meta-package (`linux-headers-generic`, `linux-headers-amd64` or `kernel-devel`) so DKMS has the headers of each new kernel. On Arch it installs the headers of every installed kernel (`linux-headers`, `linux-lts-headers` and so on), so DKMS rebuilds the module whichever kernel an update brings.
4. Builds and installs it through DKMS.
5. With Secure Boot on, finds the key DKMS signed the module with and, if it is not enrolled yet, asks the firmware to enrol it at the next start (`mokutil --import`, with a one-time password: asked on the terminal, or read from standard input with `--mok-password-stdin`). It then ends with exit code 10 and the restart steps ([Secure Boot](#secure-boot)).
6. Loads it, and adds `/etc/modules-load.d/elastio-snap.conf`.

Running it again changes nothing when that build is already installed. If an older elastio-snap is loaded and no snapshot is in use, the script loads the new build in its place; with a snapshot in use, the new build loads at the next start. `--ref <commit, tag or branch>` fetches and builds another elastio-snap version with git instead of the packaged source, and `--with-elioctl` (with `--ref`) also installs the module's own tool, `elioctl`, in `/usr/local/bin`. The script checks the patch against that version first: when it already has the fix, it builds without the patch; when the patch no longer fits Axcient's code, it stops before changing anything and says so, rather than build a half-patched module. The patch is offered to Axcient as [pull request 138](https://github.com/Axcient/elastio-snap/pull/138); once Axcient releases the fix, the project drops the patch.

The sections below give the same steps by hand.

#### dattobd from Datto packages (Debian, Ubuntu, Mint)

Datto publishes dattobd for Ubuntu LTS releases and for Debian (its repository has `jammy`, `noble`, `bookworm` and `trixie`, among others). The packages build the module with DKMS and load it at every start (`/etc/modules-load.d/dattobd.conf`). Linux Mint needs the name of the Ubuntu release it is based on, which `/etc/os-release` gives as `UBUNTU_CODENAME`; `lsb_release -sc` gives Mint's own name (such as `virginia`), which Datto does not have.

```bash
. /etc/os-release
CODENAME=${UBUNTU_CODENAME:-$VERSION_CODENAME}
curl -fsSL https://cpkg.datto.com/DATTO-PKGS-GPG-KEY | sudo gpg --dearmor -o /usr/share/keyrings/datto-archive-keyring.gpg
echo "deb [arch=amd64 signed-by=/usr/share/keyrings/datto-archive-keyring.gpg] https://cpkg.datto.com/datto-deb/public/$CODENAME $CODENAME main" | sudo tee /etc/apt/sources.list.d/datto-linux-agent.list
sudo apt-get update
sudo apt-get install dattobd-dkms dattobd-utils
sudo modprobe dattobd
```

Datto's own [INSTALL.md](https://github.com/datto/dattobd/blob/main/INSTALL.md) adds the key with `apt-key`, which is deprecated; the `signed-by` form above does the same. `dattobd-utils` adds `dbdctl`, the module's own tool. The app does not need it.

#### elastio-snap with DKMS (Debian, Ubuntu, Mint)

By hand, without the kernel 7 patch (for that, see [kernel 7](#kernel-7)):

```bash
sudo apt-get install git build-essential dkms linux-headers-$(uname -r)
git clone --depth 1 https://github.com/Axcient/elastio-snap.git
cd elastio-snap
VER=$(grep -oP 'ELASTIO_SNAP_VERSION "\K[^"]+' src/elastio-snap.h)
sudo cp -r src /usr/src/elastio-snap-$VER
sed "s/@MODULE_VERSION@/$VER/" dist/elastio-snap-dkms-conf | sudo tee /usr/src/elastio-snap-$VER/dkms.conf > /dev/null
sudo dkms install elastio-snap/$VER
echo elastio-snap | sudo tee /etc/modules-load.d/elastio-snap.conf
sudo modprobe elastio-snap
```

`dkms install` builds the module for the running kernel and installs it in `/lib/modules/<kernel>/updates/dkms/`. When a kernel update is installed, DKMS builds it for the new kernel by itself. For that it needs the new kernel's headers, so keep the headers meta-package installed (`linux-headers-generic` on Ubuntu and Mint, `linux-headers-amd64` on Debian).

The module's own tool, `elioctl`, is optional. To build it, in the same folder:

```bash
sudo make application-static
sudo install -m 0755 app/elioctl /usr/local/bin/elioctl
```

Do not run `sudo make install`: it also installs a copy of the module outside DKMS, which the next kernel update leaves behind. If an older version was installed that way, remove it first: `sudo make uninstall` in its source folder, then `sudo depmod -a`.

#### Fedora and the RHEL family

By hand, without the kernel 7 patch, which Fedora 44 needs ([kernel 7](#kernel-7)):

```bash
sudo dnf install git gcc make dkms kernel-devel-$(uname -r) kernel-devel
git clone --depth 1 https://github.com/Axcient/elastio-snap.git
cd elastio-snap
VER=$(grep -oP 'ELASTIO_SNAP_VERSION "\K[^"]+' src/elastio-snap.h)
sudo cp -r src /usr/src/elastio-snap-$VER
sed "s/@MODULE_VERSION@/$VER/" dist/elastio-snap-dkms-conf | sudo tee /usr/src/elastio-snap-$VER/dkms.conf > /dev/null
sudo dkms install elastio-snap/$VER
echo elastio-snap | sudo tee /etc/modules-load.d/elastio-snap.conf
sudo modprobe elastio-snap
```

`kernel-devel` keeps the headers of each new kernel coming, which DKMS needs to rebuild the module after an update. Fedora's DKMS creates its own signing key the first time and signs the module with it ([Secure Boot](#secure-boot)). SELinux in enforcing mode did not stop a snapshot in our test ([kernel 7](#kernel-7)).

On RHEL, AlmaLinux and Rocky Linux (not tested) DKMS comes from EPEL. Datto publishes dattobd packages for them; its INSTALL.md gives `sudo yum localinstall https://cpkg.datto.com/datto-rpm/repoconfig/datto-el-rpm-release-$(rpm -E %rhel)-latest.noarch.rpm`, then `sudo yum install dkms-dattobd dattobd-utils`. Datto has no packages for Fedora releases after 32.

#### Kernel 7

In November 2026 neither module builds on kernel 7.2, the kernel Fedora 44 runs after its updates, as it comes:

* elastio-snap 0.12.11 stops at `implicit declaration of function 'strncpy'` (in `main.c` and `nl_debug.c`): kernel 7 no longer has `strncpy`. It builds on Fedora 44's own release kernel, 6.19. The project's patch, [kernel7-strscpy.patch](../../packaging/linux/elastio-snap/kernel7-strscpy.patch), replaces each call with what that call needs (`strscpy`, `strscpy_pad` or `memcpy`). With it, elastio-snap builds through DKMS on Fedora 44 with kernel 7.2.14, loads at every start with SELinux enforcing, and both `elioctl` and the app's snapshot code take, mount and read snapshots. The same patched build passed the same tests on Linux Mint 21.3 with kernel 5.15. The [project's script](#elastio-snap-with-the-projects-script) applies the patch. It is offered to Axcient as [pull request 138](https://github.com/Axcient/elastio-snap/pull/138); when a released elastio-snap has the fix, the script finds it there and builds without the patch.
* dattobd 0.12.2 (its `main` branch, April 2026) fails to build on Fedora 44 with either kernel, 6.19 or 7.2.

To apply the patch by hand, fetch elastio-snap at the commit the project tested, patch it, then follow the DKMS steps of [Fedora and the RHEL family](#fedora-and-the-rhel-family) from `VER=` on:

```bash
git clone --depth 1 https://github.com/salvanza/salvanza_client.git
git clone https://github.com/Axcient/elastio-snap.git
cd elastio-snap
git checkout 971ba56a607022efc72cb3567c3cc29b2e4d10cf
patch -p1 < ../salvanza_client/packaging/linux/elastio-snap/kernel7-strscpy.patch
```

Without the patch, `dkms install` ends with "Bad return status for module build" on kernel 7, and `dkms status` shows the module as `added`, not `installed`. Remove a module that will not build with `sudo dkms remove elastio-snap/<version> --all`, so DKMS does not try again at every kernel update. A Linux machine Backup Set on a computer without a snapshot module can only read its mounted disks live: untick **Use snapshots** and tick "Run without a snapshot: I accept the backup may be inconsistent".

#### Secure Boot

Check whether Secure Boot is on:

```bash
mokutil --sb-state
```

`SecureBoot disabled`, or `EFI variables are not supported on this system` (a computer started the legacy BIOS way), means nothing more is needed. `SecureBoot enabled` means the kernel loads only modules signed with a key it trusts. **Install it for me** and the project's script enrol the key for you ([Install it from the app](#install-it-from-the-app)); the steps below are the same by hand.

DKMS signs every module it builds, as both test machines showed. The key it uses:

| Distribution | Key to enrol |
|---|---|
| Ubuntu, Mint | `/var/lib/shim-signed/mok/MOK.der` (tested on Mint 21.3) |
| Fedora, and Debian 12 or later (DKMS 3) | `/var/lib/dkms/mok.pub`, created the first time DKMS builds a module (tested on Fedora 44). `dkms install` prints it as "Public certificate (MOK)" |

With Secure Boot on, enrol that key once as a Machine Owner Key (MOK):

```bash
sudo mokutil --import /var/lib/dkms/mok.pub     # Ubuntu, Mint: /var/lib/shim-signed/mok/MOK.der
```

`mokutil` asks for a one-time password. Restart the computer: a blue MOK Manager screen appears before Linux starts. Choose **Enroll MOK**, **Continue**, **Yes**, type the password, then **Reboot**. Afterwards `mokutil --test-key <the same file>` says the key is already enrolled, and the module loads. DKMS signs later builds (after kernel updates) with the same key, so this is needed only once. On Ubuntu and Mint, installing a DKMS module on a computer with Secure Boot on usually asks for that password itself and sets up the enrolment for the next restart.

On Fedora, akmods (the way RPM Fusion builds its modules) has its own key in `/etc/pki/akmods/`; it does not sign DKMS modules, so enrol DKMS's key as above.

How a signature problem shows:

* `modprobe` says `Key was rejected by service`: Secure Boot is on and the key is not enrolled.
* `dmesg` shows `Lockdown: modprobe: unsigned module loading is restricted`: the module is not signed at all and the kernel is locked down.
* `dmesg` shows `module verification failed: signature and/or required key missing - tainting kernel`: Secure Boot is off, and the kernel loaded the module anyway. This is harmless; the test machines show it at every start.

#### Checking that it works

```bash
lsmod | grep -E 'elastio_snap|dattobd'      # loaded now
dkms status                                  # "installed" for the running kernel
ls /etc/modules-load.d/                      # elastio-snap.conf or dattobd.conf: loaded at every start
cat /proc/elastio-snap-info                  # or /proc/datto-info: the version, and any snapshots in use
```

Then close the app and start it again: it looks for the module when it starts. The machine backup screen then says "Snapshot module loaded: elastio-snap. Mounted disks are read through a snapshot." instead of the yellow "No snapshot module loaded" box. A machine backup's log has a line starting `Created elastio-snap snapshot of` (or `dattobd`) for each mounted partition.

To try a snapshot by hand with the module's own tool, on a small file system of its own (with dattobd, use `dbdctl` and `/dev/datto0`):

```bash
truncate -s 256M /tmp/snaptest.img
LOOP=$(sudo losetup --find --show /tmp/snaptest.img)
sudo mkfs.ext4 -q "$LOOP"
sudo mkdir -p /mnt/snaptest /mnt/snapview
sudo mount "$LOOP" /mnt/snaptest
echo before | sudo tee /mnt/snaptest/marker.txt
sync
sudo elioctl setup-snapshot "$LOOP" /mnt/snaptest/.cow 0
echo after | sudo tee /mnt/snaptest/marker.txt
sudo mount -o ro /dev/elastio-snap0 /mnt/snapview
cat /mnt/snaptest/marker.txt /mnt/snapview/marker.txt    # after, then before
sudo umount /mnt/snapview
sudo elioctl destroy 0
sudo umount /mnt/snaptest
sudo losetup -d "$LOOP"
rm /tmp/snaptest.img
```

#### Snapshot module problems

* **The app still says no module is loaded.** Check with `lsmod`. If the module is loaded, close the app and start it again. If not, `sudo modprobe elastio-snap` (or `dattobd`) says why.
* **`modprobe: FATAL: Module elastio-snap not found`.** It is not installed for the running kernel. `dkms status` shows the kernels it is built for. Install the running kernel's headers (`linux-headers-$(uname -r)` or `kernel-devel-$(uname -r)`), then `sudo dkms autoinstall`.
* **It worked until a kernel update.** It was probably installed with `make install`, not DKMS. Remove that copy and install it with DKMS as above.
* **`dkms install` fails.** The build log is `/var/lib/dkms/<module>/<version>/build/make.log`. The usual causes are missing kernel headers and a kernel newer than the module supports ([kernel 7](#kernel-7)).
* **`Key was rejected by service`.** See [Secure Boot](#secure-boot).
* **Removing `dattobd-dkms` fails** with "pre-removal script subprocess returned error exit status 1" (seen with 0.12.2): its script stops when the module is not loaded. Run `sudo modprobe dattobd`, then remove it again.
* **A backup stops with "refusing to back up without a snapshot".** The message says why: the backup did not run as root, no module is loaded, or both, each with what to do.
* **"elastio-snap and dattobd cannot snapshot this file system (btrfs …)".** The folder or partition is on btrfs, which neither module supports. Untick **Use VSS** for a folder set, or turn **Use snapshots** off for a machine set (`-novss` and `-liveread` on the command line).

### Where settings are kept

| | Windows | Linux |
|---|---|---|
| Settings, servers, Backup Sets, history, with the background service | `C:\ProgramData\Salvanza\` | `/var/lib/salvanza/` |
| The same without the background service | `%USERPROFILE%\.salvanza\` | `~/.salvanza/` |
| Each user's theme (and on Windows the web view's data) | `%APPDATA%\Salvanza\` | `~/.salvanza/` |
| The app's log files | `%LOCALAPPDATA%\Salvanza\Logs\` | `~/.local/state/salvanza/` (or `$XDG_STATE_HOME/salvanza`) |
| The background service's log files | `C:\ProgramData\Salvanza\` | `/var/log/salvanza/` |
| Key generated by the GUI | `keys\encryption-key.json` in the settings folder | `keys/encryption-key.json` in the settings folder |

A branded build uses folders of its own, named after its brand: `C:\ProgramData\NimbusBackup`, `~/.nimbusbackup`, `/var/lib/nimbusbackup` for Nimbus Backup, `EtitechBackup` and `~/.etitechbackup` for Etitech Backup, and so on. Before the rename to Salvanza every build used `ProxmoxBackupClient`, `/var/lib/proxmoxbackupclient` and `~/.proxmox-backup-guardian`; Salvanza moves those folders to the new names the first time it starts ([install](#2-install-and-start)).

With the background service installed, the settings are the computer's. The service keeps them, and the app shows and changes them through the service once it is connected ([section 15](#connecting-to-the-background-service)). Without the service, each account keeps its own settings in its own folder, as version 1.2 did. **Run as Service** copies yours to the service when it has none yet.

The main files are `config.json` (servers, tokens, remembered passphrases, email account), `scheduled_jobs.json` (Backup Sets), `job_history.json` (Reports) and `message_log.json` (Message Log).

**Passwords in `config.json`.** On Windows the PBS tokens and passwords, remembered key passphrases and the email password are stored encrypted with Windows' own data protection (DPAPI) for this computer: they show as `"dpapi:..."` in the file. The program that keeps the settings (the background service, or the app without one) can read them; a copy of the file on another computer cannot. An older `config.json` is converted the first time the app or the service starts. This does not keep them from an administrator of this computer, who can read anything the service can; the folder permissions below keep other accounts out. If you copy `config.json` to another computer, enter the passwords again there (or use **Export settings** with secrets, which writes them in plain text). Going back to version 1.2 or older after the conversion means entering them again too. On Linux they are stored in plain text, protected by the folder permissions.

**Who can read them.** On Windows the service's settings folder is open to SYSTEM and Administrators only. Only the service and a program started as administrator can open it: the app started normally cannot, even on an administrator's account, so it works through the service. Earlier versions also let each local administrator account read the folder without a prompt; the service removes that when it starts, and sets the permissions again each time. On Linux `/var/lib/salvanza/` belongs to root alone (folders 0700, files 0600). Earlier versions let the `sudo` (or `wheel`) group read it; the service undoes that when it starts. The service's API token, which the app needs to connect, is in the same folder. A settings folder of your own, used without the service, is private to you.

On Linux, **Restart as administrator** (`salvanza-gui-root`) runs the GUI as root. Without the background service it uses your own settings folder, and hands the settings and log folders back to you when it closes. With the service it works on the service's settings and connects without asking. A GUI started with plain `sudo` uses root's home folder, so without the service it has its own settings.

## 3. The window

The left sidebar has **Backup**, **Restore**, **Undelete**, **Roll back** and **Manage** ([section 18](#18-manage-a-server)), a thin divider, then **Reports**, **Message Log** and **View Full Logs**. **Preferences**, **Help** and **About** are at the bottom. The language picker (flag) is at the top right; 19 languages are available. Beside it, a small **A** and a large **A** choose the app's size: **Normal** (the large A, as the app has always looked, and where every user starts) or **Compact** (the small A: smaller text and less space around everything, closer to other desktop programs and handy on a small screen). Each user's choice is kept for them and used from the next start's first moment. Dates and numbers follow the app's language; with the app in English they follow the computer's regional format (Windows' Region settings; on Linux `LC_ALL`, `LC_TIME`, then `LANG`), so a British PC shows 23/10/2026, 14:05. The status bar at the bottom shows the version ("Version v..." for a release, "Development build ..." otherwise) and a **Known Limitations** link.

The menu bar:

| Menu | Item | What it does |
|---|---|---|
| File | Backup Now (Ctrl+B) | Opens the Backup page |
| File | Minimize to Tray | Hides the window to the notification area (Windows) |
| File | Exit (Ctrl+Q) | Quits the program |
| View | Reports, Message Log, Full Logs | Opens that page |
| Tools | Backup, Restore, Undelete, Roll back | Opens that page |
| Tools | Preferences… | Opens the Preferences dialog |
| Tools | Download Bare Metal Restore ISO… | Opens the release page of this version of the app in your browser, whose ISO restores everything this version writes (a test build opens the latest release) |
| Tools | View Bare Metal Restore Guide | Opens the bare-metal restore manual on the Help page |
| Tools | Save Bare Metal Restore Guide… | Saves that manual as a Markdown file |
| Help | User Manual (F1) | Opens this manual on the Help page |
| Help | Command-Line Manual, Bare-Metal Restore Manual, Which Restore Do I Need? | Opens that manual on the Help page |
| Help | View Full Logs | Opens the log files in the app ([section 13](#13-message-log-and-log-files)) |
| Help | Known Limitations, About | Information pages |

**Help** shows the user manuals, built into the program so they work offline and match its version: this one, the command-line manual, the bare-metal restore manual and the restore scenarios ("Which restore?"). Pick one at the top; the contents list on the left jumps to a section, and links between the manuals stay in the app. **Find in this manual** searches the page (Enter for the next match, Shift+Enter for the previous one). **Save a copy…** saves the manual as a Markdown file, for example to read on a phone during a bare-metal restore; **Open on GitHub** shows it online at this version. The manuals are in English.

Anything that deletes, replaces or restores asks first in a dialog naming the action, for example **Delete this Backup Set?** with **Cancel** and **Delete**. For risky actions the dialog is red and Cancel is selected, so pressing Enter does nothing harmful; Escape or a click outside the dialog cancels.

## 4. Adding a PBS server

On first start, with no server configured, Preferences opens on **Account Information**. The Backup and Restore pages also show "No PBS server is configured." with **Open Preferences**. Later, open **Preferences > Account Information** and click **+ Add server**.

The server editor has four tabs.

### Server tab

| Field | Notes |
|---|---|
| Server name | A label for you, for example "Main PBS" |
| Server ID | Only when adding. Left empty, one is generated |
| PBS server URL | Full URL with port, for example `https://pbs.example.com:8007` |
| Datastore | The PBS datastore name |
| Namespace (optional) | A PBS namespace inside the datastore |
| SSL certificate fingerprint (optional) | The server's SHA-256 fingerprint. See below |
| Description (optional) | Free text |

**Certificate fingerprint.** PBS normally uses a self-signed certificate. If you leave the fingerprint empty, **Test** fetches the fingerprint the server presents and asks you to confirm it (**Trust this server's certificate?**). Compare it with the one shown on the PBS dashboard (Show Fingerprint), then click **Trust and connect**. The fingerprint is then pinned and must match on every connection (trust on first use).

**What the account may do.** **Test** also asks PBS what the account may do on the datastore (and on the namespace, if you use one). Backing up needs the **Datastore.Backup** permission; restoring other machines' backups needs **Datastore.Read** (an account with Datastore.Backup also restores the backups it made, which is all the DatastorePowerUser role gives). An account that can back up passes with no comment. An account that can only restore, with Datastore.Read but not Datastore.Backup, passes with a warning: *restore only: this account has Datastore.Read but not Datastore.Backup on /datastore/...*, because that is right for a server you only restore from, and a backup to it would be refused. An account that can do neither fails, and the message lists the permissions it has. A PBS that does not report permissions is not asked, and the test is as before.

### User / Password tab

A PBS user such as `backup@pbs`. The realm is required. The password is stored and a fresh PBS ticket is obtained for every backup.

Avoid `root@pam` or any administrator account: if this computer were compromised, that account could delete your backups. The editor shows a warning for any `@pam` user.

### API Token tab

| Field | Example |
|---|---|
| Authentication ID | `backup@pbs!laptop` |
| Secret (API Token) | the token secret PBS showed when you created it |

Create tokens in the PBS web interface under **Configuration > Access Control > API Tokens**. Give the token (or its user) the **DatastoreBackup** role on the datastore. To list and restore snapshots that another user or token made, it also needs **DatastoreReader** (or higher) on that datastore.

Fill in one of the two: User / Password or API Token. Switching to one tab clears the other.

### Encryption tab

| Control | What it does |
|---|---|
| Encryption key file (optional) | Path to a PBS key file. Empty means no encryption |
| Import... | Brings in a key kept elsewhere: a copy of the key file, or a paper key read with the camera, from a scan or photo, or typed in. It is checked and saved into the keys folder; see **Importing a key** below |
| Generate... | Creates a new key at a place you choose (default `keys\encryption-key.json` in the settings folder: the service's, when the background service is installed). The GUI makes keys without a passphrase; for a passphrase-protected key, create it with `proxmox-backup-client key create` and bring it in with Import... |
| Clear | Stops encrypting future backups to this server |
| Compress encrypted backups | Shown once the server has a key. On, the data is compressed before it is encrypted, as proxmox-backup-client does, and restoring needs version 2.1 or later. Off, it is written as version 2.0 and earlier wrote it, which those versions and the restore ISOs made with them can still restore. See **Compress encrypted backups** below |

The tab shows the key's fingerprint. Every chunk is encrypted with AES-256-GCM and the manifest is signed. PBS never sees the key.

**Compress encrypted backups.** Versions up to 2.0 sent encrypted data uncompressed and cannot read encrypted data that was compressed first. From 2.1 the switch says which of the two this computer writes to the server; it does not affect restoring, since version 2.1 and later read both.

* **On** is the setting to aim for: encrypted backups then take about as little space and time as unencrypted ones. A server you add starts on.
* **Off** keeps the backups this computer makes restorable by version 2.0.0 and earlier, by other computers still on those versions, and by restore ISOs made before 2.1. Compression (Preferences > Backup Options) has no effect on encrypted backups while it is off.

The first time version 2.1 starts with the settings of an earlier version, every server that has a key starts **off**, so that updating one computer does not stop another, or a restore ISO you made earlier, from restoring what it backs up from then on. The app then asks once for each such server whether to turn it on, and the Message Log notes the servers left off; the text-mode window asks the same on a computer with no desktop. **Keep off for now** leaves it off and the question is not asked again. A computer updated from RDEM Systems' Nimbus Backup 0.4.1 to 0.4.5, which already compressed its encrypted backups, starts on, and so does a server that had no key.

Turn it on when every computer that backs up to the datastore with the same key runs 2.1 or later and your restore ISOs have been made again. Turning it on asks first, because it is the step older versions cannot follow. Turning it off again changes nothing already stored: PBS does not take a chunk it already holds a second time, so later backups can still refer to chunks stored compressed, by this computer or by another with the same key and datastore, and may still need 2.1 or later to restore. Off keeps a datastore readable by 2.0 only while nothing has written compressed encrypted data with that key there.

**Without the key file an encrypted snapshot cannot be restored.** Keep a copy somewhere safe, away from this computer (a password manager, a USB stick in a drawer). Under **Keep a copy of the key**:

| Button | What it does |
|---|---|
| 💾 Save a copy… | Saves a copy of the key file where you choose, for example on a USB stick. The copy is the same file: a passphrase-protected key stays protected |
| 🖨️ Print a paper key… | Shows the key's fingerprint and a QR code of the key file, and **Print** prints a page with both and the key file's text. The QR code is printed 14 cm wide so that a laptop camera can read it. To get the key back, use **Import...** (below). On Windows, when the app runs as administrator, its window cannot print, so **Print** opens the page in your web browser instead, which offers to print it: print from there and close the tab. The page is sent to the browser once, straight from the app, and is not saved as a file |

A key without a passphrase on paper is as good as the file: anyone with the page can read your encrypted backups. The paper key says so.

**Importing a key.** **Import...** asks where the key is coming from:

| Choice | What it does |
|---|---|
| Key file | A copy of the key file, for example on a USB stick (the file dialog). It is copied into the keys folder, so the stick can be put away |
| Camera | Hold the paper key's QR code up to the computer's camera, inside the square, about 30 to 50 cm away in good light. It is read as soon as it is sharp enough. Greyed out when the computer has no camera |
| Picture | A scan or photo of the paper key: JPEG, PNG, GIF, BMP, TIFF or WebP. An iPhone's HEIC photo cannot be read: save it as JPEG first |
| Type or paste | The key text printed under the QR code, or the text a phone's camera app read from the QR code. Curly quotes and stray spaces from typing are tidied up. The official `proxmox-backup-client key paperkey` layout, between its BEGIN and END lines, is read too |

Before anything is saved, the key is checked and its fingerprint shown: compare it with the one printed on the paper key. A key without a passphrase must match its own fingerprint, so a mistyped or misread character is caught ("This key has a mistake in it"). A key file written without a fingerprint cannot be checked this way; the dialog says so, and the fingerprint it shows must then be compared with the paper with care. A passphrase-protected key asks for its passphrase, which must unlock it; the passphrase is not stored, and afterwards you choose as usual whether the app asks for it or remembers it. **Save and use this key** writes it into the keys folder (`keys` in the settings folder) as `encryption-key-<first 8 characters of the fingerprint>.json`, with the same protected permissions as a generated key, and puts it in the field. An existing file is never overwritten, and a key that is already in the keys folder is not saved twice: that file is used.

A photo or scan of a key without a passphrase is enough to read the backups. The dialog says so: once the key is imported, delete the picture from your phone, email and cloud storage.

To use a key file where it is, without a copy in the keys folder (a key kept on a network share, say), type or paste its path into the field.

A key generated or imported by the GUI is written with a protected ACL (you, SYSTEM and Administrators; on Linux, readable by you only). A key whose path you type in yourself keeps its permissions; if other accounts on the computer can read it, the tab says "Other accounts on this computer can read this key file." and **🔒 Restrict access** limits it to you, SYSTEM and Administrators (on Linux, to its owner). A key on a USB stick formatted FAT or exFAT has no permissions to change and is not flagged.

**Passphrase-protected keys.** For a key protected with a passphrase (scrypt or PBKDF2), choose how the GUI unlocks it:

| Choice | Behaviour |
|---|---|
| Ask me (once per app session) | You are asked (**Passphrase required**, **Unlock**) the first time a backup or restore needs it. It is kept in memory only. Scheduled and startup backups do not prompt: they fail straight away with a clear message until you have entered it in this session. Runs handed to the background service also fail with an Ask key |
| Remember on this computer | The passphrase is stored in `config.json`, encrypted like the PBS token. Needed for unattended schedules and the background service |

**Verify** checks a typed passphrase against the key.

**Change the passphrase...** gives such a key a new passphrase, as `salvanza-cli key change-passphrase`. The key itself stays the same, so every backup made with it still restores. Where this computer remembers the old passphrase, it remembers the new one instead. Copies of the key file and paper keys made earlier keep the old passphrase: make new ones. A key without a passphrase cannot be given one here.

**What backups do with the key.** Shown once the server has a key:

| Choice | What it does |
|---|---|
| Encrypt the backups (recommended) | Every chunk is encrypted and the snapshot is signed, as above |
| Only sign the backups | The data is stored unencrypted and only the snapshot is signed with the key, as `-crypt-mode sign-only` and the official client's `--crypt-mode sign-only`. A restore checks the signature with the key. Anyone who can read the datastore can read these backups |

**Master key.** With a master public key, each backup to the server also stores a copy of the encryption key, locked with it (`rsa-encrypted.key.blob`, as `-master-pubkey-file` and the official client's `--master-pubkey-file`). If the key is ever lost, the master key's private half opens that copy. Shown once the server has a key:

| Button | What it does |
|---|---|
| Create master key... | Makes an RSA 4096 master key pair in a folder you choose: `master-public.pem` and `master-private.pem`, the private half protected by a passphrase you type twice (at least 5 characters). Existing files are never overwritten. The public half is copied into the keys folder and set for the server |
| Use a master public key file... | Copies a `master-public.pem` made by the app, `salvanza-cli key create-master-key` or `proxmox-backup-client key create-master-key` into the keys folder and sets it for the server. A private key is refused |
| Stop storing key copies | Takes the master public key off the server. Copies already in snapshots stay there |

The tab shows the master public key's size and a short fingerprint. **Keep the private half and its passphrase away from this computer** (a USB stick in a drawer, a password manager): the app never stores them, and nobody can recover them for you. Without them a lost key cannot be recovered.

**Recover a lost key with the master key...** opens a key copy with the master private key: choose `master-private.pem`, type its passphrase, and pick where the copy is: a snapshot on this server (the list shows the snapshots that hold one; save a new server first), or a file saved with `salvanza-cli restore <snapshot> rsa-encrypted.key <file>`. The recovered key is checked, shown with its fingerprint, and saved in the keys folder without a passphrase, like an imported key; **Use this key for the server** puts it in the field. Compare the fingerprint with your notes, save the server, and keep a copy.

### Server list

Each server shows its URL, datastore and namespace, and a status dot (Online, Offline, Testing..., Not tested). The buttons are **Test**, **Edit** and **Delete**. Click **☆ Default** to make a server the default. The default (⭐ DEFAULT) is preselected for new backups and for Restore.

## 5. One-off backups

On the **Backup** page click **One-off Backup…**. A one-off backup runs once and is not saved. It always uses Legacy change detection.

| Field | Notes |
|---|---|
| Backup Name (for PBS Comment) | Optional. Shown in the Comment column in PBS |
| Backup type | **Directory (specific folder)** or **Machine (full disk)** |
| Directories to backup | Folder tree with tick boxes, including mapped network drives. Several folders are allowed. **Advanced: edit list as text** takes one path per line, including UNC paths such as `\\server\share`. For a share that needs a login, see [section 6.10](#610-folders-on-network-shares) |
| Physical disks to backup | Machine type only. Each disk shows its device, size and model, with **BOOT** and **SYSTEM** marks. **Select All** and **Deselect All** help |
| Backup as | Machine type only. See below |
| Files to exclude | Directory type only. See [exclusions](#exclusions) |
| Destination PBS server | Defaults to the default server |
| Backup ID | Defaults to the computer name. Snapshots with the same ID form one backup group in PBS |
| Use VSS (Windows Shadow Copy / Linux Snapshot) | On by default. Takes a shadow copy (Windows) or block snapshot (Linux) so open files are read consistently |
| Split this backup into multiple parts | Directory type only. For a very large first backup: it measures the folders and runs several smaller, resumable backups |

Click **Start backup**. Progress appears in the card at the top of the page ([section 8](#8-the-backup-progress-card)).

### Several folders in one backup

All folders ticked in one backup go into one snapshot, each as its own archive. In Restore they show as separate top-level folders.

### Machine backups: host or vm

**Backup as** has two choices:

* **Host backup (default).** Stored as `host/<Backup ID>`. Restore it to bare metal with the Clonezilla ISO.
* **Proxmox VE virtual machine.** Stored as `vm/<number>` so Proxmox VE lists it as a VM backup and can restore it as a VM. You type a VM ID (1 to 999999). To keep clear of your real VMs the ID is changed: **Reserved range (9000000 + ID)** (default) or **Leading zeros (000 + ID)**. The form shows the resulting "Backup ID in PBS". The VM Proxmox VE creates is bare-bones: a SATA disk, OVMF firmware for GPT disks, and no network card, TPM or drivers. The same snapshot can also be restored to bare metal with the Clonezilla ISO.

A Windows machine backup (unless the set is a forensic copy, [section 6.1](#61-source-tab)) reads free space as zeros instead of from the disk, using each NTFS volume's own allocation map, and leaves the paging, hibernation and swap files out the same way. A Linux machine backup does the same for ext2/3/4 and XFS. A half-empty disk is read in about half the time, and deleted data never reaches the backup. The image is still a complete disk. If the disk cannot read part of a partition (a bad sector), that part goes into the image as zeros and the run finishes as a partial backup that says where.

### Exclusions

One pattern per line, not case sensitive:

| Pattern | Matches |
|---|---|
| `*.tmp` | any file or folder name ending in `.tmp`, anywhere |
| `node_modules` | any file or folder with exactly that name, anywhere |
| `logs/*.tmp` | `.tmp` entries directly in `logs` under the backup folder |
| `C:\Users\Alice\Temp` | that folder and everything below it |
| `**\cache` | any `cache` from the backup folder down, at any depth |
| `build\` | the folder `build` (a pattern ending in `\` or `/` matches folders only) |
| `!keep.log` | brings back `keep.log` where a pattern above it left it out |

A pattern without a `\` or `/` matches a name anywhere in the tree. A pattern with one is anchored to the backup folder; there `*` stays within one folder, and `**` between separators crosses any number of folders.

The lines are read from top to bottom and the last one that matches decides, so a line starting with `!` brings back what the lines above it left out. A folder that is left out is not looked into, so to keep only some files, bring the folders back too. To back up only the Outlook data files of a folder:

```
*
!**\
!*.pst
```

The first line leaves out everything, the second brings back every folder (at any depth), the third the `.pst` files in them. Unticking a folder or file in the folder tree excludes just that item, after all the lines.

Some names are always skipped: the folders `System Volume Information`, `$RECYCLE.BIN` and `.pbs-rollback` (the Roll back safety folder) at any depth, a folder called `Recovery` only at the root of a drive (Windows' own `C:\Recovery`), and the files `pagefile.sys`, `hiberfil.sys`, `swapfile.sys` and `DumpStack.log.tmp`. The backup log lists every skipped and excluded entry.

## 6. Backup Sets

A Backup Set is a saved backup with a name, its schedules and options. The **Backup** page lists them under **Your backup sets**. Each card shows the set's name, badges, the schedule that gives the next run and **Next run** (for scheduled sets), and **Last run** with how long ago that was ("- 2 days, 20 hours, 45 minutes ago"), which moves on each minute.

| Badge | Meaning |
|---|---|
| DAILY, REPEAT, WEEKLY, MONTHLY, YEARLY, MANUAL | The kind of schedule that gives the next run, with +1, +2... for the set's other schedules that are on. MANUAL: the set only runs on Run Now, or none of its schedules is on |
| DIRECTORY, MACHINE, MACHINE (VM) | The backup type; (VM) for a machine set stored as a Proxmox VE VM |
| FORENSIC | A machine set that reads free space too ([section 6.1](#61-source-tab)) |
| VSS ON, VSS OFF (Linux: SNAPSHOT ON, SNAPSHOT OFF) | Whether the set reads through a snapshot. Machine sets always show ON |
| VSS PARTLY, VSS N/A (amber) | The set asks for a snapshot, but some (PARTLY) or all (N/A) of its folders are network drives or shares, which cannot be snapshotted and are read live. Hover the badge for the list |
| SHARED ID (amber) | Another set writes into the same backup group on PBS ([section 6.4](#64-destination-tab)). Hover it for the other set's name |
| DISABLED (grey) | The set is out of its schedule (**More > Disable**, or the **Enabled** switch in its editor); Run Now still works |

A set whose last run did not succeed says so under Last run: **Failed:** (or **Stopped:** for a run that was stopped, or, in amber, **Completed with warnings:** for a run that stored its snapshot but could not read some files) with the last part of the error, which is what PBS or the system answered, then **View this run**, which opens the run on the Reports page with its full error and log, and below it **Last successful run** with how long ago that was. These are the set's own runs: a renamed set keeps them, and a new set given the name of a deleted one starts with none.

A Metadata set with a full read set up also shows, after Last run, when its last full read finished (**Last full read:** and the date, or "not recorded yet" until one has run with this version) and **Next full read in N runs** or **Next run: full read (reads every file)**.

Each card has **Run Now**, **Edit** and a **More ▾** menu:

| Button | What it does |
|---|---|
| Run Now | Starts the set now, as its schedule would. It runs beside the backups already going, or waits its turn ([section 6.7](#67-several-backups-at-once)) |
| Edit | Opens the editor |
| More > Run now: quick (changed files only) | Metadata folder sets only. Reuses unchanged files even when the set is due its full read; the full read stays due for the next run ([section 7](#read-every-file-every-n-runs)) |
| More > Run now: full read (every file) | Metadata folder sets only. Reads every file now and restarts the full-read count |
| More > Undelete removed files... | Opens Undelete with this set picked ([section 10](#10-undelete)) |
| More > Roll back to chosen snapshot... | Opens Roll back with this set picked ([section 11](#11-roll-back)) |
| More > Clone this Backup Set | Opens the editor with a copy, named "<name> (copy)" |
| More > Disable / Enable | Disable takes the set out of its schedule but keeps it and its settings: the card shows **DISABLED** and "Next run: disabled", and Run Now still works. Enable puts it back on its schedule from the next due time, without catching up the runs it missed. The set's editor has the same choice as the **Enabled** switch beside its name |
| More > Delete this Backup Set | Asks for confirmation, then deletes the set (not its snapshots) |

Click **Add New Backup Set** to create one. Give it a **Backup set name** (the **Enabled** switch sits beside it), then fill in the five tabs: **Source**, **Exclusions**, **When to run**, **Destination**, **Before and after**. The tabs can be clicked in any order. Under them is a row of buttons, all one width: **← Back** on the left (greyed on the first tab), then **Cancel**, **Save** and **Next →** on the right (the last tab has no Next). For a new set **Next** is the main (coloured) button, leading you through the tabs, until the last tab, where **Save** is. When you edit a set, **Save** is the main button throughout, since an edit is usually one or two changes. **Save** is also at the top of the editor, beside **✕**, which closes it. **Cancel** closes the editor and forgets what was typed. Each set needs its own name: a name another set already has (in any mix of capitals) is flagged under the name box and the set is not saved.

### 6.1 Source tab

**Backup type**, then the folders (Directory) or disks and **Backup as** (Machine), as for one-off backups ([section 5](#5-one-off-backups)).

A machine set also has **Forensic copy: read free space too**. Ticked, every sector is read, free space and the paging and hibernation files included, so deleted files can be recovered from the image later (like `salvanza-cli backup-disk -readfreespace`). Unticked (the default) they go into the image as zeros without being read ([machine backups](#machine-backups-host-or-vm)). A forensic set reads the whole disk on every run and its backups take more space. Its card shows a **FORENSIC** badge.

A machine set can leave partitions out. Under each ticked disk its partitions are listed, each with a tick box, ticked (backed up) by default. Untick one and it is not read or snapshotted, and goes into the image as zeros, which take almost no space. The partition table is kept, so a restore gives the partition back in its place and at its size, but empty and unformatted: Windows shows it as RAW and offers to format it, Linux sees an empty partition. Leaving out the partition the system runs from, or the EFI or boot partition, shows a warning: the restored disk will not start. A partition is known by its disk and where it starts. If the disk's partitions change (one moved, resized or deleted), the run backs that partition up after all and says so in its log; edit the set to choose again. On Linux a set that leaves out every mounted partition of a disk needs no snapshot for it. One-off backups always read whole disks.

A machine set also has **Folders for Undelete and Roll back**, one per line. Undelete and Roll back work on these folders, reading their files from the disk images. Left empty, they use your Desktop, Documents, Pictures, Music, Videos and Downloads. The folders must be on the disks the set backs up. Each folder's volume is found in an older disk image by its NTFS volume serial number, so a partition moved or resized since that backup is still found; without a match (another file system, or a volume formatted again) it is found by where its partition starts.

### 6.2 Exclusions tab

**Files to exclude (one per line, optional)**, Directory sets only. See [exclusions](#exclusions).

Below the list, a Directory set has the choices of the command line's `backup-folder` (version 2.1 and later):

- **Read the patterns as the official Proxmox client does**: the list is read with the official client's rules (case sensitive; a pattern with a `/` matches at any depth unless it starts with `/`; see [CLI.md](CLI.md#the-official-clients-pattern-rules)) instead of the rules above. A folder or file left out in the folder tree on the Source tab is still left out: its full path is taken as the same place from the top of its folder.
- **Leave out lost+found folders** leaves out every `lost+found`, at any depth.

On Linux it also has **File systems and special folders**, the official client's choices:

- **Stay on the file system of each folder**, ticked for a new set: a folder where another file system is mounted (another disk, a tmpfs, a network share, a btrfs subvolume) is backed up as an empty folder and named in the run's log. Below it, **Also back up the file systems these paths are on** lists paths, one per line, whose file systems are backed up all the same. Untick it to back up every file system mounted inside the set's folders.
- **Leave out files and folders marked no dump (chattr +d)**. Off by default: the official client backs them up.

A Linux set saved before 2.1 keeps backing up every file system, as it did: when the 2.1 service (or the app, without a service) first starts, it writes that choice into each such set, and its Exclusions tab shows the first box unticked with a note saying why. Tick the box to make the set stay on one file system, as new sets do. A one-off backup stays on each folder's file system.

Whatever is ticked, virtual file systems such as `/proc`, `/sys` and `/dev/pts` are never backed up (their folders are kept empty). On every system (Windows and macOS too), a `.pxarexclude` file in a folder leaves out what its patterns match there and below, as with the official client. The set's exclusion patterns are recorded in each archive as the official client records them (a `.pxarexclude-cli` file at its root, or in the prelude of a split archive). A restore puts the `.pxarexclude-cli` file back with the other files, as the official client's restore does. [CLI.md](CLI.md#what-a-linux-backup-walks) has the details.

**Dry run: show what would be backed up** walks the set's folders with the exclusions and choices on screen, as a run would, and lists for each folder how many files and folders it would back up and their size, each mount point or system folder it would skip and why, and each entry the exclusions leave out. No file contents are read, nothing is uploaded and the set need not be saved first. With the background service the service walks the folders, so it sees what the set's runs see. The text window's set editor (`salvanza-cli tui`) has the same choices and a **Dry run** button on its Options page.

### 6.3 When to run tab

(Called **Schedule** before 2.1.) **When to run** lists the set's triggers: everything that makes it run. The set runs whenever any trigger that is ticked fires; its On battery rule and its other options apply to every one. Each row says the kind of trigger and what it does in words, with a tick to turn it off without deleting it, **Edit** and **Delete**.

The first row is always **By hand: When I click Run Now**. It is always ticked and cannot be edited or deleted: every set can be run with **Run Now**. A new set starts with only this row, so it runs only when you click Run Now until you add a trigger. A set saved as "Only when I click Run Now" in an older version opens with its schedules turned off, so it still runs only by hand, and keeps them for when you tick them again.

**+ Add a trigger** opens a new trigger under the list with its **Type** to pick first: **At set times**, **When the server can be reached** or **When something happens on this computer**. A set can have several **At set times** triggers, and the other two once each, so once the set has one it shows in the list greyed out, "(already added)". **Edit** opens a trigger under the list; picking another **Type** there replaces the trigger with a new one of that type, and its old settings go.

| Trigger | What it does |
|---|---|
| At set times | Runs at the times of a schedule (below). Each schedule can wake the computer for its runs, wait for the server when it cannot be reached at the time, and be limited to some networks |
| When the server can be reached | Runs whenever the set's server answers, at most every so many hours. For laptops that are away from the server for days |
| When something happens on this computer | Called **Computer events** before. Tick any of: **When the computer starts** (what **Also run at machine startup** was before); **When it wakes from sleep or hibernate**; **When someone signs in**; **When nobody has used the keyboard or mouse for N minutes** (1 to 1440); and **At most every** so long. See below |

**When something happens on this computer.** **When the computer starts**: with the background service that is when the service starts, whether or not anyone signs in; without it, when the app starts. **When it wakes**: any wake from sleep or hibernate, except a wake the set's own schedule asked for (that run is the schedule's). **When someone signs in**: a new sign-in at the computer itself, not a remote one; someone already signed in when the service starts does not count. **Idle**: counts keyboard and mouse use by anyone signed in; it runs once each time the computer goes idle, then not again until someone uses it and it goes idle again, and not while nobody is signed in. **At most every N** minutes, hours or days (ticked, 4 hours, for a new trigger): an event starts nothing while the set's last backup that worked, whatever started it, ended less than that ago, so a phone call or a walk away from the desk does not start a backup each time, and a night backup covers the next morning's sign-in. Unticked, every event starts one; a set saved before 2.1 with **Also run at machine startup** opens unticked, as it ran at every start. A run soon after the computer (or the service) started or woke first waits for its server while the network comes up: up to 10 minutes after a start, up to 2 minutes after a wake. Events close together start one backup, not several: an event within 15 minutes of one that started a backup for the set, while the set is running, or when an **At set times** run is due (that run goes first), starts nothing. On battery, when the set's On battery rule would hold the run back, the event starts nothing and is not kept for later. The service log has a `[Trigger]` line for each event and what it did. Reports shows these runs as **When the computer woke**, **When someone signed in** and **When the computer was idle**.

**At set times.** A set can have several schedules. It runs at the earliest time any of them gives; two due at the same minute give one run. A new **At set times** trigger runs every day at 02:00. **Repeat every** takes a number and a unit; the fields below it depend on the unit:

| Unit | Fields |
|---|---|
| minutes, hours | **All day**, or **Between** two times. Hours, all day: **At minute** past the hour. **Only on**: the days it runs (none picked means every day). The shortest repeat is 5 minutes |
| days | **At** a time. **Only on**: the days it runs |
| weeks | **On**: one or more days. **At** a time |
| months | **On** a day of the month, **the last day**, or **the** 1st, 2nd, 3rd, 4th or last weekday ("the 2nd Tuesday"). **At** a time |
| years | **On** a day and month. **At** a time |

Repeats run on the clock: every 2 hours between 08:00 and 18:00 runs at 08:00, 10:00 and so on to 18:00, however long each run takes. With a number above 1 for days, weeks, months or years, **Starting** sets the day the count runs from (every 2 weeks from this Monday). A day that a month or year does not have (the 31st, 29 February) runs on the nearest earlier day, and the editor says so. **Next 3 runs** lists when the schedule will run.

A schedule that cannot run is named in the list and the set is not saved: a repeat under 5 minutes, a time window that ends before it starts, or a weekly schedule with no day.

**If the server cannot be reached at the time.** Each schedule says what its run does when the set's server does not answer at its time:

- **Record the run as failed** (as before, and for every schedule saved before this choice): the run fails, with its Reports entry and its failure e-mail.
- **Wait, and run as soon as it can be reached, for up to N hours** (1 to 168, 12 to begin with): the run is held. Reports gets one **Held back** entry ("At 22:00 the server could not be reached. The backup will start as soon as it can be reached, until 10:00."), the set's card shows **Waiting for the server** and no failure e-mail is sent. The server is tried every couple of minutes; when it answers the run starts, and its Reports entry says it ran late and how long it waited. Only when the wait runs out is the run recorded as failed, with the failure e-mail.

**Only on these networks** limits the schedule's runs to the networks ticked in the list under it: the networks this computer has joined, by the name the system gives them (Windows: Settings, Network; Linux: NetworkManager), each with **Connected now** or when it was last seen. **Not on metered connections** leaves out phone hotspots and mobile data (as the system marks them). On another network a run that waits keeps waiting for one of them; a run that does not wait is skipped, and Reports shows it as **Skipped**. When the computer was woken for the run (the Wake option below) on another network, it goes back to sleep, as it does on low battery. A computer that does not say which network it is on has these choices greyed out.

**When the server can be reached.** The set runs when its server answers, at most every N hours (or days), counted from the set's last backup that worked. A laptop that is away for a week backs up when it is next home; one that stays connected for days still backs up every N hours; a network that drops and comes back starts nothing extra. **Networks**: **Any network**, or **Only these** with the list of networks as above; **Connection**: **Wired**, **Wi-Fi**, **VPN** and **Mobile**, all on to begin with (click one to leave it out); and **Not on metered connections**. **Right now** shows, for this computer at this moment, the network it is on, whether that is allowed, whether the server answers and when the last backup that worked was, and whether the trigger would start a backup now. After a run it started (worked or not), the trigger waits an hour before it tries again. Its runs show as **When the server could be reached** in Reports. On battery, the set's On battery rule holds such a run back silently: the trigger tries again later.

**Waking the computer** (in each **At set times** trigger): **Wake the computer from sleep or hibernate for these runs**, off to begin with. The computer is woken from sleep or hibernate about 2 minutes before each of that schedule's runs, so a backup for the night runs at night, not when someone wakes the computer in the morning. Once awake it stays awake until the backup ends, then sleeps again as usual. Each schedule has its own choice: a set with a night schedule and a lunchtime one can wake for the night only. A set saved before 2.1 had one choice for the whole set; each of its schedules starts with that choice. See below.

If the computer is off or asleep at the time (in each At set times trigger): "Run it when the computer is back" (to begin with, and for every schedule saved before this choice) or "Skip it and wait for the next time". A run is missed when the computer was off or asleep at its time, or the app (or its background service) was not running, so that it could not start within 10 minutes of its time; a run a few minutes late still runs. With Skip, a missed run does not start when the computer is back: Reports gets one Skipped entry ("Skipped: due at 01:00, the computer was off or asleep. This schedule skips missed runs."), the Message Log and the service log a line each, and the set's next run is the schedule's next time to come, however many times it missed. A night backup missed because the laptop was off then does not start in the working day. A run found in time and then held back (On battery, waiting for the server, waiting its turn, or cut off by a restart of the app or the computer) is not skipped, however long it waits. The one exception is a Modern Standby laptop: there the app keeps running while the laptop sleeps, and a run that waits for the screen to come on is skipped when the screen comes on more than 10 minutes after its time. When a set has several schedules, the missed run goes ahead if any of the schedules that had a time while the computer was off says to run it. The choice applies to a schedule that wakes the computer too, as the computer may have been off. The schedule's summary says "skips missed runs". Run Now and the other triggers are not affected: with "When the computer starts" ticked, the set still runs at startup.

| Setting | Notes |
|---|---|
| On battery | Laptops only; on mains the set always runs. **Wait for the computer to be plugged in before starting the backup**; **Start backup only if battery charge is at least N %** (5 to 95; the N box is greyed out unless this is chosen); or **Start backup anyway**. Then, for all three, **Automatically cancel a running backup if the battery charge drops below M %** (0 to 99, 0 never cancels, lower than N). A new set starts with "Wait for the computer to be plugged in" and "cancel below 10 %"; a set saved before this option existed starts anyway and is never cancelled, as before. On a computer with no battery (a desktop, a VM) the section is greyed out: the set always runs. See below |

A summary under the settings gives the set's next run and which schedule it comes from, its server trigger, and the set's On battery rule; with no trigger on, it says the set runs only when you click Run Now. If the computer is off or asleep at a run time, the set runs once when it is back, however many times it missed, unless the set wakes the computer or the schedule skips missed runs (above). A scheduled run that starts more than 10 minutes after its time says so in Reports ("Ran late: due at 22:00, started at 07:40.").

**On battery.** The start choice applies to the set's scheduled runs and its run at startup; **Run now** always starts, whatever the charge. A run that may not start is held back, not lost: Reports gets one entry, **Held back** ("At 02:00 the computer was on battery at 22%, below the required 30%. The backup will start when the computer is plugged in."), the Message Log one line, and the service log a `[Battery]` line. The scheduler looks again every minute, and once the computer is plugged in the run starts, once, however many run times passed; its Reports entry says it ran late ("Ran late: held back at 02:00 (battery 22%), started at 07:40 when the computer was plugged in."). When the computer was woken from sleep for the run (the Wake option above) and it is held back, the computer is put straight back to sleep, with the wake for the next run set first, unless another backup is running; Reports shows it as **Skipped**. The cancel level applies to every run of the set, Run now included: while it runs the battery is checked every 30 seconds, and below the level on battery the backup is stopped as Stop does, so nothing from it is saved and the next run starts it again in full. Plugged back in before the check, it carries on. A cancelled run is a failure for **E-mail when it fails**; a held or skipped run sends nothing. Reports notes the charge at the start and end of a run that worked on battery, and after two battery cancels in a row adds "This backup has not completed on battery twice in a row. Plug the computer in to let it finish."; nothing changes by itself.

**Waking the computer.** It wakes a computer from sleep, and usually from hibernate, but not from shut down. Whatever runs the schedules sets the wake: the background service, or the app when there is no service (it must then be running, in the tray is fine). On Windows the power plan decides: **Power Options > Change plan settings > Change advanced power settings > Sleep > Allow wake timers** must be **Enable**. Windows usually allows it on mains power and not on battery, so a laptop on battery is not woken; the option's note in the editor says what this computer's plan allows. On Linux the background service sets the wake (it needs the rights of the service, not just the app), and the computer's hardware clock must be able to wake it (`/sys/class/rtc/rtc0/wakealarm`). The service's log notes each wake it sets (`[Wake] wake timer set for ...`); on Windows `powercfg /waketimers` lists it. Once woken, the computer is kept awake until the run has started (Windows would otherwise put it back to sleep after a couple of minutes), and the run first waits up to 2 minutes for its server while the network comes back. A server still out of reach then is down, or the network did not come back: the run is not started, Reports says the server could not be reached after the computer woke, and what the set does after a run still happens, so a computer woken for it goes back to sleep.

**Modern Standby: waking is best effort.** Many newer Windows laptops have Modern Standby (S0 low power idle) instead of classic sleep (S3); `powercfg /a` shows "Standby (S0 Low Power Idle)" on such a computer. There Windows decides for itself whether to honour a program's requests to wake the computer, to keep it awake and to put it to sleep, and it often does not, above all on battery: a timer may not wake it, or wakes it only for a moment, and the computer may drop back into standby while the backup waits for the network or runs. Salvanza sends Windows every request a backup needs (the wake timer, a keep-awake request from the wake until the backup ends, and the sleep or hibernate request after it if the set says so), but whether they work is up to Windows, so on these computers waking for a backup is best effort: the run may start late, or only when the computer is next awake. While the screen is off, such a computer has no network unless networking in standby is on. So there, an automatic run first tries its server for up to 30 seconds instead of waiting the usual two minutes: if the server answers, the run goes on; if not, the run is not started and not recorded as failed, but waits until the screen comes on (someone uses the computer), then runs once, and Reports says "Waited for the screen to come on" with the time it began waiting. A screen that has not come on after 12 hours (a computer run without a monitor) lets the run go ahead anyway, so a failure is recorded and e-mailed as usual. The service log has a `[Wake]` line for each. A computer with classic sleep is not affected. On such a computer the editor shows this under the Wake option, and under **Goes to sleep** on the Before and after tab, and the service log says so once (`[Wake] this computer uses Modern Standby ...`). The only reliable way is to turn Modern Standby off and use hibernate instead of sleep: a timer wakes a hibernated computer on a computer with Modern Standby and with classic sleep alike. To turn Modern Standby off, as an administrator run `reg add HKLM\System\CurrentControlSet\Control\Power /v PlatformAoAcOverride /t REG_DWORD /d 0` and restart (delete the value and restart to turn it back on). Salvanza never changes this itself. Many such laptops have no classic sleep in their firmware, so once Modern Standby is off, sleep may disappear from the power menu and hibernate is left: make sure hibernate is on (`powercfg /hibernate on`), have the computer hibernate when idle or when the lid closes, and choose **Hibernates** after the backup. Check with `powercfg /a` afterwards.

Schedules run while the GUI is running (in the tray is fine) or in the installed background service ([section 15](#15-background-service-tray-and-closing-the-window)).

### 6.4 Destination tab

| Setting | Notes |
|---|---|
| Destination PBS server | Which server the set backs up to |
| Backup ID | Not shown for a vm set (the VM ID decides it). A folder set gets a suggested ID made from the computer's and the set's name (below); a machine set defaults to the computer name |
| Use VSS (Windows Shadow Copy / Linux Snapshot) | As for one-off backups |
| Change detection | **Legacy: read every file**, **Data: read every file, split archive** or **Metadata: skip unchanged files (fastest, default)**, with **Read every file every N runs** for Metadata. A new folder set starts on Metadata, reading every file every 30 runs; an existing set keeps the mode it was saved with. See [section 7](#7-incremental-folder-backups-change-detection). Greyed out for machine sets |

**Give every Backup Set its own Backup ID.** All snapshots with the same type and ID form one group in PBS. Metadata mode compares with the newest snapshot in the group, and Legacy mode reuses chunks from it. If two sets share an ID, each run compares with the other set's snapshot and reads every file, and Undelete and Roll back list both sets' snapshots. A good pattern is `<computer>-<set>`, for example `fileserver-data`. The editor does this for you: a new folder set's Backup ID follows its name as you type it, the computer's name first and then the set's name without it. On `fileserver`, "Fileserver - Data" becomes `fileserver-data` and "Accounts" becomes `fileserver-accounts`, so every set of one computer sits together in PBS's list. An ID another set already uses gets `-2`, `-3` and so on, and typing your own ID stops the suggestion. A clone gets its own ID from the copy's name. Editing an existing set whose ID differs from the suggestion offers **Use <suggestion>**: a new ID starts a new group on PBS, so its first incremental run reads every file and its earlier backups stay under the old ID.

**Sets that share a group are flagged.** When another Backup Set writes to the same PBS server with the same type and Backup ID, the editor shows an amber note under the Backup ID naming that set, with **Use <suggestion>** for a folder set, and both sets' cards carry an amber **SHARED ID** badge. An empty Backup ID counts as the computer's name, and a set with no server chosen counts as on the default server. It is a warning only: saving is still allowed, for the rare case where sharing a group is what you want.

### 6.5 Before and after tab

What happens around the backup: emails when it works or fails, a program to run before or after it, what the app window does when it finishes and what the computer does then. (This tab was called Alerts before 2.1.0.)

| Setting | Notes |
|---|---|
| Send an e-mail when the backup completes | With a recipient address |
| Send an e-mail if the backup fails | With a recipient address |
| Run an application before the backup | Path or command |
| Run an application after the backup | Path or command |
| When the backup finishes, the app window: | **Stays as it is** (default), **Minimises to the tray** or **Closes (the app exits)**. Minimising needs the tray, so it does nothing on Linux, and it does nothing for a run the background service makes |
| When the backup finishes, the computer: | **Stays as it is (its own sleep settings apply)** (default), **Goes to sleep**, **Hibernates** or **Shuts down**. **Hibernates** is greyed out, with the reason under it and as its tooltip, when this computer cannot hibernate: on Windows when hibernation is turned off (an administrator turns it on with `powercfg /hibernate on`) or the computer has no hibernate state, as in most VMs; on Linux when the kernel offers no hibernation (`/sys/power/state` has no `disk`) or turns it off (`/sys/power/disk` reads `[disabled]`), when there is no swap space or less than the memory in use (`/proc/swaps` against `/proc/meminfo`; the reason says about how much is needed), or when no resume device is set (`/sys/power/resume` reads `0:0`: `resume=` on the kernel command line; with systemd 255 or later on a UEFI computer, logind's say is taken instead). The settings below apply to whichever of the three is chosen, and are greyed out while the computer stays as it is |
| After N minutes (0 = at once) | 0 to 240 minutes to wait once the set has finished; 1 to begin with, which leaves time to press **Cancel** (a set saved before keeps what it had). The computer is kept awake while it waits, so Windows does not put a computer woken for the backup back to sleep first; if it sleeps anyway (put to sleep by hand, a laptop's lid closed), what was to be done is dropped, not done on whoever next wakes it |
| Only if this backup woke the computer | Only after a run that a schedule's **Wake the computer from sleep or hibernate for these runs** ([section 6.3](#63-when-to-run-tab)) woke the computer for: a night backup puts the computer back to sleep, but a Run now, or a run while someone is using the computer, leaves it alone. Ticked to begin with when the set wakes the computer; greyed out, with a note, when it does not |
| Not if the backup was stopped by hand | Ticked to begin with: a backup stopped with **Stop** leaves the computer as it is, as someone is at it. A backup the battery rule stopped still goes on to the set's choice. Untick it to have the computer sleep, hibernate or shut down after a Stop too |
| Not if someone has used the computer since it woke or the backup started | Ticked to begin with: if anyone signed in to the computer used its keyboard or mouse after it woke for the backup (or, for a backup it was not woken for, after the backup started), the computer stays as it is. On Windows the background service asks each signed-in session; on Linux it asks the desktop (GNOME's idle monitor), and otherwise goes by when logind last saw the desktop session go idle or come back (text and ssh sessions do not count). Untick it to have the computer act whoever is using it |

When the computer is to shut down, a warning says that this closes every program on the computer, with any unsaved work (programs are asked to close, not forced, so one with unsaved work can hold the shutdown up); with **Wake the computer** ticked as well, a second note says that a computer that is shut down cannot be woken for the next backup, so only the first one runs on time. A set saved with the older **Turn off the computer after the backup** ticked opens with **Shuts down**, at once, after any run: what it did before.

The actions run in this order when the set finishes, whether it worked or failed, and after **Run now** too: the email, the "after" application, the window choice, then what the computer does, last. A run held back or skipped for the battery never started, so nothing follows it. Closing the app waits until the other backups and restores already running or waiting at that moment have finished, so it never cuts one short ([section 6.7](#67-several-backups-at-once)); a run that starts later is not waited for. What the computer does waits its minutes first, then until no backup or restore is running or waiting at all, those that started meanwhile included. During the wait the window, when it is open, shows a notice at the top ("Documents: the computer goes to sleep after the backup, as this set is set to do. At about 02:40.") with **Cancel**, which leaves the computer as it is. Before sleep or hibernation the wake for the set's next run is set, so a set that wakes the computer still runs on time. When it is carried out, or left undone because the backup was stopped by hand or someone is using the computer, the Message Log has one line for it, and the service log `[After backup]` lines for each step; if two sets are waiting to act, the first to act stands for both. A Backup Set run by the background service is acted on by the service, so this works with the app closed.

Email needs the SMTP account in **Preferences > Email** ([section 14](#14-preferences)). The tab warns if none is set up. If a successful backup's e-mail cannot be sent (the mail server is down or refuses it), "Error sending notification email, check client mail configuration." is added to the snapshot's comment on PBS, after the set's name, as the command-line tools do, so it shows in the PBS web interface.

### 6.6 What PBS sees

The set's name is written to PBS as the snapshot comment, so it shows in the PBS web interface and in the bare-metal restore menus.

### 6.7 Several backups at once

Up to three backups and restores run at the same time (**Preferences > Backup Options > Maximum Concurrent Backups**, 1 to 8). A long first backup of a large set, which can take a day or more, or a set's full read ([section 7](#read-every-file-every-n-runs)), no longer holds up the other sets: a set of documents that runs every hour keeps its hourly runs, and a machine backup still runs at its time. Whatever the number:

| Rule | Why |
|---|---|
| One machine backup at a time | Each reads whole disks. A machine backup does run beside folder backups |
| One restore at a time | |
| Nothing runs at the same time as another run of the same PBS backup group: a set never runs twice at once, and a restore or another set with the same Backup ID waits | PBS keeps one group's snapshots in order, and two backups (or a backup and a restore) of one group clash |
| Undelete and Roll back run alone | They put files back into folders other sets may be reading |

Anything that cannot start yet waits its turn, in the order it was started, and the progress card lists it with a **Stop** button ([section 8](#8-the-backup-progress-card)). A set whose run is still going, or waiting, is not started again by its schedule meanwhile; its next run is its next scheduled time after that run ends.

Each run makes its own snapshot of what it reads (VSS on Windows), so two sets reading the same drive each have their own and never see each other's. Windows makes one snapshot at a time, so a run starting at the same moment as another waits a few seconds for it. On Linux, elastio-snap and dattobd allow one snapshot of a drive at a time: a backup that needs a drive another backup has a snapshot of waits until that one has finished with it, while sets on other drives run together.

Runs at the same time share the computer's disks and network and the PBS server. Two backups reading the same hard disk slow each other down; sets on different drives gain the most. Set **Maximum Concurrent Backups** to 1 to run them one after another, as before.

Each run writes its own log file (`backup-<date>-<time>-<backup id>.log`), however many run at once ([section 13](#13-message-log-and-log-files)).

### 6.8 Speed limits

**Preferences > Backup Options > Speed limits** has three limits, in MB/s (1 MB is 1,000,000 bytes), so backups leave room on the network and disks for other work:

| Limit | What it counts |
|---|---|
| **Upload to PBS** | Everything sent to the PBS server: new chunks and the indexes |
| **Download from PBS** | Everything read from the PBS server: restores, browsing and searching a snapshot, Undelete and Roll back |
| **Disk read** | What backups read from this computer's disks: the files of a folder backup, the disks of a machine backup |

Leave a box empty (or 0) for no limit, which is the default. Each limit is shared by everything running at the same time: three backups under a 10 MB/s upload limit share 10 MB/s, they do not get 10 MB/s each. A change applies at once, also to backups and restores already running.

A backup reads and then uploads, so it goes no faster than the lower of **Disk read** and **Upload to PBS**. Data that has not changed is read but not uploaded (PBS already has its chunks), so a mostly unchanged backup is held back by **Disk read**, not by **Upload to PBS**. A Metadata backup ([section 7](#7-incremental-folder-backups-change-detection)) does not read unchanged files at all.

With the background service the limits are the service's and hold for every run it makes. Restores and browsing in the app use the same limits, but the app has its own share of them, apart from the service's.

### Upload threads

**Preferences > Backup Options > Upload threads** is how many chunks a backup sends to PBS at a time. **Auto**, the default, starts with one and allows one more for every 4 Mbit/s of upload speed it measures, up to 8. On a local network a backup soon sends 8 at a time, which is about twice as fast as one by one; on a slow link, such as a home connection to a PBS somewhere else, it sends one or two, so each chunk arrives in seconds rather than minutes and the link is not shared out so thinly that PBS goes quiet for minutes at a time. Hashing the data and checking it against the chunks PBS already has always use all the workers, whatever this is set to.

Choose a number from 1 to 8 to override Auto. A change applies at once, also to backups already running. With the background service the setting is the service's.

### Chunk timeout

A chunk upload is watched while it goes. It is given up, and the chunk sent again (up to 5 times), only when nothing has been sent for a while, or when all of it has been sent and PBS has not answered. A slow link that is still sending is not given up however slowly it goes, up to a limit of 60 minutes for one chunk, so a backup over a busy or distant connection is not cut short; a link that has stopped is noticed within a couple of minutes instead of holding the backup.

**Preferences > Backup Options > Chunk timeout** is that while: **Automatic** waits 90 seconds. A longer time suits a link that often stops for a minute or two and then carries on, such as a chain of Wi-Fi links or a mobile connection; a shorter one gives up sooner. It applies to the next chunks, also in backups already running. With the background service the setting is the service's.

### Compression

**Preferences > Backup Options > Compression** sets how hard backup data is compressed before it is sent to PBS: **None**, **Fastest**, **Default (zstd level 3)**, **Better** or **Best**. PBS stores the data as it arrives and does not compress it again, so a higher level sends less and uses less space on the datastore, for more processor time on this computer. Default suits most computers; Fastest helps a slow computer on a fast network, Better or Best a fast computer on a slow link. None sends the data as it is, for data that does not compress (video, archives) or a PBS datastore on a filesystem that compresses for itself.

The level applies to every backup this computer makes, folder and machine alike, and with the background service it is the service's. It only affects data PBS does not have yet: what is already stored stays as it was, and restores read any level, so the setting can be changed at any time. Encrypted backups are compressed too, before they are encrypted, as proxmox-backup-client does, when the server's **Compress encrypted backups** is on ([Encryption tab](#encryption-tab)). Earlier builds used Fastest for folder backups and Default for machine backups, with no way to choose.

**Encrypted backups and versions up to 2.0.** Versions up to 2.0 sent encrypted data uncompressed, and they cannot read encrypted data that was compressed first: their restore stops with *compressed encrypted blobs (zstd block format) are not supported*. An encrypted backup made with **Compress encrypted backups** on therefore needs version 2.1 or later to restore, browse or search, and that includes the restore ISOs ([BMR.md](BMR.md)): build or download them again before turning it on. proxmox-backup-client reads these backups, as it writes the same form. Unencrypted backups are not affected. A server that had a key before the update starts with the switch off and keeps writing what version 2.0 reads until you turn it on.

Setting Compression to None is not a substitute for that switch. PBS does not take a chunk it already holds a second time, so a backup made with None can still refer to chunks an earlier run stored compressed, and computers that share a key and a datastore share those chunks: turn the switch on for them together.

From version 2.1, each backup records the version that made it and, when it is encrypted, the oldest version that can read it. A version that meets a backup written in a form newer than it knows says so before it reads any data, and names the version needed: *this snapshot was written by version ... of this client in a format this version cannot read: restoring it needs version ... or later*.

### 6.9 Administrator protection

With the background service installed, the Backup Sets are the computer's and the service keeps them. The app reaches them only once it has connected to the service, which needs administrator rights ([section 15](#connecting-to-the-background-service)). So adding, editing, deleting, importing and running Backup Sets, and changing servers or any other setting, already needs an administrator, on Windows and on Linux. A standard account can connect too, with an administrator's name and password.

Earlier versions had a setting for this on Windows, **Require administrator rights to add, change or delete Backup Sets** (Preferences > Advanced). It is gone, as there is nothing left for it to protect. A value an earlier version left in `HKLM\SOFTWARE\ProxmoxBackupClient\Policy` is ignored.

Without the background service each account keeps its own Backup Sets ([section 2](#where-settings-are-kept)) and can change them.

### 6.10 Folders on network shares

A folder on another computer's share (`\\server\share\folder`, or a drive letter mapped to one) can be backed up like any other. With the background service on Windows, the service reads it, and the service runs as SYSTEM, which reaches another computer as this computer's own account, not as you. In a domain where the share lets the computer in (for example **Domain Computers**), or on a share open to anyone, nothing more is needed. A share that needs a user name and password, as most do in a home or small office, refuses that account, and the backup of the folder fails with "Access is denied".

For such a share, save a login for its server:

* **When you save a Backup Set or start a backup** with a folder on a share the service cannot open, the app asks for a user name and password for that server (as `user`, `SERVER\user` or `DOMAIN\user`). It tries them on the folder before saving them, so an incorrect password shows straight away.
* **Preferences > Network Shares** lists the saved logins, with **Change...** and **Remove**, and **Add login...** for another server, with a folder to try it on.

One login is kept per server and used for all its shares; Windows allows one user name per server at a time anyway. The password is stored encrypted with the service's other secrets and is never shown again. At each backup the service connects to the share with it before reading (as `net use` would), and lets go when the backup ends. If a saved login stops working (the password was changed on the server), the folders on that server fail with the reason, and the other folders of the set are still backed up.

A drive letter you map (`Z:`) exists only in your own session, and the service does not see it, so a folder on one is kept in the Backup Set as the share's own path: choose `Z:\Photos` and the set says `\\server\share\Photos`. A set saved by an earlier version with a mapped letter fails with "the background service has no drive Z:"; edit it and save it again.

Without the background service the app runs the backups itself, as you, and reads shares with your own access: no login is needed, and the Network Shares tab says so. Restores, Undelete and Roll back always run in the app, as you. On Linux, see below.

#### Backing up network shares on Linux

A share you open in the file manager (Files, Nemo, Dolphin: `smb://`, `sftp://`, `nfs://`) is mounted by the desktop for you alone, under `/run/user/<your uid>/gvfs/`. Linux lets no other account into such a mount, root included, and the mount is only there while you are logged in. The background service runs as root, so it cannot back up a folder there: when you save a Backup Set or start a backup with one, the app says so, and a run reports "is on a share or drive that the desktop mounted for ... only". The same applies to a share you mounted yourself with `sshfs` or `rclone` without `allow_other`. (Without the background service, the app backs such a folder up as you, while you are logged in.)

Mount the share for the whole computer instead, and back up the folder it is mounted at. For a Windows or Samba share (SMB):

1. Install the share tools: `sudo apt install cifs-utils` (Debian, Ubuntu, Mint), `sudo dnf install cifs-utils` (Fedora) or `sudo pacman -S cifs-utils` (Arch).
2. Make the folder to mount it at: `sudo mkdir -p /mnt/nas-data`
3. Keep the share's user name and password in a file only root can read: `sudo install -m 600 /dev/null /etc/nas-data.cred`, then put these lines in it (`sudo nano /etc/nas-data.cred`):
   ```
   username=alice
   password=the share's password
   ```
   Add `domain=OFFICE` when the share needs a domain.
4. Add one line to `/etc/fstab` (`sudo nano /etc/fstab`), with your own user and group number from `id` in place of 1000:
   ```
   //nas/data  /mnt/nas-data  cifs  credentials=/etc/nas-data.cred,uid=1000,gid=1000,_netdev,nofail,x-systemd.automount  0  0
   ```
   `_netdev` and `nofail` keep the computer starting normally when the server is away, and `x-systemd.automount` mounts the share the first time something reads it. Without systemd, leave `x-systemd.automount` out.
5. `sudo systemctl daemon-reload`, then `ls /mnt/nas-data` should list the share.

For an NFS export, install `nfs-common` (Debian, Ubuntu, Mint) or `nfs-utils` (Fedora, Arch), and use a line such as `nas:/export/data  /mnt/nas-data  nfs  _netdev,nofail,x-systemd.automount  0  0`; NFS needs no password file.

Then choose `/mnt/nas-data` (or a folder in it) in the Backup Set. The share is now there for the service whoever is logged in, also at night, and it still appears in the file manager.

## 7. Incremental folder backups (change detection)

Folder Backup Sets can use the same change-detection modes as the official `proxmox-backup-client`. This is the biggest time saver in the client.

| Mode (as shown in the editor) | Reads | Stored as |
|---|---|---|
| Legacy: read every file | every file | one `<name>.pxar.didx` per folder, as in earlier versions |
| Data: read every file, split archive | every file | a split archive: `<name>.mpxar.didx` (metadata) and `<name>.ppxar.didx` (file contents) |
| Metadata: skip unchanged files (fastest, default) | only new and changed files | the same split archive |

A new folder Backup Set starts on Metadata, with a full read every 30 runs ([below](#read-every-file-every-n-runs)). Sets saved by an earlier version keep the mode they had, Legacy included, until you change it. Machine sets and one-off backups are not affected.

### How Metadata mode works

On each run the client reads the file list of the previous snapshot in the group. A file whose size, modification time (to the nanosecond), mode and owner match is not opened at all: its data is taken from the previous snapshot's chunks. Only new and changed files are read and uploaded.

* The **first run** in Metadata mode reads every file, because there is nothing to compare with yet.
* Later runs read only what changed. Since unchanged data is never read and never sent, this also saves bandwidth to a remote PBS.
* Reuse only happens from a previous snapshot encrypted the same way, with the same key. Changing the key reads every file once.
* A file that could only be partly read on an earlier run (zero-padded after a read error) is always read again.

Real example, a 480.9 GB data share with 761,866 files on USB disks, to a PBS on the local network:

| Run | Time | Files read | New chunks |
|---|---|---|---|
| First run (no previous snapshot) | 4 h 17 min | all | 135,549 |
| Next runs, nothing or little changed, an hour or more after the last run | about 15 min | only changed files (all 761,866 unchanged files reused) | 4 to 40 |
| The same, run again within a few minutes | about 9 to 10 min | the same | the same |
| After deleting 39 GB (136 files) | about 10 min | none | 21 (about 106 MB) |

**Why the time varies.** Even an unchanged file has to be looked up on disk (size, time, permissions). Right after a run, Windows still holds those details for every file in memory, so the next run is quick. After an hour or more they have been pushed out and come off the disk again, which on a large set of small files on USB disks adds a few minutes. Nothing is wrong when a 4-hourly run takes longer than a run started straight after another.

**Deleting files still uploads a little.** The file list (names, sizes, times, permissions) is stored apart from the file contents. Where files were removed, the affected parts of the list are written again; the contents of the files that are left are reused. The space the deleted files take on PBS is freed only once the older snapshots that still hold them are pruned and garbage collection runs.

### Read every file every N runs

A file changed in a way that keeps its size and modification time is not noticed in Metadata mode. To catch such changes, set **Read every file every N runs** (0 = never, otherwise 2 to 366). Every Nth run then reads every file, like Data mode. It also drops the small amount of unused data (padding) that reuse leaves behind.

A new set starts at 30, which is about once a month for a daily set. When you save a Metadata set, a note under the editor says how often it reads every file and that **Read every file every** on the Destination tab changes it; at 0 it warns that a change which keeps a file's size and time is then never backed up. The note stays until you close it.

Only runs that finish successfully count. A stopped or failed run does not bring the next full read closer. The set's card shows **Last full read:** with the date it last finished (or "not recorded yet"), and **Next full read in N runs**, or **Next run: full read (reads every file)**.

**One scheduled full read a day.** A full read of a large set can take hours, so the computer's sets take turns: only one set a day has its scheduled full read. A set whose full read falls due on a day another set has already had one reads only changed files that time, and its full read is due again on its next run. **Run now: full read (every file)** is never held back. Together with several backups running at once ([section 6.7](#67-several-backups-at-once)), a long full read does not hold up the other sets.

As a guide: for a set that runs every 4 hours, 42 means about once a week. For a daily set, 7 means once a week and 30 about once a month.

To choose for one run, use the card's **More** menu: **Run now: quick (changed files only)** skips a full read that is due (it stays due for the next run), and **Run now: full read (every file)** reads every file now and restarts the count. The progress card then says "Full read requested: reading every file". Plain **Run Now** does what the schedule would.

### Switching an existing set to Metadata

1. Update every computer you restore from to version 2.0 or later first. Versions before split-archive support show the folders of a Data or Metadata snapshot without their files.
2. Give the set its own Backup ID if it shares one ([section 6.4](#64-destination-tab)).
3. Edit the set, **Destination** tab, choose **Metadata: skip unchanged files (fastest, default)**, check **Read every file every N runs** (it starts at 30), and save.

The first split backup of a folder shares little with its older Legacy snapshots. Expect it to use roughly one more full copy of that folder on the datastore until the old Legacy snapshots are pruned and garbage collection runs.

Machine sets ignore change detection: disks are stored as images. One-off backups always use Legacy.

**Reports** show the mode of each folder run and how many unchanged files were reused.

## 8. The backup progress card

When a backup starts, a card appears at the top of the Backup page with the set's name, a percentage and a progress bar. Every row is there from the start. A value shows **Calculating...** until it is known, and **Not available** where the run cannot provide it.

**Several backups at once** ([section 6.7](#67-several-backups-at-once)). The card shows one of them in full. **‹ 1/3 ›** beside the percentage steps through the backups running, and the card's Pause and Stop act on the one it shows. Under the buttons, **Also running** lists the others, each with its percentage (or **Paused**), **Show** to put it on the card, **⏸**/**▶** to pause or resume it and **⏹** to stop it. When the backup on the card finishes, the card moves on to the next one still running. A backup's figures (speeds, forecast) start again a second or so after it is put on the card.

The line under the bar says what the run is doing:

| Stage line | Meaning |
|---|---|
| Starting... | Connecting, taking the VSS snapshot, preparing |
| Change detection: unchanged files are reused without reading | A Metadata run, comparing with the previous snapshot |
| Scheduled full read: reading every file | This is the set's every-Nth-run full read |
| Full read requested: reading every file | You chose **Run now: full read (every file)** |
| No previous snapshot to compare with: reading every file | A Metadata run with no usable previous snapshot (first run, different key) |
| Reading every file (change detection: data) | A Data mode set |
| Reading and uploading files | A Legacy run |
| Finishing: closing the catalog and uploading the manifest... | The last step |
| Connecting to the server... / Taking a snapshot of the volumes... | A machine backup getting ready |
| Reading disk 1 of 2: CT500MX500SSD1, \\.\PhysicalDrive0 (465.8 GiB) | A machine backup reading a disk: its model, device and size |
| Finishing: closing the disk image and uploading the manifest... | The last step of a machine backup |
| Stopping... | You pressed Stop |
| ⏸ Paused for ... | You pressed Pause; the time counts up |

The rows are read down each column. The left column has the clock times, then where the backup has got to; the right column has the time spent and left, then the data on its way to the server. The rows of a folder backup:

| Row | Meaning |
|---|---|
| **Left column** | |
| Started | Clock time the run started |
| Forecast finish | Clock time it is expected to end |
| Folder | The folder being processed |
| Current file | The file being read now, updated 5 times a second |
| Files | Files done / total files. The total comes from the previous snapshot or a scan |
| Processed | Data done / total, in GB with GiB in brackets (1 GB = 1,000,000,000 bytes, 1 GiB = 1,073,741,824 bytes; the two figures always use the same step, so 1.1 GB shows as 1.0 GiB, not 1004.3 MiB) |
| **Right column** | |
| Elapsed time | Time since the start |
| Time remaining | Estimate. It uses the last 2 minutes of progress and takes the longer of the bytes-based and files-based estimates, so a run of many small files is not under-estimated. A machine backup counts only what it reads: the free space of each snapshotted volume and the partitions left out go into the image as zeros at once, so they are taken out of the total as soon as the snapshot is made, and the percentage and this estimate follow the data actually read (Data read; Position on disk still goes through the whole disk). It and Forecast finish change at most every 10 seconds, while the speed and counts update as they go. Shows **Finishing...** during the last step |
| Processing | Data processed per second over the last 10 seconds, plus files per second. Reused data counts, so this shows how fast the run is getting through the folder |
| Upload | Data actually sent to PBS per second over the last 10 seconds, compressed, as it goes over the network. Close to zero when nearly everything is reused |
| New/changed data | The size of the new chunks so far (new files, and the parts of files or disk blocks that changed), before compression. Only new chunks are sent, so this is usually far less than Processed |
| Data transferred | What the new chunks took on the network once compressed: the data actually sent to PBS so far in this run, without the few percent of connection overhead |
| Compression ratio | New/changed data divided by Data transferred, for example 6.0:1 |

A machine backup has the same right column. Its left column, under the clock times, goes from the disk down to the figure the percentage counts:

| Row | Meaning |
|---|---|
| Disk | Model, device and size, for example "CT500MX500SSD1, \\.\PhysicalDrive0 (465.8 GiB)" |
| Partition | For example "C: (NTFS)", "Partition 2" or "Unpartitioned space"; on Linux "/dev/sda2 (/, ext4)" |
| Blocks | 4 MiB blocks of the current disk, done / total |
| Position on disk | How far through the current disk the backup is, free space included |
| Data read | The data read so far / the data there is to read on all the disks: the disks without their free space and the partitions left out. This is what the percentage counts, so a mostly empty disk shows 99% here while Position on disk is still far from the end |

The box underneath shows the number of **New** and **Reused** chunks. A machine backup adds how many of the reused chunks are blank space, how much goes into the image without being read (free space or partitions left out), and in red how much of the disk could not be read (zeros in the image). Failed chunks show in red.

**Why a repeat run still sends data.** A machine backup stores a disk in 4 MiB blocks. A block in which anything changed, even a few bytes of a log or database file, is a new chunk and is counted whole as New/changed data. Compression then shrinks it before it is sent, which is why Data transferred is often several times smaller. On a metered or slow link, Data transferred and Upload are the figures to watch.

**When the connection is lost.** If the connection to PBS drops during a machine backup (a mobile link losing signal, PBS restarting), PBS ends that backup, so the app starts it again with a new snapshot of the disks: after 2 minutes, then 5, 10 and 15 if it keeps failing, five attempts in all. The line under the bar says "Connection to the server lost: starting again at ..." while it waits, and **Stop** ends the wait. The new attempt sends again the chunks the lost one had sent, as PBS keeps only what a finished backup refers to, and the figures start again from zero. A folder backup does the same once, after waiting 25 minutes.

Real example, a small Linux PC at an unoccupied remote site, recording two cameras with live detection and running home automation, backing up over a 4G mobile connection (about 4.8 Mbit/s upload) and a VPN to a PBS at home:

| Run | Time | New chunks | New/changed data | Data transferred |
|---|---|---|---|---|
| Whole 128 GB disk image (an earlier image of it already on PBS), then the home folder (folder backup, Metadata mode, 346 unchanged files reused) | 10 min 38 s, then 14 s | 213 of 30,527 (25,418 of them blank), then 12 | 861 MiB | about 172 MiB |
| The same disk again, two minutes later | 5 min 32 s | 76 | 300 MiB | about 46 MiB |

The PC kept recording without dropping frames throughout. The network figures above were measured at the VPN server, before the app counted them, so they include the connection overhead. On a later run the app showed 508.3 MiB of new/changed data and 84.6 MiB transferred (6.0:1); the VPN server counted 91.1 MiB from the PC over the same half hour, other traffic included.

**Pause** holds the run where it is, part way through a file if need be, and the button becomes **Resume**. Nothing is read or uploaded while it is paused, and the connection to PBS stays open, so Resume carries on from the same place. Stopping a backup and starting it again would read everything from the beginning. Use it when the PBS server or the network is busy with something else, or the computer is needed for a while. While a backup is paused:

- only this backup waits: other backups and restores carry on, and it keeps its place among the backups running at once;
- the VSS snapshot stays in place, so its shadow storage grows as files on that drive change;
- if the connection to PBS drops (the server restarts, the network goes down) PBS ends the backup as it would while running, and the app starts it again as described under **When the connection is lost** above;
- Forecast finish and Time remaining show **Paused**, and pick up again from fresh measurements after Resume.

Pause works for folder and machine backups, whether the app or the background service runs them. With **Run as Service** on ([section 15](#15-background-service-tray-and-closing-the-window)), a Backup Set the service starts on its schedule shows the same card in an open app window, with its set's name, within a few seconds, and Pause, Resume and Stop act on the service's run. A window opened during the run picks it up, paused or not. On Windows the tray icon's menu has **Pause backup** too (**Resume backup** while paused), so a run can be paused without opening the window ([section 15](#15-background-service-tray-and-closing-the-window)). The card of a run the service started on its own fills in as for a run of the app's own: the stage line, the percentage, and the Files, Folder, Upload and data rows. (A background service from version 1.2 or earlier sends only its percentage, and the other rows then read **Not available**.)

**Stop** ends the run at once, part way through a file if need be, and also works while paused. No snapshot is kept for the stopped run, so the next backup compares with the last complete one. Reports record it as cancelled (⏹️), not failed.

Anything waiting for its turn is listed under the card, each backup with a **Stop** button that ends its wait (it is recorded as cancelled).

## 9. Restore

For scripts, or a computer without the app, `salvanza-cli restore` restores a folder archive with the same code ([CLI.md, section 12](CLI.md#12-restore-and-the-listings)), and `salvanza-cli snapshot` sets the notes and protection this page shows ([section 13](CLI.md#13-managing-snapshots-groups-and-namespaces)).

Open the **Restore** page. It is a wizard of five steps, shown as chevrons across the top: **1 Source**, **2 Snapshot**, **3 Files**, **4 Destination** and **5 Options and restore**. Each step asks for one thing:

* **Next** (for example **Next: list snapshots →**) goes on, and **← Back** goes back. Next is greyed, with what is missing as its tooltip, until the step is filled in.
* From the second step on, a summary bar names what you have chosen so far (server, Backup ID, snapshot, files), with a **Change** link back to that step.
* A step not reached yet is greyed, with what it needs as its tooltip. Any step already open, before or after the one shown, can be clicked. A step gets a tick once the step after it is open.
* Changing an earlier choice (another server, Backup ID or snapshot) clears what depended on it, and the wizard goes back to the step that is still valid.
* The restore card ([section 9.5](#95-the-restore-card)) and the list of restores waiting their turn stay above the steps on every step.
* Clicking **Restore** in the side menu starts the wizard afresh, unless it is busy listing or searching or a restore is running.

The box on the first step lists what restore supports: files and folders (full tree), selective restore, modification times, creation times (Windows), several PBS servers, NTFS ACLs (Windows) or POSIX ACLs (Linux), and alternate data streams and NTFS extended attributes (Windows; folder backups made by version 1.1 or earlier, or by a test build from before 14 October 2026, lack them).

Windows files that NTFS stores in a special way come back the way they were. Encrypted (EFS) files are backed up in their encrypted form, never decrypted, also when the backup runs as the SYSTEM service; after such a backup the Backup page shows a notice you can dismiss, telling how many files that was and that they open only with the EFS certificate of the user who encrypted them, so export that certificate (Windows search: Manage file encryption certificates, then Back up now). A restore on Windows onto an NTFS drive recreates them encrypted for that user, and the log warns when the account doing the restore does not hold the certificate. On Linux, macOS, a drive that cannot hold encrypted files, or when recreating one fails, the export is written as `<name>.efs` with the reason in the log, never under the file's own name. Files from an older backup, which stored them decrypted as plain content, come back as plain files with a line suggesting you encrypt them again. Sparse files are marked sparse and keep their holes, and compressed files and folders are compressed again. A backup run as an administrator or as the SYSTEM service also reads files its account has no permission to open (the Windows backup privilege), with their permissions, attributes, streams and extended attributes; the log says so once. If you have lost the certificate but still have a disk image of the computer, the restore guide ([Lost the certificate but have a disk image](../RESTORE_GUIDE.md#lost-the-certificate-but-have-a-disk-image)) shows how to get it back.

More NTFS details come back as well, from a backup made by this version or later. Alternate data streams have no size limit: a stream up to 1 MiB (8 MiB in all for a folder) is kept in the details file, and a larger one is kept in the backup itself, in a second archive of the snapshot (`<archive>.pstr1.didx`) that is cut into chunks, compressed, compared with earlier backups and encrypted with the snapshot's key like the rest, so an unchanged large stream is not sent again; a restore reads it back without any step from you, and the official client simply leaves that archive alone. The integrity label (Low, Medium, High) of a file or folder is backed up by every backup and put back when ACLs are ticked (one line in the log says how many could not be, for example one above the restoring account's own level, which also needs the Relabel privilege). A symbolic link or junction gets its own permissions and label back, never its target's. Two names that differ only in case (`a.txt`, `A.txt`) restored into a Windows folder that is not case sensitive: the second is reported as failed, with the reason and the `fsutil file setCaseSensitiveInfo <folder> enable` command that makes the folder case sensitive. The audit list (SACL) of a file or folder, counted apart from the label, is backed up when the backup runs as an administrator or as the SYSTEM service (the Security privilege) and put back when the restore runs with that privilege and ACLs are ticked; otherwise the log says once that audit lists were left out. Short (8.3) names, object IDs, the case-sensitive flag of a folder and the last access time are recorded and put back (short names and object IDs need the Restore privilege, so an administrator or SYSTEM restore; a volume with 8.3 names switched off cannot take short names back, and an object ID already in use on the target volume is kept as it is; the log says once what could not be put back). A case-sensitive folder is made case sensitive again before its contents are restored. An encrypted folder is marked encrypted again after its contents, so new files in it are encrypted. OneDrive placeholders and deduplicated files are backed up as real files with their full content (a file not on the computer is brought down by the read) and restored as ordinary files; the reparse tag and the pinned or unpinned state are recorded, and the pinned or unpinned attribute is put back so OneDrive manages the file again, while the placeholder itself is not recreated. Short names, object IDs and the encrypted folder flag follow the Permissions choice; the case-sensitive flag does not, because it is part of the folder's structure (without it a folder holding `sub` and `SUB` would merge them and lose a file), so it comes back even with Permissions off. Every folder's times are put back last, after the short names, object IDs and streams given to what is inside it (which would change them), and in an in-place restore the original top folder's own modification and last access time are put back too. A file that was not compressed at the source comes back not compressed even when the folder it is restored into is compressed. Verify after restore compares an encrypted (EFS) file as its encrypted form, which is what the backup holds, and says once when this account cannot read that form and the content was not compared. The last access time follows the times choice, and the audit list follows the ACLs choice.

A folder backup made on Windows can be restored on Linux too (to another folder). Where the app gives an example path, it gives a Linux one on Linux (`/home/name/Restore`).

### 9.1 Find the snapshot

**Step 1, Source** ("Where is the backup?"):

1. **Source PBS server**: pick the server.
2. **Backup ID to restore (optional)**: type an ID, or use the buttons beside it:
   * **▾** lists the Backup IDs your Backup Sets use (with the set names), plus this computer's name for one-off backups.
   * **✕** clears the field. An empty field lists every backup in the datastore, which is what you want when restoring onto a replacement computer.
3. Click **Next: list snapshots**. A moving bar shows while PBS answers. If it takes more than 15 seconds the GUI says PBS is slow to respond (a verify, garbage collection or backup may be running on the server).

**Step 2, Snapshot** ("Choose a snapshot") lists the snapshots, newest first, with date, Backup ID, type and size, in **Tile** or **List** view. 🔒 marks a protected snapshot, and a machine backup is marked "disk image". Click a snapshot (or its **Select**) to choose it; the wizard goes on to its files.

The list shows a page at a time. Above it, and again below it when there is more than one page, the arrows **«** **‹** **›** **»** go to the first, previous, next and last page either side of "Showing 11-20 of 120". **Show** sets how many a page holds: 5, 10 (the default), 25, 50 or All; the choice is kept, and Roll back's list uses the same one. **At or before:** takes a date and time and lists only the snapshots at or before it; **✕** clears it and goes back to the page with the chosen snapshot.

### 9.2 Search for a file

On step 1, click **🔍 Find a file instead** to open the search panel. It searches every snapshot whose Backup ID starts with the ID in the box, over a date range.

| Setting | Notes |
|---|---|
| Search term | For example `invoice`, `*.docx`, `report-2024` |
| Type | **File name**, **Regular expression** or **Full path** |
| From / To | Date range of snapshots to search |
| Also assemble snapshots not yet browsed | Slower: downloads the file lists of snapshots not already cached |

Click **Search**. Each result shows the file's name, its original path (for example `D:\Data\Documents\Invoices\INV-0412.pdf`), the Backup ID and the snapshot's date. Results stop at 5,000; refine the search if you reach it. **Prepare restore** on a result chooses that snapshot and ticks that file, and the wizard goes straight to step 4, Destination.

### 9.3 Choose what to restore

**Step 3, Files** ("Choose what to restore") shows the snapshot's **Original source**, **Machine** and **Backed up at**, and the snapshot's contents as a tree. Folders load one level at a time; a folder with many entries shows the first 1,000 with **Show N more**.

* Tick the files and folders to restore. **Select all** and **Select none** help. Nothing ticked means nothing is restored.
* The line under the tree shows how many entries are ticked and their total size.
* **Reload** downloads the tree again from PBS instead of the local cache.
* **Tick by pattern** opens a box for patterns, one a line, and **Tick matches** ticks what they match in place of the ticks you had. They are the patterns of `salvanza-cli restore -pattern` and of the official client: `*.conf` matches a name at any depth, `etc/hosts` (with a slash) is taken from the top of the backed-up folder, `var/log/**` is everything below, `cache/` matches folders only, and `!*.tmp` leaves out again what an earlier pattern took in. The last pattern that matches decides. Each backed-up folder (each top folder of the tree) is matched from its own top.

Selective restore reads only the chunks that hold the ticked files, so restoring a few folders from a large snapshot is quick. Click **Next: destination**.

### 9.4 Choose where and how

**Step 4, Destination** ("Where should the files go?") has the first three settings below; **Next: options** opens **step 5, Options and restore**, with the rest, and **Ready to restore**, a list of everything chosen ([screenshot: step 5, Options and restore](../screenshots/gui-restore.png)).

| Setting | Notes |
|---|---|
| Restore to original path | Writes back to where the files came from. Overwrites existing files. Not available when the snapshot has no record of its original path, was made on another operating system, or is a disk image. If the snapshot came from another computer you must tick "Force cross-host" |
| Restore to alternate path | Writes to the **Destination folder** you choose (**Browse**) |
| Keep original directory structure | Alternate path only. On: `dest\Users\alice\doc.txt`. Off: `dest\doc.txt` (good for a single file) |
| If a file already exists | **Keep it** (the default: the restored copy is left out and counted as kept) or **Replace it** with the copy from the backup. Always replace for original path. Under **More options**, which kinds may replace what is there: a file, a symbolic link, a hard link (all ticked by default), as `salvanza-cli restore -overwrite-files`, `-overwrite-symlinks` and `-overwrite-hardlinks`. Choosing only some kinds reads the folder's whole list first, which takes longer on a large archive |
| Restore modification times | Sets file and folder modification times as they were in the backup. Untick it to leave restored files with the time of the restore (`-no-times`). Creation times (Windows) and birth times (macOS) follow it. Undelete and Roll back always put the times back |
| Verify after restore | Reads every restored file back and compares it with the snapshot. Mismatches are reported; nothing is deleted |
| Restore ACLs | On by default (`-ignore-acls` when off), as in the command line, the text window and the official client. Windows: the owner, group and permissions (DACL). Linux: POSIX ACLs, default ACLs included. macOS: the ACL. Run as administrator (or root) to put back every owner: without, the permissions still come back and the restoring account stays the owner, and the log says so. Restoring onto another computer, the ACLs may name users and groups that computer does not have, so a restored folder may open only for an administrator until its permissions are changed: untick it there, and the files take the permissions of the folder they go into. The page checks this for you when you pick a snapshot: on Windows it asks Windows about every account the backup's permissions name (built-in ones such as SYSTEM and Administrators exist everywhere and do not count; a domain account counts as known when the domain can be reached); elsewhere it compares the computer the backup came from with this one (its machine id from 2.1, its name before). When they differ, Restore ACLs starts unticked and a notice above the options names the accounts not found and offers Keep ACLs off or Restore ACLs anyway. A folder the restore creates, the backed-up folder itself included, gets its recorded permissions; a folder that is already there, at the destination or above a restored file, keeps its own, and so do the other files in it. Permissions a folder only inherited from a folder above the one backed up are not recorded: restored somewhere else, it takes on the permissions of its new place. Undelete and Roll back always put the ACLs back |
| Restore extended attributes (Linux, macOS); Restore alternate data streams and extended attributes (Windows) | On by default (`-ignore-xattrs` when off). Linux and macOS: extended attributes such as the SELinux label or the macOS quarantine mark; file capabilities are put back either way. Without root, `trusted.*` attributes and file capabilities are not restored and the restore log says so. Windows: the data attached to files and folders, such as the "downloaded from the internet" mark (Zone.Identifier), and NTFS extended attributes (WSL keeps Linux owners and permissions in them). Streams of any size come back: large ones are kept in a second archive of the snapshot, the stream store, and read back by the restore itself. Backups made before 2.1 recorded a stream over 1 MiB by name only, and the restore log says how many it could not restore. Folder backups made by version 1.1 or earlier, or by a test build from before 14 October 2026, did not record them; disk images of any version give them back |
| Restore permissions (Linux, macOS); Restore file attributes (Windows) | On by default (`-ignore-permissions` when off). Linux and macOS: the permission bits; on macOS, FreeBSD and NetBSD also the file flags, on Solaris and illumos the system attributes. Off, files and folders get the mode a new one gets here. Linux file attributes (immutable, append-only and the others `chattr` sets) and quota project ids are put back either way, last, as by the official client. Windows: the attributes Windows lets a program set (Read-only, Hidden, System, Archive, Not content indexed, Temporary, Offline), NTFS compression, and the pinned or unpinned state of OneDrive files; sparse files come back sparse |
| Restore owners | On by default (`-ignore-ownership` when off). The recorded owner and group, only put back when the app runs as root on a Unix system (Linux, macOS, the BSDs, Solaris); otherwise greyed with the reason. On Windows greyed too: the owner comes back with **Restore ACLs** |
| Owners: Owner of every file, Restore uids as, Restore gids as | Unix, run as root, only. Empty, the files get the owners the backup recorded. For a restore onto a computer where the same people have other user or group numbers: **Owner of every file** gives every file one owner (`user`, `user:group` or `:group`, names or numbers here); **Restore uids as** and **Restore gids as** change chosen numbers, as `1000:1512` (several separated by commas), and leave the rest as recorded. Not in the official client. See [CLI manual, "Restoring as another owner"](CLI.md#restoring-as-another-owner) |

Restores from backups made on Linux by version 2.1 or later or by the official client take these details from the archive itself, older ones from the snapshot's details file. Before anything is written, an encrypted or signed snapshot is checked against the server's key: a key the snapshot was not made with, or a signature that does not match, is refused with that reason, as by `salvanza-cli restore`.

On Windows the **creation time** (Explorer's "Date created") of every file and folder is put back too, whether or not permissions are restored, for backups made by version 1.2 or later; version 1.1, and test builds from before 11 October 2026, did not record it.

**Symbolic links and junctions.** A folder backup stores every symbolic link as a link and never follows it; on Windows junctions too (version 2.1 and later; earlier versions left both out), with their kind (file or folder symbolic link, junction) and their own permissions and attributes, so Windows' own junctions such as `Application Data` and `My Music` keep their deny entry and stay hidden and system. A restore on Windows makes the links after every file and folder, each pointing where it pointed when it was backed up, with its own time, and, with **Restore ACLs** and **Restore file attributes** ticked, its own permissions and attributes, put on the link itself and never on what it points to. Restored to another folder, a link keeps its recorded target: one given as a full path (`C:\Users\Public`) still points to the original place, and the restore log says so. Making a symbolic link needs administrator rights or Developer Mode (the background service has them); without them the link is left out with that reason. A link from a Linux backup is made on Windows when its target is relative. Such a backup's owners and permission bits, which Windows cannot hold, are written to `unix-permissions.salvanza.sh` in the destination folder; run it as root on a Unix copy of the folder to put them back ([CLI manual, section 12](CLI.md#restore)). A Windows link restored on Linux gets its target with forward slashes, or is left out with the reason when it points to a full Windows path. Undelete and Roll back list and put back links like files.

Click **▶️ Restore** (with **Stop** beside it). The result shows under the options until another restore starts. Once a restore has finished, its button reads **✓ Completed** and is greyed, so the same restore is not started twice by mistake; change any choice (files, destination, an option) and it reads **Restore** again.

### 9.5 The restore card

The restore card works like the backup card and stays at the top of the page, whichever step is open. Its stage line shows **Connecting and preparing restore...**, **Reading snapshot index and locating files...**, **Fetching chunks and writing files...**, then, after the data, **Setting folder timestamps...**, **Restoring ACLs and attributes...** (or **Restoring creation times...** when permissions are not being restored) and **Verifying restored files...** as they apply. The rows are Started, Forecast finish, Elapsed time, Time remaining, Speed (shown as the average once the transfer is done), Downloaded (data done / total) and Current file. Under them a box of two lines gives the restore's own detail ("Restoring Photos.ppxar.didx: 12.5 GB ... written"); it keeps its height, so the card does not jump as the text changes, and longer text shows whole on hover. **Stop** ends the restore.

A restore of several backed-up folders is followed as one: the bar, Downloaded, Time remaining and Forecast finish cover the whole restore, each folder weighed by its size (a partly ticked folder by the size of what is ticked). Two more rows show the folder being restored: **Current folder:** with its full original path, cut in the middle with "..." when long, and which it is ("(2 of 3)"), and **This folder:** with how much of it is done.

The finished restore is recorded in Reports with its snapshot, destination, paths, file count, size, verification result and duration.

### 9.6 Files from a machine backup

A machine backup (a `host` or `vm` snapshot of whole disks) opens in Restore like a folder backup. Each volume in the image is a top-level folder, for example "Partition 3 - Windows (NTFS, 127.3 GB)". A disk with a file system but no partition table shows as "Whole disk", and with several disks the folders start with "Disk 2" and so on. Nothing is mounted and the image is not downloaded: the partition table and the volume's file table are read straight from the backup, then only the chunks holding the chosen files.

* **File systems**: NTFS, FAT12/16/32 (EFI partitions, memory cards), exFAT, ext2/3/4 and XFS. Swap, LVM and unknown partitions are left out. A BitLocker partition cannot be browsed, and the restore log says why.
* **Where to**: files always go to another folder (Restore to alternate path). They are never written over the live disk.
* **What comes back**: file contents, and from an NTFS volume, restored on Windows, each of these on its own choice, as in a folder restore: the NTFS permissions (**Restore ACLs**), the owner and group (**Restore owners**), the alternate data streams (such as Zone.Identifier) and extended attributes (such as the ones WSL keeps for Linux owners and permissions) of files and folders (**Restore alternate data streams and extended attributes**), the file attributes (**Restore file attributes**: read-only, hidden, system, archive, not content indexed, NTFS compression, and sparse files marked sparse with holes where they are empty), and the modification and creation times (**Restore modification times**). With a choice unticked, that detail is left as a new file gets it. Symbolic links and junctions of an NTFS volume are made again as a folder restore makes them: making a symbolic link needs administrator rights or Developer Mode, and without them the link is listed as skipped with the reason. Files from ext2/3/4 and XFS volumes keep their symbolic links and, restored on Linux, their permissions (and owners when restoring as root).
* **What does not come back**: a file encrypted with EFS is not written, because the disk image holds its encrypted data and only the original computer's keys open it. It is listed as failed with the reason "encrypted (EFS) file: restore the whole disk image, or restore it from a folder backup". A file whose content NTFS keeps outside the file itself (a OneDrive placeholder, a deduplicated file) is also not written, with its reason. The permissions come back as they do from a folder backup: a file's own entries as recorded, and the ones it inherited are taken from the folder it goes into. A list that does not say which entries were inherited (older programs make them) is put back exactly as it was stored, with nothing added.
* **Speed**: a 127 GB laptop C: with 430,000 files lists in 4 to 15 seconds. Each volume's file list is kept on this computer once read, so opening the same snapshot again, even after a restart, is quick. `System Volume Information` is left out.

The same reading is what Undelete and Roll back use for machine sets.

## 10. Undelete

**Undelete** (side menu, or **More > Undelete removed files...** on a Backup Set's card) finds files that are in a Backup Set's backups but no longer on disk, and puts them back. Like Restore it is a wizard ([section 9](#9-restore)), with three steps: **1 Set**, **2 Deleted files** and **3 Destination and undelete**, a summary bar with **Change**, and **← Back** and **Next** buttons. Choosing Undelete in the side menu, or on a card, starts it afresh unless it is busy.

**Step 1, Set** ("Which files went missing?"):

1. Pick the **Backup Set**. A machine set is listed with the folders it covers ([section 6.1](#61-source-tab)); their file lists are read from the disk images (NTFS on Windows; ext4 or XFS on Linux, where folders on LVM or RAID are left out with the reason).
2. Choose how far to **Look back**:

   | Choice | What is checked |
   |---|---|
   | Latest backup | Files in the newest backup that are not on disk now |
   | Last 7 days / Last 30 days | Every backup of that period. Each missing file is offered from the **newest** backup that still has it |

3. Click **Find deleted files →**. The GUI reads each backup's file list (its catalog, a few MB even for hundreds of thousands of files, kept on this computer afterwards so the next search is quicker) and lists the set's folders on disk. No file is opened or read. The set's exclusions apply, so excluded files never show up.

   The bar shows where it is: **Reading the file list of snapshot 2 of 6**, then **Reading the folder F:\Data: 312,400 of about 868,592 files and folders** (the total is what the newest backup had there, so it is an estimate), with the time taken. As a guide, for a set of 760,000 files on USB disks: a backup's file list takes about 10 seconds the first time and a second or two after that, and listing the folders takes from about 30 seconds (just after a backup) to 3 or 4 minutes (disk not read for a while). A 7-day search typically takes 1 to 5 minutes.

When the search ends the wizard moves on to **step 2, Deleted files**: a folder tree of the missing files with a tick box on every file and folder. Each file shows its size and when it went: **deleted since** the newest backup, or **deleted between** two backups. A file whose name, size and time match a file somewhere else in the folder is marked **probably moved to ...** and is not ticked, since it most likely still exists under another name or folder. Files under a folder that cannot be read now (permissions) are not listed as missing; a note says how many.

**A set folder the logged in user cannot open.** Undelete runs in the app, as you, while the backups may run in the background service with a login saved for a network share ([section 6.10](#610-folders-on-network-shares)). A set folder you cannot open yourself is left out, and the others are still checked, with a note: "Couldn't open `\\server\share\Photos` as the logged in user, so nothing there was checked. If it is a network share, open it once in File Explorer, then try again." (on Linux: "in the file manager"). Only when no folder of the set opens is it an error, with the same wording. A folder that does not exist at all is still an error.

Use the filter box to narrow the list, and **Select all shown** and **Clear shown** for what is visible. The line under the tree counts the files ticked and their size. Click **Next: destination →** for **step 3, Destination and undelete** ("Where should they go?"), and choose **Restore to**:

| Choice | What happens |
|---|---|
| Where they were | Each file goes back to its original place. A file that exists there again is left alone and reported as skipped |
| Another folder | The files go under the folder you choose (**Browse...**), keeping their folder structure |

Tick **Verify after restore** to check every restored file against the backup. **Ready to undelete** lists the set, the files and the destination. Click **Undelete N files (size)**. The restore card shows the progress (several backups are restored one after another), Stop works as usual, and Reports records the run as **Undelete**. When it has finished the result shows above the buttons, with **Find deleted files** to search again, and the button reads **✓ Completed**, greyed, until you change the files, the destination or **Verify after restore**.

Undelete also runs from the command line for any Backup Set ([below](#undelete-and-roll-back-from-the-command-line)).

## 11. Roll back

**Roll back** (side menu, or **More > Roll back to chosen snapshot...** on a Backup Set's card) puts a Backup Set's folders back as they were at a chosen backup. You see what would change first, and everything it replaces or removes is kept, so the roll back can be undone. For a machine set it works on the set's **Folders for Undelete and Roll back**, reading them from the disk images.

Like Restore it is a wizard ([section 9](#9-restore)), with four steps: **1 Set**, **2 Backup**, **3 Changes** and **4 Roll back**, a summary bar with **Change** (or **Change backup**), and **← Back** and **Next** buttons. Choosing Roll back in the side menu, or on a card, starts it afresh unless it is busy listing, comparing or undoing.

1. **Step 1, Set** ("Which folders?"): pick the **Backup Set**. Its earlier roll backs are listed here, with **Undo** (see **Earlier roll backs of this set** below). Click **Next: choose a backup →**.
2. **Step 2, Backup** ("Roll back to which backup?"): the set's backups, newest first, with their size; 🔒 marks a protected snapshot. The list is paged as Restore's snapshot list is ([section 9.1](#91-find-the-snapshot)), with the same **Show** choice. Pick a backup, or enter a date and time in **The backup at or before:** to pick the newest backup at or before it and list only those.
3. Click **Show what would change →**. Nothing is written. **Step 3, Changes** compares the backup with the folders now:

   | Box | Meaning |
   |---|---|
   | Missing now | In the backup, gone from disk: restored |
   | Changed since | Different size or modification time: replaced by the backup's version |
   | Added since | On disk but not in the backup: kept, unless you choose an exact roll back |
   | Unchanged | Left as they are |

   The files of each group are listed underneath (the first 2,000 of each); click a group's name to open its list.

   A set folder the logged in user cannot open (a network share only the service's saved login reaches, as for Undelete above) is left alone: nothing in it is compared, moved or restored, and the preview says "Couldn't open ... as the logged in user, so it is left alone.", with the same hint. Only when no folder of the set opens is it an error. If such a folder opens by the time you start, the roll back stops without changing anything, since that folder was never compared: show what would change again.

4. Click **Next: roll back options →**. On **step 4, Roll back**, choose **What to do**:

   | Choice | Effect |
   |---|---|
   | Restore missing files and replace changed ones; keep files added since | The usual roll back (default) |
   | Restore missing files only | Nothing on disk is replaced; changed files keep their current version |
   | Exact roll back: also remove files added since | The folders end up exactly as in the backup. You confirm by typing the number of files that will be removed |

5. **Back up the set first** runs the Backup Set once before anything changes, so today's state is a backup too. It is on by default for a folder set and off for a machine set, whose backup is a whole-disk image and takes about as long as its usual backup. While that backup runs, the card reads "Backing up the set before the roll back: 37%". **Verify after restore** checks the restored files. Then click **Roll back to ...** (the backup's date). When it has finished, the wizard goes back to step 1, with the result above the set's roll backs and the new one's **Undo**.

**The safety net.** Before a file is replaced or removed it is moved, not deleted, into a hidden `.pbs-rollback` folder on the same drive. Moving within a drive is instant, whatever the file size. For folders inside a user's own profile or home (`C:\Users\<name>\...`, `/home/<name>/...`) it is in that profile (`C:\Users\<name>\.pbs-rollback\<set name>\<date-time>\`), so a user rolling back their own files needs no administrator rights; for anything else it is at the root of the drive (`F:\.pbs-rollback\...`). Only SYSTEM (root), the administrators and the account that ran the roll back can open it: it holds copies of the set's files. The folder also holds `rollback.json`, the record of what was moved, restored and removed; Undo and Delete kept versions refuse a record that names anything outside the set's folders or its own safety folder. `.pbs-rollback` is never backed up. Files that are open in another program cannot be moved; they are left as they are and listed in the result, with the reason.

While a roll back runs, the set's own scheduled backups wait, and Run Now on that set is refused. Reports records the run as **Roll back**.

**Earlier roll backs of this set** are listed on step 1, under the set, with what each restored, replaced and removed and how much the kept versions take up:

| Button | What it does |
|---|---|
| Undo | Deletes the files the roll back restored, moves every kept version back, makes removed folders again and removes folders the roll back created if they are empty. The safety folder is removed when everything went back |
| Delete kept versions | Deletes that roll back's safety folder to free the space. It can no longer be undone |

### Undelete and Roll back from the command line

The service program, `salvanza-svc.exe` on Windows (in `C:\Program Files\Salvanza`), also runs Undelete and Roll back from the command line, for scripts and servers without a desktop, for a Backup Set defined in the GUI: the same servers, folders, exclusions and safety folder. On Linux the app takes the same options: run `salvanza-gui` (the package's launcher in `/usr/bin`) or `/usr/lib/salvanza/salvanza-gui`, which then runs on the command line without a window; the package's `/usr/libexec/salvanza/salvanza-svc` takes them too. On Windows the app itself has no console, so use the service program. Run it as administrator (Windows) or root (Linux), as the backups run. (These options belong to the GUI's programs, not to `salvanza-cli`, which only backs up: [CLI.md](CLI.md).)

The service program works on the background service's Backup Sets, in `C:\ProgramData\Salvanza` or `/var/lib/salvanza`, which only administrators (Windows) or root (Linux) can open. With the background service installed, use it for the sets the service runs. The Linux app works on the sets in `~/.salvanza`, as it does without the service.

```
salvanza-svc.exe -list-sets
salvanza-svc.exe -undelete "Documents" [-days 7] [-to D:\Recovered] [-dry-run] [-no-verify]
salvanza-svc.exe -rollback "Documents" [-at "2026-10-10 14:30"] [-policy replace|missing|exact]
                 [-backup-first] [-dry-run] [-yes] [-no-verify]
salvanza-svc.exe -list-rollbacks "Documents"
salvanza-svc.exe -undo-rollback "Documents" -created 2026-11-08T14:30:00Z
salvanza-svc.exe -delete-rollback-copies "Documents" -created 2026-11-08T14:30:00Z
```

| Option | Meaning |
|---|---|
| `-list-sets` | Lists the Backup Sets: name, id and folders (or disks) |
| `-undelete <set>` | Lists the set's files that are in its newest backup but not on disk, then restores them where they were (never over a file that has come back) or under `-to`. Files that look moved (same name, size and time elsewhere) are listed, not restored |
| `-days N` | Undelete: also looks in the backups of the last N days; each file comes from the newest backup that has it |
| `-to <folder>` | Undelete: restore under this folder instead of where the files were |
| `-rollback <set>` | Puts the set's folders back as the newest backup (or the one at or before `-at`) has them. Shows the counts first; asks for `yes` unless `-yes`. Everything replaced or removed is moved to the safety folder first, so Undo in the GUI can put it back |
| `-at "YYYY-MM-DD HH:MM"` | Roll back: use the newest backup at or before this local time |
| `-policy` | `replace` (default: restore missing and changed files, keep files added since), `missing` (missing files only) or `exact` (also remove files added since) |
| `-list-rollbacks <set>` | Lists the set's earlier roll backs that left a safety folder, newest first: one line each with the time, state, policy and counts |
| `-undo-rollback <set>` | Undoes one roll back, the one made at `-created` (the time `-list-rollbacks` printed): the files it restored are deleted and the files it moved aside go back |
| `-delete-rollback-copies <set>` | Deletes the safety copies of the roll back made at `-created`; it can no longer be undone |
| `-backup-first` | Roll back: back the set up before changing anything |
| `-yes` | Roll back: do not ask for `yes` |
| `-dry-run` | Only show what would be done |
| `-no-verify` | Do not check the restored files against the backup |

A set is named by its name (any case) or its id. Undelete does not ask before it restores (it never replaces a file), so use `-dry-run` to look first. The exit code is 0 when it worked, 1 on any failure (or when a roll back was not confirmed), 2 for bad options. Machine sets work too: their folders are read from the disk images.

There is no command line option for a full restore; use [Restore](#9-restore), or the official client ([section 16](#16-compatibility-with-the-official-proxmox-client)).


## 12. Reports

**Reports** lists every backup and restore run, newest first, with ✅ success, ⚠️ completed with warnings, ❌ failed, ⏹️ cancelled or ⏳ running. A run **completed with warnings** when its snapshot was stored but some files could not be read (permission denied, locked, gone during the backup, an error reading the file) and were skipped; the rest of the backup is in the snapshot. The run's details say how many files were skipped, and the run's log names each one (**📄 View log**). A run is **failed** when no snapshot was stored, or when a whole folder of the set is missing from it. A run with warnings is not retried, does not show as failed on the Backup page or in the tray, and counts as the set's last good run for **When the server could be reached**. If the set sends e-mail, a run with warnings is reported with "completed with warnings" in the subject, to the on-completion address, or, if that is off, to the on-failure address. A machine backup with unreadable sectors is shown the same way. Runs saved by earlier versions with unreadable files stay as they were recorded (failed). The list also shows 🔒 Encrypted or Unencrypted, and for Metadata runs how many files were reused.

Click a run for its details:

| Detail | Notes |
|---|---|
| Status, Date / Time | |
| Mode | What started the run: At a set time, When the computer started, When the computer woke, When someone signed in, When the computer was idle, When the server could be reached, Manual (Run Now) or Manual (one-off) |
| Type | Folders, Full machine, Restore, Undelete or Roll back |
| Encryption | Encrypted or Unencrypted |
| Change detection | Legacy, Data (split archive) or Metadata (unchanged files skipped), with "N unchanged files reused without reading, size" |
| Duration, Backup size, Chunks, New/changed data, Data transferred, Compression ratio | A finished backup's figures. Chunks gives the total, New, Reused and, for a machine backup, Blank (reused chunks that are blank space). New/changed data is the size of the new chunks; Data transferred is what they took on the network once compressed (backups made before this version show New/changed data only). Warnings gives the number of files the backup could not read; Left out gives the sockets, pipes and system files it leaves out on purpose, which is not a problem. The backup log names each one |
| Message | The result message, for a failed run, a run completed with warnings (how many files could not be read) or a machine backup with unreadable sectors (where they are) |
| Backup ID, VSS, Folders | |
| Snapshot, Destination, Paths, Files, Size, Verification, Duration | Restores, Undeletes and Roll backs |

A failed backup has a **Rerun** button that loads its folders and Backup ID into the Backup page. **📄 View log** opens the run's own log file in **View Full Logs** ([section 13](#13-message-log-and-log-files)); for a restore, or a backup whose own log is no longer there, it opens the backup log at the run's time.

## 13. Message Log and log files

**Message Log** is a timestamped list of backup and restore messages (✅ finished, ℹ️ information, ⚠️ warning, ❌ error, ⏹️ stopped by you) with their source, capped at 1,000 entries. A finished backup shows its figures underneath, as in Reports: duration, backup size, chunks, new/changed data, data transferred and the compression ratio. It has a ✅ when it read everything it set out to, also when it left out sockets, pipes or system files on purpose (listed as "items left out by design"), and a ⚠️ when it could not read some files.

Each line has a **📄** button that opens the log at that message: a backup's own run log, or for anything else the app's log at the message's time.

**View Full Logs** (in the side menu under Message Log, and on the **Help** and **View** menus) shows the log files themselves, in the app. The list on the left has every log file, newest first: a backup run's own log ("Backup run: fileserver-data", with when it started), the backup and restore log, and the app and schedules log, marked "service" when the background service wrote it, with its size. The one picked shows on the right, its last 2,000 lines to begin with, or, opened from Reports or the Message Log, the lines around that time with the line itself highlighted:

* **Show only lines containing…** then **Show** (or Enter) keeps only the lines with that text, in any case, for example `skipped`, `ERROR` or a file name.
* **Hide chunk lines** (ticked to begin with) leaves out the "New chunk" and "Reuse chunk" lines, one per 4 MiB of data, which make up most of a run's log.
* **Show more lines** shows four times as many lines, up to 200,000. The line above the box says how many lines are shown of how many there are.
* Errors show in red and warnings and skipped files in amber. Compressed (`.gz`) logs are read as they are.
* **Refresh** reads the list and the log again; **Open log folder** opens the folder.

On Windows the app's log files are in `%LOCALAPPDATA%\Salvanza\Logs\`, and the background service's in `C:\ProgramData\Salvanza\`, which only administrators can open (Linux: [section 2](#where-settings-are-kept)). **View Full Logs** lists both, for every user of the computer: the service hands out its own logs (and nothing else from that folder) to any program on the computer, with no administrator rights and without connecting, so anyone can see why a scheduled backup failed. **Open service log folder** opens the service's folder where the file manager may read it, and otherwise a copy of the service's logs in your own log folder (`service-logs-copy`); the service's folder keeps its permissions. Only when the service is not running does it offer to restart the app as an administrator. **Preferences > Message Log > View Logs** opens the app's log folder.

Because every user can read them, the service's logs never hold a secret: passwords, API token secrets and keys are masked, a server's address is written without any `user:password@` in it, and a Backup Set's **Run before backup** and **Run after backup** commands are not written down, nor what they print (the log says only that the command ran, or that it failed). They do name the folders and files backed up, the servers, datastores and login names.

| File | Contents |
|---|---|
| `backup-logs-YYYYMMDD.log.gz` | The logs of a week's backup runs, the date being the Monday the week starts on. Open with 7-Zip or `zcat` |
| `backup-YYYYMMDD-HHMMSS-<backup id>.log` | The log of a run under way |
| `backup-gui.log` | General backup and restore log of the GUI |
| `service-gui.log` | Scheduler and general operations of the GUI |
| `backup-service.log`, `service-service.log` | The same for the background service |

Each run writes its own log. When the run ends it is compressed and added to the end of its week's file, so there is one file a week however often a Backup Set runs, instead of one per run. **View Full Logs** still lists every run under its own name (`backup-YYYYMMDD-HHMMSS-<backup id>.log.gz`) and shows only that run's lines, and **View this run** in Reports opens it the same way; the week's file can also be opened as a whole. The runs of the last 52 weeks are kept: an older week's file is removed when the app or the service starts and after a run. **Preferences > Message Log > Keep backup run logs** changes the number of weeks, and **Keep all** never removes them (the text-mode window has it on its Backup options page). A week of a Backup Set that runs every hour takes about 5 MB. Run logs left by an earlier version as files of their own are added to their weeks the first time this version starts.

The other logs rotate at 10 MB, keeping 5 old files.

Every run log ends with a `[RESULT]` line, for example:

```
[RESULT] outcome=verified_success dirs_ok=1/1 new=9 reused=158838 failed=0 read_errors=0 excluded=0 bytes=480858587134 new_data=37748736 transferred=9215932 duration=10m24.4s
```

A Metadata run also logs how many unchanged files were reused, how many chunks were reused and how much padding that added. A machine backup logs one progress line per 1%.

### Debug logging

Debug logging adds detail to the logs for a problem report. Turn it on in Preferences, Message Log, Debug logging: on for 1 day, 7 days or 30 days, or until turned off. It turns itself off at that time, and the service's log says so. While it is on, lines marked `[DEBUG]` go into a debug log of their own in the log folder (`debug-service.log` for the background service, `debug-gui.log` for the app), each marked with the run or restore it belongs to; each run's log says where its detail is. They are:

* at the top of each backup and restore: the program's version, the operating system, kernel and architecture, whether it runs in a container, the Synology DSM or QNAP QTS version, the file system of each folder, the time zone and the locale, then the run's options;
* whether each folder was read through a snapshot, each file backed up (read, or reused unchanged from the previous snapshot), each file or folder left out and why, and how long each stage took with the chunk counts;
* the conversation with the server, with the token, ticket and CSRF token masked;
* each restored file and folder: its mode, owner and time, the names of its extended attributes (not their values), its ACL and attributes, and what could not be put back;
* the scheduler's reasons: why each Backup Set did or did not start, when it runs next, and runs held back or missed;
* each request to the background service: what was asked, by which program, how long it took and the answer's code, never what was sent.

Passwords, API token secrets, keys and passphrases are never written, as in the other lines. The debug log keeps 20 old files of 10 MB (compressed), each backup or restore writes at most 50 MB of its per-file lines (then a line says the rest was left out), and its files are removed a week after their last line, also once debug logging is off. The other logs are as they are without it. The background service shows and hands its debug log only to an administrator or an app that holds its token: other users of the computer see its other logs but not this one, as it names files and folders. The text-mode window has the same setting on its Backup options page, and `salvanza-cli debug` turns it on or off from the command line ([CLI.md](CLI.md#16-debug-logging-and-reporting-a-problem)). A background service whose environment has `SALVANZA_DEBUG=1` (a container, for example) logs this way whatever the setting says; the setting then says so. To send the logs with a problem report, see [Reporting a problem](#reporting-a-problem).

## 14. Preferences

Open Preferences from the side menu or **Tools > Preferences…**. The dialog has **OK**, **Cancel** and **Help** at the bottom; each setting is saved as you change it (or with the tab's own **Save** button). **Help** opens this section of the manual.

| Tab | Contents |
|---|---|
| Account Information | PBS servers ([section 4](#4-adding-a-pbs-server)) |
| Backup Options | **Parallel restore extraction (experimental)**: writes several files at once during a restore. Not always faster; on our test machine it was slightly slower. **Multi-threaded backup reading (experimental)**: reads files ahead in the background during a backup, with a **Worker count:** (1 to 32, default 8). Helps when the disk is the bottleneck. Turn either off if anything behaves unexpectedly. **Maximum Concurrent Backups:** how many backups and restores may run at the same time, 1 to 8, default 3 ([section 6.7](#67-several-backups-at-once)). 1 runs them one after another, as before. A change applies to the next backup to start. **Speed limits**: **Upload to PBS**, **Download from PBS** and **Disk read**, in MB/s, empty for no limit, each shared by everything running at the same time ([section 6.8](#68-speed-limits)). **Upload threads:** how many chunks go to PBS at a time ([Upload threads](#upload-threads)). **Chunk timeout:** how long a chunk upload may stop moving before it is sent again ([Chunk timeout](#chunk-timeout)). **Compression:** Fastest, Default (zstd level 3), Better or Best, for every backup ([Compression](#compression)) |
| Network Shares | The logins the background service uses for folders on network shares, one per server, with **Change...**, **Remove** and **Add login...** ([section 6.10](#610-folders-on-network-shares)) |
| Theme | Amber, Classic Blue, Green, Red, Dark, or Custom… (your own Accent color, Accent (hover) and the two gradient ends, as 6-digit hex values, with a preview). **Dark** turns the whole app dark, pages, lists and dialogs, with grey buttons; the others are light with their own accent. A printed paper key and anything else printed stay light. Each user has their own theme: until they choose one it is Green, or after an upgrade the theme the computer had. A branded build (one whose program file carries a brand name the app knows) uses the brand's own colours and has no Theme tab |
| Email | The SMTP account all Backup Sets use: SMTP server, Port, Username, Password, From address, and "Allow an unencrypted connection (not recommended)". For a relay that takes mail without a login, leave Username and Password empty and fill in From address. The From address may include a name, for example `Backups <backup@example.com>`. **Save**, then **Send test email** to an address to check it ("Sending..." with a wait bar while it goes). Each set picks its own recipient on its Before and after tab |
| Export / Import Settings | **Export Settings...** saves your servers, the default server, theme, email account and Backup Sets to a `.json` file. Tick "Include passwords/tokens in the export" to include the PBS tokens and passwords, remembered key passphrases, the SMTP password and the network share passwords, in plain text, so keep that file safe. The network share logins' servers and user names are always included. Without it, none of them is written. Encryption key files are not included: copy them yourself (**Save a copy…** on the Encryption tab). **Import Settings...** loads such a file, for example from another computer. Servers and Backup Sets with the same ID are replaced, others are added, and nothing else is removed. With the background service, export and import go through the service, as every other change does. The same file sets up many computers at once when the Windows installer is given it (`CONFIGFILE`, see [installer/DEPLOYMENT.md](../../installer/DEPLOYMENT.md)): there, a set whose backup ID is the exporting computer's name backs up under each computer's own name |
| Message Log | **Keep backup run logs:** how many weeks of backup run logs are kept, 4 to 260, default 52, or **Keep all** to never remove them ([section 13](#13-message-log-and-log-files)). **View Logs** opens the log folder. Debug logging: off, or on for 1 day, 7 days, 30 days or until turned off, for a problem report ([Debug logging](#debug-logging)) |
| Advanced | **Run as Service** ([section 15](#15-background-service-tray-and-closing-the-window)) |

## 15. Background service, tray and closing the window

**Closing the window on Windows** (the X) asks whether to **Minimize to Tray** or **Exit**. Minimised, the GUI keeps running in the notification area and its schedules still run. **Exit** (also **File > Exit**) quits completely, and no schedules run from the GUI until you open it again.

The **tray icon** (Windows) menu has Show window, Pause backup, Backup status and Quit. **Pause backup** can be clicked while a backup runs, whether the app or the background service runs it, and pauses it as the progress card's Pause does ([section 8](#8-the-backup-progress-card)); with several backups running it pauses them all. It then reads **Resume backup** (which resumes them all), and the icon's tooltip says **Backup paused**. While backups run, the tooltip names them ("Backup running: Data and Music"). Windows notifications report finished backups and restores.

While the GUI is not connected to the background service (it has not asked yet, you declined, or it let go of the token after 15 minutes in the tray: [connecting](#connecting-to-the-background-service)), the tray does not name Backup Sets. Its tooltip says what the service reports to anyone: how many backups are running or waiting ("2 backups running, 1 waiting"), "Last backup failed: open the app" when the last run of a Backup Set failed, or when the last backup ended. **Pause backup** then reads **Pause backup...**: it opens the window and asks for administrator rights to connect first, then pauses the service's backups.

**Linux has no tray.** Closing the window quits the app, and **Minimize to Tray** does nothing. Use the background service for schedules that run while the app is closed.

### Windows service

With the background service installed and running, the service runs the schedules and backups started from the GUI are handed to it, so scheduled Backup Sets run even when nobody is signed in and the GUI is closed. The service runs as Local System, so VSS works without starting the GUI as administrator. Encryption keys used through the service must be set to **Remember on this computer**. Without the service, the GUI runs the schedules itself while it is open. The MSI installs and starts the service for you; if it has been removed, install it again here.

**Run as Service** (Preferences > Advanced) shows whether the service is installed, whether it is running, how it starts ("starts with Windows"), and whether the GUI is handing its work to it ("This app hands backups and schedules to the service." or "This app is running the schedules itself."). As administrator you can:

| Button | What it does |
|---|---|
| Install and start | Installs `salvanza-svc.exe`, which must be in the same folder as `salvanza-gui.exe`, as an automatic Windows service named `salvanza-svc`, running as Local System, restarted automatically if it stops unexpectedly. If the service has no settings yet, your own (servers, Backup Sets, history and Message Log) are copied to it first; your own folder is left as it was, and key files stay where they are. Then starts it. The GUI stops its own scheduler and hands schedules and backups to the service, so nothing runs twice |
| Start / Stop | Starts or stops the installed service. While it is stopped nothing runs the computer's Backup Sets: the GUI does not run them itself, and says that the service is not running, with **Start the service** ([connecting](#connecting-to-the-background-service)), until it is back. Stop is refused while the service is running a backup |
| Remove | Stops and uninstalls the service. Its settings stay in `C:\ProgramData\Salvanza\`; the GUI works on your own settings again and runs their schedules while it is open |

If the GUI is not running as administrator, a **Restart as administrator** button is shown. If the installed service runs a program other than the one beside this GUI, the tab says which. A service installed before the rename to Salvanza (`ProxmoxBackupClientSVC`, or `ProxmoxBackupClient` from an early test build) is recognised too. **Install and start** does not reuse such a service: it installs `salvanza-svc`, and the new service removes the earlier one, and another brand's service, when it starts.

### Linux service

The .deb, .rpm and Arch packages install the service program (`/usr/libexec/salvanza/salvanza-svc`) and the systemd unit `salvanza.service`. A fresh install enables and starts the service, as the Windows installer does; an upgrade keeps your choice, so a service you turned off stays off. **Run as Service** (Preferences > Advanced, in the GUI started as administrator) turns it on again:

| Button | What it does |
|---|---|
| Install and start | Copies your Backup Sets, servers, keys and history to `/var/lib/salvanza/` (only if nothing is there yet, and no earlier install's settings in `/var/lib/proxmoxbackupclient/` are there to take over; your own `~/.salvanza/` is left as it was), then enables and starts the unit, which runs as root and starts with the computer. From then on the service keeps the settings, the GUI works on them through the service ([connecting](#connecting-to-the-background-service)), and it hands schedules and backups to the service |
| Start / Stop | `systemctl start` / `stop`. While it is stopped nothing runs the computer's Backup Sets: the GUI does not run them itself, and says that the service is not running, with **Start the service** ([connecting](#connecting-to-the-background-service)), until it is back. Stop is refused while the service is running a backup |
| Remove | Stops and disables the unit. The settings stay in `/var/lib/salvanza/` for when the service is turned on again; the GUI works on your own settings again |

`/var/lib/salvanza/` belongs to root alone (folders 0700, files 0600), as `C:\ProgramData\Salvanza\` belongs to SYSTEM and Administrators. A GUI started normally works on the settings through the service once it has connected ([below](#connecting-to-the-background-service)). Earlier versions let the `sudo` (or `wheel`) group read the folder directly; the service undoes that when it starts. Backups you start from the GUI run in the service, which records them in Reports as it does its scheduled runs. An upgrade of the package restarts a running service. Removing the package stops and disables the service and keeps `/var/lib/salvanza/`; delete that folder yourself to remove the settings.

**Without systemd.** On a computer started by SysV init (Devuan, or Debian with sysvinit), Slackware's rc.d or OpenRC (Alpine, Gentoo), the service runs from an init script instead of the unit, and the buttons above do the same with it: **Install and start** writes the script, turns it on at boot and starts it; Start, Stop and Remove use it. The status then names the service manager, as in "Installed (salvanza, SysV init), running, starts with the computer" ([screenshot on Devuan](../screenshots/linux-service-sysv.png)). The script starts the service with a clean environment, so it runs the same whether it was started at boot or from the GUI. The script is `/etc/init.d/salvanza` (SysV and OpenRC; with SysV it is turned on at boot with `update-rc.d`, or `chkconfig`, or links in `/etc/rcN.d`), or `/etc/rc.d/rc.salvanza` on Slackware, started from `/etc/rc.d/rc.local` and stopped from `rc.local_shutdown`. The service writes its process number to `/run/salvanza.pid`, which is how the script and the GUI tell that it runs. The .deb includes the SysV script and uses it on Devuan. For a computer with no Salvanza package (Slackware, Alpine and others), the service archive installs the service and the command line ([Linux without a package](#linux-without-a-package-slackware-alpine-and-others)). Putting the computer to sleep or into hibernate after a backup uses elogind's `loginctl`, else the kernel's `/sys/power/state`. A computer with none of these has no service, and the GUI runs the schedules while it is open.

Runs the service makes on its own schedule show in an open GUI window, with Pause, Resume and Stop ([section 8](#8-the-backup-progress-card)); several at once each have their own. The service runs backups side by side as the app does, with the same **Maximum Concurrent Backups** setting ([section 6.7](#67-several-backups-at-once)), which it reads before each run.

### The service program from the command line

The service program also installs and controls itself:

```
salvanza-svc.exe -service install|uninstall|start|stop|restart
```

Run it as administrator (Windows) or root (Linux). Usually you do not need to:

* **Windows.** The installer (MSI) installs the service as `salvanza-svc` (a branded build's as its own program name, such as `nimbusbackup-svc`), and **Preferences > Advanced > Run as Service** in the GUI installs, starts, stops and removes it under the same name, and so does `-service install`. **Run as Service** also copies your own settings (`%USERPROFILE%\.salvanza`) to `C:\ProgramData\Salvanza` if the service has none yet; `-service install` does not. The services of earlier installs (`ProxmoxBackupClientSVC`, `ProxmoxBackupClient` from test builds before 14 October 2026, and the other brands' services) are stopped and removed by the new service when it starts, so there are never two.
* **Linux.** The `.deb`, `.rpm` and Arch packages install the systemd unit `salvanza.service`, and a fresh install enables and starts it; an upgrade keeps your choice, so a service you turned off stays off. To turn it on again, use **Run as Service** in the GUI started as administrator: it copies your Backup Sets, servers, keys and history to `/var/lib/salvanza`, where the service reads them, then enables and starts the unit. `systemctl` and `/usr/libexec/salvanza/salvanza-svc -service ...` act on the same unit but do not copy any settings. Without systemd, use the init script (`/etc/init.d/salvanza start|stop|status`, `rc-service salvanza ...` on OpenRC, or `/etc/rc.d/rc.salvanza ...` on Slackware) or the service archive's `install.sh` ([Linux without a package](#linux-without-a-package-slackware-alpine-and-others)).
* **macOS.** No app, but the background service: the macOS service archive's `install.sh` installs it as the launchd daemon `net.salvanza.service` (`/usr/local/libexec/salvanza/salvanza-svc`, settings in `/Library/Application Support/Salvanza`, logs in `/Library/Logs/Salvanza`), and the text window, `sudo salvanza-cli tui`, sets it up ([CLI.md, macOS: the background service](CLI.md#macos-the-background-service)). `sudo /usr/local/libexec/salvanza/salvanza-svc -service install|uninstall|start|stop` writes, removes, loads and unloads the same job.
* **FreeBSD, OpenBSD, NetBSD and Solaris.** No app and no background service: the command line, `salvanza-cli`, is the whole client there, and backups on a timetable are a cron line run as root ([CLI.md, Scheduling](CLI.md#10-scheduling)).

The service's settings folder is the service's alone: SYSTEM and Administrators on Windows, root (0700, files 0600) on Linux and macOS. The GUI reaches it through the service's local API on `127.0.0.1:18765`, which needs the token in `api-token` in that folder. The GUI gets the token by asking for administrator rights (UAC, or pkexec on Linux) and keeps it in memory. The service makes a new token each time it starts, and every 24 hours.

### Connecting to the background service

With the background service installed, the service alone keeps the computer's settings: the PBS servers and their tokens, Backup Sets, Reports, the Message Log and the keys folder. The GUI shows and changes them through the service, and for that it needs the service's token, which only administrators can read. So the GUI asks for administrator rights once to get it: a UAC prompt on Windows, a password prompt (pkexec) on Linux. On a standard account, give an administrator's name and password.

The GUI does not ask when it starts in the tray at sign-in (if the installer was told to start it then). It asks the first time its window is in front of you: when you open it from the tray or the Start menu, or click into it. Until you agree, or if you decline, the window shows "Not connected to the background service. It keeps this computer's PBS servers and Backup Sets; connecting asks for administrator rights." with a **Connect** button. While it is not connected the GUI shows no servers or Backup Sets and cannot change any. After a decline it does not ask again by itself: click **Connect** when you are ready.

The GUI keeps the token in memory only, and only while its window is in use. While it holds the token, another program running as you could read it from the GUI's memory and use the service, which runs as Local System or root. So once the window has been hidden in the tray for 15 minutes (**Minimize to Tray**, or started in the tray at sign-in), the GUI lets go of the token and is no longer connected; opened again within the 15 minutes, it keeps it. The service also replaces its token each time it starts and every 24 hours. Either way the window then shows **Connect** again and asks once more the next time it comes to the front. Requests the GUI makes in the background never ask, and the service goes on running the Backup Sets. A GUI running as administrator or as root lets go of the token too, and connects again without asking.

Before it sends anything, the GUI checks on each connection that the program answering is the background service itself (on Windows the service's own process, on Linux a program run as root), so another program listening in its place while the service is stopped never gets the token or your settings; the GUI then behaves as if the service were not running.

**The service is not running.** While the service is installed but stopped, the window says "The background service is not running, so this computer's Backup Sets do not run on their schedules." instead of offering **Connect**, and **Add New Backup Set** and **One-off Backup** stay greyed out. **Start the service** starts it with one administrator prompt, which also connects the GUI (no prompt when the GUI already runs as administrator or as root); if you decline, or the service does not start, the banner says so. The GUI notices within a few seconds when the service stops or starts again, and on Windows the tray icon's tooltip says so too.

**Use my own settings.** A user who cannot answer the prompt (no administrator's password to hand) can click **Use my own settings** beside **Connect**. The GUI then works on that user's own PBS servers and Backup Sets, kept in their user folder (`~/.salvanza`), as it does on a computer without the service. Those Backup Sets run only while the app is open or minimised to the tray: the background service does not run them when the app is closed or the user is signed out. A banner says so, with **Connect** to go back to the computer's settings. The choice is remembered for that user. The computer's own Backup Sets carry on in the service either way.

**The computer's servers on your own settings.** On your own settings, **Preferences > Account Information** also offers **Use one of this computer's servers**: a list of the PBS servers the computer already has, by name, address and datastore. Choosing one opens the add-server form filled in with its name, address, datastore, namespace and certificate fingerprint, on the login tab the computer uses, for your own API token or user name and password. The computer's login, token secret, password and encryption key are never shared: if the computer encrypts its backups to that server, the list says so, and you choose your own key under **Encryption**. The button is greyed out, with the reason as its tooltip, while the background service is not running or the computer has no servers.

**Connect with your own Backup Sets.** Clicking **Connect** while the GUI works on your own settings first says how many Backup Sets you have of your own, that they do not run while connected, and that they are kept and come back with **Use my own settings**. **Connect and copy my sets to this computer** also adds them, with their PBS servers, to the computer's settings, where the service runs them whether or not anyone is signed in. A server the computer already has (same address, datastore, namespace and login) is used as it is; a server or Backup Set whose name or ID is taken gets your user name added; an encryption key is copied into the service's `keys` folder. The computer's default server, e-mail account and theme are not changed, and your own copy is left as it was.

A GUI already running as administrator (after **Restart as administrator**, or started with **Run as administrator**) or as root reads the token itself and connects without asking. Otherwise the GUI stays a normal program while connected: only a small helper is elevated to fetch the token, so mapped network drives and drag and drop from Explorer keep working.

For a restore, browsing a backup or a search, the service hands the GUI only what that one operation needs: a fresh login ticket for a server with a user name and password, or the API token for a server with a token, and the encryption key when the backup is encrypted. The GUI keeps them in memory only.

Schedules run in the service whether the GUI is connected or not, also when nobody is signed in.

On Linux, connecting needs pkexec (polkit): the .deb recommends it, and the .rpm and the Arch package require it.

### The web interface

The background service can show the app's screens in a browser, so a computer without a desktop (a server, a NAS, a container) can be looked after from another one. It is off until it is turned on, and it serves HTTPS only, on port 18766, to this computer only (127.0.0.1) unless network access is chosen.

Turning it on. Every way changes the same setting in the service's settings folder:

* The command line, as administrator or root: `salvanza-cli webui on` (add `-network` for other computers), `salvanza-cli webui off` and `salvanza-cli webui status` ([CLI.md, The web interface](CLI.md#15-the-web-interface)). On Linux and macOS this is the way: the packages ask nothing.
* The app: Preferences, tab Web interface (on, network, and who may reach it).
* The text window, `salvanza-cli tui`: Preferences, page Web interface.
* The Windows installer: on the Start at sign-in page, Turn on the web interface and, below it, Let other computers reach it over the network. They show the current setting (the service keeps a copy of it in the registry, under `HKLM\SOFTWARE\Salvanza\WebUI`, for this); left as shown they change nothing, unticking turns it off and ticking turns it on. For a silent install, `WEBUI=1` turns it on and `WEBUI=0` off; `WEBUI_NETWORK=1` lets other computers reach it and `WEBUI_NETWORK=0` keeps it to this computer, for example `msiexec /i Salvanza.msi /qn WEBUI=1`. Any other value stops the install. The installer applies them when it installs or upgrades, or when an administrator runs it again, never on a repair.
* In a container, the service's environment: `SALVANZA_WEBUI=on` (or `off`), `SALVANZA_WEBUI_PORT`, `SALVANZA_WEBUI_LISTEN=network` (or `local`), `SALVANZA_WEBUI_AUTH=password`, `SALVANZA_WEBUI_HOSTS` (other host names, commas between) and `SALVANZA_WEBUI_ALLOW` (who may reach it, below). These win over the stored setting, and the status says which are in force.

The web page itself can neither turn the web interface on or off nor change where it listens or who may reach it; its Preferences show the setting greyed out.

Who may reach it. On the network, the service checks the address of every request before anything else, sign-in included. An address not allowed gets a plain "403 Forbidden" page, and the access log gets a line (`address-refused`; at most one each 10 minutes for one address and 20 a minute in all, the next line saying how many were left out). Who is allowed:

* This computer, always: its loopback and its own addresses. Not on the network at all, this is all. The one exception is an application container (Docker, Podman, Kubernetes, a Windows container) on the network: there loopback counts only when it is listed, and the container's own address only as part of its network, as a port forwarder in front of the service can make any client look local (below).
* Same network: the range each network card is set to, as it is set (a card set to 192.168.0.0/16 allows all of it, not only a /24), IPv4 and IPv6, link-local addresses left out. This is the default: network access switched on with nothing else chosen (the installer's tick box, `salvanza-cli webui on -network`, `SALVANZA_WEBUI_LISTEN=network`, the app's or the text window's tick box) means the same network, until it is turned off or narrowed. Each card's ranges are read again every 30 seconds, and at once when an address is refused, so they follow a card that changes. A computer with several cards lists each range, and each can be left out. When the ranges the same network takes in change, the service's log says so ("the network cards changed; the same network is now ..."), and a page left open from an address no longer allowed loses its connection within 20 seconds. A card with no mask, or one the service cannot read, is skipped: it never becomes every address.
* Internal cards are listed but not ticked: container and virtual machine networks (Docker's `docker0` and its `br-` networks, Podman, CNI, LXC and LXD, libvirt's `virbr0`, VirtualBox and VMware host-only cards, Hyper-V's WSL and Default Switch) Tailscale's own card (`tailscale0`; Add Tailscale below covers it) and other tunnels and VPNs (`tun`, `tap`, `wg`, `zt`, `utun` and `ppp` cards, and on Windows the cards whose description names WireGuard, Wintun, OpenVPN, TAP-Windows or ZeroTier), which reach networks other than this one. They are found by name and, on Linux, by what Podman, CNI and libvirt have set up and by bridges whose every port is a container's. They show as, say, `docker0 (container network)`, and each can be taken in by ticking it. LAN bridges and bonds (Proxmox's `vmbr0`, `br0`, `bond0`) are real cards and count as the same network.
* Public and very wide card ranges are listed but not ticked either, with the warning: a real card's range that is public (not within the private, carrier-grade NAT, IPv6 unique local or link-local ranges, such as a server's public address), and any card range wider than /8 for IPv4 or /32 for IPv6. Such a range is taken in only by its range (tick it, or `salvanza-cli webui allow card 203.0.113.0/24 on`), never by the card's name. One kind of public range does count as the same network: a real card's global IPv6 prefix of /64 or longer, which is the card's own on-link prefix (the one SLAAC hands out), so only computers on that network have those addresses; a wider IPv6 range on the card, such as a /48 or /56, is treated as public.
* More ranges and single addresses on top, such as `192.168.10.0/24`, `192.168.0.50` or `fd00:1::/64`; Tailscale's own two ranges (`100.64.0.0/10` and `fd7a:115c:a1e0::/48`) with one click or the word `tailscale`. With same network turned off, only these (and this computer) are allowed; with nothing listed either, only this computer (`salvanza-cli webui allow local`).
* Every address: not recommended.

Every range is shown as its first and last address and how many it holds: `192.168.0.0/16: 192.168.0.0 to 192.168.255.255 (65,536 addresses)`, `192.168.0.50 (1 address)`; IPv6 as `fd00:1::/64: fd00:1:: to fd00:1::ffff:ffff:ffff:ffff (a /64: about 18 billion billion addresses)`; every address as "Every address (not recommended)". Allowing more than before is warned of (taking away is not): plainly for a private range, and as not recommended for every address and for a public range (one not within the private, carrier-grade NAT or IPv6 unique local ranges), which computers on the internet could reach. To reach the web interface from outside, use WireGuard or Tailscale rather than port forwarding or a DMZ. The app asks before saving such a change, as does the text window; `salvanza-cli webui allow` prints the warning.

Where it is set: the app (Preferences, Web interface), the text window (Preferences, page Web access: same network, cards or ranges to leave out, cards or ranges off by default to take in, more ranges, every address; commas between, as a Windows card's name such as `Ethernet 2` has a space), `salvanza-cli webui allow` (`list`, `add`, `remove`, `same-network on|off`, `card <name or range> on|off`, `any on|off`, `local`; see [CLI.md](CLI.md#15-the-web-interface)), and in a container `SALVANZA_WEBUI_ALLOW`, commas between ranges and addresses and the words `same-network`, `tailscale`, `any`, `local`, `!card` or `!range` to leave one out and `+card` or `+range` to take in one off by default, for example `SALVANZA_WEBUI_ALLOW=same-network,!Ethernet 2,tailscale` (commas only: a space is part of a card's name). `SALVANZA_WEBUI_ALLOW` is the whole list: it gives the same network only when it says `same-network`, `!card` or `+card`; without it, the stored list applies. The setting is kept in the service's config.json under `webui`, as `allow`. The Windows installer has no choice for it yet.

In a container, use host networking (`network_mode: host` in a compose file, `--network host` with `docker run`): the service then sees the real addresses. Behind a container's own bridge network, browsers can all seem to come from the bridge's gateway (`172.17.0.1`, say) when Docker's own proxy passes them on (IPv6 browsers, a browser on the computer itself through a published port, Docker Desktop, rootless Docker or Podman, some NAS systems), which hides who they are. So in an application container the service refuses requests from its network's gateway (the first address of a network in Docker's `172.16.0.0/12` or Podman's `10.88.0.0/16` default ranges) unless a listed address or range, or every address, covers it, and the refusal's access log line says why; `salvanza-cli webui status`, the app and the text window say which gateway. A network given its own range outside those defaults is not recognised: use host networking. When several different browsers come from a listed gateway, the service writes a warning once to its log and the access log, and the status shows it.

A port forwarder or reverse proxy on the same computer makes its clients look local, so the allow list cannot see who they are: rootless Docker and Podman (their port forwarding), `netsh interface portproxy`, `ssh -L`, `tailscale serve`, `cloudflared` and the like hand every client over from 127.0.0.1 or the computer's own address. On a computer this is allowed (this computer always may), so whoever can reach the forwarder can reach the sign-in page: limit who can reach the forwarder itself. In an application container on the network, loopback is refused unless listed for this reason.

The firewall. On Windows, while the web interface runs on the network, the service keeps one inbound rule in Windows Firewall, named after the product ("Salvanza web interface"), that lets TCP to the web interface's port in to the service's own program on every network profile; it changes the rule when the port changes and removes it when the web interface is turned off or kept to this computer, and uninstalling removes it too. The rule only lets the traffic reach the service: the allow list above still decides who may use it. `salvanza-cli webui status`, the text window and the app say whether the rule is there, and warn when Windows Firewall would still keep other computers out: a group policy that makes it ignore the computer's own rules (ask for a rule for the port in the policy), or "Block all incoming connections" on the active network (noting when that network is Public). Other systems are not changed: with network access on, open the port yourself if a firewall runs, for example `sudo ufw allow 18766/tcp` (Ubuntu, Debian), `sudo firewall-cmd --permanent --add-port=18766/tcp` and then `sudo firewall-cmd --reload` (Fedora, RHEL and the like), or on macOS allow incoming connections for the service when the application firewall asks, or add it under System Settings, Network, Firewall, Options. Use the port that is set, if not 18766.

Opening it. Go to `https://localhost:18766/` on the computer itself, or `https://<computer>:18766/` from another one with network access. The page answers only to the computer's own names (its host name, its full DNS name and `.local` name) and addresses; a browser that reaches it by another name, such as a reverse proxy's or a DNS alias, is refused until that name is listed with `salvanza-cli webui on -hosts name1,name2`, `SALVANZA_WEBUI_HOSTS` or in the text window (Other host names). Listed names are served in both modes, so a reverse proxy on the same computer can reach a page kept to this computer. The service makes its own certificate (ECDSA, kept in its settings folder), so the browser warns the first time: compare the certificate's fingerprint with the one `salvanza-cli webui status` shows, then accept it. `salvanza-cli webui on -cert file.pem -key file.key` uses your own certificate instead.

Signing in. Only the computer's administrators can sign in, with their own user name and password:

* Windows: a member of the Administrators group (a UAC split token counts), checked by Windows itself as a network sign-in. A policy that denies network sign-in to local administrators (the security baselines' "Deny access to this computer from the network" for "Local account and member of Administrators group") stops local administrator accounts here too: use a domain account in Administrators, or change the policy. The access log names the reason. Domain accounts sign in too, typed as `CORP\alice` or `alice@corp.example` (a plain name is a local account) and named `CORP\alice` in the access log; tested with Windows Server 2016 joined to a Samba Active Directory domain. Windows reports a locked or expired account as disabled (error 1331), so the access log says "the account is disabled" for all three.
* Linux: root, or a member of sudo, wheel or admin, checked by the system through PAM, with the `salvanza` service (`/etc/pam.d/salvanza`, which the packages install with the distribution's own rules: `common-auth` and `common-account` on Debian and Ubuntu, `password-auth` on Fedora and RHEL, `system-auth` on Arch; an administrator can change it, and an upgrade keeps the change). Both the password and the account are checked, so locks, account expiry, password ageing and the rules set in PAM (pam_faillock, pam_access, sign-in times) apply: an expired password, or one that must be changed, is refused, as signing in here cannot change it. Only a password is answered: a PAM rule that asks for more, such as a one time code, refuses the sign-in. Accounts from a directory (LDAP, or Active Directory through sssd or winbind) sign in this way too, with their groups as the system sees them. The check runs in a small helper program, `salvanza-auth-helper` (in `/usr/libexec/salvanza`, or beside the service), which loads the system's PAM library; where it cannot (Alpine and other musl systems, 32-bit and other processors than x86-64 and ARM64, no PAM library, no `salvanza` file in `/etc/pam.d`, no helper installed), the service checks `/etc/shadow` itself as before, with its locks, expiry and ageing but without PAM's rules or directory accounts, and its log says why. A helper that is there but is not owned by root, can be changed by others, or does not start is never bypassed that way: signing in is refused until it is put right (reinstall the package), and the service's log says why. The helper tells PAM the browser's address (`PAM_RHOST`) and the terminal name `salvanza-web` (`PAM_TTY`), so pam_access rules for remote sign-ins apply (for example `-:ALL EXCEPT (wheel):ALL EXCEPT LOCAL` in `/etc/security/access.conf`, with `account required pam_access.so` in `/etc/pam.d/salvanza` before its `common-account` line, as on Debian and Ubuntu with sssd that file ends with `sufficient pam_localuser.so`, which ends the check for a local account before any later line; `LOCAL` never matches a sign-in here, even from this computer, as the address is always given: Linux-PAM has decided `LOCAL` by whether an address is given, not by a dot in it, since well before every supported distribution's version, so IPv6 addresses are not taken for local ones), and the system's log (`auth.log`, the journal) names the address. A check that PAM has not answered in 10 seconds is stopped, with anything its modules started. Messages PAM's modules give with a refusal (such as winbind's "Your account has been locked") go to the access log. Tested with the Debian package on Debian 12 joined to Active Directory with sssd and with winbind, and with an LDAP directory through sssd, and with the rpm package on Fedora 44 with local accounts (pam_faillock on and off) and joined to Active Directory with sssd.
* macOS: a member of the admin group, checked by macOS itself through PAM (the `authorization` service, which the system's own password dialogs use; an administrator can set other rules in `/etc/pam.d/salvanza`, which is used instead when it exists). Only a password is answered: a PAM rule that asks for more, such as a one time code, refuses the sign-in. Accounts on a Mac bound to Active Directory sign in this way too, typed as `alice`, `alice@corp.example` or `CORP\alice` (tested with macOS 15 bound to a Samba domain); binding does not make Domain Admins members of admin unless the bind was told to, so name the group as one of the more administrators below. A Mac bound to an LDAP directory has not been tested. This needs the service from the release archive for macOS, which is built on a Mac; a service built elsewhere refuses accounts and says why (and as the web password is only for application containers, nobody can sign in to it).
* An application container (Docker, Podman, Kubernetes, a Windows container), where the computer's accounts mean nothing, with `-auth password`: the web password, which the service keeps only as a hash (Argon2id). `SALVANZA_WEBUI_PASSWORD`, or `SALVANZA_WEBUI_PASSWORD_FILE` with a file holding it, sets it when the service starts and none is set yet; the service then removes `SALVANZA_WEBUI_PASSWORD` from its own environment, so programs it starts do not get it. The file form keeps it out of the environment altogether. Outside an application container the web password is refused, as one shared password would bypass the computer's own checks of its accounts: turning it on fails with a message saying so, and a web interface set to it by hand or by `SALVANZA_WEBUI_AUTH` does not start (the service's log and `salvanza-cli webui status` say why). A system container (LXC, LXD, a Proxmox CT, systemd-nspawn) has real accounts of its own, so there the service uses them as on any computer: its administrators sign in with their own user name and password. The service knows an application container by the marks Docker, Podman, Kubernetes and Windows containers leave. There is no exception: where the service cannot check the computer's accounts (the BSDs, or a macOS service built without cgo), nobody can sign in to the web interface outside an application container, and the service's log, `salvanza-cli webui status`, the text window and the sign-in page say so.

A refused sign-in always gets the same answer, "The account name or password is incorrect, or this account is not permitted to sign in here.", whether the account does not exist, the password is incorrect, the account is locked or expired, or it is not an administrator: the page never confirms a password or an account. The access log has the reason.

* An application container on a network with Active Directory or an LDAP directory, with `-auth directory`: the directory's accounts, each with its own password, and only members of one group in it. The service binds to the directory as the account, over LDAPS (`ldaps://`, port 636) or StartTLS (`ldap://`, port 389, where the service starts TLS before the password is sent and refuses the server if it cannot); the password never goes in plain text. The server's certificate is checked against the system's certificate authorities, or against the file given as the directory's CA. Set it with `salvanza-cli webui directory` ([CLI.md](CLI.md#15-the-web-interface)) or in the container's environment: `SALVANZA_WEBUI_AUTH=directory`, `SALVANZA_WEBUI_LDAP_URL` (one or more servers, commas between, tried in turn), `SALVANZA_WEBUI_LDAP_CA_FILE`, `SALVANZA_WEBUI_LDAP_BASE` (where accounts and groups are searched, such as `DC=corp,DC=example`), `SALVANZA_WEBUI_LDAP_ADMIN_GROUP` (the group's name or full DN; on Active Directory, members of groups inside it count too), and either `SALVANZA_WEBUI_LDAP_USER`, the form an account name is bound with (`{user}@corp.example` for Active Directory, `uid={user},ou=people,dc=example,dc=org` for LDAP), or `SALVANZA_WEBUI_LDAP_BIND_DN` and `SALVANZA_WEBUI_LDAP_BIND_PASSWORD_FILE`, an account that may search the directory, which then finds the account by `sAMAccountName`, `userPrincipalName` or `uid`. Accounts may be typed as `alice`, `alice@corp.example` or `CORP\alice`; an entry with neither `sAMAccountName` nor `uid` is refused, and the access log says so. A refusal takes at least 3 seconds, and the lockout and access log are as for the other ways. When no directory server answers, the page says the sign-in could not be checked, and the access log says why. A Samba domain controller's own temporary certificate cannot be used: it has a negative serial number and no subject alternative names, which Go's TLS refuses, so give the domain controllers a certificate from a certificate authority (the log says which of these it is). Tested against a Samba Active Directory domain over LDAPS and StartTLS, and against OpenLDAP with both the account form and the search account.

More administrators. Besides the groups above, an administrator can name more groups whose members may sign in: `salvanza-cli webui admins "CORP\Salvanza Admins"`, `SALVANZA_WEBUI_ADMINS` (commas or semicolons between, as a group's name can have spaces), the text window (Preferences, page Web interface) or the app's Preferences. Give a group with its domain: `CORP\Salvanza Admins` or `Salvanza Admins@corp.example` matches only that domain's group. The short name (CORP) and the DNS name (corp.example) count as one domain only when the computer itself says so: on Linux the group is looked up by the system (`getent group`, through sssd or winbind) and matched by its number, and winbind's own list of domains (`wbinfo`) links the two names; on Windows the group is looked up by Windows and matched by its SID; on a Mac, the domain it is bound to links them (with "All Domains" on or off), when that domain is its forest's root; a Mac bound to another domain of a forest links none, so name the group as the Mac shows it (`dscl /Search -read "/Groups/Domain Admins" RecordName`, for example `CORP\Domain Admins`). The short name is never guessed from the DNS name, as a trusted domain may have the same short name (CORP and corp.partner.example). A group without a domain, such as `domain admins`, matches a group of that name in any domain the computer trusts, and a local group, so name the domain where more than one domain is trusted. Capitals do not matter. On Windows, a group named this way counts as well as Administrators; on macOS as well as admin. On Linux, `salvanza-cli webui admins -sudo on` (`SALVANZA_WEBUI_SUDO_ADMINS=on`) also lets in accounts that sudo allows to run every command (`sudo -l` saying `(ALL) ALL` or `(ALL : ALL) ALL`, such as `%domain\ admins ALL=(ALL) ALL` in sudoers): it is off unless chosen, as it asks sudo about every account that signs in. The access log names the account as the system does (`alice@corp.example` with sssd, `CORP\alice` with winbind), whatever form was typed.

Active Directory through sssd or winbind. sssd checks group policy for each PAM service, and refuses services it does not know when its policy is enforcing (the default), so directory accounts are refused here (the access log says the account check refused them) until the `salvanza` service is mapped in `/etc/sssd/sssd.conf`, in the domain's section: `ad_gpo_map_remote_interactive = +salvanza` (signing in here then follows the policy for Remote Desktop sign-in, "Allow log on through Remote Desktop Services"), or `ad_gpo_map_network = +salvanza` (the policy for network sign-in), then `sudo systemctl restart sssd`. With `use_fully_qualified_names = True` (what `realm join` sets), accounts are typed as `alice@corp.example` or `CORP\alice`; plain `alice` is not found unless `default_domain_suffix` is set. winbind needs no change; with `winbind use default domain = no` (the default) accounts are typed as `CORP\alice` or `alice@corp.example`, as a plain name is only a local account. Note that pam_winbind lets an account whose password has expired, or must be changed at next sign-in, through with only a warning, so the web interface lets it in too (sssd and macOS refuse it); use sssd where that matters.

One session at a time. When someone signs in while another browser is signed in, the page says from where and as whom, and asks whether to close it; the other browser then shows that it was closed, when, and by whom. A session belongs to the browser that signed in: its cookie does not work from another address or another browser. A session left unused for 30 minutes ends.

Incorrect passwords. An empty account name or password is not an incorrect password: the page outlines the empty field and says "The account name is empty. Enter an account name." or "The password is empty. Enter a password.", nothing is checked, and it counts nowhere. Each account name is counted, from any address, as typed (in any case: `alice` and `ALICE` count as one, `CORP\alice` and `alice@corp.example` each on their own), whether the account exists or not, so the answers tell nothing about which names exist. The answer to the 2nd incorrect password for a name warns, under the usual message: "Two incorrect sign-in attempts have been made for this account. If the next attempt is also incorrect, sign-in to this web page will be locked for this account for 10 minutes." The 3rd is checked as usual, and if it is incorrect too the answer says "Three incorrect sign-in attempts. Sign-in to this web page is now locked for this account for 10 minutes." While the lock lasts, signing in to that name gets "Sign-in to this web page is locked for this account. Try again in N minutes." Once it ends each further incorrect password locks it for 10 minutes again, never longer; a right password clears the count. A right password from a browser that has signed in to that account here before also lifts the name's lock at once, for every browser; it lifts no address block. A browser that has signed in to that account here before (it keeps a cookie for 30 days, for the account it last signed in to; the key that signs it is kept in `web-known.key` in the service's settings folder, for root or administrators only, so a restart of the service keeps such browsers known, and deleting that file and restarting the service forgets them all) is not held by the name's lock, so someone guessing at an administrator's name from elsewhere cannot keep that administrator out. Its own incorrect passwords for that account have a count of their own instead, which the name's count and lock do not include: the answer to its 2nd says "Two incorrect sign-in attempts have been made for this account. If the next attempt is also incorrect, you will have to wait 1 minute before trying again.", and from the 3rd it waits before the next try, longer each time: 1 minute after the 3rd, 2 after the 4th, 4 after the 5th, 8 after the 6th, then 15 minutes at most ("Three incorrect sign-in attempts. Wait 1 minute before trying again.", and while it waits "Try again in N minutes."). A right password clears that count. Each address is counted as well, on its own (IPv6 too, as it is blocked): 3 incorrect passwords in a row from it, for any names, block it for the blocked address time (below). A browser that has signed in to an account here before is the exception for that account: its own incorrect passwords for it count to its own count only, never to its address, so an administrator who mistypes at their own desk is not blocked; its incorrect passwords for other names count to the address as usual, and the limit over all addresses and one check at a time still apply. An address that is never blocked (this computer's own, or one on the never block list) is paused for 10 minutes instead, and again after each further incorrect password. Typing the password again for a change, once signed in, counts the same way, but is never held by the name's lock, and 3 incorrect ones pause its address for 10 minutes rather than block it (the answer warns before the third); it is refused while its address is paused or blocked. A block lifted by hand frees the address at once, pause and all. Passwords being checked count at once, so sending many at the same time gains nothing. Over all addresses together, at most 30 incorrect passwords a minute are checked; the service checks at most 2 passwords at a time, and one address at most 1, so people who reach the service through one proxy or NAT router (one address) take turns to sign in. The locks, pauses and blocks apply to the web interface only: the account's owner can still sign in in other ways, and the access log names the addresses. On Linux, the system's own lockout counts too: with pam_faillock (the default on Arch, on Fedora and RHEL when authselect's `with-faillock` is chosen, and in some hardened Debian and Ubuntu set-ups) incorrect passwords typed here count towards locking the account for every way in, ssh and the console as well, and on Active Directory incorrect passwords count towards the domain's lockout policy. pam_faillock's default (`deny = 3` in `/etc/security/faillock.conf`, within 15 minutes, locking for 10 minutes) would be reached by the same third incorrect password that locks the name here, and it locks every way in, so the web interface stops one attempt short of it. With a higher `deny`, the web interface's own warning and lock come first, and its warning names pam_faillock only when one more incorrect password would reach pam_faillock's lock. Where the service finds pam_faillock in the rules of `/etc/pam.d/salvanza` (following their `include`, `substack` and `@include` lines; `deny`, `fail_interval`, `unlock_time` and `even_deny_root` come from faillock.conf, or from the pam_faillock line's own arguments, which win), it reads the account's incorrect passwords from pam_faillock's own record (`/var/run/faillock/<account>`) before each check, so those typed over ssh or at the console count too. When one more incorrect password would lock the account:

* A browser that has not signed in to that account here before is refused without the password being checked. When incorrect passwords typed here explain it, the answer is "Too many incorrect passwords", as for any locked name, and an address that typed incorrect passwords for the account itself is blocked (below). When they were typed elsewhere (over ssh or at the console), the answer is that of an incorrect password, with no block, and it counts as one, so the page tells nothing about the account.
* Two checks of the account at once that could both be the one that locks it are not run together: the second waits ("Other sign-ins are being checked").
* A browser that has signed in to that account here before was warned with the incorrect password before, with the numbers set on the computer: "Two incorrect sign-in attempts have been made for this account. If the next attempt is also incorrect, this computer will lock the account for 10 minutes, including SSH and signing in at this computer's own screen." Its next password is checked; if that is incorrect too, the answer says "Three incorrect sign-in attempts. This computer has now locked this account for 10 minutes, SSH and signing in at this computer's own screen included." While the account is locked, such a browser is told so. For a browser that has not signed in to the account before, the warning goes by the web interface's own count of incorrect passwords for the name, so it is the same for every name, made up or not.
* Typing the password again for a change, once signed in, is refused until the oldest of those incorrect passwords no longer counts.

An account name the system does not know has no record, so the web interface's own count of incorrect passwords for that name stands in, and it is stopped at the same point: the answers do not tell the two apart. root is left out, as pam_faillock leaves it out, unless `even_deny_root` is set (then `root_unlock_time` counts for it); when the account has a record, it alone counts, so `faillock --reset` frees the account here at once; with `deny = 1` nothing can stop short, and passwords are checked as before. pam_faillock keeps its record under the name as typed, so `CORP\alice` and `alice@corp.example` are counted apart, as pam_faillock does; its `admin_group` and `local_users_only` are not read (those accounts are guarded too). The service reads the rules again every 2 minutes, and its log says when it finds pam_faillock. This keeps the web interface from locking an account, but a guesser who knows an administrator's name can still lock it over ssh, and incorrect passwords there make the web interface stop a new browser sooner. Where that matters, give `/etc/pam.d/salvanza` its own rules without pam_faillock (it is kept on upgrade), or raise `deny`, and keep the web interface to this computer or to listed addresses. Passwords longer than 1024 bytes are refused unchecked.

Refused and blocked addresses. An address that reaches the limit of incorrect passwords (3 in a row from it, as above, or, with pam_faillock, a new browser stopped short of the lock after incorrect passwords from that address) is blocked as well: for the blocked address time it gets the same plain "403 Forbidden" page as an address not allowed, the sign-in page included, so it cannot carry on guessing once its pause ends. The time is twice pam_faillock's unlock time where it is used (20 minutes with its default of 10), else 20 minutes, unless set (1 minute to 7 days). Only that one address is blocked, IPv6 too: the page is meant for the local network, where an IPv6 /64 can hold every computer, the administrator's included. Wider ranges go in the deny list. A browser already signed in from a blocked address carries on, but cannot sign in again from there: the block applies to signing in and to the pages that need no session. This computer's own addresses (loopback included) are never blocked, nor the addresses and ranges on the never block list, such as a trusted reverse proxy that every browser comes through; they are paused for 10 minutes instead. The blocks are kept in `web-blocks.json` in the service's settings folder (for root or administrators only), so a restart of the service keeps them; one that has ended by then is dropped. Each block, and each end or lifting of one, goes to the access log (`address-blocked`, `address-unblocked`). The deny list holds addresses and ranges that may never reach the web interface, whatever the allow list says, this computer's own addresses too when listed: the deny list wins, signed in browsers included, and a page left open from an address put on it loses its connection. Where they are set: the app (Preferences, Web interface, Refused and blocked addresses, which also lists the blocks now, with Unblock and Unblock all), the text window (Preferences, page Web access: the deny list, never block, the blocked address time, and Unblock with an address or `all`), and `salvanza-cli webui deny`, `webui never-block`, `webui blocks` and `webui unblock` ([CLI.md](CLI.md#15-the-web-interface)). They are kept in the service's config.json under `webui`, as `deny`, `never_block` and `block_minutes`.

What it shows. The app's screens: Backup Sets, their runs with progress, Pause, Resume and Stop, Restore, Undelete and Roll back, Reports, the Message Log and log files, servers, Manage a server and preferences. A Backup Set's commands to run before and after it ([section 6.5](#65-before-and-after-tab)) run as Local System or root, so setting or changing one from the web page asks for the signed-in account's password again, for that one save only; a save that leaves them as they were does not ask. The same limits as signing in apply to it (incorrect passwords count towards the same lockout), and a set saved as a copy of another never takes that set's commands. A server's token or password, and the mail password, are kept when left empty only while the server's address and account (or the mail server and user) stay the same; after changing them, give the secret again.

Restore, Undelete and Roll back work from the web page as in the app, on the computer the service runs on and with the service's rights (Local System or root). Browse opens the page's own folder browser: it lists the drives (on Linux and macOS, `/` with the mounted disks and network shares), the folders in the one open, and a folder whose path is typed in, and New folder makes a folder in the one open (written to the access log). It works from the keyboard: the arrow keys move in the list, Enter opens the folder marked, Backspace goes up, Escape closes it. A folder typed or picked on the web page must be a full path, without a `..` part and, on Windows, not a device path such as `\\?\` or `\\.\`. The service writes with its own rights and puts back the owners and permissions the backup recorded, so a file restored to the right folder could run as Local System or root. What writes files where the page chooses, replaces them or deletes them therefore asks for the signed-in account's password again, after the confirmation the app shows: every restore (to the original place, with "If a file already exists" set to Replace it, or to another folder), an undelete to another folder, a roll back, undoing one, and deleting the versions a roll back kept. An undelete to where the files were (it never replaces a file) and New folder do not. A restore to another folder that replaces nothing does not ask, nor does an undelete, which never replaces a file. A restore, undelete or roll back started from one browser shows, with Stop, in a browser signed in later and in the same page loaded again. The app on the computer keeps the system's own folder picker. One-off backups, and anything that opens a window or a file picker on the computer, do not work from the web page in this version: the page greys them out (One-off Backup, Export and Import Settings, View Logs, and the encryption key buttons that pick or save a file), with a note to use the app on the computer itself.

The access log. The service writes every start and stop of the web interface, sign-in, failed sign-in, lockout, address blocked or unblocked, closed session and sign-out, password typed again (or incorrect), every change to a Backup Set's commands to run before and after it (the set, the commands before and after the change, who and from where), and every restore, undelete, roll back, undo of a roll back, deletion of the versions a roll back kept, Stop of one of these, and folder made with New folder (who and from where, the server, the set or backup ID, the snapshot, what was restored and where to), with the time, address, user name and, for a refusal, the reason, to `web-access.log` in its log folder (started afresh at 10 MB, with the last 5 files kept). It never holds passwords: before a command is written there, the password just typed again and every password the service knows (the servers' tokens and passwords, the mail password, the network shares' passwords and the encryption key passphrases) are replaced with `[password removed]`, also URL-encoded, escaped for a shell, cmd or PowerShell, or with their quotes doubled (a password shorter than 4 characters only where it stands as a whole word, so the rest of the line stays readable), and so are the values of the usual ways a command carries one, such as `password=...`, `--password ...`, `pass:...`, `token=...`, names with such a word in them (`AWS_SECRET_ACCESS_KEY=...`, `--secret-access-key ...`, `clientSecret: ...`), environment variables ending in `_KEY` or `_TOKEN`, a web address's `user:password@`, and the options of the programs that take a password that way (`mysql -p...` and the other MySQL and MariaDB tools, `sshpass -p`, `7z -p`, `rar -hp`, `zip -P`, `sqlcmd -P`, `smbclient -U user%...`, `lftp -u user,...`, the password of `net use`), only after that program's name, so `mkdir -p` and `cp -p` read as typed, and also inside a command given in quotes to another (`cmd /c "..."`, `sh -c '...'`). That filter cannot know every program's options, so still do not put a password in those commands.

## 16. Compatibility with the official Proxmox client

This client and the official `proxmox-backup-client` read each other's backups. Tested with `proxmox-backup-client` 3.4.9 and PBS 4.2:

* Legacy, Data and Metadata snapshots made by this client (GUI and command line, Windows and Linux) restore byte-identically with the official client, and PBS 4.2's file browser opens them.
* Legacy, Data and Metadata snapshots made by the official client restore byte-identically with this client, fully or selectively.
* Both use the same split archive format (pxar version 2) and the same encryption key file format, so keys work in both.

This client adds two things to its folder snapshots, and the official client restores the files as normal without them:

* `.proxmox_backup_client_meta.json` at the root, which records the original path. The official client restores it as an ordinary file.
* `proxmox-client-acls.json.gz.blob`, which records the permissions and other file details: on Windows the NTFS permissions, attributes, creation times, alternate data streams and extended attributes; on Linux the extended attributes and POSIX ACLs. The official client and the PBS web page leave it out; this app's Restore puts them back.

A Windows symbolic link or junction is stored as an ordinary symlink entry holding its target as Windows shows it (`C:\Users\Public`, `..\notes.txt`); the official client restores it on Linux as a symbolic link with that text as its target. Its kind and its own permissions are in the metadata blob above.

On Linux the official client keeps extended attributes, POSIX ACLs, file capabilities, file attributes (such as immutable), quota project ids, hard links, FIFOs, sockets and device nodes inside the archive itself. From version 2.1 this client writes and reads them the same way, so they carry between the two clients in both directions ([CLI.md, Permissions, attributes and dates](CLI.md#permissions-attributes-and-dates) lists them); the details file above is still written for older versions. The SELinux label is not in the archive, as with the official client; this app restores it from the details file. Two differences: the official client does not put the no-dump attribute back and this client does, and a restore not run as root skips device nodes with that reason where the official client stops.

## 17. Troubleshooting

### Reporting a problem

1. Turn on debug logging: Preferences, Message Log, Debug logging, On for 1 day (longer if the problem only comes now and then).
2. Make the problem happen again: run the backup or restore, or wait for the schedule.
3. Save logs for a bug report (Preferences, Message Log, or View Full Logs). It saves one zip with the app's logs, the service's logs and a `debug-info.txt`: the program's version, the operating system, time zone and locale, the settings and the Backup Sets, with every password, token, key, e-mail address and command left out. The service adds its settings and its debug log only when the app is connected to it (it holds the service's token); otherwise run the app as an administrator, or use `salvanza-cli` as one.
4. Look through the zip before posting it in public: the logs name your folders, files, servers and datastores. Attach it to the issue with what you did, what you expected and what happened.
5. Turn debug logging off again, or let it turn itself off.

From the command line, `salvanza-cli debug on -for 1d` and `salvanza-cli debug off` do the same ([CLI.md](CLI.md#16-debug-logging-and-reporting-a-problem)).

**A USB or external source disk drops out during a backup.** The backup waits up to 2 minutes for the disk to come back, reopens the file and carries on, logging both events. If one file still cannot be read, only that file is affected: it is filled with zeros to its recorded size, marked incomplete in the log, and read again on the next run. If the disk does not come back within 2 minutes the backup fails. A recurring drop-out usually means a cable, port or hub problem; avoid chaining USB hubs.

**A backup stays at "Creating VSS snapshot..." (Windows).** Another shadow copy is being made, by another backup program, System Restore or a backup of this app that timed out. The backup tries again every 30 seconds for up to 10 minutes, then fails with "another shadow copy was still being made after 10m0s". It never deletes other shadow copies or restarts the VSS service; `vssadmin list shadows` and `vssadmin list writers` show what VSS is doing.

**A folder backup says files or folders could not be read.** The run's log (the **Logs** page, or **View this run** on the set's card) has a part headed `=== COULD NOT BE READ (N) ===`: a count for each reason, then each file by name, up to 50,000. "Access is denied" and "permission denied" mean the account the backup runs as may not open the file; "being used by another process" means a program held it open (on Windows, check that **Use VSS** is ticked for the Backup Set). The part headed `=== LEFT OUT BY DESIGN (N) ===` counts what is skipped on purpose (system files, sockets, pipes) and is no cause for concern. Symbolic links and junctions are backed up as links, not skipped, since version 2.1.

**A machine backup ends as partial.** Part of a disk could not be read (bad sectors). That part is zeros in the image; the card, the Reports row and the log say where and how much. Check the disk's health.

**Listing snapshots takes a long time.** PBS reads its datastore directory to answer. On a datastore that is cold (spun-down disks) or busy with a verify, garbage collection or another backup this can take a minute or more. The GUI waits up to 120 seconds and shows the slow-server hint after 15.

**A PBS verify job fails on an empty snapshot folder.** A backup that was interrupted at the wrong moment can leave a snapshot folder on PBS with no `index.json.blob`. Verify reports it as "manifest load error ... No such file or directory" and the job ends as failed, even though every real snapshot verified. Delete that snapshot in the PBS web interface (Datastore > Content), or remove the empty folder on the PBS host.

**Restore says the owner of some files stayed the restoring account (Windows).** Setting a file's owner to another account needs the "Restore files and directories" privilege, which the GUI switches on when it runs as administrator. Run as administrator, any recorded owner comes back, even an account this computer does not know. Without it the permissions are still restored and only the owner differs; the restore log lists those files.

**Every Metadata run reads every file.** Check that no other set or computer uses the same Backup ID on the same server and namespace (look for a **SHARED ID** badge, [section 6.4](#64-destination-tab)), and that the encryption key has not changed. The stage line says why the run is reading every file.

**Scheduled backups fail with a passphrase message.** The key is set to **Ask me** and nobody has entered the passphrase since the GUI started, or the run went through the service. Use **Remember on this computer** for unattended runs.

**A restore says "this snapshot was encrypted with another key".** The key on the server's **Encryption** tab is not the one the snapshot was made with. The message gives the fingerprint of the key the snapshot needs and of the key in use; bring the right one in with **Import...** (the paper key or a copy of the key file). With no key set, it says the snapshot needs its encryption key and gives that key's fingerprint. Nothing is restored or overwritten before this check.

**"Not connected to the background service."** The GUI has not had administrator rights yet in this session, or you declined. Click **Connect** and allow the prompt; on a standard account, give an administrator's name and password ([section 15](#connecting-to-the-background-service)).

**Machine backup on Linux fails with a permission or snapshot error.** With the background service, the service runs it as root; without it, use **Restart as administrator** in the app. Load `elastio-snap` or `dattobd` first ([installing them](#linux-snapshots-installing-elastio-snap-or-dattobd)).

**Restore of an older client version shows folders without files.** That computer has a version without split-archive support. Update it.

**Hard links.** On Linux, from version 2.1, a file with several names is backed up once and every name comes back as a link to the same file. A name selected for restore whose file lies outside the selection cannot be made and is counted as failed, with the file's path in the log: select that file too. Windows does the same now (CreateHardLink makes the links on a Windows restore, and a restore of a Windows backup on Linux or macOS makes ordinary hard links); backups made on Windows by earlier versions, and by earlier versions elsewhere, store each name as a separate file. Version 2.0 and earlier restore only the first name of a newer Linux backup's file.

**A restore says "the archive ends early, so this backup is incomplete or damaged".** The backup stopped part way when it was made, so the files after that point were never stored. The files before it are restored. A known cause: the Linux client of version 1.1.3 followed a symbolic link to a folder as if it were a file, and the backup ended there without an error; the official client cannot restore such a backup either. Back that folder up again with a current version. Later versions store such a link as a link.

**A restore of many small files is slow (Windows).** Restoring many small files takes longer than a few large ones of the same total size. Most of the time per file goes on Windows Defender (or another virus scanner) checking each new file, and then on putting back its permissions; writing several files at once was measured and gave no gain. Restoring without **Restore ACLs**, when you do not need them, saves part of it. See also the next entry.

**Backups and restores are slow with Windows Defender on (Windows).** Defender's real-time protection scans every file Salvanza opens or writes, so a folder with many files can take much longer. Measured: restoring many small files was about 3.5 times slower with Defender on, and a 762,000-file backup went from about 34 to about 25 minutes with Salvanza left out of the scanning. Large files and machine (disk image) backups are affected much less. If you want the best speed and accept that what Salvanza reads and writes is not scanned as it happens, add an exclusion for the Salvanza programs, in an administrator PowerShell:

```powershell
Add-MpPreference -ExclusionProcess "C:\Program Files\Salvanza\salvanza-svc.exe"
Add-MpPreference -ExclusionProcess "C:\Program Files\Salvanza\salvanza-gui.exe"
Add-MpPreference -ExclusionProcess "C:\Program Files\Salvanza\salvanza-cli.exe"
```

or in Windows Security under Virus & threat protection > Manage settings > Exclusions > Add an exclusion > Process. Exclude the programs rather than the folders you back up: a backup with a snapshot reads the files through the Volume Shadow Copy, which a folder exclusion does not cover. Defender still checks the files in its scheduled scans and when other programs open them. Undo it with `Remove-MpPreference -ExclusionProcess` and the same path. Another virus scanner usually has a similar setting.

## 18. Manage a server

**Manage** in the sidebar does for a server what `salvanza-cli snapshot`, `group`, `prune`, `garbage-collect`, `change-owner`, `namespace`, `status` and `task` do ([command-line manual](CLI.md)), with the same calls. Choose the **Server** and the **Namespace** at the top: it opens on the default server and its own namespace, and any other namespace of the datastore can be shown. The line below names the datastore, the login, and the rights the login has in that namespace (Audit, Read, Backup, Prune, Modify, as the Proxmox Backup Server reports them). A button for something the login may not do is greyed out; its tooltip says why (for example "This login has no Modify right here", or "Only the owner of this group may remove its snapshots with this login"). [Screenshot: the Manage page of a login that has Audit, Read, Backup and Prune but not Modify, with Move to namespace... and the protected snapshot's Remove... greyed out](../screenshots/gui-manage.png).

It has four tabs.

**Backups.** The namespace's backup groups on the left, with their number of snapshots, last backup and comment. Choose one to see its snapshots on the right, newest first, with size, comment, a padlock when protected and a key when encrypted. For the group:

* **Prune...** takes keep rules (keep last, hourly, daily, weekly, monthly, yearly). **Preview** asks the server for a dry run and lists every snapshot with keep or remove; **Remove N snapshot(s)** then asks once more, naming them. Protected snapshots are always kept. With no rule at all it refuses, as prune would remove everything.
* **Move to namespace...** moves the group with its snapshots, merging into a group of the same name there if you tick it.
* **Change owner...** gives the group to another user or API token, after asking.
* **Remove group...** removes it with all its snapshots, after a red question that names the number and size of what goes. Protected snapshots stay, and so does the group then.

For each snapshot: **Notes...** edits its notes (the first line is its comment); **Protect** and **Unprotect** guard it against prune and removal; **Remove...** removes it after asking (greyed out while it is protected). The arrow opens its files with sizes and encryption. A blob, such as the manifest `index.json.blob` or the log `client.log.blob`, can be shown (**View**) or saved to a file (**Save...**), decrypted with the server's key when it is encrypted. **Attach a log file...** stores a file with the snapshot as `client.log.blob` (replacing one already there), as `salvanza-cli snapshot upload-log` does, encrypted with the server's key when the snapshot is encrypted.

**Namespaces.** Every namespace of the datastore. **Show backups** opens one on the Backups tab. **New namespace...** creates one inside the one you choose. **Move...** puts a namespace, with everything in it, below another one. **Remove...** removes an empty namespace; for one that holds backups tick **Also remove the backups in it and below it**, and the question names how many groups and snapshots go. Protected snapshots stay, and so do the namespaces that hold them.

**Datastore.** Its size, use and free space, and **Start garbage collection...**, which frees the space of data no snapshot uses any more (after snapshots were removed or pruned). It removes no snapshot. Its log is shown as it runs.

**Tasks.** The login's server tasks on the datastore: the running ones, or with **Also tasks that have ended** the others too. **Log** follows a task's log while it runs; **Stop task** asks the server to stop a running one. Moving a group or a namespace and garbage collection open their task's log by themselves; closing it leaves the task running.
