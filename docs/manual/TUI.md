# The text window: user manual

`salvanza-cli tui` is the desktop app's Backup Sets, running backups, history, servers, preferences and restore in a terminal. Use it on a server without a desktop, over SSH, or whenever a text screen is quicker than the app. It works with the computer's background service, the same one the desktop app uses, so what you do here shows in the app and the other way round.

It is new after version 2.0.

## Contents

1. [Start it](#1-start-it)
2. [The screens](#2-the-screens)
3. [Backup Sets](#3-backup-sets)
4. [Back up folders now](#4-back-up-folders-now)
5. [Restore](#5-restore)
6. [Servers and encryption keys](#6-servers-and-encryption-keys)
7. [Reports and log files](#7-reports-and-log-files)
8. [Preferences](#8-preferences)
9. [Keys](#9-keys)
10. [Scripts and checks](#10-scripts-and-checks)
11. [What it does not do yet](#11-what-it-does-not-do-yet)
12. [Manage a server](#12-manage-a-server)

## 1. Start it

Run it as **administrator** (Windows) or **root** (Linux and macOS; an administrator of the Mac uses `sudo`), with the Salvanza service running:

```
salvanza-cli tui
sudo salvanza-cli tui      # macOS, or Linux as a user who may use sudo
```

The service gives its API token only to administrators and root. A launcher that already has the token can pass it in the environment variable `SALVANZA_API_TOKEN`; `-token-file <file>` names the token file when it is not in the service's settings folder, and `-url <address>` the service's address when it is not `http://127.0.0.1:18765`.

`salvanza-cli tui -demo` shows invented data and needs no service: a good way to look around. Everything works in it, but nothing is stored anywhere.

**Colours.** The window uses the app's blue where the terminal can show it (true colour or 256 colours). A terminal with only 8 or 16 colours, such as the Linux text console, gets the plain ANSI colours instead: white (bold, which is what makes it bright white there) on blue for buttons and fields, on black, so nothing depends on how the terminal rounds a colour. The window decides from `TERM` and `COLORTERM`. If your terminal does not say what it can do, set `SALVANZA_TUI_COLORS` to `8`, `16`, `256` or `truecolor` to choose.

If the window says "the Salvanza service is not running or not reachable", start the service ([GUI manual, section 15](GUI.md#15-background-service-tray-and-closing-the-window)). If it says the service refused the token, you are not running as administrator or root. On a computer with no Salvanza package and no desktop, such as Slackware or Alpine, install the service from the service archive first ([Linux without a package](GUI.md#linux-without-a-package-slackware-alpine-and-others)); the window then works with it as on any other computer. On a Mac, install the service from the macOS service archive ([CLI manual, macOS: the background service](CLI.md#macos-the-background-service)): there is no desktop app for macOS, so this window is how the service is set up and how files are restored there. The service's token is in `/Library/Application Support/Salvanza` on a Mac.

The window needs a terminal at least 80 columns wide and 24 lines high; it uses more room when there is any. Closing it does not stop backups: they run in the service.

## 2. The screens

The top line shows whether the service answers, its version and how many backups run. **Left** and **Right** on a list, **Tab**, the numbers 1 to 9 and 0 and the function keys F1 to F10 switch screens. (While you are typing in a field the characters belong to the field, so there use the function keys or the Ctrl keys below.)

| Screen | Shows |
|---|---|
| 1 Dashboard | The Backup Sets with their next and last run and result, the backups running now with progress bars, and the latest runs |
| 2 Backup Sets | The same list with the selected set's details beside it |
| 3 History | Every run recorded, newest first. **Enter** opens the run's log |
| 4 Messages | The Message Log |
| 5 Servers | The Proxmox Backup Servers set up on this computer, and their encryption keys ([section 6](#6-servers-and-encryption-keys)) |
| 6 Restore | Browse a backup and restore files ([section 5](#5-restore)) |
| 7 Reports | Runs, successes and failures for each Backup Set ([section 7](#7-reports-and-log-files)) |
| 8 Logs | The service's log files |
| 9 Preferences | Backup options and the e-mail account ([section 8](#8-preferences)) |
| 0 Manage | A server's backups: notes, protection, removing snapshots and groups, prune, namespaces, the datastore's use, garbage collection and the server's tasks ([section 12](#12-manage-a-server)) |

On a narrow terminal the screen names in the top bar are shortened.

## 3. Backup Sets

On the Dashboard or the Backup Sets screen:

| Key | Does |
|---|---|
| **r** | Runs the selected set now |
| **p** | Pauses the running backup, or resumes it |
| **s** | Stops the running backup, after asking. No snapshot is kept |
| **e** | Turns the set on or off |
| **Enter** | Edits the set |
| **n** | Makes a new set: it asks whether it backs up **folders** or a **disk image** |
| **d** | Deletes the set, after asking. Its backups on the server stay |
| **u** | Undelete: puts back files that are in the set's backups but gone from the disk ([below](#undelete-and-roll-back)) |
| **k** | Roll back: puts the set's folders back as an earlier backup had them ([below](#undelete-and-roll-back)) |

The editor has three steps like the app's: **General** (name, backup ID, folders, server), **When to run** (on its triggers or only by hand; every N minutes, hours, days, weeks or months; time of day; days of the week; whether to wake the computer from sleep or hibernate for that schedule's runs; if the server cannot be reached at the time, record the run as failed or wait up to 1 to 168 hours for it; also when the computer starts, when it wakes, when someone signs in, and when it has been idle (no keyboard or mouse use) for 1 to 1440 minutes (0 for off), these at most every so many minutes from the last backup that worked (0 no limit); also when the server can be reached, at most every 1 to 744 hours, and not on metered connections, as in the app's [When to run tab](GUI.md) (the networks a set is limited to are chosen in the app, and kept here); and the set's On battery rule: wait for the computer to be plugged in (a new set's choice), start only at a charge of at least a start level, or start anyway, and whether to cancel a running backup on battery below a cancel level, as in the app; on a Windows computer with Modern Standby the Wake option says that waking for a backup is best effort there, as the app does) and **Options** (change detection, VSS, files to leave out and what the folder walk does: **Read the patterns as the official client does**, **Leave out lost+found folders** and, on Linux, **Stay on the file system of each folder** with **Also the file systems of** the paths you list, and **Leave out files marked no dump**, as in the app's [Exclusions tab](GUI.md#62-exclusions-tab), with a **Dry run** button that lists what the set would back up and what it would leave out, without reading file contents or uploading; a Linux set saved before 2.1 keeps all file systems and its hint says so; e-mail when it completes and e-mail when it fails, each with its own address, as in the app (a run that completes with warnings goes to the completion address when that one is ticked with an address, otherwise to the failure one); and what the computer does when the backup finishes: stays as it is, goes to sleep, hibernates or shuts down, after 0 to 240 minutes (1 to begin with), whether only after a run that woke the computer, which counts only when the set wakes it, and, both ticked to begin with, not after a backup stopped by hand and not when someone has used the computer since it woke or the backup started, as in the app's [Before and after tab](GUI.md); a computer that cannot hibernate says so beside that choice). **PgDn** and **PgUp** move between the steps, **Ctrl+S** saves and **Esc** cancels. The service checks what you save, as for the app, and says what is wrong. A set that has several schedules keeps the others: only the first is edited here.

### Disk images (machine sets)

A disk image set backs up whole disks instead of folders, like the app's Machine backup. Its editor has **Choose disks** on the first step (or **Ctrl+D**), which lists the computer's physical disks with their partitions. **Space** ticks a disk. On a ticked disk, **Space** on a partition leaves it **out**: it is not read and goes into the image as zeros (the window warns when it is a system or boot partition, as the restored disk then does not start). **Enter** keeps the choice, **Esc** drops it. A disk the set names that the computer no longer lists stays in the set, and the picker says so. Each disk is recorded by its own identity (serial, GUID or `/dev/disk/by-id` name), so the set still backs up the right disk if the system numbers the disks differently later.

The Options step has what the app's Machine backup has: reading free space too (a forensic copy), backing up as a Proxmox VM (`vm/<number>`, with the number and which of the two ID styles to use), the folders Undelete and Roll back look at, and on Linux whether to read mounted disks live without a snapshot (which needs the second box ticked, or every run would stop). The disks are listed by the service, so the window needs administrator or root for this. On Linux the service marks every `sd` and `nvme` disk as a boot disk, so the **[boot]** badge there says little: check what is mounted.

### Undelete and Roll back

Both work on the selected Backup Set through the service program (`salvanza-svc`, the same engine as the desktop app and the [command line in the GUI manual](GUI.md#undelete-and-roll-back-from-the-command-line)), so they need the same account as the rest of this window: administrator or root. The window finds the program next to itself, in the install folders or on the search path; the variable `SALVANZA_SVC` names it when it is somewhere else. Its output appears in the window as it comes; **Esc** closes the window (work that has started goes on).

**Undelete (u).** Choose how far back to look (0 is the newest backup only; N also looks in the last N days) and, if you like, a folder to restore under instead of where the files were. **Look** lists the files that are in the backups but not on disk and changes nothing. **Restore** puts them back, never over a file that has come back. Files that look moved are listed, not restored. The restored files are checked against the backup unless you turn that off.

**Roll back (k).** Choose the backup (the newest, or the newest at or before a local time written `2026-10-10 14:30`) and what to do: **replace** (restore missing and changed files, keep files added since), **missing** (only files that are gone) or **exact** (also remove files added since). **Preview** shows the counts and changes nothing. **Roll back** shows the same counts and then waits: press **y** to go ahead, **Esc** to cancel. Everything replaced or removed is first moved to a safety folder. **Earlier roll backs** (a button on the Roll back form) lists the set's roll backs that left a safety folder, newest first: **u** undoes the selected one (the files it restored are deleted and the files it put aside go back), **d** deletes its safety copies, after which it can no longer be undone. Both ask first.

Folders for one run. For a machine set both forms have a Folders button, last on the form, that shows what the run works on: "Folders: the set's" or "Folders: only 2". It opens a form with the same choice as the desktop app ([Folders for one run](GUI.md#folders-for-one-run)): Folders of the Backup Set, or Only these folders, one per line, for this run only and never saved in the set. A system folder (for Roll back) or the root of a drive (for both) must also be typed in the box below, System folders and drive roots typed again; without it the run prints the warning and stops, changing nothing. Look and Preview go ahead with the warning. For a folder Backup Set the button is greyed: "Folders: the set's (machine sets only)".

## 4. Back up folders now

**b** opens a one-off backup without a Backup Set. It asks first whether to back up **folders** or a **disk image**. The folder form has the folders (one per line), backup ID, server, compression, VSS, files to leave out and a comment. The disk form has **Choose disks** (or **Ctrl+D**; the same list as above, without partitions to leave out), backup ID, server, compression, VSS, backing up as a Proxmox VM, and a comment. **Ctrl+S** starts it. It then shows under Running now like any other backup.

## 5. Restore

Screen 6 follows the app's five steps. Without the service, or in a script, `salvanza-cli restore` does the same from the command line ([CLI.md, section 12](CLI.md#12-restore-and-the-listings)).

1. **Source.** Pick the server (**Tab** moves between the server and the list) and then a backup group, such as `host/DESKTOP-01`.
2. **Snapshot.** Pick one of its snapshots.
3. **Files.** The snapshot's files appear as a tree from its catalog. **Right** opens a folder and **Left** closes it, **Space** ticks a file or folder (a ticked folder takes everything in it), **a** ticks everything and **c** clears the ticks. **p** ticks by pattern (below). Nothing ticked restores the whole snapshot. **PgDn** goes on.
4. **Destination.** Where the files go and how (below). Run as root on Linux, macOS, the BSDs or Solaris, it also has an **Owners** button, before **Restore**, which opens **Owner of every file**, **Restore uids as** and **Restore gids as**: empty (**As recorded**), files get the owners the backup recorded; filled in and **OK**, as the command line's `-owner`, `-map-uid` and `-map-gid`, and the step's title shows the choice ([CLI.md, "Restoring as another owner"](CLI.md#restoring-as-another-owner)). Choose **Restore**.
5. **Restore.** The files are written as they are read from the server. The end shows how many were restored, how many were already there and kept, and what details could not be put back. A file whose name differs only in case from one just written, in a Windows folder that is not case sensitive, is not counted as kept: it is reported as failed, with the reason. **Esc** starts over when it has finished.

Search for a file. When you do not know which backup holds a file, press `/` (or `f`) on the first step. A search window opens over it and looks through every snapshot of the server chosen at the top, as the app's "Find a file" does ([GUI manual, section 9.2](GUI.md#92-search-for-a-file)):

* Search for: the name, for example `invoice`, `*.docx` or `report-2024`. `*` and `?` work as wildcards.
* Match: part of the file name (the default), part of the whole path (folders included), or a regular expression on the file name. Capitals do not matter.
* Backup name contains: only the backups whose name contains this are searched, so the split parts of one computer are searched together. Empty searches them all.
* From day and To day: only snapshots taken in that period, written as `2026-03-01`. Either can be left empty.
* Also read snapshots with no file list (slow): the app keeps a file list for most snapshots (the catalog) and the search reads those at once. A snapshot without one is left out unless this is ticked, because it has to be read through, which can take a long time and a lot of downloading. The summary under the results says how many were left out.

Choose Search (or press Enter in the first field). The results show the snapshot's date, the backup, the file and its size, newest snapshot first. The search stops at 5,000 results; narrow it if you reach that. Esc on the results goes back to the fields, and Esc again closes the search. If a backup is encrypted and its key needs a passphrase, the window asks for it, masked, and searches again.

Enter (or Right) on a result opens that snapshot, ticks that file and goes straight to the Destination step; choose where to put it as for any restore. Esc there goes back to the snapshot's files.

**Tick by pattern.** **p** asks for patterns, separated by commas, and ticks what they match in place of the ticks you had. They are the patterns of `salvanza-cli restore -pattern` and of the official client: `*.conf` matches a name at any depth, `etc/hosts` (with a slash) is taken from the top of the backed-up folder, `var/log/**` is everything below, `cache/` matches folders only, and `!*.tmp` leaves out again what an earlier pattern took in. The last pattern that matches decides. Each backed-up folder of the snapshot is matched from its own top.

**Destination options.** The same choices as the app and `salvanza-cli restore` ([screenshot: the Destination step](../screenshots/tui-restore.png)):

* **Put the files**: into a folder keeping the folder tree (a new one named with the date is suggested); into a folder with only the ticked items, without the folders above them; or **back where they came from** (in place), to the folder each backed-up folder was backed up from. In place asks first and replaces what is there. A backup from another computer is refused in place unless **Allow another computer's backup** is ticked; one from another system (a Windows backup on Linux) always.
* **If a file already exists**: keep it (the default; the restored copy is left out and counted) or replace it. **More overwrite options** shows which kinds may replace what is there: a file, a symbolic link, a hard link, as `-overwrite-files`, `-overwrite-symlinks` and `-overwrite-hardlinks`.
* **Restore modification times**, **Restore ACLs**, **Restore extended attributes** (on Windows the alternate data streams and NTFS extended attributes), **Restore permissions** (on Windows the file attributes), **Restore owners**: each detail on its own, all ticked by default, as `-no-times`, `-ignore-acls`, `-ignore-xattrs`, `-ignore-permissions` and `-ignore-ownership`. Owners are only put back when the window runs as root on a Unix system (Linux, macOS, the BSDs, Solaris); elsewhere the choice is greyed and the hint below the form says why (on Windows the owner comes back with the ACLs). When the snapshot's ACLs name accounts this computer does not have (on Windows: accounts Windows does not know here; elsewhere: a backup from another computer), **Restore ACLs** starts unticked and the window asks once, naming the accounts: **Keep ACLs off** gives the files the permissions of the folder they go into, **Restore ACLs** puts them back anyway.
* **Verify after restore** reads every restored file back and compares it with the backup.

The details a backup keeps in its separate permissions file (`proxmox-client-acls.json.gz.blob`: NTFS permissions, attributes, creation times and streams on Windows, the SELinux label on Linux, ACLs, file flags and birth times on macOS, file flags on FreeBSD and NetBSD, system attributes and creation times on Solaris) are put back too, by the same code as the app's Restore, following the choices above.

Windows files that NTFS stores in a special way come back as they were. Encrypted (EFS) files, which a backup keeps in their encrypted form and never decrypts, are recreated encrypted for their user on a Windows restore onto NTFS; the log warns when the account doing the restore lacks the certificate they need. Anywhere else, or when that fails, each is written as `<name>.efs` with the reason, never under its own name. Sparse files keep their holes and compressed files and folders are compressed again. After a backup that held encrypted files the dashboard shows a note under the finished run, telling how many and that they open only with the EFS certificate of the user who encrypted them; export that certificate (Manage file encryption certificates, Back up now). The restore guide's section "Lost the certificate but have a disk image" covers the case where it is lost.

More NTFS details come back too, from a backup made by this version or later: alternate data streams of any size (the larger ones are kept in the backup in a second archive of the snapshot, `<archive>.pstr1.didx`, chunked, compared with earlier backups and encrypted like the rest), the integrity label (Low, Medium, High; kept by every backup, put back by an administrator or SYSTEM restore), the audit list (SACL, counted apart from the label, when the backup and the restore run as an administrator or SYSTEM), short (8.3) names, object IDs, the case-sensitive flag of a folder (set before the folder's contents are restored, and put back even when the restore of attributes and permissions is off, because without it `sub` and `SUB` would merge), the encrypted flag of a folder (set after them), the last access time (all folder times are set last, so nothing done inside a folder changes them), and the pinned or unpinned state of OneDrive files (the placeholder itself is not recreated: such files are backed up with their full content and restored as ordinary files). What could not be put back is named once at the end of the restore.

A snapshot of several folders restores each into a folder of its own below the destination. An encrypted or signed snapshot is checked against the server's key before anything is written: a key it was not made with, or a signature that does not match, is refused.

**Encrypted backups.** The server's encryption key is the one the service has stored for it (set up under [Servers and encryption keys](#6-servers-and-encryption-keys) or in the app). If the key has a passphrase and the service has not stored it, the window asks for it once, masked, when you open the snapshot, and uses it for the restore. An incorrect passphrase is explained and asked for again. A server with no key set up says so.

Files from a disk image. A machine backup is listed as "disk image" in the Archives column. Open it like any other snapshot: its files tree has one folder for each partition, such as "Partition 2 - Windows (NTFS, 127.3 GB)", with "Disk 2" in front when the backup holds several disks. NTFS, FAT, exFAT, ext2/3/4 and XFS partitions open; swap, LVM, BitLocker and unknown ones are left out. Nothing is mounted or downloaded: the partition table and each partition's file list are read from the backup, then only the parts holding the files you tick. A large partition can take a minute to list. Tick files and folders and go on as above. The files always go into a folder, never back over a disk, so "Back where they came from" is refused for a disk image. File contents and modification times come back, and on Linux the permissions of ext and XFS files (and their owners, as root). Restored on Windows, files and folders of an NTFS partition also get, each on its own restore choice as in the app: the NTFS permissions (ACLs), the owner and group (ownership), the alternate data streams and extended attributes, the file attributes (read-only, hidden, system, archive, NTFS compression, sparse files marked sparse with holes), and the creation times, and its symbolic links and junctions are made again (a symbolic link needs administrator rights or Developer Mode, else it is listed as skipped with the reason). Restored on another system, a relative symbolic link of an NTFS partition is made, and a junction or a link to a path of the Windows computer is left out with the reason. A file encrypted with EFS is not written, because the image holds only its encrypted data: it is listed as failed with the reason "encrypted (EFS) file: restore the whole disk image, or restore it from a folder backup". See [GUI manual, section 9.6](GUI.md#96-files-from-a-machine-backup). An encrypted disk image asks for the key's passphrase in the same way.

## 6. Servers and encryption keys

Screen 5 lists the servers; the details of the selected one show beside the list, never its login.

| Key | Does |
|---|---|
| **Enter** | Edits the server |
| **n** | Adds a server |
| **d** | Deletes it, after asking. Its backups stay on it |
| **t** | Tests the connection (address, login, datastore and what the account may do there). An account that can only restore (Datastore.Read without Datastore.Backup) passes with the warning *restore only*; one that can neither back up nor restore fails and lists the permissions it has. An older service reports the test without the warning |
| **u** | Makes it the default server |
| **f** | Reads the certificate the server presents and pins its fingerprint, after you have compared it with the one in the Proxmox Backup Server (Dashboard, Show Fingerprint) |

The editor has three steps. **Server**: name, address (`https://pbs.example.com:8007`), fingerprint, datastore, namespace, description. **Fetch fingerprint** fills the fingerprint in from the server; compare it with the one in the Proxmox Backup Server before you save. **Login**: an API token (token ID and secret) or a user name and password. On an existing server leave a secret or password empty to keep the stored one. The service checks the server on saving, as for the app. **Encryption** is the third step ([below](#encryption-keys)).

### Encryption keys

A server's backups are encrypted with the key whose file is named in the server's **Encryption** step; with no key file the backups are not encrypted. The key file stays in the service's keys folder. The window never shows a key, only its fingerprint and where the file is.

**Compress encrypted backups**, in the same step, says how this computer writes them: ticked, compressed before they are encrypted (restoring needs version 2.1 or later); not ticked, as version 2.0.0 and earlier wrote them, which those versions and restore ISOs made before 2.1 can still restore. The server's details show which, on the line **Compressed**. A server that had a key before the update to 2.1 starts not ticked, and the window asks once, when it opens, whether to turn it on (**Keep off for now** has the focus, and Esc answers the same). Ticking it for a saved server asks first. The whole of it is in the app's manual, [GUI.md, Encryption tab](GUI.md#encryption-tab).

| Button | Does |
|---|---|
| **Generate key** | Makes a new key (without a passphrase, as the app does) in the keys folder and puts it in the **Key file** field. It never overwrites an existing file. A server that has a key already asks first, because a new key cannot read what the old one encrypted |
| **Import key file** | Reads a key file from anywhere on this computer (a USB stick, a backup copy), checks it, shows its **fingerprint** to compare with your notes or paper copy, and stores a copy in the keys folder. A key without a passphrase must match its own fingerprint; a protected key is checked when you give its passphrase, which also lets it be stored. An existing key file is never overwritten |
| **Inspect** | Shows the key file's fingerprint, creation date, whether it has a passphrase, and whether other accounts can read it |
| **Restrict access** | Limits who can read the key file to the service and administrators (or its owner on Linux) |
| **Key tools** | The list below |

**Backups**, in the same step, says what backups do with the key: *are encrypted with the key*, or *are only signed with it*: the data is then stored unencrypted and only each snapshot is signed with the key (`-crypt-mode sign-only` of salvanza-cli). **Master public key** names a master public key in the keys folder: each backup then also stores a copy of the key, locked with it, which the master key's private half can open if the key is ever lost. Both need a key file; without one they are dropped on saving. The server's details and each Backup Set's details say *signed, not encrypted* for a server that only signs.

**Key tools** (a list; Esc closes it):

| Tool | Does |
|---|---|
| Save a copy of the key file | Writes a copy of the key file where you say (a USB stick, say), readable by you only, never over a file, and checks that it reads back as the same key. A passphrase-protected key stays protected |
| Change the key's passphrase | For a key that has one: the current passphrase, then the new one twice. The key stays the same, so its backups still restore; a passphrase the service remembers for it is replaced. Copies made earlier keep the old passphrase |
| Create a master key | Makes an RSA 4096 master key pair in a folder you name, the private half protected by a passphrase you type twice (12 or more characters, or at least 10 mixing uppercase and lowercase letters, numbers and symbols), and sets its public half for the server. The pair is made in the window's own process: the private half never goes to the service. Existing files are never overwritten |
| Use a master public key file | Stores a `master-public.pem` (made here, by the app, salvanza-cli or the official client) in the keys folder and sets it. A private key is refused |
| Show the master public key | Its size and a short fingerprint |
| Recover a lost key with the master key | Opens a key copy with `master-private.pem` and its passphrase: from a snapshot on this server (the list holds those with a copy) or a file saved with `salvanza-cli restore <snapshot> rsa-encrypted.key <file>`. The key is stored in the keys folder without a passphrase and put in the **Key file** field |

**Keep the master key's private half and its passphrase away from this computer.** The window never stores them, and without them a lost key cannot be recovered.

**Key passphrase** stores the passphrase of a protected key in the service so scheduled backups can run alone; leave it empty to keep what is stored, or tick **Forget the stored passphrase**. Without a stored passphrase the window asks for it when it needs the key, for a restore. The server's details on the Servers screen, and each Backup Set's details, say whether backups are encrypted, with which key, and warn when the key file can be read by other accounts.

Save the server to use a new key. **Keep a copy of the key file somewhere safe: without it the backups cannot be restored.**

Printing the key as a **paper key**, and reading a paper key back (from its QR code or typed text), are done in the desktop app only, on purpose: the window never puts the key itself on screen.

## 7. Reports and log files

**Reports** (7) shows, for each Backup Set, how many runs there were, how many succeeded, how many completed with warnings (the snapshot was stored, but some files could not be read: amber), how many failed, the success rate (runs that stored a snapshot, with or without warnings) and the last result, with the latest failures and their reasons below. **w** changes the period: all recorded runs, the last 7 days, the last 30 days.

**Logs** (8) lists the service's log files. **Enter** opens one. In a log, **/** filters the lines (type a word and press Enter; an empty filter shows everything), **c** leaves out the chunk lines, **Esc** goes back, and the arrow keys, **PgUp**, **PgDn**, **Home** and **End** scroll. History's **Enter** opens the log of that run the same way.

## 8. Preferences

Screen 9 has four pages, **Backup options**, **E-mail**, **Network shares** and **Settings file**, switched with **PgDn** and **PgUp** (or the buttons). **Ctrl+S** saves, **Revert** reads the stored values again.

* **Backup options:** speed limits for upload, download and disk reading (MB/s, 0 for none), upload threads (0 for automatic), the chunk timeout (30 to 1800 seconds, 0 for the default of 90), compression, how many backups run at once, restoring files in parallel, reading folders ahead while backing up, with the number of workers, and how many weeks of backup run logs to keep (default 52, 0 keeps them all). Debug logging adds detail to the service's logs for a problem report: off, on for 1 day, 7 days or 30 days, or until turned off; on until a time, that time shows first, and saving leaves it as it is ([GUI.md](GUI.md#debug-logging)).
* **E-mail:** the account Backup Sets use to e-mail their results: server, port, user name, password (leave empty to keep the stored one), whether to accept an untrusted certificate, the sender address. **Save and send test message** saves the account and sends a short message to the address you give.

* **Network shares:** the login the service uses to reach another computer's share (`\\server\share`) when the backups run. Give the server, user name and password (leave the password empty to keep the stored one); a folder on the share can be tried before the login is saved. **Remove login** takes it away, **Check folder** tells whether the backups can read a folder on a share, with the saved login. The password is never shown.
* **Settings file:** **Export** writes the Backup Sets, servers and preferences to a new file (never over an existing one; with **Include passwords and secrets** ticked the file is readable only by you and must be kept safe). **Import** merges such a file into this computer's settings, after asking, and says what it added. **Save logs** writes the service's logs of the last two weeks into one new zip file (the name is filled in, in your home folder; never over an existing file), to attach to a bug report. The service's own folder stays closed to other users, so the window asks the service for them. The logs name your folders and servers: look through them before you post them in public.

Only what you changed is sent, through the same settings the app uses, so the service's own checks and limits apply and tell you what is wrong.

## 9. Keys

| Key | Does |
|---|---|
| **Ctrl+Q**, **Ctrl+X**, **Ctrl+C** | Quit, from anywhere, in a field and in a form too. Under an open form (Ctrl+Q, Ctrl+X) it asks first, as what the form holds is lost. In a text area Ctrl+X is cut, so use Ctrl+Q there. Running backups go on in the service |
| **Ctrl+G** | Help, from anywhere |
| **Ctrl+S** | Save, in a form |
| **Left**, **Right** | On a list, the previous or next screen. On Restore's lists **Right** goes in (it is Enter) and **Left** goes back. In a form, a field or a file tree they belong to that |
| **Alt+Left**, **Alt+Right** | The previous or next page of a form or of Preferences (**PgUp** and **PgDn** do the same) |
| **Tab**, **1** to **9** and **0**, **F1** to **F10** | Switch screen (the numbers when you are not typing) |
| **Up**, **Down**, **PgUp**, **PgDn**, **Home**, **End** | Move in a list |
| **g** | Refresh now (the window also refreshes every 2 seconds) |
| **?** | Help (when you are not typing) |
| **q** | Quit (when you are not typing) |
| **Esc** | Cancel a form, close a window, go back a step |

The Ctrl keys work everywhere, in the way of nano; the plain letters and numbers are shortcuts only when nothing is being typed. The bar at the bottom shows the keys that work on the screen you are on, the Ctrl keys first. Each screen's own keys are in its section. The mouse works in terminals that pass it on.

## 10. Scripts and checks

`salvanza-cli tui -check` connects, prints what the service reports (its version, the Backup Sets, history and server counts) and exits with 0, or with 1 when the service did not answer. It needs no terminal, so it suits a health check or a script. Some options go further and change or read things, so use them on a test machine:

* `-check -write` makes a temporary manual Backup Set and a temporary server, changes and deletes them, changes one preference and puts it back, and reads a log file, to prove the service takes what the window sends.
* `-check -encryption` proves the whole encryption chain against a real Proxmox Backup Server (named in the environment variables `TUI_CHECK_PBS_URL`, `_AUTHID`, `_SECRET`, `_DATASTORE`, `_FINGERPRINT`): it makes a key, lets a temporary server use it, backs a folder up, restores it with the server's key and compares the files, then removes the server and the test backups. The key file it made stays in the keys folder; its path is printed as `KEYFILE=`.
* `-check -recover` (same environment variables) backs a folder up with a temporary Backup Set, deletes one file, changes one and adds one, then proves Undelete (the file comes back, and the look changes nothing), Roll back with **exact** (the changed file is restored, the added one removed, the preview changes nothing), Undo of that roll back, and deleting the safety copies of a second one, and removes everything it made. It needs the service program, as above.
* `-check -write` also saves, lists and removes a share login, and exports the settings to a temporary file and imports them back.
* `-check -access` tests the connection to a real Proxmox Backup Server with accounts of different permissions, through the service, as the Servers screen does. `TUI_CHECK_ACCESS_CASES` names a JSON file with the server (`url`, `fingerprint`, `datastore`, optionally a `namespace`) and the accounts (`authid`, `secret`, optionally a `namespace`, and `want`: `full`, `restore-only`, `denied`, `no-permission` or `bad-login`). Each account gets a temporary server, which is removed again. The service must be this version or newer to report the warning and the denial.
* `-check -machine` (same environment variables, and `TUI_CHECK_DISK`, the disk to read, such as `/dev/sdb` or `\\.\PhysicalDrive4`) proves the disk image backups against a real Proxmox Backup Server: it lists the disks, backs the disk up as a one-off, saves a disk image Backup Set that leaves the last partition out, runs it, and checks from the run's log that the partition was left out and not read. It refuses a disk with a mounted, system or boot partition, only reads the disk, and removes the set, the server and the test backups. Use a scratch disk: an image of a large one takes long.
* `-check -restore-check` restores a few small files of the newest readable snapshot into a temporary folder and deletes it. `-restore-group <backup ID>` tries only that backup, which also shows why an encrypted one cannot be read.

## 11. What it does not do yet

* The **paper key** (printing it, reading it back) is in the app only, by design.
* A whole disk image cannot be put back on a disk here: use the [bare-metal restore](BMR.md). Single files and folders from inside one can be restored ([section 5](#5-restore)).
* The window is in English only.

## 12. Manage a server

Screen 0 (or **F10**) does what `salvanza-cli snapshot`, `group`, `prune`, `garbage-collect`, `change-owner`, `namespace`, `status` and `task` do ([CLI.md](CLI.md)), for one server at a time, with the same calls. It opens on the default server and its own namespace. The top lines name the server, the namespace shown, the datastore, the login, and the rights the login has there (Audit, Read, Backup, Prune, Modify, as the Proxmox Backup Server reports them).

On the left are the namespace's backup groups; **Enter** goes to the chosen group's snapshots on the right, **Esc** back. The box below lists what can be done with the group or snapshot in focus. What the login may not do is greyed out there with the reason (for example "this login has no Modify right here", or "only the group's owner may remove with this login"), and its key then only puts that reason on the status line. [Screenshot: the Manage screen of a login without the Modify right, with moving the group greyed out and its reason shown](../screenshots/tui-manage.png).

| Key | On | Does |
|---|---|---|
| **s** | anywhere | Chooses the server |
| **n** | anywhere | Chooses the namespace to show, also one that is not the server's own |
| **w** | anywhere | Namespaces: **Enter** shows one's backups, **c** creates one inside the chosen one, **m** moves it below another (with everything in it), **x** removes it |
| **d** | anywhere | The datastore: its size, use and free space, and **Start garbage collection** |
| **t** | anywhere | The login's server tasks on the datastore (**a**: also those that have ended). **Enter** follows a task's log, **s** asks the server to stop it |
| **p** | a group | Prune: keep the last N, and the newest of each of the last N hours, days, weeks, months and years. **Preview** lists what would go and what stays; nothing is removed until you press **y** there |
| **m** | a group | Moves it to another namespace, merging into a group of the same name there if you like |
| **o** | a group | Gives it another owner (a user or an API token), after asking |
| **x** | a group | Removes the group with all its snapshots, after asking with their number and size |
| **e** | a snapshot | Its notes; the first line is its comment. **Ctrl+S** saves |
| **p** | a snapshot | Protects it from prune and removal, or takes the protection off |
| **f** | a snapshot | Its files with sizes and encryption. On a blob (the manifest `index.json.blob`, the log `client.log.blob`) **v** shows it and **w** saves it to a file (never over an existing one) |
| **l** | a snapshot | Attaches a log file to it as `client.log.blob`, as `salvanza-cli snapshot upload-log` does; encrypted with the server's key when the snapshot is encrypted |
| **x** | a snapshot | Removes it, after asking. A protected snapshot is never removed: remove its protection first |

Whatever removes something asks first and names what goes and how much. Removing a namespace that holds backups says how many groups and snapshots it and the namespaces below it hold, and removes them only with your yes; protected snapshots stay, and so do the namespaces that hold them. Garbage collection removes no snapshot: it frees the space of data no snapshot uses any more, and its log is shown as it runs. Moving a group or a namespace runs as a server task, whose log is shown too. An encrypted blob needs the server's key; a key with a passphrase the service has not stored asks for it.
