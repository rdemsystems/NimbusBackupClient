# Restore scenarios

Which restore to use, and where the steps are. Applies to version 2.1 (see the [changelog](../CHANGELOG.md)). The steps themselves are in the [GUI manual's Restore chapter](manual/GUI.md#9-restore) and in [BMR.md](manual/BMR.md); this page only points the way.

| Scenario | Method | Steps |
|---|---|---|
| A file or folder deleted or damaged | GUI Restore wizard, selective: tick just what you need on its Files step | [GUI.md, Restore](manual/GUI.md#9-restore) |
| Files deleted from a Backup Set's folders, and you do not know exactly which | GUI **Undelete**: lists what is in the backups but gone from disk | [GUI.md, Undelete](manual/GUI.md#10-undelete) |
| A Backup Set's folders should be as they were at a certain backup | GUI **Roll back**: preview first, Undo afterwards | [GUI.md, Roll back](manual/GUI.md#11-roll-back) |
| A whole folder backup back to where it came from | GUI, **Restore to original path** | [GUI.md, Restore](manual/GUI.md#94-choose-where-and-how) |
| Data onto a new or replacement computer | GUI on the new computer, Backup ID field cleared to list every backup, **Restore to alternate path** (a Windows folder backup restores on Linux too) | [GUI.md, Restore](manual/GUI.md#91-find-the-snapshot) |
| Find a file when you do not know which backup has it | GUI Restore, **Find a file instead** on the first step | [GUI.md, Search](manual/GUI.md#92-search-for-a-file) |
| A few files out of a machine (disk image) backup | GUI Restore: the image's volumes open like folders (NTFS, FAT, exFAT, ext2/3/4, XFS) | [GUI.md, files from a machine backup](manual/GUI.md#96-files-from-a-machine-backup) |
| Ransomware or mass corruption | Any method, from a snapshot taken **before** the problem. Isolate the affected machines first | below |
| Dead system disk, same or similar machine | Bare-metal restore ISO | [BMR.md](manual/BMR.md#4-automated-restore-step-by-step) |
| Physical machine into a Proxmox VE VM | `vm` machine backup restored from Proxmox VE | [BMR.md, Proxmox VE](manual/BMR.md#6-restoring-a-vm-snapshot-onto-proxmox-ve) |
| Very different hardware | Fresh OS install, then a GUI restore of the data (from a folder backup, or the files of a machine backup) | [BMR.md, different hardware](manual/BMR.md#7-restoring-onto-different-hardware-p2v-and-replacement-machines) |
| Mount a disk image read-only (Linux, or from the ISO) | `pbs-nbd` on the ISO, or `salvanza-cli attach-nbd` on Linux, then mount read-only | [BMR.md, pbs-nbd](manual/BMR.md#5-the-manual-pbs-nbd-entry) |
| Undelete or Roll back without the GUI (a script, a server) | `salvanza-svc -undelete` / `-rollback`, or the text window (`salvanza-cli tui`) | [GUI.md, from the command line](manual/GUI.md#undelete-and-roll-back-from-the-command-line), [TUI.md](manual/TUI.md#undelete-and-roll-back) |
| Restore files on a server, a Mac or a BSD with no app | `salvanza-cli restore` (a folder, a pattern, an archive or a disk image to a file), or the text window's Restore screen | [CLI.md, restore](manual/CLI.md#12-restore-and-the-listings), [TUI.md, Restore](manual/TUI.md#5-restore) |
| A restore onto a computer where the same people have other user or group numbers (Unix, as root) | The owner options: `-owner`, `-map-uid`, `-map-gid`, or the Owners fields of the app and the text window | [CLI.md, Restoring as another owner](manual/CLI.md#restoring-as-another-owner) |
| A folder snapshot without this client | The official `proxmox-backup-client restore` (Legacy, Data and Metadata snapshots verified) | [CLI.md, compatibility](manual/CLI.md#11-compatibility-with-the-official-proxmox-client) |

## Ransomware and corruption

1. Stop it spreading: disconnect the affected machines from the network (unplug them, turn off Wi-Fi, or isolate their switch port or VLAN), or shut them down. A restore has to reach PBS, so bring a machine back only once it is clean, and only onto a network that holds just it and PBS: wipe it and restore the system with the bare-metal ISO, or restore onto a different, clean computer or a new disk. Keep the affected disks aside, unchanged, if they may be needed for an investigation or an insurance claim.
2. Find the last good snapshot: Reports and the snapshot dates help, and Search can show when a file last looked normal.
3. Prefer restoring to an alternate path first and checking the files, then move them into place. Roll back's preview also shows what changed since a backup, without writing anything.
4. For a system that cannot be trusted any more, restore the system disk with the bare-metal ISO from a snapshot before the infection, then restore data the same way.
5. Change the passwords and PBS tokens the machine used.

## What a restore brings back

From a folder backup:

* File contents, verified against the snapshot if you tick **Verify after restore**.
* Modification times of files and folders, and on Windows creation times (backups made by version 1.2 or later).
* Each detail has its own choice (in the app and the text window, and as options of `salvanza-cli restore`): **Restore ACLs** (on to begin with everywhere; untick it when restoring onto another computer whose users and groups differ), extended attributes, permissions (on Windows the file attributes) and owners, each of them on its own, and modification times. On Windows ACLs are the owner, group and permissions (DACL), with the Hidden, System, Archive and ReadOnly attributes under file attributes (run as administrator so any recorded owner can be set); on Linux and the other Unix systems they are POSIX ACLs, with extended attributes, file capabilities, file attributes such as immutable (set last) and quota project ids, plus owner and mode when restoring as root.
* **Restore alternate data streams and extended attributes** (Windows, on by default): the data attached to files and folders, such as Zone.Identifier, of any size, and NTFS extended attributes. A stream up to 1 MB is kept in the details file; a larger one is kept in the snapshot itself, in a second archive (`<archive>.pstr1.didx`) that is chunked, compared with earlier backups and encrypted like the rest, and the restore reads it back by itself. Backups made before this version recorded a stream over 1 MB, or past 8 MB in all, by name only, and cannot restore its content. Folder backups made by version 1.1 or earlier, or by a test build from before 14 October 2026, lack streams altogether.
* More NTFS details (Windows, from a backup made by this version or later): the audit list (SACL; backup and restore as administrator or SYSTEM), short (8.3) names, object IDs, the case-sensitive flag of a folder, the encrypted flag of a folder, the last access time, and the pinned or unpinned state of OneDrive files. Short names and object IDs need an administrator or SYSTEM restore; a volume with 8.3 names switched off cannot take short names back, and an object ID already in use on the target volume is kept as it is. The result says once what could not be put back. OneDrive placeholders and deduplicated files are backed up with their full content and restored as ordinary files (the placeholder is not recreated); the pinned or unpinned attribute is put back so OneDrive manages the file again.
* Encrypted (EFS) files on Windows: a backup keeps each one in its encrypted form and never decrypts it, whether it runs as an administrator or as the SYSTEM service. The archive holds the raw export of the file, and the backup result says how many files that was and reminds you to export the certificate. A restore on Windows onto an NTFS drive recreates the file encrypted for the user who encrypted it, then puts back its times, attributes and permissions like any other file. It opens only for that user, with that user's EFS certificate and private key; when the account doing the restore does not hold the certificate, the result names its thumbprint and says the file will not open until it is imported. Anywhere else (Linux, macOS, a drive that cannot hold encrypted files, or a Windows restore that fails) the export is written as `<name>.efs` beside where the file belongs, with the reason, and never under the file's own name as if it were the content; restore the snapshot on Windows onto NTFS to get the encrypted file. Backups made by an older version read these files decrypted and stored them as plain content; they restore as plain files, and the result suggests encrypting them again.
* Export the EFS certificate now, so a reinstalled Windows can open the restored files: in Windows search for "Manage file encryption certificates", choose Back up now, and keep the .pfx file and its password somewhere safe, away from the computer. If it is too late for that, see "Lost the certificate but have a disk image" below.
* Sparse files (Windows): the sparse attribute is recorded and a restore marks the file sparse before it writes it, then leaves a hole wherever the content is zeros, so the file takes about the disk space the original did. Holes are found by zeros in 4 KiB steps; the ranges are not stored apart. A drive that has no sparse files (FAT) gets the file written in full.
* NTFS compression (Windows): files and folders that were compressed come back compressed (the default format), on drives that can compress. A drive that cannot is left alone and the log says how many files could not be compressed.
* Files the account has no permission to read: when the backup runs as an administrator or as the SYSTEM service it switches on the Windows backup privilege, so such a file is still backed up with its content, permissions, attributes, streams and extended attributes. The run log says so once. Without that right (a normal user) the file is skipped as before.
* Where a file has two names (a hard link), both come back as links to one file for backups made on Linux, macOS, the BSDs or Solaris by version 2.1 or later or by the official client; a name whose file is outside the selection is reported as failed. Other backups store each name as its own file, so a backup made before 2.1 restores those names as separate copies, each complete. Older versions cannot restore the links, special files and file attributes that newer backups hold: upgrade to restore them. FIFOs, sockets and device nodes come back on those systems (device nodes only as root).
* A backup made on a Unix system and restored on Windows has its owners and modes written to `unix-permissions.salvanza.sh` in the destination folder, to run as root on a Unix copy of the folder.

From a machine backup the files always go to another folder; the GUI manual lists what comes back ([section 9.6](manual/GUI.md#96-files-from-a-machine-backup)).

Restoring permissions onto a network share applies only what the share's file system supports. Restore to a local NTFS disk if permissions matter.

## Lost the certificate but have a disk image

Encrypted (EFS) files open only with the EFS certificate and private key of the user who encrypted them. If Windows was reinstalled or the user's profile is gone, and no certificate was exported, the restored files will not open. If you still have a disk image of the original computer (a machine backup of its system disk), the key is inside it:

1. Restore the image to a spare computer or a virtual machine, as the [machine backup manual](manual/BMR.md) describes.
2. Start it and sign in as the user who encrypted the files, with the password that user had then. A password that was reset from outside (by an administrator, or by a reset disk used before the files were encrypted) leaves the keys unreadable, so use the old one.
3. In Windows search for "Manage file encryption certificates" and choose Back up now. Export the certificate with its private key to a .pfx file, protected by a password.
4. On the new computer sign in as the user who should own the files, double-click the .pfx file, import it into the Personal store with its password, and open the restored files.

Do this export before you need it. It takes a minute, and the .pfx file is all a new Windows needs.
