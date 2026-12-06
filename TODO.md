# Salvanza for Proxmox Backup Server: roadmap

What is still open after 2.0. Finished work is in [CHANGELOG.md](CHANGELOG.md).

## Release and distribution

- [ ] **Authenticode signing** of the programs and the MSIs, through SignPath Foundation (free for open source, signs builds from CI). Pending; until then SmartScreen and Defender may warn, and the checksums and the build attestation are the proof of origin. Once signed, check that the signature shows in the file properties and that a fresh Windows 11 install gives no SmartScreen warning.
- [ ] **Salvanza's own icon and header logo.** The rename to Salvanza for Proxmox Backup Server is done (programs, folders, packages, MSI, the `salvanza-cli` command line); the unbranded app still wants artwork of its own.
- [ ] **Installer: another brand found, replace it or install beside it.** Today every brand's MSI (Salvanza, Nimbus Backup, Etitech Backup) removes any other brand's install, and the new service removes the other brands' services and takes over their settings when it has none. The installer could detect another brand and ask whether to replace it (today's behaviour) or install side by side, each with its own service, folders and settings. Side by side also needs the services not to share the local API port (`127.0.0.1:18765`) and the command line's one-run-at-a-time lock to be thought through.
- [ ] Maybe: without a subcommand, `salvanza-cli` could choose the kind of backup from the options: `-backupdir` (or `-backupstream`) for folders, `-backupdev` for disks, from the command line or the config file. Later, one run could back up both.
- [ ] **"Unable to automatically close all requested applications" on removal.** Removing the app from a desktop (Programs and Features, or `msiexec /x` with a UI) shows it every time the background service is running; OK carries on and the removal completes. Windows Installer's Restart Manager check runs before the package stops the service, finds `salvanza-svc` (before the rename, `ProxmoxBackupClientSVC`) holding its program file and ends with error 350 (restart required). Stop the service before that check, or change how the package uses Restart Manager (`MSIRESTARTMANAGERCONTROL`, `MSIRMSHUTDOWN`), without breaking upgrades and repairs; details in [MSI_UNINSTALL_TEST.md](MSI_UNINSTALL_TEST.md), where the removal pages themselves now pass.

## Background service

- [ ] **The service could also run each user's own Backup Sets.** Sets made with **Use my own settings** run only while that user's app is open or in the tray; the service could run them too, so that they also run when the app is closed or the user is signed out.
- [x] **macOS check of who answers on the service's port.** Done for 2.1: on macOS too the app checks, before it sends anything, that the program on `127.0.0.1:18765` is the service. It reads which process holds the port with `netstat` and which user runs it with `ps`, and accepts only a root process that holds every socket listening there, as on Windows and Linux.
- [ ] Test **Restart as administrator** (pkexec) from a Linux desktop session, and **Install** in the app run as root.
- [ ] Test **Pause backup** in the Windows tray by hand for a backup the app runs itself (**Use my own settings**, or no background service). Pause and Resume from the tray work for a backup started in the app and run by the service.
- [ ] Maybe: a "resume at" time for a paused backup.

## Backing up

- [x] **Attributes and ACLs inside the archive, as the official client does.** Done for 2.1, with no option: on Linux the archive holds extended attributes, POSIX ACLs, file capabilities, file attributes, quota project ids, hard links, FIFOs, sockets and device nodes as the official client writes them, and the reader applies them. macOS, FreeBSD, NetBSD, Solaris and illumos now also store extended attributes (and POSIX ACLs where the system has them), hard links and special files in the archive. `proxmox-client-acls.json.gz.blob` is still written for what the archive cannot hold: Windows NTFS permissions, macOS ACLs, flags and birth times, NFSv4 ACLs, the BSD system namespace and the SELinux label; older snapshots restore from it as before. Windows symbolic links and junctions are backed up as links. The first Metadata run after updating reads again only the files that have such details, since their recorded metadata changes.
- [ ] **Smaller fixed chunks for machine backups** (1 MiB or 512 KiB instead of 4 MiB), to cut the data each backup sends for a changed block, rather than tracking dirty blocks through the USN journal. Measured on daily backups of three Windows VMs: the changed data at 1 MiB is 48 to 68% of the 4 MiB figure, at 512 KiB 35 to 49%. The cost is 4 to 8 times more chunks (index size, garbage collection, verify, upload requests). First check that PBS takes and verifies a fidx with another chunk size, that Proxmox VE restores it (also live restore) and that file browsing works: the fidx header carries the chunk size, but 4 MiB may be assumed elsewhere (`PBS_FIXED_CHUNK_SIZE` here). Ideas: a chunk size per disk (small for the system disk, larger for a disk of big shared files), and a warning about scheduled defragmentation of hard disks, which moves blocks so they all count as changed.
- [ ] **Very large folders in split backups** are split one level deep only (`gui/backup_analysis.go`): a 700 GB subfolder becomes one 700 GB part. Decide whether recursive splitting is still wanted now that change detection reuses unchanged files.
- [x] **Windows fidelity.** Done for 2.1: a backup run as an administrator or as the service uses the backup privilege (files its account cannot read are backed up); EFS files stay encrypted; sparse and compressed files, large alternate data streams (in a stream store), the audit list, integrity label, 8.3 names, object IDs, case-sensitive folders, pinned and unpinned files, the access time, hard links, 100 ns times and the hidden, system and archive flags are recorded and put back, from a folder backup and from a disk image, in the app and in the text window.
- [ ] Maybe: a status of its own (warning) in Reports for a partial run (some files unreadable, the rest backed up), which shows as failed today.
- [ ] Maybe: options per schedule (the monthly schedule does a full read, or goes to another server).
- [ ] Maybe: an empty-block marker in machine backups, skipping the 4 MiB copy for blank chunks (a few minutes off a half-hour laptop run).

## Restoring

- [ ] **Optionally format a left-out partition on restore.** A partition left out of a machine backup comes back empty and unformatted, in its place and at its size; the restore could offer to put a file system on it.
- [ ] **Disk images: BitLocker volumes** cannot be browsed (they would need the recovery key).
- [ ] Maybe: an "Other backup..." choice in the Undelete and Roll back set picker (server, backup ID, target folder) for another machine's backups.
- [x] **Text window: search for a file across snapshots.** Done for 2.1: `/` on the first step of Restore, as the app's Find a file.
- [x] **Text window: restoring files from a disk image.** Done for 2.1: files inside a machine backup are browsed and restored, with every NTFS detail as in the app. A whole disk image is still put back with the bare-metal ISO.
- [x] **Restore ACLs on by default** in the app, with a check that asks first when the backup comes from another system. Done for 2.1.
- [x] **A run after the computer starts waits up to 10 minutes for its server** (#176). Done for 2.1.

## Command line and packages

- [ ] The official client's `mount`, `map`, `catalog shell`, `benchmark` and `key paperkey` are not in `salvanza-cli` (the app browses snapshots, `attach-nbd` attaches images and the app prints paper keys).
- [ ] An app package for Alpine. Today Alpine has the service archive and the text window only.
- [ ] Apple silicon: the macOS service for arm64 is built and expected to work, but has not been tried on a real Apple silicon Mac.
- [ ] Per-user rights on the service API, from the caller identity the system already provides (#163).
- [ ] A Docker image of `salvanza-cli` for Synology and QNAP NAS (#164).
- [ ] Waking from sleep and Modern Standby: known limits, and reports (#169).
- [ ] Optional password protection for the administrative panel (#170).

## Bare-metal restore ISO

- [ ] Boot-stick exclusion on a real USB SSD (tested so far: the ISO as a fixed SATA disk, a Ventoy stick with UEFI and BIOS, and a USB disk that reports itself non-removable on a VM). Check that the key-file step lists a Ventoy stick's exFAT data partition, so the key can live on the same stick.
- [ ] Restore and start a Windows machine with the 2.0 ISO, as was done for a Debian 13 machine (UEFI and BIOS, same size and larger disk).

## Security

- [ ] Paper key printing from the Linux app run as root (`salvanza-gui-root`): untested.
- [ ] Key import with a real webcam: tested only with a camera feed played to WebView2 (Windows) and WebKit's test camera (Linux). Also untested: the camera in the Linux app run as root.
- [ ] Restore of an encrypted snapshot through the Proxmox VE storage configuration (key given to Proxmox VE): untested.

## Languages and docs

- [ ] **Kernel 7 and the snapshot modules.** elastio-snap 0.12.11 does not build on kernel 7 (no `strncpy`); the project carries `packaging/linux/elastio-snap/kernel7-strscpy.patch`, applied by `install-elastio-snap.sh`, and has offered it to Axcient as [pull request 138](https://github.com/Axcient/elastio-snap/pull/138). When Axcient merges and releases it: move the script's pinned commit to that release, drop the patch (and the patch step from the script), and update "Linux snapshots: installing elastio-snap or dattobd" in the GUI manual. dattobd 0.12.2 does not build on Fedora 44 at all (kernels 6.19 and 7.2). The Secure Boot steps in the manual were not tried on a machine with Secure Boot on.
- [ ] **The translated READMEs want a native speaker's review.** They are made from the English README.
- [ ] Native speakers to look over the app's strings in the languages its users use. All 17 were reviewed against the English (meaning, one term per concept, menu names, plurals, quotation marks), but a native ear still catches what is correct but unidiomatic. The About page's feature lists were not part of that review.

## Parked

Kept, not being worked on.

- **Bare-metal restore wizard in other languages**: the wizard is English only by design (it skips Clonezilla's language prompt for speed); a picker would need a full string table for its own prompts.
- **Speed limit per Backup Set**: the speed limits in Preferences apply to everything running; a limit per set would slow its runs even when the link is free. Revisit for a real case such as a slow site link.
- **A separate bare-metal restore command-line tool** for a Linux live USB: the restore ISO's wizard covers bare-metal restore; build it only if a rescue path without a GUI is wanted.
- **Retention per Backup Set in the client**: retention is the server's job (the datastore's prune job), the usual backup token cannot prune, and a client prune would fight the datastore's job unless the set had its own namespace.
- **Skipping free space in partitions without a drive letter** (EFI, recovery), which are read whole. The EFI partition is FAT32, which VSS cannot snapshot, and skipping free space without a snapshot could zero clusters written during the backup. Together they are about 1 GB, read in seconds and nearly all reused. Not worth the risk.
