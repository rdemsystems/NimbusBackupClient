# Salvanza for Proxmox Backup Server 2.1: release notes

Salvanza for Proxmox Backup Server (Salvanza for short, formerly Proxmox Backup Client) backs up folders and whole computers to Proxmox Backup Server, with a desktop app, a text-mode window, a background service and a command line. Project site: [salvanza.org](https://salvanza.org/); source, releases and issues: [github.com/salvanza/salvanza_client](https://github.com/salvanza/salvanza_client).

Version 2.1 is a large release: more like a major version than a point release. Upgrading from 2.0 is in place and keeps every setting ([Upgrading](#upgrading)).

## New in 2.1

The [README](README.md#-new-in-21) lists the big additions and [CHANGELOG.md](CHANGELOG.md) every change. In short:

- A text-mode window, `salvanza-cli tui`, with the app's screens in a terminal. Its Restore searches for a file across all the snapshots of a server and restores files from inside disk image backups.
- Backup Sets run on triggers (set times, when the computer starts, wakes, is signed in to or goes idle, when the server can be reached), can wake the computer, and have rules for battery and for what the computer does afterwards. A run after the computer starts waits up to 10 minutes for its server.
- Windows backups keep much more: the backup privilege (files the account cannot read), EFS files kept encrypted, sparse and compressed files, alternate data streams of any size, the audit list and integrity label, 8.3 names, object IDs, case-sensitive folders, pinned files, hard links, 100 ns times, and symbolic links and junctions. A restore puts them back, from a folder backup and from a disk image, in the app and in the text window.
- Linux, macOS, the BSDs and Solaris backups keep the details the official client keeps, both ways: extended attributes, ACLs, hard links, special files and, on Linux, file attributes and capabilities.
- Restores: every choice of `salvanza-cli restore` is in the app and the text window, and Restore ACLs is on by default, with a check that asks first when the backup comes from another system. Files named with 255 characters restore, sparse files stay sparse, and the backup's own details file is not put in the restored folder.
- `salvanza-cli` has the official client's restore, list, snapshot, prune, namespace and key commands, and the app and the text window can manage a server's backups.
- The recovery ISO restores onto a smaller disk, and backs up whole computers. Every release has the Windows 7 and 32-bit Windows installers and the 32-bit ISO under "Legacy systems", as best-effort support.
- Compression None, and a Compress encrypted backups switch per server. Encrypted backups compressed by 2.1 need 2.1 or later to restore, including restore ISOs; a server that already had a key starts with the switch off.
- The release files have new names, `<name>-<version>-<system>-<processor>`: scripts that download them by name need the new names (see the table in CHANGELOG.md).

## In 2.0

Version 2.0 was the first release under the name Salvanza. It merged a large body of work on the GUI, the background service and the backup engine into the project: Backup Sets with several schedules each, incremental folder backups with the official client's change detection, machine backups that skip free space and can leave partitions out, several backups at once, speed limits, Undelete and Roll back, client-side encryption with keys you can keep, a guided bare-metal restore ISO that also restores into a virtual machine (P2V), and 18 interface languages. With the background service installed, the computer's PBS servers and Backup Sets belong to the service, and the app connects to it with administrator rights. The command line is one program, `salvanza-cli`. The [README](README.md#-new-in-20) lists what was new.

## Downloads

All files are on the [releases page](https://github.com/salvanza/salvanza_client/releases), with `SHA256SUMS.txt` and a build provenance attestation ([verifying a download](README.md#-verifying-any-download)). The Windows programs are not yet Authenticode-signed.

| For | File |
|---|---|
| Windows | `Salvanza-<version>-windows-x64.msi` (2.0.0: `Salvanza-2.0.0-x64.msi`): the app (`salvanza-gui.exe`), the background service (`salvanza-svc.exe`) and the command line (`salvanza-cli.exe`), in `C:\Program Files\Salvanza`. The branded installers (`NimbusBackup-<version>-windows-x64.msi`, `EtitechBackup-<version>-windows-x64.msi`) are the same build under another brand |
| Debian, Ubuntu, Mint | `salvanza_<version>_amd64.deb` |
| Fedora | `salvanza-<version>-*.rpm` |
| Arch, Manjaro, EndeavourOS | `salvanza-<version>-1-x86_64.pkg.tar.zst` (2.0.0: built from [packaging/arch/PKGBUILD](packaging/arch/PKGBUILD) with `make pkgarch`) |
| Command line only | The per-platform archives, `salvanza-cli-<version>-<system>-<processor>` (for example `salvanza-cli-<version>-linux-x64.tar.gz`) |
| A machine to restore | `Salvanza-BMR-<version>-x64.iso` (2.0.0: `Salvanza-BMR-2.0.0.iso`), the bare-metal restore ISO |

From 2.1 a release also has `salvanza-service-<version>-linux-x64.tar.gz`, `-linux-arm64.tar.gz`, `-macos-x64.tar.gz` and `-macos-arm64.tar.gz` (the background service and the command line, for systems with no package), and, under "Legacy systems", `Salvanza-<version>-windows7-x64.msi`, `-windows7-x86.msi` and `Salvanza-BMR-<version>-x86.iso`.

When a release has no Linux package, build it with `make deb`, `make pkgfedora` or `make pkgarch` ([BUILD.md](BUILD.md)).

## Upgrading

**From 2.0.** Install the 2.1 MSI or package over 2.0: it upgrades in place and keeps the servers, keys, Backup Sets and history; a Backup Set's schedules become its At set times triggers. Three things to know:

- Restore ACLs is now on by default in the app, as it always was in the command line. When a backup comes from another computer whose users and groups differ, the app and the text window start with it off and ask.
- Compress encrypted backups (a switch on each server with a key) makes encrypted backups that version 2.0 and its restore ISO cannot read. A server that already had a key starts with it off; turn it on once every machine that restores from that server, and the restore ISO you keep, are 2.1.
- Linux, macOS and BSD backups made by 2.1 keep more details (hard links, special files, file attributes) in the archive the official client's way. Version 2.0 can restore those backups, but leaves out what it does not know: only the first name of a hard-linked file, no special files and no file attributes. To restore everything, use 2.1.

Backups made by 2.0 and earlier restore with 2.1 as they always did.

**From Proxmox Backup Client.** The upgrade is automatic. The Salvanza MSI removes an installed Proxmox Backup Client (and a Nimbus Backup or Etitech Backup install) as it would an older version of itself, and the Linux package `salvanza` replaces the `proxmoxbackupclient` and `pbsgo` packages. The earlier background service is removed. The first time Salvanza starts, it moves the earlier settings over once, from `C:\ProgramData\ProxmoxBackupClient`, `%APPDATA%\ProxmoxBackupClient`, `~/.proxmox-backup-guardian` or `/var/lib/proxmoxbackupclient`, to `C:\ProgramData\Salvanza`, `%APPDATA%\Salvanza`, `~/.salvanza` or `/var/lib/salvanza`, and keeps a dated copy of the settings files there, in `pre-salvanza-<date>`. The PBS servers, keys, Backup Sets and history carry on, and nothing changes on PBS.

| Before | Now |
|---|---|
| `ProxmoxBackupClient.exe`, `ProxmoxBackupClientSVC.exe` (service `ProxmoxBackupClientSVC`) | `salvanza-gui.exe`, `salvanza-svc.exe` (service `salvanza-svc`) |
| `proxmoxbackup-directory`, `proxmoxbackup-machine`, `proxmoxbackup-nbd` | `salvanza-cli backup-folder`, `salvanza-cli backup-disk`, `salvanza-cli attach-nbd` |
| Package and service `proxmoxbackupclient` | Package `salvanza`, service `salvanza.service` |
| Local API header `X-Proxmox-Client-Token`, `PBSGO_API_TOKEN`, `PBSGO_TOKEN_ROTATION`, `PBSGO_TOKEN_GRACE` | `X-Salvanza-Token`, `SALVANZA_API_TOKEN`, `SALVANZA_TOKEN_ROTATION`, `SALVANZA_TOKEN_GRACE` (the earlier names are still accepted) |

The earlier command line names still work: the Linux packages install them as links to `salvanza-cli`, and the MSI as `.cmd` files beside it, so scripts and scheduled tasks keep running ([command line manual](docs/manual/CLI.md#earlier-names)). Nimbus Backup and Etitech Backup now have their own program names (`nimbusbackup-gui`, `etitechbackup-gui`, ...) and settings folders (`NimbusBackup`, `EtitechBackup`, `~/.nimbusbackup`, `~/.etitechbackup`). The Acme Backup demonstration brand is gone.

**From 1.2.0-rc.** Install the 2.0 MSI or package over it: it upgrades in place and keeps the settings and Backup Sets, with each set's PBS server, Proxmox VE VM type and weekly or monthly schedule. On Linux the package is now called `salvanza` and replaces `pbsgo`; the service takes over the `pbsgo` settings when it has none of its own.

**From 1.1.x.** Version 1.1 had the command-line tools only; 2.0 adds the app and the background service beside them. The machine backup (now `salvanza-cli backup-disk`) sends its e-mail report and exits with code 3 when some sectors could not be read, and on Windows the commands print errors instead of showing message boxes. See the [command line manual](docs/manual/CLI.md).

**The background service.** The installers set up the background service and start it (an upgrade of a Linux package keeps a service you turned off, off). With the service, only the service reads the computer's settings folder (`C:\ProgramData\Salvanza`, `/var/lib/salvanza`), and the app asks once for administrator rights to connect to it: UAC on Windows, your password through pkexec on Linux, or an administrator's name and password on a standard account. Schedules run whether or not anyone is signed in. A user who cannot answer the prompt can choose **Use my own settings** and keep their own servers and Backup Sets, which run only while the app is open or in the tray; **Connect** later offers to copy them to the computer's. See [section 15 of the GUI manual](docs/manual/GUI.md#connecting-to-the-background-service).

**Change detection.** Before switching a Backup Set to **Data** or **Metadata** change detection, update every machine that restores from it to 2.0: earlier versions show the folders of a split archive without their files ([section 7 of the GUI manual](docs/manual/GUI.md#7-incremental-folder-backups-change-detection)).

**Passwords on Windows.** PBS tokens and passwords in `config.json` are encrypted for the computer the first time 2.0 starts. Going back to an earlier version afterwards means entering them again.

## More

- [CHANGELOG.md](CHANGELOG.md): every change in 2.1 and 2.0, and the history of the GUI before it.
- [GUI manual](docs/manual/GUI.md), [command line manual](docs/manual/CLI.md) and [bare-metal restore manual](docs/manual/BMR.md); the same manuals are in the app (**Help**, F1).
- [installer/DEPLOYMENT.md](installer/DEPLOYMENT.md): deploying the MSI to many computers.
