# Backup and restore matrix

What a backup records and what a restore puts back, for every kind of file, owner and restoring user, on every Unix system Salvanza runs on, and across systems. The tests are in `pbscommon/pxar_perm_matrix_unix_test.go`; `.github/workflows/restore-matrix.yml` runs them nightly and on demand.

## What is tested

**Systems:** Linux, macOS, FreeBSD, OpenBSD, NetBSD and Solaris. Each one backs up its own fixture, and every archive is restored on every system: an archive made on FreeBSD is restored on Linux, one made on Linux on Solaris, and so on. On Linux, the official `pxar` tool also restores each archive, as the reference reader.

**What is backed up** (as root, each set three times, owned by root, by a system account, uid 1, and by a user, uid 1000):

| Kind | Modes |
|---|---|
| Files | 0755, 0644, 0444, 0400, 0700, 0600, 0640, setuid 4755, setgid 2755, both 6755, 4400, 4711 |
| Folders, each with a file in it | 0755, 0750, 0700, 0555, 0500, sticky 1777, setgid 2775 |
| Symbolic links, with their own owner and time | relative, dangling |
| A user's home, owned by uid 1000 | `~/.ssh` 0700 with its keys 0600, `~/.gnupg`, `~/private` 0700, `~/shared` 2775, `~/bin`, dot files, a link |

**Who restores:**

| User | uid | Case |
|---|---|---|
| root | 0 | a full restore |
| daemon | 1 | a system account |
| richard | 1000 | the user who owns the home, on the same computer |
| other user | 1512 | richard on another computer, where their uid is 1512: restoring their home from a laptop onto a desktop |

Each user also backs up and restores its own files.

**What is compared**, for every entry: the content (files), the target (links), the mode, the owner and the modification time (files and links; a folder's time is set by the app, `gui/restore_dirtimes.go`). The archive itself must record exactly what the file system had.

**How it is restored**, by each user:
1. Into an empty folder.
2. Again over that restore, with overwrite, as a second restore or a Roll back does. Folders the first restore made read-only (0555, 0500) must not stop it, and they end as recorded again.
3. One file alone, `home/.ssh/id_ed25519`, into an empty folder. The folders on the way to it (`home`, `home/.ssh`) must come back with their recorded modes and owners, not just be created.

## Expected results

| | root | any other user |
|---|---|---|
| File permission bits | as recorded | as recorded |
| setuid, setgid, sticky | as recorded | dropped, as `tar` does |
| Folder permissions | as recorded | as recorded, but never more open than 0755 (the folder's mode at creation, under the usual umask): 0700 stays 0700, 0777 becomes 0755 |
| Owner and group | as recorded | the restoring user |
| Link target and own time | as recorded | as recorded |
| File time | as recorded, to the nanosecond where the file system keeps it | the same |

So richard restoring their home as uid 1512 gets every file owned by uid 1512, with `~/.ssh` still 0700 and the keys still 0600.

A result that differs from the recorded value for one of these reasons is counted as **ok by design** in the summary, with the reason in the log. Anything else fails the job.

## Extended attributes and ACLs across systems

`pbscommon/pxar_gap8_*_test.go` check that FreeBSD, NetBSD, Solaris and illumos keep extended attributes and ACLs. Each part needs a file system with the feature, chosen by environment: `SALVANZA_GAP8_DIR` (attributes: UFS, FFSv2ea or ZFS), `SALVANZA_GAP8_ACL_DIR` (POSIX ACLs: UFS mounted with `acls`, NetBSD FFS made with `newfs -O 2ea` and mounted with `posix1eacls`, Solaris UFS) and `SALVANZA_GAP8_NFS4_DIR` (ZFS, or NetBSD FFS with `nfs4acls`); a part whose file system lacks the feature is skipped. With `SALVANZA_GAP8_OUT` set they also save their archives and a manifest of what each entry's records hold; `SALVANZA_GAP8_MANIFEST` then restores one with this reader on any system (`TestGap8Restore`), or, with `SALVANZA_GAP8_EXTRACTED`, checks a tree the official `pxar extract` made (`TestGap8Extracted`).

## Running it

Any user, the current system only:

```sh
cd pbscommon && go test -run 'TestPermMatrix|TestFinishDirs|TestApplyDirMode' -v .
```

As root, the matrix also runs as uid 1, 1000 and 1512 (the test reruns itself with those credentials; no accounts are needed):

```sh
cd pbscommon && go test -c -o /tmp/pbscommon.test . && sudo /tmp/pbscommon.test -test.run TestPermMatrix -test.v
```

`run.sh` is what the workflow runs on each system. It writes the archive for the other systems and a summary that `summary.sh` turns into the job summary.

## Known gaps

What a backup or a restore does not keep yet. A gap that can be shown in a unit test gets a subtest in `pbscommon/pxar_gaps_unix_test.go` (`TestRestoreGaps`) that records it with `reportGap` without failing; the job summary lists them under the matrix. When a gap is closed, its subtest becomes a check that fails if the gap comes back, and the gap moves to the closed list.

None is open at the moment.

### Closed gaps

| | Gap | Closed by | Checked by |
|---|---|---|---|
| GAP-1 | Restoring onto a computer where the user's uid differs: a root restore gave richard's home (uid 1000 on the laptop) to uid 1000 on the desktop, where he is 1512 | b32fc726: a restore can give every file one owner (`-owner`) or restore chosen uids and gids as others (`-map-uid 1000:1512`, `-map-gid`), in the shared restore code: `salvanza-cli restore`, the app's restore wizard and the text window's Restore screen. The official client has no such option | `TestRestoreGaps` (root: without a map the recorded 1000, with one 1512, with `-owner` everything), `TestParseOwnerMap` |
| GAP-2 | Parent folders of a selective restore came back 0755 | 0e80a6a7: the selection's ancestors are read from the index and restored | the matrix (restore of one file alone), `restore_dirs_unix_test.go` |
| GAP-3 | Hard links were backed up and restored as separate files | ea535223 (Linux), 65a81240 (macOS, the BSDs, Solaris): each further name is a HARDLINK record, as the official client writes it, and a restore links it | `TestRestoreGaps` on every system, `pxar_hardlink_linux_test.go` |
| GAP-4 | FIFOs, sockets and device nodes were skipped | 86ec9a99 (Linux), 65a81240 (macOS, the BSDs, Solaris): recorded as entries without data, as the official client records them, and made again by a restore (a socket off Linux by binding one, since mknod makes none there) | `TestRestoreGaps` on every system, `pxar_special_linux_test.go` |
| GAP-5 | The text-mode window's restore put back no owners, special bits, folder permissions or folder times | 6c42a038: it finishes a restore as the app does | `tui/restore_live_test.go` (needs a PBS) |
| GAP-6 | A Windows backup restored on Unix gave every file 0777 and, as root, uid 1000 | 0e80a6a7: an archive without real permissions restores files 0644 (0755 from a Linux client before 2.0), folders as created, owned by whoever restores | `restore_gaps_fixed_test.go`; a Windows producer in the matrix would check it with real archives |
| GAP-7 | A Unix backup restored on Windows: no symbolic links, modes and owners lost | 15426756 (Windows links): relative links are made as Windows symbolic links, a link to an absolute Unix path is left out with its reason; 6ae15233: owners and modes are written to `unix-permissions.salvanza.sh` in the restore's folder, to run as root on a Unix copy. No Windows ACLs are made up from them | `TestWriteUnixPermsScript`; by hand on Windows Server (VM 161) with a Linux backup, 17 checks |
| GAP-8 | Extended attributes and ACLs: in Salvanza's sidecar only on Linux, not recorded at all on the BSDs and Solaris | 312f8883 (Linux), 13724fd3 (macOS), 42fe8a9d (FreeBSD, NetBSD, Solaris, illumos): in the archive as the official client writes them (`user.*` attributes, POSIX ACL records); the rest in the sidecar (BSD system namespace, attributes too large for a record, NFSv4 ACLs). OpenBSD has neither | `TestGap8Xattrs`, `TestGap8PosixACL`, `TestGap8NFS4ACL` on each system (folders on UFS, FFS and ZFS chosen with `SALVANZA_GAP8_*_DIR`); `TestGap8Restore` and `TestGap8Extracted` read each system's archives on the others and after the official `pxar` extracted them |
