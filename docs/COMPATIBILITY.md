# Supported systems

What Salvanza 2.1 runs on and what it has been tested with.

**Tested**: we run it there ourselves or in CI. **Expected to work**: it should,
but we have not tested it. **Not available**: the feature does not exist on that
system.

## The app and the background service

| System | Download | Status |
|---|---|---|
| Windows 10 and 11, Windows Server 2022 and 2025 (x64) | MSI, `windows-x64` | Tested |
| Windows Server 2016 and 2019 (x64) | MSI, `windows-x64` | Expected to work |
| Windows 7 SP1 (x64) | MSI, `windows7-x64` (legacy) | Tested, best effort: the app, and folder backups with and without a shadow copy; the app needs WebView2 Runtime 109 ([Windows 7](manual/GUI.md#windows-7-a-separate-build-best-effort), [installing it, also offline](manual/GUI.md#installing-webview2-109-on-windows-7-8-and-81)) |
| Windows 8 and 8.1, Server 2008 R2 and 2012 (R2) (x64) | MSI, `windows7-x64` (legacy) | Expected to work with the Windows 7 build; not tested |
| Windows 7 SP1 (32-bit) | MSI, `windows7-x86` (legacy) | Tested, best effort: the 32-bit build; the app needs WebView2 Runtime 109 for x86 ([installing it, also offline](manual/GUI.md#installing-webview2-109-on-windows-7-8-and-81)) |
| Windows 10 (32-bit) | MSI, `windows7-x86` (legacy) | Tested, best effort: the 32-bit build |
| Windows 8 and 8.1 (32-bit) | MSI, `windows7-x86` (legacy) | Expected to work with the 32-bit build; not tested |
| Windows Vista, Server 2008, XP and 2003 | | Not supported: Go, which the client is built with, does not run there. The whole computer can be backed up and restored with the recovery ISO ([below](#the-restore-iso)) |
| Windows on ARM | | No build |
| Debian, Ubuntu, Linux Mint (amd64, arm64) | .deb | Tested |
| Fedora (x86_64, aarch64) | .rpm | Tested |
| Arch Linux (x86_64) | .pkg.tar.zst | Tested |
| Devuan 5 and 6 (sysvinit, amd64) | .deb | Tested: the service, and on Devuan 6 the app with Xfce, including Run as Service |
| Alpine 3.23 (OpenRC, x86_64, aarch64) | .apk | Tested: the service under OpenRC, the command line, the text window and the app (musl, webkit2gtk-4.1); install, removal. On aarch64: build, install, command line, app libraries, removal (Raspberry Pi 5) |
| Slackware 15 (x86_64) | Service archive | The service and the command line tested; no app package |
| Synology, QNAP and other Docker hosts (amd64, arm64) | Docker image, `ghcr.io/salvanza/salvanza` | The service and the text window checked in CI on both processors; on a NAS expected to work, first test pending on a Synology DS1522+ ([DOCKER.md](manual/DOCKER.md)) |

The legacy builds, `windows7-x64` for Windows 7, 8 and 8.1 and Server 2008 R2
and 2012, and `windows7-x86` for 32-bit Windows 7 to 10, are in every release
from 2.1.0 on, under "Legacy systems", with their command line on its own
(`salvanza-cli-<version>-windows7-x64.zip` and `-windows7-x86.zip`). They are
the same code built with go-legacy-win7 (a community build of Go with Windows 7
support put back), so they may get Go's security fixes later than the main
build, and they are best effort, with no warranty, including on performance.
See [Optional builds for older computers](../README.md#optional-builds-for-older-computers).

On Linux the app needs WebKitGTK, and polkit to connect to the service. The
background service runs under systemd, SysV init, Slackware's rc.d or OpenRC.
Alpine has an .apk with the app ([Alpine](manual/GUI.md#alpine)). For a computer with no Salvanza package, the service archive
(`salvanza-service-<version>-linux-x64.tar.gz` or `-linux-arm64.tar.gz`) installs the service and the
command line with `install.sh`; see [Linux without a package](manual/GUI.md#linux-without-a-package-slackware-alpine-and-others)
in the GUI manual. Without any service, the app still
runs its Backup Sets itself while it is open.

On macOS (Intel x64 and Apple silicon arm64) there is no app, but there is the
background service: the macOS service archive
(`salvanza-service-<version>-macos-x64.tar.gz` or `-macos-arm64.tar.gz`)
installs it as a launchd daemon with `install.sh`; see
[macOS: the background service](manual/CLI.md#macos-the-background-service).
Tested on macOS 15 (Intel, in a virtual machine): started by launchd at boot,
Backup Sets on their timetable and run by hand, restore with the text window;
Apple silicon expected to work (the same code, built for arm64).

The text-mode window (`salvanza-cli tui`) works through the background service,
so it runs where the service does: on the Windows, Linux and macOS systems
above, over SSH or on a text console as well.

## The command line (salvanza-cli)

A single file with nothing to install alongside it. On the BSDs and Solaris it
is the whole client, with no app or background service: the system's own
scheduler runs it ([cron](manual/CLI.md#10-scheduling)). On macOS it comes with
the background service, or runs on its own as a launchd job.

| System | Folder backups | Machine backups | Snapshot |
|---|---|---|---|
| Windows 10 and 11, Server 2016 to 2025 (x64) | Tested | Tested | VSS |
| Windows 7 SP1 (x64), `windows7-x64` build | Tested, with and without a shadow copy | Expected to work; not tested | VSS |
| Windows 8 and 8.1, Server 2008 R2 and 2012 (x64), `windows7-x64` build | Expected to work; not tested | Expected to work; not tested | VSS |
| Windows 7 and 10 (32-bit), `windows7-x86` build | Tested | Tested | VSS (on 32-bit Windows only) |
| Windows 8 and 8.1 (32-bit), `windows7-x86` build | Expected to work; not tested | Expected to work; not tested | VSS |
| Linux (amd64, arm64) | Tested | Tested | elastio-snap or dattobd (not btrfs) |
| FreeBSD, OpenBSD, NetBSD, Solaris (x86_64) | Tested in CI | Not available (Windows and Linux only) | None: files are read as they are |
| macOS (Intel, Apple Silicon) | Tested on macOS 15 (Intel), including a launchd timetable; Apple Silicon expected to work | Not available (Windows and Linux only) | None: files are read as they are |
| Other 32-bit systems | No build | | |

What a folder backup keeps of each file besides its contents:

| | Symbolic links | Permissions and owner | Other |
|---|---|---|---|
| Linux | Stored as links | Real permissions, owner, time to the nanosecond | In the archive as the official client keeps them: extended attributes, POSIX ACLs, file capabilities, file attributes (chattr), quota project ids, hard links, FIFOs, sockets and device nodes; the SELinux label in the details file |
| Windows | Stored as links, junctions too, with their kind and their own permissions and attributes (since 2.1; earlier versions skipped them) | NTFS permissions (owner, group, access list, and the audit list when run as administrator or SYSTEM); time to 100 ns | Hard links (in the archive, each further name a link, as on Linux), hidden, system and archive attributes (also in the archive, as FAT attributes), attributes, creation and last access time, alternate data streams of any size, extended attributes, short (8.3) names, object IDs, the case-sensitive flag and the encrypted flag of folders, the pinned or unpinned state of OneDrive files; encrypted (EFS), sparse and compressed files as they were (details in the list below) |
| macOS | Stored as links | Real permissions, owner, time to the nanosecond | ACLs, birth (creation) time, file flags (hidden, locked and the others), extended attributes (Finder tags and info, resource forks, the quarantine mark); hard links, FIFOs, sockets and device nodes |
| FreeBSD, NetBSD | Stored as links | Real permissions, owner, time to the nanosecond | In the archive: user namespace extended attributes (as `user.*`), POSIX.1e ACLs, hard links, FIFOs, sockets and device nodes; in the details file: the system namespace, NFSv4 ACLs (ZFS), file flags (`chflags`: locked, append-only, nodump and the others) |
| Solaris, illumos | Stored as links | Real permissions, owner, time to the nanosecond | In the archive: named attributes (as `user.*`), POSIX-draft ACLs (UFS), hard links, FIFOs, sockets and device nodes; in the details file: NFSv4 ACLs (ZFS), system attributes (`chmod S+v`: hidden, read-only, immutable and the others) and the creation time (ZFS) |
| OpenBSD | Stored as links | Real permissions, owner, time to the nanosecond | Hard links, FIFOs, sockets and device nodes (OpenBSD has no extended attributes or ACLs) |

On Windows, the details beyond the file's content travel in the details file (`proxmox-client-acls.json.gz.blob`, or, when the details are over the 16 MiB PBS allows a blob, in the archive `proxmox-client-acls.json.didx`, chunked like any archive with no size limit) and, for large alternate data streams, in one more archive of the snapshot, `<archive>.pstr1.didx` (the stream store). None of them changes the folder archive, so `proxmox-backup-client` reads and restores it as before, ignoring them:

* Alternate data streams: up to 1 MiB each (8 MiB in all per archive) in the details file, larger ones in the stream store, chunked, compressed, deduplicated and encrypted like any archive, with no size limit. Backups made before this lists such streams by name only and cannot restore them.
* Integrity label (Low, Medium, High): recorded by every backup, whatever the account, apart from the audit list; put back by an administrator or SYSTEM restore (a label above the restoring account's own level also needs its Relabel privilege).
* Audit list (SACL), short (8.3) names, object IDs, the case-sensitive flag of a folder, the last access time: recorded in the details file. Restoring the audit list, short names and object IDs needs the Security and Restore privileges (an administrator or SYSTEM restore); a volume with 8.3 names switched off, or an object ID already used on the target volume, is reported once and left as it is.
* OneDrive placeholders and deduplicated files: backed up as real files with their full content (hydrated) and restored as ordinary files; the reparse tag and the pinned, unpinned and recall state are recorded, the pinned or unpinned attribute is put back so OneDrive manages the file again, and the placeholder itself is not recreated.
* Encrypted folders: the flag is put back (EncryptFile on the folder, after its contents) so new files in it are encrypted again; encrypted files are kept in their encrypted form (see the restore guide).

A Windows backup's hard links, 100 ns times and hidden, system and archive attributes are in the folder archive in the official client's own records (HARDLINK records and the FAT bits of the entry flags), so `proxmox-backup-client` lists and restores them (tested with 4.2.10: hard links shared, times exact, and the attributes set on a FAT drive), and a Windows restore of an official client archive puts back the FAT attributes it recorded. Older Windows backups, which hold each name as a copy and whole seconds, restore as before. Metadata change detection leaves these three attributes out, so the first metadata-mode backup after updating from an older version reuses unchanged files (2.1.0 read every file again once, because the entry flags were new).

A backup from Linux, macOS, the BSDs or Solaris restored on Windows gets Windows symbolic links for its relative links, and its owners and modes in `unix-permissions.salvanza.sh` (Windows cannot hold them). A root restore on Unix can map owners to other numbers (`-owner`, `-map-uid`, `-map-gid`), which the official client cannot.

## Proxmox Backup Server

| PBS | Status |
|---|---|
| 4.0, 4.1, 4.2 | Tested |
| 3.4 | Passes our test suite, but PBS 3 is no longer supported by Proxmox |

## The official Proxmox client

Backups made by Salvanza restore byte for byte with proxmox-backup-client
(tested with 3.4.9 and 4.2.14), and backups made by it restore with Salvanza.
What Salvanza records beside the archive (Windows permissions and attributes,
the Linux SELinux label, macOS ACLs, birth times and file flags) is only
applied by Salvanza; see the [command line manual](manual/CLI.md). On Linux,
extended attributes, POSIX ACLs, file capabilities, file attributes, quota
project ids, hard links, FIFOs, sockets and device nodes are in the archive
itself from version 2.1 and carry both ways (tested with 4.2.8); macOS
extended attributes are in the archive too, and so are the extended
attributes and POSIX ACLs of FreeBSD, NetBSD, Solaris and illumos (their
archives extracted by the official client's pxar 4.2.10 on Linux match). The official client does not put
the no-dump attribute back; Salvanza does. Salvanza 2.0 and earlier restore a
2.1 Linux backup's files, and from the details file its extended attributes
and ACLs, but not its file attributes, special files or further hard link
names.

From version 2.1 `salvanza-cli` also has the official client's restore,
listing, snapshot management, namespace, task and key commands, with its names
and arguments ([sections 12 to 14](manual/CLI.md#12-restore-and-the-listings)),
on every system the command line runs on. Tested both ways with
proxmox-backup-client 4.2.10 on Linux: each restores the other's snapshots
(unified and split archives, encrypted and sign-only), and keys, master keys,
recovered keys, notes and protection made by one are used by the other; the
restore was also checked on Windows Server 2022. The official client's
`mount`, `map`, `catalog shell`, `benchmark` and `key paperkey` are not in
`salvanza-cli` (the app browses snapshots, `attach-nbd` attaches images and the
app prints paper keys).

From version 2.1 a folder backup on Linux walks what the official client walks:
it stays on one file system unless told otherwise (`-all-file-systems`,
`-include-dev`, and the same in a Backup Set), never enters virtual file
systems such as `/proc` and `/sys`, follows `.pxarexclude` files, can leave out
`lost+found` (`-skip-lost-and-found`), and records its exclusion patterns as
`.pxarexclude-cli` or in the prelude of a split archive. `-exclude-style
official` reads `-exclude` with the official client's rules. Tested with
proxmox-backup-client 4.2.8 on a tree with other file systems, virtual file
systems, a bind mount, `lost+found` and `.pxarexclude` files at several levels:
both clients' archives hold the same entries, restored by either client, and
the recorded patterns are byte for byte the same. Two differences are on
purpose: `-skip-nodump` can leave out files marked `chattr +d`, which the
official client always backs up, and `-dry-run` walks the folders and needs no
server, where the official one only names the archives. A restore by either
client puts `.pxarexclude-cli` back as a file. A Linux Backup Set saved before
2.1 keeps backing up every file system, as it did; new sets stay on one.

## The restore ISO

The bare-metal restore ISO (built on Clonezilla Live) restores Windows and Linux
machine backups on UEFI and BIOS computers, MBR and GPT disks. It restores onto a
disk at least as large as the original, or onto a smaller one when the data fits
(see [Restoring onto a smaller disk](manual/BMR.md#8-restoring-onto-a-smaller-disk)).

Its second menu entry, the Full Computer Backup Wizard, backs up a whole
computer that cannot run the client, such as one with Windows XP, as an ordinary
machine backup ([Backing up a whole computer from the ISO](manual/BMR.md#10-backing-up-a-whole-computer-from-the-iso)).

| ISO | Processor | Status |
|---|---|---|
| `Salvanza-BMR-<version>-x64.iso` | 64-bit (x86-64) | Tested: Windows 10, Windows Server 2022, Windows XP and several Linux distributions; BIOS and UEFI ([tested routes](manual/BMR.md#tested-routes), [smaller disks](manual/BMR.md#89-tested)) |
| `Salvanza-BMR-<version>-x86.iso` (legacy, best effort) | 32-bit or 64-bit PC, BIOS | Tested: Windows XP backed up and restored on a 32-bit-only processor; 32-bit UEFI not tested ([the 32-bit ISO](manual/BMR.md#12-the-32-bit-iso-for-computers-without-64-bit-support)) |

An older computer that will not start from a USB stick can start the ISO from a CD.

## Older versions of Salvanza

Encrypted backups made with **Compress encrypted backups** on (a switch on each
server that has a key) can only be restored by Salvanza 2.1 or later, and by
restore ISOs made with 2.1 or later. With the switch off, version 2.0 and its
ISOs still restore them. Unencrypted backups are read by every version.

## Older Windows

Windows 7, 8 and 8.1 and Server 2008 R2 and 2012 have the separate Windows 7
build (above), and 32-bit Windows 7 to 10 its 32-bit installer. For Windows XP, Vista, 2003 and Server 2008, back the whole
computer up with the recovery ISO's Full Computer Backup Wizard (the 32-bit ISO on a
processor without 64-bit support), or back the folders up
from outside: share them over SMB and run the Linux command line on a small VM,
for example in Proxmox VE. XP and 2003 need SMB1, so keep that on an isolated
network. There are no shadow copies that way, so run it while the programs are
idle.
