# Command line: user manual

This manual covers the command line, `salvanza-cli`. It applies to version 2.1 (see the [changelog](../../CHANGELOG.md)). For the graphical client see [GUI.md](GUI.md); for bare-metal restore see [BMR.md](BMR.md).

## Contents

1. [salvanza-cli and its commands](#1-salvanza-cli-and-its-commands)
2. [Connecting to PBS](#2-connecting-to-pbs)
3. [backup-folder: folder backups](#3-backup-folder-folder-backups)
4. [Incremental backups with -change-detection-mode](#4-incremental-backups-with--change-detection-mode)
5. [backup-disk: whole-disk backups](#5-backup-disk-whole-disk-backups)
6. [attach-nbd: attach a disk image (Linux)](#6-attach-nbd-attach-a-disk-image-linux)
7. [Encryption](#7-encryption)
8. [Email reports](#8-email-reports)
9. [Exit codes](#9-exit-codes)
10. [Scheduling](#10-scheduling)
11. [Compatibility with the official Proxmox client](#11-compatibility-with-the-official-proxmox-client)
12. [restore and the listings](#12-restore-and-the-listings)
13. [Managing snapshots, groups and namespaces](#13-managing-snapshots-groups-and-namespaces)
14. [Keys and the master key](#14-keys-and-the-master-key)
15. [The web interface](#15-the-web-interface)
16. [Debug logging and reporting a problem](#16-debug-logging-and-reporting-a-problem)

## 1. salvanza-cli and its commands

The command line is one program, `salvanza-cli` (`salvanza-cli.exe` on Windows), with a command for each job:

| Command | Purpose |
|---|---|
| `salvanza-cli backup-folder` | Backs up folders (or a stream from standard input) as a `host` snapshot |
| `salvanza-cli backup-disk` | Backs up whole disks as images, as a `host` or `vm` snapshot |
| `salvanza-cli attach-nbd` | Linux only. Attaches a disk image from PBS as a read-only `/dev/nbdN` block device. The bare-metal restore ISO has the same code as `pbsnbd` |
| `salvanza-cli install-snapshot-module` | Linux only, as root. Builds and loads the elastio-snap snapshot module that `backup-disk` needs ([below](#installing-the-snapshot-module-linux)) |
| `salvanza-cli tui` | A text-mode window for Backup Sets, running backups, history, restore, servers and keys, and managing the backups on a server, for servers and SSH sessions. Run it as administrator or root with the service running ([TUI.md](TUI.md)) |
| `salvanza-cli server-details` | Saves or reads the recovery ISO's server details file, `salvanza-server.json` ([below](#the-server-details-file)) |
| `salvanza-cli restore` | Restores an archive of a snapshot into a folder, a file or standard output ([section 12](#12-restore-and-the-listings)) |
| `salvanza-cli list`, `snapshot list`, `snapshot files`, `catalog dump` | List backup groups, snapshots, a snapshot's files and every file in its catalog ([section 12](#12-restore-and-the-listings)) |
| `salvanza-cli snapshot forget`, `snapshot notes`, `snapshot protected`, `snapshot upload-log`, `group`, `prune`, `garbage-collect`, `change-owner`, `namespace`, `status`, `task` | Manage what is on the server ([section 13](#13-managing-snapshots-groups-and-namespaces)) |
| `salvanza-cli key` | Create and manage encryption keys and the RSA master key ([section 14](#14-keys-and-the-master-key)) |
| `salvanza-cli webui` | As administrator or root: turns the background service's web interface on or off, shows it, and sets its password ([section 15](#15-the-web-interface)) |
| `salvanza-cli debug` | Turns the background service's debug logging on or off, or shows it, as administrator or root ([section 16](#16-debug-logging-and-reporting-a-problem)) |
| `salvanza-cli version` | Prints the version (also `-version`) |
| `salvanza-cli help` | Lists the commands. `salvanza-cli <command> -help` (or `salvanza-cli help <command>`) lists a command's options |

Everything after the command is that command's options, for example `salvanza-cli backup-folder -backupdir C:\Data ...`. In its messages and help a command names itself `salvanza-cli <command>`.

### The server details file

The recovery ISO's wizards keep the backup server's details on a USB stick ([BMR.md](BMR.md#11-server-details-on-a-usb-stick)). `salvanza-cli server-details` makes and reads that file on any computer:

| Command | Does |
|---|---|
| `server-details save -file F` | Writes F from `SALVANZA_SERVER_URL`, `SALVANZA_SERVER_USER`, `SALVANZA_SERVER_DATASTORE` (with `/namespace`), and optionally `SALVANZA_SERVER_FINGERPRINT` and `SALVANZA_SERVER_PASSWORD`. With `SALVANZA_FILE_PASSWORD` set, the file is encrypted (scrypt and AES-256-GCM); without it, it is plain JSON |
| `server-details load -file F` | Prints `name<TAB>value` lines (`server`, `username`, `datastore`, `fingerprint`, `password`). A protected file needs `SALVANZA_FILE_PASSWORD`. Exit code 2: the file needs a password; 3: the password is incorrect or the file was changed |
| `server-details info -file F` | Prints `protected` or `plain` |
| `server-details fingerprint -baseurl URL` | Prints the certificate fingerprint the server shows |

The values go through the environment, never as arguments, which other users of the computer could see.

Where to get it:

| You have | `salvanza-cli` is |
|---|---|
| The Windows installer (MSI) | Installed with the app and the service, as `C:\Program Files\Salvanza\salvanza-cli.exe`. The installer adds that folder to the system `PATH`, so `salvanza-cli` runs from any new terminal. Every brand's installer installs the same `salvanza-cli` |
| The Linux packages (`.deb`, `.rpm`, Arch; package `salvanza`) | `/usr/bin/salvanza-cli`, next to the app |
| The macOS service archive (`salvanza-service-<version>-macos-arm64.tar.gz` or `-macos-x64.tar.gz`) | `/usr/local/bin/salvanza-cli`, next to the background service ([section 10](#macos-the-background-service)) |
| Neither | The per-platform `salvanza-cli` archives on the [releases page](https://github.com/salvanza/salvanza_client/releases): Windows, Linux, macOS, FreeBSD, OpenBSD, NetBSD and Solaris. It is a static build and needs no installation. On the BSDs and Solaris it is the whole client: there is no app and no background service, and the system's own scheduler runs it ([section 10](#freebsd-openbsd-netbsd-and-solaris-cron)). On macOS there is no app either, but there is the background service, set up with the text window ([section 10](#macos-the-background-service)); a launchd job running `salvanza-cli` also works ([section 10](#macos-launchd)) |

From version 2.1 `salvanza-cli restore` restores folder backups, and the listing, management and key commands of the official `proxmox-backup-client` are here too, with its names and arguments, so scripts and computers without the app (servers, macOS, the BSDs, Solaris) can do everything from the command line ([sections 12 to 14](#12-restore-and-the-listings)). Two of the GUI's restores, Undelete and Roll back, can also be run from the command line, for a Backup Set defined in the GUI, by the GUI's own programs (on Windows its service program, `salvanza-svc.exe`), which come with the GUI's installer or Linux package: see [GUI.md, Undelete and Roll back from the command line](GUI.md#undelete-and-roll-back-from-the-command-line). The service program's other options (install, start, stop) are in [GUI.md](GUI.md#the-service-program-from-the-command-line) too.

Run the backup commands as administrator (Windows) for VSS, or as root (Linux) for snapshots and disk access. `backup-folder` and `backup-disk` also print their version with `-version`.

A command split over several lines ends each line with `\` in bash, with a backtick (`` ` ``) in PowerShell and with `^` in cmd. A `\` in PowerShell or cmd is passed to the tool as an argument, and the backup commands stop there with a message rather than leave out the options after it.

On Windows, `backup-folder` and `backup-disk` take a process lock, so only one of them runs at a time in a Windows session: a second one started meanwhile exits with code 2 ([section 9](#9-exit-codes)). On Linux there is no lock. The lock does not involve the GUI or the background service, which run several backups at once ([GUI manual, section 6.7](GUI.md#67-several-backups-at-once)).

### Earlier names

Before version 2.0 these were three separate tools. Their names still work and run the matching command, with the same options, so existing scripts and scheduled tasks keep working:

| Command | Earlier names |
|---|---|
| `backup-folder` | `proxmoxbackup-directory`, `pbsdirectorybackup`, `directorybackup` |
| `backup-disk` | `proxmoxbackup-machine`, `pbsmachinebackup`, `machinebackup` |
| `attach-nbd` | `proxmoxbackup-nbd`, `pbsnbd` |

On Linux the packages install `/usr/bin/proxmoxbackup-directory`, `proxmoxbackup-machine` and `proxmoxbackup-nbd` as links to `salvanza-cli`. On Windows the installer puts small `.cmd` files with the earlier names beside `salvanza-cli.exe`, on the `PATH` too (`proxmoxbackup-directory.cmd`, `proxmoxbackup-machine.cmd`, `pbsdirectorybackup.cmd`, `pbsmachinebackup.cmd`, `directorybackup.cmd`); they pass the options and the exit code through. A command that names the program with `.exe` (`proxmoxbackup-directory.exe`) does not find a `.cmd`: drop the `.exe`, or better, change it to `salvanza-cli backup-folder`. A copy of `salvanza-cli`, or a link to it, under any of the earlier names in the table also runs that command.

## 2. Connecting to PBS

All the commands that talk to PBS take the same connection flags:

| Flag | Meaning |
|---|---|
| `-baseurl` | PBS URL with port, for example `https://192.168.1.10:8007` |
| `-certfingerprint` | The server certificate's SHA-256 fingerprint, `aa:bb:...` (also `-fingerprint` for the commands of sections 12 to 14) |
| `-authid` | API token ID, for example `backup@pbs!laptop` |
| `-secret` | API token secret |
| `-datastore` | Datastore name |
| `-namespace` | Namespace (optional; `-ns` too for the commands of sections 12 to 14) |

The commands of sections 12 to 14 also take the official client's `-repository [[auth-id@]server[:port]:]datastore` (or `--repository`, as every option can be written with two dashes), and log in with a user's password when the auth-id is a user (`user@pbs`, no `!`), asking for it when it is not given.

Instead of a token you can log in with a PBS user. The backup commands use `-pbsusername` and `-pbspassword`; `attach-nbd` uses `-username` and `-password`. A user login takes priority over a token. If you give a user name without a password, the backup commands ask for it on the console.

**Fingerprint.** Without `-certfingerprint` the backup commands fetch the fingerprint the server presents, print it and ask `Trust and pin this fingerprint for this run? [y/N]`. Always pass `-certfingerprint` in scripts and scheduled tasks, since nobody is there to answer. Read it from the PBS dashboard (Show Fingerprint) or with `proxmox-backup-manager cert info` on the PBS host.

**Environment variables.** The commands also read the official client's variables. A flag wins over the environment.

| Variable | Sets |
|---|---|
| `PBS_REPOSITORY` | `[[auth-id@]server[:port]:]datastore`, as in the official client. Takes priority over `PBS_SERVER`, `PBS_PORT`, `PBS_DATASTORE` and `PBS_AUTH_ID` |
| `PBS_SERVER`, `PBS_PORT` | Server and port (default port 8007) |
| `PBS_DATASTORE` | Datastore |
| `PBS_AUTH_ID` | Token ID |
| `PBS_PASSWORD` | Token secret; for `attach-nbd -username`, the user's password |
| `PBS_FINGERPRINT` | Certificate fingerprint |
| `PBS_ENCRYPTION_PASSWORD` | Passphrase for a protected `-keyfile` |
| `PBS_NAMESPACE` | Namespace (version 2.1 and later) |

A secret in the environment stays out of the process list, where any user on the computer can read a command line.

**Secrets from a file, a descriptor or a command** (version 2.1 and later). As with the official client, `PBS_PASSWORD` and `PBS_ENCRYPTION_PASSWORD` can each be given in one of four forms, tried in this order; each takes the first line only:

| Form | The secret is |
|---|---|
| `PBS_PASSWORD` | the value itself |
| `PBS_PASSWORD_FD=3` | read from the open file descriptor 3 (`3<file` in the shell) |
| `PBS_PASSWORD_FILE=/root/pbs.secret` | read from the file |
| `PBS_PASSWORD_CMD="pass show pbs/backup"` | printed by the command (split as a shell would split it, but run without a shell) |

**systemd credentials.** When none of these is set, the secret, the repository and the fingerprint are read from the systemd credentials `proxmox-backup-client.password`, `proxmox-backup-client.encryption-password`, `proxmox-backup-client.repository` and `proxmox-backup-client.fingerprint` in `$CREDENTIALS_DIRECTORY`, the names the official client reads, so a unit written for it works unchanged:

```ini
[Service]
LoadCredentialEncrypted=proxmox-backup-client.password:/etc/salvanza/pbs-password.cred
Environment=PBS_REPOSITORY=backup@pbs!host@pbs.example.com:backup
ExecStart=/usr/bin/salvanza-cli backup-folder -backupdir /home -certfingerprint AA:BB:...
```

None of the commands prints a secret; a message names the variable, not what it holds.

**JSON config file.** `backup-folder` and `backup-disk` take `-config <file>`. Flags given on the command line override values from the file. See [`config.json.example`](../../config.json.example):

```json
{
  "baseurl": "https://pbs.example.com:8007",
  "certfingerprint": "AA:BB:...",
  "authid": "backup@pbs!laptop",
  "secret": "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx",
  "datastore": "backup",
  "namespace": "",
  "backup-id": "laptop-documents",
  "backupdir": "C:\\Users\\alice\\Documents",
  "change-detection-mode": "metadata",
  "keyfile": "",
  "keyfilepassphrase": ""
}
```

A config file keeps the secret off the command line and out of the process list. Restrict who can read it.

**Speed limits.** `backup-folder` and `backup-disk` take the GUI's three speed limits, in MB/s (1 MB = 1,000,000 bytes), each from 0 (no limit, the default) to 100000:

| Flag | JSON name | Limits |
|---|---|---|
| `-upload-limit <MB/s>` | `upload-limit` | what is sent to PBS |
| `-download-limit <MB/s>` | `download-limit` | what is read from PBS: the previous backup's index, and in `metadata` mode its file list |
| `-disk-read-limit <MB/s>` | `disk-read-limit` | what is read from the files or disks being backed up (not standard input with `-backupstream`) |

A flag overrides the config file. The run prints the limits it uses, for example `Speed limits: upload 10 MB/s, download none, disk read 50 MB/s`. A backup goes no faster than the lower of the disk read and upload limits, and a mostly unchanged backup is held back by the disk read limit, since unchanged data is read but not uploaded. The limits apply to the one run: two runs at once each have their own.

**Upload threads.** `-upload-threads <n>` (JSON `upload-threads`) is how many chunks are sent to PBS at a time, 1 to 8. Left out (or 0) it is auto: a run starts with one and allows one more for every 4 Mbit/s of upload speed it measures, so on a LAN it soon sends 8 at a time, and on a slow link (a home connection to a PBS offsite) it sends one or two, and each chunk arrives in seconds rather than minutes. Hashing and the check against the chunks PBS already has always use all the workers. Set a number to override auto; the run prints it, for example `Upload threads: 2`.

**Chunk timeout.** A chunk upload is watched while it goes, and given up (then sent again, as below) only once nothing has been sent for 90 seconds, or, once all of it is sent, PBS has not answered in that time plus a little for each MB. A slow link that is still sending is not given up however slowly it goes, up to a limit of 60 minutes for one chunk; a stopped one is found within a couple of minutes. `-chunk-timeout <seconds>` (JSON `chunk-timeout`) changes the 90 seconds, 30 to 1800: longer for a link that often pauses for a while, shorter to give up sooner. Left out (or 0) it is 90. The run prints it when set, for example `Chunk timeout: 300 s`.

**Lost connections.** The backup commands retry as the GUI does. A request to PBS that fails in a way that passes (a timeout, a reset connection, HTTP 502, 503, 504 or 429) is tried again, up to 5 times over about 15 seconds; each retry is printed. If the connection itself is lost, PBS ends the backup session, and the backup starts again with a new one:

* `backup-folder` backs the folder up once more, 25 minutes later, which gives PBS time to release the backup group. In a run with several folders, only the folder that was cut off runs again. A backup of standard input (`-backupstream`) is not run again, as what was read is gone.
* `backup-disk` tries again up to 4 more times, after 2, 5, 10 and 15 minutes. It also tries again when PBS cannot be reached, or still holds the backup group from the lost session.

Chunks sent in the lost session are sent again. The run prints when it starts again; a scheduled task's time limit should allow for the wait.

## 3. backup-folder: folder backups

### Flags

| Flag | Default | Meaning |
|---|---|---|
| `-backupdir <path>` | | Folder to back up. Must not be a symlink. Repeat the flag for several folders ([below](#several-folders)) |
| `-backup-id <id>` | computer name | Backup ID. Snapshots with the same ID form one group |
| `-change-detection-mode <mode>` | `legacy` | `legacy`, `data` or `metadata` ([section 4](#4-incremental-backups-with--change-detection-mode)) |
| `-exclude <pattern>` | | Leave out files and folders matching the pattern. Repeat for several ([below](#leaving-files-out)) |
| `-exclude-style <style>` | `default` | `official` reads the `-exclude` patterns as `proxmox-backup-client --exclude` does ([below](#the-official-clients-pattern-rules)) |
| `-all-file-systems` | off | Linux: also back up the file systems mounted inside the folder ([below](#what-a-linux-backup-walks)) |
| `-include-dev <path>` | | Linux: also back up the file system `<path>` is on. Repeat for several |
| `-skip-lost-and-found` | off | Leave out every file or folder named `lost+found` |
| `-skip-nodump` | off | Linux: leave out files and folders marked no dump (`chattr +d`) |
| `-dry-run` | off | Say what would be backed up and what would be left out, without connecting or uploading ([below](#trying-it-first-with--dry-run)) |
| `-novss` | VSS on | Do not snapshot the source first. Needed for file systems without VSS (VeraCrypt volumes) and on Linux unless you run as root with `elastio-snap` or `dattobd` loaded, and on btrfs (Fedora's default), which neither module can snapshot. Without it the run says what is missing, or that the file system has less than the 10% free a snapshot needs. A network path (a share or a drive mapped to one; NFS, SMB/CIFS or FUSE on Linux) is read without a snapshot on its own, with a note, as in the GUI |
| `-keyfile <file>` | | Encrypt with this PBS key file ([section 7](#7-encryption)) |
| `-keyfile-passphrase <text>` | asked | Passphrase for a protected key |
| `-keyfd <n>` | | Read the key from open file descriptor `n` instead of `-keyfile` (version 2.1 and later) |
| `-crypt-mode <mode>` | `encrypt` with a key | `encrypt`, `sign-only` (data stored unencrypted, the snapshot signed with the key) or `none` ([section 7](#7-encryption)) |
| `-master-pubkey-file <file>`, `-master-pubkey-fd <n>` | | Also store the key in each snapshot, encrypted with this RSA master public key ([section 14](#14-keys-and-the-master-key)) |
| `-no-compress-encrypted` | off | With `-keyfile`: write encrypted chunks uncompressed, as version 2.0 did, so version 2.0 and restore ISOs made with it can restore the backup. Without it chunks are compressed before they are encrypted and the backup needs version 2.1 or later to restore ([section 7](#7-encryption)) |
| `-no-mtime` | off | Record 1970-01-01 as every file and folder time ([below](#leaving-times-out-of-the-archive)) |
| `-backupstream <name>` | | Back up standard input as `<name>.didx` instead of a folder |
| `-pxarout <file>` | | Also write the archive to a local file (debugging). Single folder only |
| `-pbsusername`, `-pbspassword` | | User login instead of a token |
| `-config <file>` | | JSON config file |
| `-upload-limit`, `-download-limit`, `-disk-read-limit` | no limit | Speed limits in MB/s ([section 2](#2-connecting-to-pbs)) |
| `-upload-threads <n>` | auto | Chunks sent to PBS at a time, 1 to 8; auto adds one for every 4 Mbit/s of upload speed ([section 2](#2-connecting-to-pbs)) |
| `-chunk-timeout <s>` | 90 | Seconds a chunk upload may send nothing before it is given up and sent again, 30 to 1800; a slow link that still sends is not given up before 60 minutes for one chunk ([section 2](#2-connecting-to-pbs)) |
| `-compression <level>` | `default` | How hard chunks are compressed before they go to PBS, which stores them as sent: `none`, `fastest`, `default` (zstd level 3), `better` or `best`. A higher level sends less and takes less space on the datastore, for more processor time. Only new chunks are affected, so it can change between runs. Encrypted backups are compressed too, and then need version 2.1 or later to restore, unless `-no-compress-encrypted` is given ([section 7](#7-encryption)) |
| `-read-ahead <n>` | `0` (off) | Read up to `n` files of each folder (1 to 32) in the background, ahead of the one being archived: the app's **Multi-threaded backup reading**. It helps when reading the disk is the slow part (many small files, a network share), and the archive is the same either way. Each file read ahead, up to 128 MB, is held in memory until it is archived: at most `n` in a folder, plus those of the folders above it, which wait while it is backed up. `-disk-read-limit` counts these reads too |
| `-progress` | off | Draw a progress bar (files, bytes, MB/s, ETA) on standard error while the backup runs. The folder is walked once beforehand to count its files and size, so the bar knows where it is; that pre-pass is skipped with `-backupstream`, whose size cannot be known, and its bar then shows the bytes read with a moving (indeterminate) bar. With the bar on, the per-chunk lines are left out and other messages are printed above it; when standard output is redirected it is left alone. Without a terminal the bar prints one summary line at the end instead |
| `-verbose` | off | Show the protocol's trace (the HTTP upgrade to PBS, the index calls, the chunker's sizes) on standard error, above the bar with `-progress`. Left out, it is not shown. |
| `-debug` | off | For a problem report: what `-verbose` shows, and lines starting `DEBUG:` on standard error ([section 16](#16-debug-logging-and-reporting-a-problem)) |
| `-then <choice>` | `leave` | What the computer does once the backup has run, whether it worked or not, after the e-mail if one is sent; the exit code still says how it went. `leave`: it stays as it is, and its own sleep settings apply. `sleep`: it goes to sleep (Windows: as the Start menu's Sleep; Linux: `systemctl suspend`). `hibernate`: it hibernates (Windows: hibernation must be turned on, `powercfg /hibernate on`; Linux: `systemctl hibernate`, which needs a large enough swap area). `shutdown`: it turns off (Windows asks through the Windows API, and runs `shutdown.exe` if that fails; Linux runs `shutdown -h now`); programs still open are asked to close, not forced. Not when the run stops before it starts (wrong options, another backup running, held back for the battery). Needs the right to do it: an administrator, SYSTEM or root to shut down. A failure is printed on standard error and does not change the exit code. Unlike the app's option there is no "only if this backup woke the computer": whatever starts the command (Task Scheduler, a systemd timer) does the waking |
| `-then-after <minutes>` | `0` | Wait this many minutes (0 to 240) before `-then`; 0 is at once. Ctrl+C during the wait ends the command and leaves the computer as it is |
| `-shutdown-after` | off | The older name for `-then shutdown`, still accepted. With `-then`, it may only say `shutdown` too |
| `-on-battery <choice>` | `run` | On a laptop running on its battery: `run` starts anyway, `above:N` starts only if the charge is at least N% (5 to 95), `plugged` does not start. A run that does not start says why on standard error and ends with exit code 4, before it asks for a password or connects. On mains, or on a computer with no battery, the backup always runs. The app's **On battery** option ([GUI.md](GUI.md)) |
| `-cancel-below <M>` | `0` (never) | Cancel the backup if, on battery, the charge drops below M% (0 to 99, lower than N of `above:N`); checked every 30 seconds. Nothing from a cancelled run is saved (the snapshot is not finished, and on Linux the backup's snapshots are removed); it ends with exit code 5 |
| `-mail-...` | | Email report ([section 8](#8-email-reports)) |

Plus the connection flags in [section 2](#2-connecting-to-pbs). JSON names: `backupdir` (one folder), `backupdirs` (a list), `backup-id`, `change-detection-mode`, `exclude` (a list), `exclude-style`, `all-file-systems`, `include-dev` (a list), `skip-lost-and-found`, `skip-nodump`, `usevss`, `keyfile`, `keyfilepassphrase`, `crypt-mode`, `master-pubkey-file`, `no-compress-encrypted`, `no-mtime`, `backupstreamname`, `pxarout`, `progress`, `pbs-username`, `pbs-password`, `upload-limit`, `download-limit`, `disk-read-limit`, `upload-threads`, `chunk-timeout`, `compression`, `read-ahead`, `then`, `then-after`, `shutdown-after`, `smtp`.

New chunks are sent to PBS up to 8 at a time while the folder is read on, as in the app; they are compressed as they are sent, so this also spreads the compression over several processor cores.

### Examples

Windows, one folder, API token:

```powershell
salvanza-cli backup-folder -baseurl https://pbs.example.com:8007 -certfingerprint AA:BB:... `
  -authid "backup@pbs!laptop" -secret "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx" `
  -datastore backup -backup-id laptop-documents -backupdir "C:\Users\alice\Documents"
```

Linux, as a normal user (no snapshot):

```bash
salvanza-cli backup-folder -baseurl https://pbs.example.com:8007 -certfingerprint AA:BB:... \
  -authid 'backup@pbs!server1' -secret 'xxxxxxxx-...' \
  -datastore backup -backup-id server1-home -backupdir /home -novss
```

A database dump as a stream:

```bash
mysqldump mydb | salvanza-cli backup-folder -backupstream mydb.sql -backup-id db1 [connection flags]
```

### Several folders

Repeat `-backupdir`. Each folder becomes its own backup group, with the ID `<base>_<path>`, where `<base>` is `-backup-id` (or the computer name) and `<path>` is the folder path with `\`, `/`, `:` and spaces turned into safe characters. For example `-backup-id laptop -backupdir C:\Data -backupdir "D:\My Photos"` gives `laptop_C_Data` and `laptop_D_My-Photos`. One folder failing does not stop the others; the exit code reports the failure.

The GUI groups folders differently: a Backup Set with several folders makes one snapshot in one group (the set's Backup ID), with one archive per folder, for example `f__data.mpxar` for F:\Data.

### Permissions, attributes and dates

Besides each file's contents and modification time, the command records on Windows each file's and folder's permissions (owner, group and access list), attributes (read-only, hidden, system...), creation time, alternate data streams (of any size) and NTFS extended attributes, and on Linux extended attributes and POSIX ACLs. They are stored with the snapshot, and a restore in the GUI puts them back (permissions only when **Restore ACLs** is ticked). Backups made by `proxmoxbackup-directory` (the earlier name of `backup-folder`) in version 1.2 or earlier did not record them.

On Linux, from version 2.1, the archive itself also holds what the official `proxmox-backup-client` keeps there, written the same way, so either client restores it:

| What | Kept in the archive (Linux) |
|---|---|
| Extended attributes | `user.*`, `trusted.*` (read as root) and `security.NTACL`, in the order the file system lists them |
| POSIX ACLs | access ACL and, for folders, the default ACL |
| File capabilities | `security.capability` (for example `cap_net_bind_service+ep`) |
| File attributes | immutable, append-only, no-dump, no-atime, no-copy-on-write, compression, sync, dir-sync, project inherit (as `chattr` sets them), and on FAT the hidden, system and archive attributes |
| Quota project id | on ext4, XFS and ZFS, when it is not 0 |
| Hard links | each further name of a file is a link to its first name, not a second copy |
| FIFOs, sockets, device nodes | recorded with their type, owner, mode and time (devices with their major and minor numbers) |

Which details are read follows the official client: none on tmpfs and FAT (FAT keeps its attributes), no ACLs or capabilities on FUSE file systems. The SELinux label (`security.selinux`) is not in the archive, as with the official client; it is in the snapshot's details file, which the GUI's restore applies. An attribute that cannot be read (too large, for example) is listed as skipped and the file is still backed up. With `-change-detection-mode metadata` a file whose attributes, ACL, capabilities or file attributes changed is read again, as with a changed time or size.

On a Synology NAS with an x86_64 processor a shared folder's Synology permissions are kept too, also by a backup run in a Docker container as root. With Synology ACLs on (the default for shared folders) a file or folder shows mode 000 and its permissions are a Synology ACL: its own ACL is the extended attribute `system.syno_acl_self`, kept in the details file, and whether it is in ACL mode, has an ACL of its own and inherits are its "archive bits" (as `synoacltool -get-archive` shows them), which the backup records as well. [Section 12](#12-restore-and-the-listings) says what a restore does with them. Models with an ARM processor are not handled yet: their backups keep the ACL but not the bits, and the backup's log says so. The bits are read only once a first read on the volume answers as expected; when it does not (a DSM version this was not tested with), or reading fails in a way that means the call does not work there, the backup keeps the ACLs without the bits and says so once in its log. A file whose bits cannot be read for another reason (deleted during the backup, a folder that cannot be opened) counts as one error, and the log names it (the first 20, then how many more). A path that reaches a volume through a link (such as `/var/services/homes`) counts as on that volume.

On macOS the command records each file's and folder's ACL (the allow and deny entries `chmod +a` sets, with each user's or group's name and UUID), birth (creation) time to the nanosecond, file flags (hidden, nodump, locked `uchg`, append-only `uappnd`, and the system flags `schg`, `sappnd`, `arch`) and extended attributes: Finder tags and Finder info, resource forks, the quarantine mark a downloaded file carries, and any others. The extended attributes are stored in the archive itself; one too large for the archive's attribute record (over 64 KB, usually a big resource fork) is kept with the other details, up to 1 MB each and 8 MB per folder backup, and a larger one is named in the log of a restore as not backed up. A restore on macOS puts all of it back: the birth time always, and the ACLs, flags and the attributes kept beside the archive when permissions are restored. Flags come last, so a locked file is locked only once everything else is set; the system flags need a restore run as root, and flags macOS sets by itself (compressed, tracked, restricted) are not set. A restore on Linux or Windows writes the files and their contents and says in its log which macOS details it left out (on Windows the birth time becomes the creation time); a restore on Linux sets only `user.` attributes, which a Mac rarely has. A change of ACL, flags, birth time or attribute alone is in the next backup in every change-detection mode.

On FreeBSD, NetBSD, Solaris and illumos, from version 2.1, the archive holds extended attributes and POSIX ACLs in the same records as on Linux, so the official client and this client on any system read them:

| System | In the archive | In the snapshot's details file |
|---|---|---|
| FreeBSD, NetBSD | user namespace attributes, as `user.<name>`; POSIX ACLs (UFS mounted with `acls`; NetBSD 10 FFS with `posix1eacls`), access and default | system namespace attributes (read as root); attributes too large for the archive; NFSv4 ACLs (ZFS, UFS with `nfsv4acls`) that say more than the mode; file flags as `chflags` sets them: `nodump`, `uchg`, `uappnd`, `opaque`, on FreeBSD also `uunlnk`, `uhidden`, `usystem`, `urdonly`, `uarch`, `usparse`, `uoffline`, and root's `schg`, `sappnd`, `arch` (and `sunlnk` on FreeBSD) |
| Solaris, illumos | named attributes (`runat`), as `user.<name>`, without the system attribute views `SUNWattr_ro` and `SUNWattr_rw`; POSIX-draft ACLs (UFS) | attributes too large for the archive; NFSv4 ACLs (ZFS) that say more than the mode; the system attributes `chmod S+v` sets (ZFS): `hidden`, `system`, `archive`, `readonly`, `offline`, `sparse`, and root's `immutable`, `appendonly`, `nounlink`, `nodump`, `av_quarantined`; the creation time (`crtime`) |
| OpenBSD | nothing: the system has no extended attributes or ACLs | nothing |

Hard links, FIFOs, sockets and device nodes are recorded on these systems and on macOS as on Linux. A restore on the same kind of system puts everything back. On another system a `user.*` attribute becomes that system's own (on Linux and macOS `user.<name>`, on the BSDs the user namespace, on Solaris a named attribute) and the POSIX ACLs are set where the file system has them; NFSv4 ACLs and the BSD system namespace are left out there, with a note in the log. A named attribute restored on Solaris is readable by the file's owner only, since the archive does not record an attribute's own permissions.

From version 2.1 the file flags (FreeBSD, NetBSD) and system attributes (Solaris, illumos) are kept as well, in the details file. A restore on the same kind of system puts them back when permissions are restored, after everything else of each file and folder, so an immutable file is locked only once its content, ACLs and attributes are in place. Root's flags (`schg`, `sappnd`, `sunlnk`, `arch`; on Solaris `immutable`, `appendonly`, `nounlink`, `nodump`, `av_quarantined`) need a restore run as root: a restore as another user puts back the rest and says in its log which it left out. Flags the system sets itself (`snapshot`, `ureparse`, Solaris's `av_modified`) are recorded but never set. A FreeBSD backup restored on NetBSD, or the other way round, gets the flags both systems have. On Solaris the creation time is put back too, and so is a Windows backup's creation time or a macOS backup's birth time. A restore on any other system writes the files and says once per file in its log which flags or attributes only FreeBSD, NetBSD or Solaris puts back (the archive bit alone, which ZFS sets on every change, is not mentioned). A restore over files or folders that are immutable, append-only or may not be removed (on macOS too) clears those flags where it must replace a file or write into a folder, then gives each file and folder the flags its backup recorded, and a folder whose backup does not protect it (the restore target, for example) its own protection back at the end, which the restore's output lists; `schg` and `sappnd` cannot be cleared while the system's securelevel is above 0. A change of flags or attributes alone is in the next backup in every change-detection mode, and does not make the file's content be read again.

On Windows, three more things are in the archive itself, in the records the official client writes, so the official client and Linux see them:

| What | Kept in the archive (Windows) |
|---|---|
| Hard links | a file with several names is archived once; each further name is a link to the first (the volume and file index tell the names apart), as on Linux. A restore on Windows makes them with CreateHardLink, a restore on Linux or macOS with `link`. A name selected for restore whose first name lies outside the selection is not made and counts as failed, with the first name's path in the log: select that file too. The file's permissions, attributes, streams and other details are recorded once and apply to every name |
| Modification time | the full time the file system keeps, 100 ns on NTFS (earlier versions recorded whole seconds in the classic format) |
| Attributes | hidden, system and archive, as the FAT attributes of the entry flags; the full attribute mask stays in the details file |

A restore on Windows of a backup made on Linux or by the official client puts back the hidden, system and archive attributes of its entries (exactly as recorded, as the official client sets FAT attributes) and makes a file read-only when its mode has no write bits. The Linux file attributes (immutable, append-only and the others) cannot be held on Windows: the restore says once how many files and folders had them, not once for each. Metadata change detection does not count the hidden, system and archive attributes as a change, so the first backup in metadata mode after updating from an older version reuses unchanged files as before.

### Leaving times out of the archive

Every file's and folder's modification time is part of the archive, so a time that changes changes the archive bytes, and the chunks around that entry are uploaded again even though nothing in them changed. For most data that is the right trade. Some trees, though, keep touching their folders while the files stay the same: a store that files its data under hash-named folders (`aa/bb/<rest of the hash>`) can end up uploading a large part of the archive again on every run for that reason alone.

`-no-mtime` (`"no-mtime": true` in the JSON config) records 1970-01-01 as every file's and folder's modification time instead, so only real content changes cost new chunks. The real modification times are not kept: a restore dates every item 1970-01-01. Creation times and permissions are still recorded with the snapshot as above. With `-change-detection-mode metadata` every file is read, as in `data` mode: without the times, a file changed in place at the same size could not be told apart. The option is off by default; use it for a source where the times do not matter.

### Leaving files out

`-exclude <pattern>` leaves out every file and folder that matches; a folder that matches is left out with everything in it. Repeat the flag for several patterns, or list them in the config file as `"exclude": ["*.tmp", "node_modules"]`; flags add to the file's list. The patterns are the GUI's [exclusions](GUI.md#exclusions), case sensitive on Linux and the other Unix systems, not on Windows and macOS:

| Pattern | Leaves out |
|---|---|
| `*.tmp` | every file or folder whose name ends in `.tmp`, at any depth |
| `node_modules` | every file or folder with exactly that name, at any depth |
| `logs/*.log` | `.log` entries directly in `logs` under the folder backed up |
| `C:\Users\alice\Temp` | that folder and everything in it |
| `**/cache` | every `cache` from the folder backed up down, at any depth |
| `build/` | the folder `build` (a pattern ending in `/` matches folders only) |
| `!keep.log` | nothing: it brings back `keep.log` where an earlier pattern left it out |

A pattern without `\` or `/` matches a name at any depth. A pattern with one is taken from the folder backed up (each folder, with several `-backupdir`), and `*` does not cross a `\` or `/`; a `**` between separators crosses any number of folders. The patterns are read in order and the last one that matches decides, so a pattern starting with `!` brings back what the ones before it left out. A folder that is left out is not looked into, so to keep only some files, bring the folders back as well: `-exclude '*' -exclude '!**/' -exclude '!*.pst'` backs up every folder and only the `.pst` files in them. Put a pattern with `*` or `!` in quotes on Linux, so the shell does not expand it. The run prints each entry it left out (`Excluded: <path>`) and the count, and the snapshot's status file lists them. A pattern that can never match, such as an unclosed `[`, stops the run before it starts.

`-skip-lost-and-found` leaves out every file or folder named `lost+found`, at any depth, as the official client's option of that name does.

### The official client's pattern rules

With `-exclude-style official` (`"exclude-style": "official"` in the config file) the `-exclude` patterns are read as `proxmox-backup-client --exclude` reads them, so a script can move from one client to the other without its patterns leaving out other files:

| Pattern | Leaves out |
|---|---|
| `*.tmp` | every entry whose name ends in `.tmp`, at any depth; `A.TMP` is kept (case sensitive) |
| `logs/*.log` | `.log` entries in any folder called `logs`, at any depth |
| `/logs/*.log` | `.log` entries in `logs` at the top of the folder backed up only |
| `cache/` | every folder called `cache` (a trailing `/` matches folders only) |
| `!keep.log` | nothing: it brings back `keep.log` where an earlier pattern left it out |

`*` and `?` never cross a `/`, `**` as a whole path part crosses any number of folders, `[a-z]` and `[[:digit:]]` match one character, and `\` takes the next character as it is. The last pattern that matches decides. `.` and `..` parts are taken out, with a note, as the official client does. Without the option the patterns keep this program's own rules above, on every system.

### What a Linux backup walks

On Linux, from version 2.1, a folder backup decides what it enters as the official client does:

- It stays on the file system of the folder backed up. A folder where another file system is mounted (another disk or partition, a tmpfs, a network share, a btrfs subvolume) is kept as an empty folder, and the run lists it as a mount point whose contents were not backed up. `-all-file-systems` enters them all; `-include-dev <path>` also enters the file system that `<path>` is on (the path must exist; repeat the flag for several). The two cannot be used together. A bind mount of a folder of the same file system is entered.
- Virtual file systems are never entered, also with `-all-file-systems`: proc, sysfs, devpts, cgroup and cgroup2, debugfs, securityfs, selinuxfs, configfs, efivarfs, pstore, mqueue, hugetlbfs, binfmt_misc, fusectl, nfsd, rpc_pipefs and smackfs. Their mount points are kept as empty folders. Backing up one of them itself is refused. So a backup of `/` without a snapshot no longer reads `/proc`, `/sys` or every disk mounted below.
- A file called `.pxarexclude` in a folder leaves out what its patterns match in that folder and the folders below it. One pattern a line, with the official rules above (whatever `-exclude-style` says); a line starting with `#` is a comment; a pattern starting with `/` is taken from the folder the file is in, so `/build` in `src/.pxarexclude` leaves out `src/build` only; `!` brings back. The `.pxarexclude` file itself is backed up.
- Files and folders marked no dump (`chattr +d`) are backed up, as the official client does (it has a flag for them that it never acts on). `-skip-nodump` leaves them out.
- The exclusion patterns of the run (`-exclude` and `-skip-lost-and-found`) are recorded in the archive as the official client records them: a classic archive gets a file `.pxarexclude-cli` at its root (one pattern a line, owner the user who ran the backup, mode 0600), a split archive (`data` and `metadata` modes) gets them in its prelude, which `restore -prelude-target` writes out. A restore by either client puts `.pxarexclude-cli` back as a file, as the official restore does. A `.pxarexclude-cli` at the top of the folder backed up is never backed up.

On Windows, macOS, the BSDs and Solaris a folder backup enters every folder, as before, but `.pxarexclude` files are followed and the exclusion patterns recorded just as on Linux (from 2.1). `-skip-lost-and-found` and `-exclude-style official` work there too.

### Trying it first with -dry-run

`-dry-run` walks each folder with all the settings above, as the backup would, and prints what it would back up (files, folders, size), each mount point and system folder it would skip and why, and each entry the exclusion settings leave out. It reads no file contents, does not connect to the server (no server details are needed) and makes no snapshot. The official client's `--dry-run` only names the archives it would upload, after starting a session on the server.

```bash
salvanza-cli backup-folder -dry-run -backupdir / -novss -skip-lost-and-found -exclude '/var/cache'
```

`-progress` counts the files beforehand with the same walk, so its total matches what is backed up.

### What gets skipped

These names are always skipped, at any depth: the folders `System Volume Information`, `$RECYCLE.BIN` and `.pbs-rollback` (the Roll back safety folder), and the files `pagefile.sys`, `hiberfil.sys`, `swapfile.sys` and `DumpStack.log.tmp`. A folder called `Recovery` is skipped only at the root of a drive (Windows' own `C:\Recovery`); anywhere else it is backed up.

Symbolic links are stored as links and never followed, so a link cannot loop or back up what it points to a second time. On Windows junction points are stored as links too (since 2.1; earlier versions skipped both), with their kind (file or folder symbolic link, junction), their target as `dir` shows it, and their own permissions and attributes: Windows' own junctions such as `Application Data` and `My Music` keep their deny entry and their hidden and system attributes. A restore on Windows makes the links after every file and folder, with the targets they were recorded with, also when restoring to another folder (the log notes it: a target given as a full path still points to the original place). Making a symbolic link needs administrator rights or Developer Mode; without them a link is left out with that reason. A link from a Linux backup is made on Windows when its target is relative; a Windows link restored on Linux or macOS gets its target with forward slashes, or is left out with the reason when it points to a full Windows path such as `C:\Users`. On Linux, macOS, the BSDs and Solaris, FIFOs, sockets and device nodes are recorded (never opened) as the official client records them; on Windows they are skipped.

### Unreadable files and disk drop-outs

If a source disk drops out mid-backup ("device not ready"), the command waits up to 2 minutes for it to come back, reopens the file and carries on. A file that still cannot be read is filled with zeros to its recorded size and flagged; the snapshot is kept and the command exits with code 3. Other per-file read errors (a locked region, for example) are handled the same way.

A file or folder that cannot be opened at all (no permission, or in use by another program) is left out of the snapshot, and the command also exits with code 3. Before its closing lines the command prints what it left out, in two parts. `=== COULD NOT BE READ (N) ===` gives a count for each reason, then each file by name (up to 50,000). `=== LEFT OUT BY DESIGN (N) ===` gives a count for each kind of item skipped on purpose (system files, sockets, pipes) and the first 50 of them.

## 4. Incremental backups with -change-detection-mode

| Mode | Reads | Stored as |
|---|---|---|
| `legacy` (default) | every file | `backup.pxar.didx` |
| `data` | every file | split archive `backup.mpxar.didx` + `backup.ppxar.didx` |
| `metadata` | only new and changed files | the same split archive |

In `metadata` mode the command reads the file list of the newest snapshot in the group. A file whose size, modification time (to the nanosecond), mode and owner match is not opened: its data is reused from that snapshot's chunks. Only new and changed files are read and uploaded, so a repeat run of a large, mostly unchanged folder takes minutes instead of hours and sends very little to PBS. With no usable previous split snapshot (the first run, or a different key), the run reads every file, like `data`.

The output reports the result in this form:

```
Metadata change detection: comparing with snapshot <time> (<N> files)
Metadata change detection: <N> unchanged files (<bytes> bytes) reused without reading, <N> chunks reused, <bytes> bytes padding; <N> unchanged files read anyway to limit padding
```

Points to know:

* **Give each job its own `-backup-id`.** Metadata mode compares with the newest snapshot in the group, whichever job made it.
* **Run a full read now and then.** A change that keeps the size and modification time is not noticed. The GUI's "read every file every N runs" has no CLI flag; schedule a second task that runs the same command with `-change-detection-mode data`, for example weekly. Later `metadata` runs compare with that snapshot as normal.
* Reuse only happens from a snapshot encrypted with the same key (or both unencrypted).
* Restoring split archives needs version 2.0 of this client (or the official client). Update every machine you restore from before switching.

## 5. backup-disk: whole-disk backups

### Flags

| Flag | Default | Meaning |
|---|---|---|
| `-backupdev <device>` | | Disk to back up. Repeat for several disks. Windows: `\\.\PhysicalDrive0`. Linux: `/dev/sda`, `/dev/nvme0n1` |
| `-type <host\|vm>` | `host` | `vm` stores a Proxmox VE VM snapshot (numeric `-backup-id`), which Proxmox VE can restore as a VM |
| `-backup-id <id>` | computer name | Backup ID. Must be numeric with `-type vm` |
| `-keyfile`, `-keyfile-passphrase`, `-no-compress-encrypted` | | Encryption ([section 7](#7-encryption)) |
| `-liveread` | off | Linux: read mounted partitions live, without a snapshot (see below). The image may be inconsistent. No effect on Windows |
| `-readfreespace` | off | Also read free space (a forensic copy), and on Windows the paging, hibernation and swap files. By default they go into the image as zeros without being read |
| `-progress` | off | Draw a progress bar (files, bytes, MB/s, ETA) on standard error while the backup runs. Its percentage is the data actually read, as in the app: free space and partitions left out count as done at once, so a mostly empty disk is not measured by its size. Before the disk sizes are known the bar is indeterminate. With the bar on, the per-chunk lines are left out and other messages are printed above it; when standard output is redirected it is left alone. Without a terminal the bar prints one summary line at the end instead |
| `-verbose` | off | Show the protocol's trace (the HTTP upgrade to PBS, the index calls, the chunker's sizes) on standard error, above the bar with `-progress`. Left out, it is not shown. |
| `-debug` | off | For a problem report: what `-verbose` shows, and lines starting `DEBUG:` on standard error ([section 16](#16-debug-logging-and-reporting-a-problem)) |
| `-skippartition <device>:<number>` | | Leave a partition out, e.g. `\\.\PhysicalDrive0:4` or `/dev/sda:3`. Repeat for more. It is not read or snapshotted and goes into the image as zeros: a restore gives it back in its place, empty and unformatted. A number the disk does not have prints a warning and leaves nothing out |
| `-systray` | off | Does nothing: the tray icon was taken out of the command line. Still accepted, as is `"systray"` in a config file, so existing commands keep working; the run says it does nothing |
| `-pbsusername`, `-pbspassword` | | User login instead of a token. Without `-pbspassword` the password comes from `PBS_PASSWORD`, or is asked for |
| `-comment <text>` | | Comment on the snapshot, shown in PBS's Comment column and by the restore wizard, for example `"PC1 - Full Computer Backup"` |
| `-config <file>` | | JSON config file (`backupdev` is a list, the type is `backuptype`, and `readfreespace`, `liveread`, `compression`, `keyfile`, `keyfilepassphrase`, `no-compress-encrypted`, `upload-limit`, `download-limit`, `disk-read-limit`, `upload-threads`, `chunk-timeout`, `then`, `then-after`, `shutdown-after` and `smtp` as in the flags; `skippartitions` maps a device to a list of `{"number": N}`) |
| `-upload-limit`, `-download-limit`, `-disk-read-limit` | no limit | Speed limits in MB/s ([section 2](#2-connecting-to-pbs)) |
| `-upload-threads <n>` | auto | Chunks sent to PBS at a time, 1 to 8; auto adds one for every 4 Mbit/s of upload speed ([section 2](#2-connecting-to-pbs)) |
| `-chunk-timeout <s>` | 90 | Seconds a chunk upload may send nothing before it is given up and sent again, 30 to 1800; a slow link that still sends is not given up before 60 minutes for one chunk ([section 2](#2-connecting-to-pbs)) |
| `-compression <level>` | `default` | `none`, `fastest`, `default` (zstd level 3), `better` or `best`, as for `backup-folder` ([section 3](#3-backup-folder-folder-backups)) |
| `-then <choice>`, `-then-after <minutes>` | `leave`, `0` | Put the computer to sleep, hibernate it or turn it off once the backup has run, after a wait, as for `backup-folder` ([section 3](#3-backup-folder-folder-backups)), also after exit code 3 (unreadable sectors). `-shutdown-after` is the older name for `-then shutdown` |
| `-on-battery <choice>`, `-cancel-below <M>` | `run`, `0` | Start and cancel on a laptop's battery, as for `backup-folder` ([section 3](#3-backup-folder-folder-backups)): exit code 4 when it does not start, 5 when it is cancelled |
| `-mail-...` | | Email report ([section 8](#8-email-reports)) |

Plus the connection flags in [section 2](#2-connecting-to-pbs).

On Windows the command takes a VSS snapshot of every mounted partition on the disk, then stores a bootable image of the whole disk. On Linux mounted partitions are snapshotted with `elastio-snap` or `dattobd`, which must be loaded, and the command must run as root. Installing them (DKMS, loading at boot, Secure Boot): see [Linux snapshots: installing elastio-snap or dattobd](GUI.md#linux-snapshots-installing-elastio-snap-or-dattobd) in the GUI manual. Without a snapshot module the backup of a disk with a mounted partition stops and says so. `-liveread` (`"liveread": true` in the config file), the GUI's **Use snapshots** turned off and accepted, reads mounted partitions live instead, with a warning: files that change during the backup can be caught half written, so the image may be inconsistent, which matters most for a system disk. Reading the disk still needs root. A disk with nothing mounted is always read without a snapshot.

Later backups of the same disk to the same group only upload changed 4 MiB chunks.

Free space is not read. On Windows each NTFS volume's cluster bitmap is read from its snapshot. On Linux the free-space maps of ext2/3/4 and XFS file systems are read from the snapshot (or straight from the partition when it is not mounted). Empty stretches go into the image as zeros, so a half-empty disk takes about half the time, and deleted data never reaches the backup. The image is still a complete, bootable disk. Use `-readfreespace` to read everything.

On Linux the snapshot's own copy-on-write file (`.pbs_snapshot_N.cow` at the top of each snapshotted file system, about a tenth of its size) is always left out of the image, also with `-readfreespace`. Taking the snapshot needs at least 10% of each snapshotted file system free for that file: with less, the run stops before it starts and says which volume is too full, how much is free and how much more is needed, rather than failing part way through. `-liveread` skips the check, as it skips the snapshot. The bare-metal restore ISO deletes the file after a restore ([BMR.md](BMR.md)).

If the disk cannot read a sector, that spot goes into the image as zeros and the backup carries on. The run then prints a warning saying where, keeps the snapshot and exits with code 3.

The command prints one progress line per percent, with the chunks uploaded and reused so far, and a summary at the end. "new/changed data" is the size of the new chunks, "transferred" what they took on the network once compressed. Sizes are in decimal units (1 MB = 1,000,000 bytes), as PBS shows them:

```
 97%  \\.\PhysicalDrive1: Block 12416 / 12800  (new 101, reused 12314 (12235 blank), new/changed data 423.6MB, transferred 158.3MB, free space not read 5.4GB)
Done in 3m38s: 53.7GB read; new 102, reused 12698 (12619 blank), new/changed data 427.8MB, transferred 160.4MB, free space not read 5.4GB
```

### Examples

```powershell
salvanza-cli backup-disk -baseurl https://pbs.example.com:8007 -certfingerprint AA:BB:... `
  -authid "backup@pbs!laptop" -secret "..." -datastore backup `
  -backupdev \\.\PhysicalDrive0 -backup-id laptop-disk0
```

```bash
sudo salvanza-cli backup-disk -baseurl https://pbs.example.com:8007 -certfingerprint AA:BB:... \
  -authid 'backup@pbs!server1' -secret '...' -datastore backup \
  -backupdev /dev/sda -type vm -backup-id 9000107
```

Restore a machine backup with the bare-metal restore ISO ([BMR.md](BMR.md)), or, for a `vm` snapshot, from Proxmox VE.

### Installing the snapshot module (Linux)

On Linux, `backup-disk` (and `backup-folder` without `-novss`) needs the elastio-snap or dattobd module loaded to snapshot a mounted disk. `salvanza-cli install-snapshot-module` installs elastio-snap, as the app's **Install it for me** does: it runs the installer the `.deb`, `.rpm` and Arch packages bring (`/usr/share/salvanza/elastio-snap/install-elastio-snap.sh`), which installs the build tools and kernel headers with apt, dnf or pacman, builds the module from the source packaged with it through DKMS, and loads it now and at every start. Debian, Ubuntu, Linux Mint, Fedora, the RHEL family and Arch Linux; it must run as root:

```bash
sudo salvanza-cli install-snapshot-module
```

With Secure Boot on, the module's signing key must be approved once at the next start: the command asks for a one-time password (8 to 16 characters), then ends with exit code 10 and the restart steps. For a script, `-mok-password-stdin` reads that password from the first line of standard input instead. `-script <path>` runs another copy of the installer. Exit codes: 0, installed and loaded; 10, installed, restart to approve the key; 1, failed (the output says why). The details and the steps by hand are in [GUI.md, Linux snapshots](GUI.md#linux-snapshots-installing-elastio-snap-or-dattobd).

## 6. attach-nbd: attach a disk image (Linux)

`salvanza-cli attach-nbd` attaches a disk image (`.img.fidx`) from any PBS snapshot, including Proxmox VE VM backups, as a read-only `/dev/nbdN` device. You can then mount its partitions to copy files out, or image it onto a disk. On other systems it stops with a message: it needs Linux's `nbd` kernel module.

| Flag | Default | Meaning |
|---|---|---|
| `-path <type/id/time/file>` | | The image to attach, for example `vm/107/2026-03-01T00:07:00Z/drive-scsi0.img.fidx`. A trailing `#comment` (as printed by `-list`) is ignored |
| `-list` | | Print every image as `type/id/time/file[#comment]` and exit. Needs no root |
| `-nbd <n>` | `0` | Use `/dev/nbd<n>` |
| `-username`, `-password` | | User login instead of a token. Without `-password`, `PBS_PASSWORD` is used |
| `-keyfile`, `-keyfile-passphrase` | | Key for an encrypted snapshot |
| `-help` | | Show the flags |

Plus `-baseurl`, `-certfingerprint`, `-authid`, `-secret`, `-datastore` and `-namespace`. Without `-path` (and without `-list`) a text menu asks for the connection details and lets you pick an image. The menu uses the `-keyfile` and `-keyfile-passphrase` given on the command line, so it opens encrypted images too.

It must run as root. Load the module first with partition probing off; probing on an NBD device can loop:

```bash
sudo modprobe nbd max_part=0
salvanza-cli attach-nbd -baseurl https://pbs.example.com:8007 -certfingerprint AA:BB:... \
  -username backup@pbs -password '...' -datastore backup -list
sudo salvanza-cli attach-nbd -baseurl https://pbs.example.com:8007 -certfingerprint AA:BB:... \
  -username backup@pbs -password '...' -datastore backup \
  -path "host/laptop-disk0/2026-10-07T07:15:32Z/drive-sata0.img.fidx"
```

The command stays in the foreground while the device is attached. Press Ctrl+C to detach. Unmount everything on the device first, or the partitions stay busy. If you see `Device or resource busy`, run `nbd-client -d /dev/nbd0` or reboot.

Before it attaches the device, the command compares the key with the one the snapshot was encrypted with (the manifest names its fingerprint) and reads the first chunk, so a missing or incorrect key stops straight away with a clear message: for an incorrect key, "this snapshot was encrypted with another key" and the two fingerprints.

Do not use this on a machine running important services: a damaged file system on the attached image can upset the kernel.

## 7. Encryption

`-keyfile <file>` encrypts every chunk with AES-256-GCM and signs the manifest. The key file format is the official one: a key made with `proxmox-backup-client key create` works here, and a key made by this client (GUI **Generate...**) works with the official client.

For a passphrase-protected key (scrypt or PBKDF2), pass `-keyfile-passphrase` or set `PBS_ENCRYPTION_PASSWORD`, or leave both out to be asked on the console. Unattended runs need the passphrase in the environment, the command or the config file.

**Compressed or not.** Versions up to 2.0 sent encrypted chunks uncompressed and cannot read encrypted chunks that were compressed first. From version 2.1 `backup-folder` and `backup-disk` compress chunks before they are encrypted, as proxmox-backup-client does: the backups take about as little space as unencrypted ones and need version 2.1 or later, or proxmox-backup-client, to restore. The run says so in one line. This changes what a script written for 2.0 writes as soon as the computer is updated. Where version 2.0, or a restore ISO made with it, must still restore what the script backs up, add `-no-compress-encrypted` (or `"no-compress-encrypted": true` in the config file) before updating: chunks are then written uncompressed, as 2.0 wrote them, and `-compression` has no effect on the encrypted backup. Restoring needs no flag: version 2.1 and later read both forms. The flag keeps a datastore readable by 2.0 only while nothing has written compressed encrypted chunks with the same key there, because PBS does not take a chunk it already holds a second time. In the app and the text-mode window the same choice is each server's **Compress encrypted backups** ([GUI.md](GUI.md#encryption-tab)), which an update leaves off for a server that already had a key.

Key files from the original project's tools and GUI work too. A protected key in the flat layout that its code expected before October 2026 (`"kdf": {"kdf": "scrypt", ...}`) is read as well. A key file this client writes is always in the official layout.

Without the key an encrypted snapshot cannot be restored. Keep a copy away from the computer, or give the backups a master key (`-master-pubkey-file`, [section 14](#14-keys-and-the-master-key)) so a lost key can be recovered from any snapshot.

**Sign only.** `-crypt-mode sign-only` with a key stores the data unencrypted, as without a key, and signs the snapshot's manifest with the key, as `proxmox-backup-client --crypt-mode sign-only` does: a restore with the key (this client's or the official one) checks that the snapshot was made with it and was not changed. Such a snapshot also restores without the key. `-crypt-mode none` leaves a key given in the config file unused. Version 2.1 and later write sign-only snapshots; earlier versions already restore them.

## 8. Email reports

`backup-folder` and `backup-disk` can email a report at the end of every run, failed runs included, or only of the runs `-mail-on` picks. (In version 1.1 and earlier the machine backup tool checked the flags but sent nothing.) A machine backup with unreadable sectors reports `Partial` and lists where they are. If the email cannot be sent, the command prints the problem on standard error and keeps the backup's own exit code ([section 9](#9-exit-codes)). When the backup itself worked, "Error sending notification email, check client mail configuration." is also added to the snapshot's comment on PBS (to each snapshot of a run with several folders), so the problem shows in the PBS web interface.

| Flag | Meaning |
|---|---|
| `-mail-host`, `-mail-port` | SMTP server and port |
| `-mail-username`, `-mail-password` | SMTP login |
| `-mail-insecure` | Allow an unencrypted connection |
| `-mail-from`, `-mail-to` | Sender and recipient (the config file's `smtp.mails` list allows several pairs) |
| `-mail-subject-template`, `-mail-body-template` | Go [text/template](https://pkg.go.dev/text/template) templates |
| `-mail-on <runs>` | Which runs a report is sent for: `always` (the default), `failure` or `success` |

`-mail-on` (`"on"` in the config file's `smtp` block) picks the runs, as the app's **Send an e-mail if the backup fails** and **Send an e-mail when the backup completes** do ([GUI.md](GUI.md)):

| `-mail-on` | Worked | Saved, but not everything could be read (exit code 3) | Failed |
|---|---|---|---|
| `always`, or left out | sent | sent | sent |
| `failure` | not sent | sent | sent |
| `success` | sent | sent | not sent |

A run that saved its snapshot but could not read everything is reported under both, so it is never missed. A run of several folders where one failed counts as failed, even though the others saved their snapshots. When no report is wanted, the command says so ("No notification e-mail: ...") and does not contact the mail server. Left out, every run is reported, as in earlier versions, so existing config files and scripts work as before. `-mail-on` needs the other mail settings: on its own the run stops with `smtp: "host" and "port" are needed`.

Each entry of `smtp.mails` can have its own `"on"`, which wins over the block's. One address can then hear of every run and another only of problems. Unlike the app, which sends a run that could not read everything to one of its two addresses, the command sends it to every address that wants it. Given on the command line, `-mail-on` applies to every address, over any `"on"` in the config file.

```json
"smtp": {
  "host": "mail.example.com", "port": "587", "username": "backup", "password": "...",
  "on": "failure",
  "mails": [
    {"from": "backup@example.com", "to": "admin@example.com"},
    {"from": "backup@example.com", "to": "log@example.com", "on": "always"}
  ]
}
```

A value other than the three stops the run before it starts, with what is wrong.

For a relay that takes mail without a login, leave out `-mail-username` and `-mail-password` (or `username` and `password` in the `smtp` block). The sender may include a name, for example `-mail-from "Backups <backup@example.com>"`.

Template fields include `.Success`, `.Status`, `.NewChunks`, `.ReusedChunks`, `.Datastore`, `.Hostname`, `.StartTime`, `.EndTime`, `.Duration`, `.FromattedDuration` (spelt like that), `.ErrorStr`, `.Partial` and `.ReadErrorCount`. The default subject is `Backup {{.Status}}`.

## 9. Exit codes

| Code | Meaning |
|---|---|
| 0 | Success |
| 1 | Failed: bad options, an unknown command, connection or login failure, key problem or backup error. An email report that could not be sent does not change the code ([section 8](#8-email-reports)) |
| 2 | Windows only: another `backup-folder` or `backup-disk` run holds the process lock ([section 1](#1-salvanza-cli-and-its-commands)) |
| 3 | The snapshot was saved, but not everything could be read: `backup-folder`, some files are incomplete; `backup-disk` (version 2.0 and later), some sectors are zeros in the image |
| 4 | Not started: the computer is on battery and `-on-battery` does not let the backup start ([section 3](#3-backup-folder-folder-backups)) |
| 5 | Cancelled: on battery, the charge dropped below `-cancel-below`; nothing from the run was saved |

Exit code 3 is the same condition the app's Reports page calls "completed with warnings" ([GUI.md](GUI.md#12-reports)): the codes have not changed.

Errors go to standard error. Options that are missing are named, for example `Missing options: -baseurl, -datastore`. A mistyped option, an argument that is not an option (such as a value after a switch, `-novss true`) and, on Windows, a path with a quote in it (`-backupdir "C:\"` passes `C:"`; write `C:\` or `"C:\\"`) stop the run before it starts, with code 1 and what to change. (In version 1.1 and earlier, on Windows, missing options and "another job is running" showed a message box, which waits for a click an unattended run never gets; the folder backup tool even carried on after the box.)

## 10. Scheduling

### Windows Task Scheduler

1. Put the settings in a JSON file, for example `C:\ProgramData\pbs\documents.json`, and restrict it to Administrators and SYSTEM.
2. Create a task: **Run whether user is logged on or not**, **Run with highest privileges** (for VSS), and a trigger.
3. Action: program `C:\Program Files\Salvanza\salvanza-cli.exe`, arguments `backup-folder -config C:\ProgramData\pbs\documents.json`.
4. The task's "Last Run Result" shows the exit code ([section 9](#9-exit-codes)). Use `0x3` as a warning, anything else non-zero as a failure.

Or from an elevated command prompt (cmd):

```bat
schtasks /Create /TN "PBS Documents" /SC DAILY /ST 02:00 /RU SYSTEM /RL HIGHEST ^
  /TR "\"C:\Program Files\Salvanza\salvanza-cli.exe\" backup-folder -config C:\ProgramData\pbs\documents.json"
```

A task made for an earlier version that runs `proxmoxbackup-directory.exe` from its own folder keeps running that copy. To move it to `salvanza-cli`, change the program to `salvanza-cli.exe` and put `backup-folder` before the arguments.

### Linux cron

```cron
# /etc/cron.d/pbs-backup
# Daily metadata run at 02:00, full read every Sunday at 03:00
0 2 * * 1-6 root /usr/bin/salvanza-cli backup-folder -config /etc/pbs/home.json >> /var/log/pbs-home.log 2>&1
0 3 * * 0   root /usr/bin/salvanza-cli backup-folder -config /etc/pbs/home.json -change-detection-mode data >> /var/log/pbs-home.log 2>&1
```

`/etc/pbs/home.json` sets `"change-detection-mode": "metadata"`; the Sunday line overrides it with a flag. `/usr/bin` is where the `.deb`, `.rpm` and Arch packages put `salvanza-cli`; use your own path for the archive download. A cron line that runs `/usr/bin/proxmoxbackup-directory` keeps working through the package's link. A systemd timer works equally well.

### macOS: the background service

On macOS the background service runs Backup Sets on their timetables, as it does on Windows and Linux, and the text window (`salvanza-cli tui`, [TUI.md](TUI.md)) sets it up: servers, Backup Sets, restores, Undelete and Roll back. There is no desktop app for macOS. The service is a launchd daemon run as root, `net.salvanza.service`, which starts with the Mac.

1. Download `salvanza-service-<version>-macos-arm64.tar.gz` (Apple silicon) or `-macos-x64.tar.gz` (Intel) from the [releases page](https://github.com/salvanza/salvanza_client/releases), check it against `SHA256SUMS.txt` (`shasum -a 256 <file>`), then unpack it and install it, in Terminal:
   ```sh
   tar xzf salvanza-service-<version>-macos-arm64.tar.gz
   cd salvanza-service-<version>-macos-arm64
   sudo sh install.sh
   ```
   `install.sh` puts the service program in `/usr/local/libexec/salvanza/salvanza-svc` and `salvanza-cli` in `/usr/local/bin`, removes the quarantine mark a web browser puts on a download (the programs are not signed by a developer Apple knows), has the service write its launchd job, `/Library/LaunchDaemons/net.salvanza.service.plist`, and loads it. Run it again to update: it stops the service, replaces the programs and starts it again.
2. Set the service up as an administrator of the Mac, with `sudo` (the service's token is root's alone, as on Linux):
   ```sh
   sudo salvanza-cli tui
   ```
   Add the Proxmox Backup Server (screen 5), then the Backup Sets (screen 2). From then on the service runs them on their timetables, whether anyone is signed in or not.

| What | Where |
|---|---|
| Settings, Backup Sets, encryption keys | `/Library/Application Support/Salvanza` (root's alone) |
| Logs (the service's, and each run's) | `/Library/Logs/Salvanza`; the text window's screen 8 shows them. `net.salvanza.service.err.log` there is launchd's file of the service's standard error: a few lines when it starts, one per run, and what goes wrong before its own logs are open |
| The job | `/Library/LaunchDaemons/net.salvanza.service.plist`: started at boot, started again a minute after it stops with an error, given 90 seconds to finish when it is stopped |

Stop it, and start it again (a running backup is given 90 seconds to stop):

```sh
sudo /usr/local/libexec/salvanza/salvanza-svc -service stop
sudo /usr/local/libexec/salvanza/salvanza-svc -service start
sudo launchctl print system/net.salvanza.service    # state = running, and its pid
```

These unload and load the job, and the stop waits until the service has ended. `sudo launchctl bootout system/net.salvanza.service` stops it too, but returns before the service has ended, so a `launchctl bootstrap` straight after it can fail with "Input/output error": wait until `launchctl print` no longer finds the job. A stopped service starts again when the Mac starts.

`sudo sh install.sh remove` stops the service, removes the job and both programs, and keeps the settings, Backup Sets and keys (delete `/Library/Application Support/Salvanza` and `/Library/Logs/Salvanza` yourself to remove those). The service program also has the usual `-service install`, `uninstall`, `start` and `stop` ([GUI.md](GUI.md#the-service-program-from-the-command-line)), and `-list-sets`, `-undelete` and `-rollback` (`sudo /usr/local/libexec/salvanza/salvanza-svc -list-sets`).

Sleep and waking:

* While a backup runs the Mac does not go to sleep: the service holds a power assertion through `caffeinate` (idle sleep, disk sleep, and system sleep while on mains power). On battery, closing a laptop's lid still puts it to sleep, and the backup carries on when it wakes.
* A Backup Set whose schedule wakes the computer has macOS wake a sleeping Mac two minutes before the run (`pmset schedule wake`, shown by `pmset -g sched` as `by 'Salvanza'`). The service cancels its own wake events when they are no longer wanted and never touches other programs'. A Mac that is shut down is not started, and a laptop with its lid closed and no external display may only wake briefly and sleep again, above all on battery: for backups at night, leave it on mains power, lid open or with a display attached.
* "When someone signs in" takes the person at the screen (the owner of the console); "idle" takes the time since the last keyboard, mouse or trackpad use. Signing in over SSH counts as neither.
* What the computer does after a backup: Sleep puts the Mac to sleep (`pmset sleepnow`), and a wake set for the next run still wakes it; Shut down turns it off (`shutdown -h now`). macOS has no separate Hibernate: a sleeping Mac writes its memory to disk when its own `hibernatemode` setting says so, and the text window says Hibernate is not available.

Full Disk Access: macOS keeps some folders (Mail, Messages, Safari, other users' Desktop and Documents) closed even to root unless the program has Full Disk Access. If a run reports files it could not read there, add `/usr/local/libexec/salvanza/salvanza-svc` in System Settings > Privacy & Security > Full Disk Access (press Cmd+Shift+G in the file dialog to type the path), then stop and start the service.

Restores on the Mac are made with the text window's Restore screen, which restores as root, so owners and permissions come back, and with Undelete and Roll back, which run in the service program and so also put back what a macOS backup records beside the files. macOS keeps no snapshot of the files during a backup, so a file being written during the run is read as it is.

### macOS: launchd

Without the background service, a backup on a timetable is a launchd job that runs `salvanza-cli` as root.

1. Download `salvanza-cli-<version>-macos-arm64.tar.gz` (Apple silicon) or `-macos-x64.tar.gz` (Intel) from the [releases page](https://github.com/salvanza/salvanza_client/releases), check it against `SHA256SUMS.txt` (`shasum -a 256 <file>`), then unpack it into a folder of its own, because the archive has the program and the manuals at its top level, and install the program:
   ```sh
   mkdir salvanza-cli && tar xzf salvanza-cli-<version>-macos-arm64.tar.gz -C salvanza-cli
   sudo install -d -m 755 /usr/local/bin
   sudo install -m 755 salvanza-cli/salvanza-cli /usr/local/bin/salvanza-cli
   ```
   The program is not signed. If macOS refuses to start it because the developer cannot be verified (a file downloaded with a web browser is marked that way), clear the mark: `sudo xattr -d com.apple.quarantine /usr/local/bin/salvanza-cli`.
2. Put the settings in a JSON file only root can read ([section 2](#2-connecting-to-pbs)):
   ```sh
   sudo install -d -m 700 /etc/salvanza
   sudo nano /etc/salvanza/documents.json
   sudo chmod 600 /etc/salvanza/documents.json
   ```
3. Write the job as `/Library/LaunchDaemons/net.salvanza.backup-documents.plist`. This one backs up a user's Documents folder every day at 02:00:
   ```xml
   <?xml version="1.0" encoding="UTF-8"?>
   <!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
   <plist version="1.0">
   <dict>
     <key>Label</key><string>net.salvanza.backup-documents</string>
     <key>ProgramArguments</key>
     <array>
       <string>/usr/local/bin/salvanza-cli</string>
       <string>backup-folder</string>
       <string>-config</string><string>/etc/salvanza/documents.json</string>
       <string>-backupdir</string><string>/Users/anna/Documents</string>
       <string>-backup-id</string><string>anna-mac-documents</string>
     </array>
     <key>StartCalendarInterval</key>
     <dict><key>Hour</key><integer>2</integer><key>Minute</key><integer>0</integer></dict>
     <key>StandardOutPath</key><string>/var/log/salvanza-documents.log</string>
     <key>StandardErrorPath</key><string>/var/log/salvanza-documents.log</string>
   </dict>
   </plist>
   ```
4. Load it, and to try it at once, start it by hand:
   ```sh
   sudo chmod 644 /Library/LaunchDaemons/net.salvanza.backup-documents.plist
   sudo launchctl bootstrap system /Library/LaunchDaemons/net.salvanza.backup-documents.plist
   sudo launchctl kickstart system/net.salvanza.backup-documents
   ```
5. `sudo launchctl print system/net.salvanza.backup-documents` shows `last exit code` ([section 9](#9-exit-codes)), and the log file shows the run.

A computer asleep at 02:00 runs the job when it wakes. To change the job, `sudo launchctl bootout system/net.salvanza.backup-documents`, edit the file, and load it again; `bootout` and deleting the file remove it. Tested on macOS 15 (Intel): the job ran on its timetable as root and backed up a user's Documents folder. If a run reports files it could not read in a folder macOS protects (such as Mail or Messages), give `/usr/local/bin/salvanza-cli` Full Disk Access in System Settings > Privacy & Security. macOS keeps no snapshot of the files, so a file being written during the run is read as it is ([Supported systems](../COMPATIBILITY.md#the-command-line-salvanza-cli)).

### FreeBSD, OpenBSD, NetBSD and Solaris: cron

Like macOS, these have the command line only. Unpack the archive for the system (`salvanza-cli-<version>-freebsd-x64.tar.gz` and so on) into a folder of its own, copy `salvanza-cli` to a folder on root's path such as `/usr/local/bin`, put the settings in a file only root can read, and add a line to root's crontab (`crontab -e` as root):

```cron
# Daily at 02:00
0 2 * * * /usr/local/bin/salvanza-cli backup-folder -config /etc/salvanza/home.json >> /var/log/salvanza-home.log 2>&1
```

Root's crontab has no user field, unlike `/etc/cron.d` on Linux. On Solaris, `crontab -e` needs `EDITOR` set, for example `EDITOR=vi crontab -e`.

## 11. Compatibility with the official Proxmox client

This client and the official `proxmox-backup-client` read each other's backups. Tested with `proxmox-backup-client` 3.4.9 and PBS 4.2:

* `legacy`, `data` and `metadata` snapshots made by this client (command line and GUI, Windows and Linux) restore byte-identically with the official client, and PBS 4.2's file browser opens them. On Linux, mode, nanosecond modification time and symlink targets come back exactly too.
* `legacy`, `data` and `metadata` snapshots made by the official client restore byte-identically with this client.
* On Linux both clients keep extended attributes, POSIX ACLs, file capabilities, file attributes, quota project ids, hard links, FIFOs, sockets and device nodes in the archive in the same records (tested with `proxmox-backup-client` 4.2.8: each client restores the other's backups with the same `getfattr`, `getfacl`, `getcap`, `lsattr` and `stat` as the source). One difference: the official client does not set the no-dump attribute back on restore; this client does. A device node is only created by a restore run as root; without root it is skipped with that reason, where the official client stops.
* Both use the same split archive format (pxar version 2) and the same key file format.
* The modes have the same names and meaning as the official `--change-detection-mode`, and the same `PBS_*` environment variables are read.

To restore a folder snapshot made by this client with the official tool, list the snapshot's archives, then restore one:

```bash
export PBS_REPOSITORY='backup@pbs!restore@pbs.example.com:backup'
export PBS_PASSWORD='token-secret'
export PBS_FINGERPRINT='AA:BB:...'
proxmox-backup-client snapshot files "host/laptop-documents/2026-10-07T20:45:51Z"
proxmox-backup-client restore "host/laptop-documents/2026-10-07T20:45:51Z" <archive> /tmp/restore
```

`salvanza-cli restore` takes the same arguments ([section 12](#12-restore-and-the-listings)) and also puts back what the official client leaves out. Give the archive name without `.didx`: a snapshot from `salvanza-cli backup-folder` holds `backup.pxar.didx` (legacy) or `backup.mpxar.didx` plus `backup.ppxar.didx` (data, metadata), so restore `backup.pxar` or `backup.mpxar`. The GUI names one archive per folder (for example `f__data.mpxar` for F:\Data), so check `snapshot files` first. Add `--keyfile` for an encrypted snapshot. The restored tree contains one extra file, `.proxmox_backup_client_meta.json`, which this client adds to record the original path. The permissions and other file details this client records in the snapshot's `proxmox-client-acls.json.gz.blob` (NTFS permissions, attributes, creation times, alternate data streams and extended attributes on Windows; extended attributes and POSIX ACLs on Linux) are not applied by the official client; restore with the GUI or `salvanza-cli restore` to get them back. On Linux the archive itself also holds the extended attributes, ACLs and the rest (version 2.1 and later, [section 3](#permissions-attributes-and-dates)), which the official client restores. Version 2.0 and earlier restore a newer Linux backup's files and, from the details file, its extended attributes, ACLs and file capabilities, but not file attributes, FIFOs, sockets, device nodes, or the further names of a file with several names.

## 12. restore and the listings

These commands work as `proxmox-backup-client`'s commands of the same names, with the same arguments and options (written with one dash or two), so a script written for the official client needs only the program name changed. The server comes from the connection flags or the `PBS_*` variables ([section 2](#2-connecting-to-pbs)). A snapshot is written as the official client writes it, `type/id/time`, for example `host/laptop/2026-12-05T10:00:00Z`; where a snapshot is restored or dumped, a group (`host/laptop`) means its newest snapshot.

### Listings

| Command | Prints |
|---|---|
| `list` | The backup groups: group, last snapshot, number of snapshots, files |
| `snapshot list [group]` | The snapshots, of one group or all: snapshot, size, files |
| `snapshot files <snapshot>` | The snapshot's files (archives and blobs) with their size and crypt mode |
| `catalog dump <snapshot>` | Every folder (`d`), file (`f`, with size and time) and link (`l`) in the snapshot's catalog, as the official client prints them. Needs `-keyfile` for an encrypted snapshot |

Each prints a table, or with `-output-format json` (one line) or `json-pretty` the server's own data, for scripts. Only the command's output goes to standard output; with `-verbose` the protocol's lines are shown on standard error.

```bash
salvanza-cli snapshot list host/laptop -output-format json | jq -r '.[]."backup-time"'
```

### restore

```
salvanza-cli restore [options] <snapshot> <archive-name> <target>
```

`<archive-name>` is one of the names `snapshot files` lists, with or without `.didx`, `.fidx` or `.blob`: `backup.pxar` for a folder archive (a split archive, `.mpxar` plus `.ppxar`, is found from its `.pxar` or `.mpxar` name), `drive-scsi0.img` for a disk image, `index.json` for the manifest, `qemu-server.conf` or another blob. `<target>` is:

* for a folder archive, the folder to restore into. It is made with the archive's top folder's permissions, owner and time. If it is already there and not empty, the restore stops unless `-allow-existing-dirs` is given; folders already there are then merged into, and files already there are kept unless an `-overwrite` option says otherwise;
* for a disk image, a blob or the catalog, a file, which must not exist yet;
* `-` for standard output: the archive's bytes as they are (a folder archive as a `.pxar` stream, which a split archive cannot be), a disk image, a blob or the manifest.

The restore is done by the same code as the app's, so it puts back what the app does: contents, permissions, owners (as root on Linux, macOS, the BSDs and Solaris), times, symbolic links (on Windows junctions too, as the kind they were), hard links, FIFOs, sockets and device nodes; what the archive itself records, as the official client restores it (extended attributes, POSIX ACLs, file capabilities, file attributes such as immutable, set last, and quota project ids, [section 3](#permissions-attributes-and-dates)); and from the snapshot's `proxmox-client-acls.json.gz.blob` what only this client records: the SELinux label and, for backups older than 2.1, the extended attributes and POSIX ACLs (Linux), the NTFS permissions, attributes, creation times, alternate data streams and NTFS extended attributes, and links' own permissions (Windows), and the ACLs, file flags, birth times and large extended attributes (macOS). What could not be applied (file capabilities without root, for example) is counted at the end, and listed with `-verbose`. The file `.proxmox_backup_client_meta.json` this client puts at the top of each archive is not restored. When it ends it prints, on standard error, how many files and folders it wrote and how many were kept or failed; any failure ends it with exit code 1.

| Option | Meaning |
|---|---|
| `-pattern <p>` | Restore only what matches; repeat for several. A plain path (`etc/hosts`, `home/alice`) restores that file or folder, looked for from the archive's top; one that is not there is named in a warning, and the restore fails if none of them is (`**/hosts` finds a name in any folder). A pattern is matched as by the official client (gitignore style, case sensitive): without a `/` it matches a name at any depth (`*.conf`), with one it starts at the archive's top (`home/*/.ssh`), `**` stands for any number of folders (`var/log/**/*.gz`), a `/` at the end matches folders only and `!` first leaves out again what an earlier pattern took in; the last pattern that matches decides, and a folder that matches brings everything in it. Not with `-` as target |
| `-allow-existing-dirs` | Restore into a target folder that already has something in it |
| `-overwrite` | Replace files and links already there |
| `-overwrite-files`, `-overwrite-symlinks`, `-overwrite-hardlinks` | Replace only with the archive's files, links or hard links |
| `-ignore-acls` | Do not put back ACLs (POSIX ACLs and Synology ACLs on Linux; NTFS permissions on Windows; ACLs on macOS). Without it they are put back; when the backup's ACLs name accounts this computer does not have (on Windows) or it comes from another computer (elsewhere), the restore says so first and names the accounts |
| `-ignore-xattrs` | Do not put back extended attributes, the SELinux label among them; file capabilities are still put back, as with the official client (on Windows: alternate data streams and NTFS extended attributes) |
| `-ignore-ownership` | Do not put back owners and groups |
| `-owner <user[:group]>` | Give every restored file this owner and, with `:group`, group (`:group` alone: the group only); names or numbers on this computer. Not in the official client |
| `-map-uid <from:to>`, `-map-gid <from:to>` | Restore files recorded as uid (gid) `from` as `to`, a number or a name on this computer; repeat, or separate with commas, for several. Other numbers stay as recorded. Not in the official client |
| `-ignore-permissions` | Do not put back permission bits: files and folders get the mode a new one gets (the umask); on Windows the file attributes and on macOS the file flags are left out |
| `-no-times` | Leave the time of the restore on what is written |
| `-prelude-target <file>` | Write a split archive's prelude (the official client records its exclude patterns there) to this file |
| `-keyfile <file>`, `-keyfd <n>`, `-keyfile-passphrase` | The key of an encrypted snapshot. A signed snapshot's signature is checked against it, and a key that is not the snapshot's is refused, naming both fingerprints |
| `-crypt-mode none` | Do not use a key given in the environment |
| `-ignore-extract-device-errors`, `-ignore-missing-signature` | Taken for scripts written for the official client |
| `-debug` | For a problem report: what `-verbose` shows, and lines starting `DEBUG:` on standard error with each restored file and folder ([section 16](#16-debug-logging-and-reporting-a-problem)) |

Examples:

```bash
# The newest snapshot of a group into /srv/restore
salvanza-cli restore host/web1 backup.pxar /srv/restore
# Only the configuration files, from a given snapshot
salvanza-cli restore -pattern '*.conf' -pattern 'etc/**' host/web1/2026-12-05T02:00:00Z backup.pxar /srv/conf
# A disk image to a file, and a whole archive to another machine through a pipe
salvanza-cli restore vm/100/2026-12-05T01:00:00Z drive-scsi0.img /var/tmp/disk0.raw
salvanza-cli restore host/web1 backup.pxar - | ssh other 'cat > web1.pxar'
```

On Windows a path is given as usual (`C:\Restore`); restoring as administrator lets the recorded owners be put back.

Files NTFS stores in a special way, from a backup made on Windows:

* Encrypted (EFS) files were backed up in their encrypted form (the archive holds their raw export, never the decrypted content). A restore on Windows onto an NTFS drive recreates them encrypted for the user who encrypted them, and reports how many; it also warns, with the certificate's thumbprint, when the account doing the restore does not hold the certificate they need, since they will not open until it is imported. A restore anywhere else (Linux, macOS, a drive that cannot hold encrypted files, or a Windows restore that fails) writes each as `<name>.efs` beside where the file belongs and prints why; it never writes the export under the file's own name. Restore the snapshot on Windows onto NTFS to get the encrypted file. A backup from an older version stored such files as plain content: they restore as plain files and one line suggests encrypting them again.
* Sparse files are marked sparse before they are written and keep their holes; compressed files and folders are compressed again (both on NTFS; `-ignore-permissions` leaves the compression out with the other file attributes).
* Export the EFS certificate before you need it (Windows search: Manage file encryption certificates, Back up now). If it is lost but a disk image exists, the restore guide's section "Lost the certificate but have a disk image" shows how to get it back.
* More NTFS details are put back from a backup made by this version or later. Alternate data streams have no size limit: up to 1 MiB each (8 MiB in all per archive) they are kept in the details file; larger ones are kept in the snapshot in a second archive, `<archive>.pstr1.didx`, cut into chunks, compressed, compared with earlier snapshots and encrypted with the snapshot's key like the rest, and a restore reads them back by itself (`-ignore-xattrs` leaves them out). The official client leaves that archive alone. The integrity label (Low, Medium, High) is backed up by any backup and put back by a restore without `-ignore-acls` (one line says how many could not be, for example above the restoring account's own level, which also needs its Relabel privilege). The audit list (SACL) is counted apart from it: it is backed up by a backup that runs as an administrator or SYSTEM and put back by a restore with the Security privilege (and without `-ignore-acls`); otherwise one line says it was left out. A symbolic link or junction gets its own permissions and label back, never its target's. Two names that differ only in case (`a.txt`, `A.txt`) restored into a Windows folder that is not case sensitive: the second is reported as failed, with the reason and the `fsutil file setCaseSensitiveInfo <folder> enable` command that makes the folder case sensitive, not counted as already there. The case-sensitive flag of a folder is set before its contents are restored and always comes back, with `-ignore-permissions` too: it is part of the folder's structure, and without it `sub` and `SUB` would merge and a file be lost. Short (8.3) names, object IDs, the encrypted flag of a folder (set after its contents) and the pinned or unpinned state of OneDrive files follow `-ignore-permissions`; the last access time follows `-no-times`. Every restored folder's times (modification, last access, creation) are set last, after the short names, object IDs and streams given to what is inside it, which would change them. A file that was not compressed at the source is made not compressed again when the folder it is restored into is compressed. Short names and object IDs need an administrator or SYSTEM restore; an object ID already in use on the target volume, or a volume with 8.3 names off, is reported once with the reason. OneDrive placeholders and deduplicated files are backed up as real files with their content and restored as ordinary files; the placeholder is not recreated.

A backup made on Linux, macOS, the BSDs or Solaris restored on Windows: its relative symbolic links are made as Windows symbolic links (to a file or a folder, as the target is; a dangling one as a file link), and a link to an absolute Unix path such as `/etc/hosts` is left out with that reason. Windows cannot hold Unix owners and permission bits, and this client does not make Windows permissions up from them; the restore writes them instead to `unix-permissions.salvanza.sh` in the target folder, as a `chown` and a `chmod` line for each file and folder (`chown -h` only for a link). Copy the folder to a Unix system and run `sh unix-permissions.salvanza.sh` there as root to put them back. With `-ignore-ownership` or `-ignore-permissions` it is not written, and a Windows backup never needs it.

Names Windows does not accept, in a backup made on Linux or macOS restored on Windows: a name with a backslash, colon, asterisk, question mark, double quote, less than or greater than sign, vertical bar or control character in it (`\ : * ? " < > |`), a name that ends in a dot or a space, or a device name (`CON`, `PRN`, `AUX`, `NUL`, `COM0` to `COM9`, `LPT0` to `LPT9`, alone or with an extension, such as `con.txt`). Such a file or folder is restored under a name Windows accepts, so nothing is lost: each of those characters becomes `_` (`a:b.txt` becomes `a_b.txt`), a dot or space at the end becomes `_` (`notes.` becomes `notes_`), and a device name gets `_` after its base name (`con.txt` becomes `con_.txt`, `aux` becomes `aux_`). When the new name is already the name of another entry of the same folder in the backup (compared without regard to case), ` (2)`, ` (3)` and so on is added before the extension (`a_b (2).txt`). A renamed folder keeps its contents. Times, attributes and permissions are put back on the renamed entry. At the end the restore prints how many names were changed and the first 20, each as the path in the archive and the path restored to; `-verbose` prints every change as it is made. The new name depends on the archive only, so a second restore to the same place finds each entry under the same name and keeps or replaces it as the `-overwrite` options say. The names are not changed back: copied or restored to Linux again, the files keep their new names. A backup made on Windows keeps its names exactly, including a name that ends in a dot or a space and a device name, and a restore on Linux or macOS changes no name.

A backup of a Synology shared folder restored onto a Synology volume with ACLs (x86_64, also from a Docker container run as root): a file or folder that was in ACL mode and only inherited, restored into a folder in ACL mode, is given its owner but never its mode, not even with `-ignore-permissions`, because any change of mode there takes it out of ACL mode and drops its ACL. The restore sets its recorded archive bits and then writes its ACL, so it has the permissions it had, inherited ones included (`synoacltool -get` shows the same, except the level of inherited entries when the target is deeper). With `-ignore-acls` neither is set: it stays in ACL mode and inherits from the folder it is restored into. One with more than that (an ACL of its own, inheritance off), or restored into a folder in Linux mode, is closed at once (mode 000; a folder 700 until its contents are in), so a restore stopped early never leaves it more open than it was, and then gets its recorded bits and its ACL; with `-ignore-acls` it is put in ACL mode and inherits. Inheritance is never turned on for a file or folder whose folder is in Linux mode (the folder restored into, or a folder already there that gets its recorded mode): Synology would give it access made from that folder's mode (755 gives everyone read access). Such a file or folder is closed (mode 000, whatever mode it showed: one in ACL mode that inherits from a folder in Linux mode shows 777, and is closed as soon as it is written) and is counted with the details not put back. A file or folder whose own ACL the backup could not read inherits only, from where it is restored, when it inherited as well, and is left closed (mode 000) when its inheritance was off; either is counted with the details not put back. With `-ignore-permissions` what was closed keeps mode 000 rather than the default mode until its bits are set. A file or folder of mode 000 that a backup with the bits has no record of is left closed, with a note. One whose bits the backup could not read is closed and counted with the details not put back: with a Synology ACL of its own it gets that ACL with inheritance off (it may have inherited more), without one it keeps mode 000. The GUI's restore with ACLs left out does the same as `-ignore-acls`. A backup made before the bits were recorded is restored as far as the details show: a file or folder of mode 000 with a Synology ACL gets that ACL with inheritance on (one whose inheritance was off gets it on), and one without stays in ACL mode and inherits. Files that were in Linux mode get their mode, as does everything of a backup that is not from a Synology volume. Restored anywhere else (another Linux, or a Synology volume without ACLs) the files get their recorded mode, 000 for those in ACL mode, so only root can open them, and one line says how many could not get their Synology permissions back there. The same holds, with a line that says why, on a Synology volume whose Synology calls do not answer as expected and on a model with an ARM processor.

### Restoring as another owner

A restore run as root on Linux, macOS, the BSDs or Solaris gives every file the owner and group the backup recorded, by number. When the same people have other numbers on the computer restored to, such as Richard, uid 1000 on his laptop and 1512 on his desktop, that gives his files to whoever is 1000 there. `-map-uid 1000:1512 -map-gid 1000:1512` restores them as 1512 and leaves every other owner as recorded; `-owner richard:richard` gives every restored file to Richard. The app's restore wizard (Options step) and the text window's Restore screen (the **Owners** button of its destination step) have the same three fields, shown only where they do anything. A restore not run as root makes every file the restoring account's anyway, and ACL entries for named users and groups keep their recorded numbers. The official client has no such option.

```bash
# Richard's home from his laptop's backup, onto the desktop where he is 1512
sudo salvanza-cli restore -map-uid 1000:1512 -map-gid 1000:1512 -pattern home/richard host/laptop backup.pxar /srv/restore
```

## 13. Managing snapshots, groups and namespaces

| Command | Does |
|---|---|
| `snapshot forget <snapshot>` | Removes the snapshot (refused while it is protected) |
| `snapshot notes show <snapshot>` | Prints its notes (the first line is the comment PBS shows) |
| `snapshot notes update <snapshot> <notes>` | Sets them; `-` reads them from standard input |
| `snapshot protected show <snapshot>` | Prints `true` or `false` |
| `snapshot protected update <snapshot> <true\|false>` | Protects it from prune and removal, or lets it go again |
| `snapshot upload-log <snapshot> <file>` | Attaches a log (for example the output of the backup run) as `client.log.blob`; with `-keyfile` and `-crypt-mode encrypt` it is encrypted. PBS keeps it beside the snapshot, not in its manifest: `salvanza-cli restore <snapshot> client.log <file>` reads it back, which the official client cannot |
| `group forget <group>` | Removes the group with all its snapshots. It asks first; `-yes` answers for a script |
| `group move <group> -target-ns <ns>` | Moves the group to another namespace (`-merge-group` decides about a group of the same name there) |
| `prune <group>` | Removes the snapshots the keep rules do not keep: `-keep-last`, `-keep-hourly`, `-keep-daily`, `-keep-weekly`, `-keep-monthly`, `-keep-yearly`. `-dry-run` shows what would go and removes nothing; `-quiet` shows only what goes. Protected snapshots stay. A prune with no keep rule is refused rather than removing everything |
| `garbage-collect` | Starts garbage collection on the datastore and shows its log until it ends |
| `change-owner <group> <new-owner>` | Gives the group another owner (a user or an API token) |
| `namespace list [ns]`, `namespace create <ns>`, `namespace delete <ns>`, `namespace move <ns> -target-ns <ns>` | Namespaces; `delete` removes an empty one, or with `-delete-groups` everything in it |
| `status` | The datastore's size, use and free space |
| `task list`, `task log <upid>`, `task stop <upid>` | This login's server tasks (`-all` for ended ones too); `log` follows a task until it ends |

Each needs the right on PBS that the web interface needs for the same thing: removing, pruning and protecting snapshots of a group the token owns need `Datastore.Backup` there, garbage collection, namespaces and other owners' groups need `Datastore.Modify`. A refusal is printed with PBS's own message and ends with exit code 1. Commands that start a server task (garbage collection, moves) show its log, or with `-output-format json` print only its task ID.

```bash
# Keep the last 7 daily and 4 weekly snapshots of a group
salvanza-cli prune host/web1 -keep-daily 7 -keep-weekly 4 -dry-run
salvanza-cli prune host/web1 -keep-daily 7 -keep-weekly 4
# Keep a snapshot for good, with a note
salvanza-cli snapshot protected update host/web1/2026-12-01T02:00:00Z true
salvanza-cli snapshot notes update host/web1/2026-12-01T02:00:00Z "Before the upgrade to 2.1"
```

The app shows notes and protection in its restore list; these commands also set them.

## 14. Keys and the master key

`salvanza-cli key` makes and manages keys in the official client's formats: a key or master key made by either program works with the other.

| Command | Does |
|---|---|
| `key create [path]` | Makes a new key. `-kdf scrypt` (the default) or `pbkdf2` protects it with a passphrase, asked for twice; `-kdf none` stores it as it is. `-hint` stores a hint for the passphrase. Without a path it becomes the default key, `~/.config/proxmox-backup/encryption-key.json` |
| `key change-passphrase [path]` | Changes the passphrase, or with `-kdf` the protection; the key and its fingerprint stay, so existing backups still restore |
| `key show [path]` | Prints the kdf, the dates, the fingerprint and the hint; no passphrase needed |
| `key create-master-key` | Makes an RSA 4096 master key pair in the current folder: `master-public.pem` for the computers, and `master-private.pem`, protected by a password, to keep safe elsewhere. The password needs 12 or more characters, or at least 10 mixing uppercase and lowercase letters, numbers and symbols; a master private key made before with a shorter one still opens |
| `key import-master-pubkey <file>` | Makes a master public key the default one (`~/.config/proxmox-backup/master-public.pem`) |
| `key show-master-pubkey [file]` | Prints its modulus, exponent and length |
| `key import-with-master-key [path] -master-keyfile <private> -encrypted-keyfile <copy>` | Recovers a key from a snapshot's copy of it; `-kdf` and `-hint` as for `create` |

A key's passphrase is asked for on the terminal. For scripts, where the official client needs a terminal, it can also come from `PBS_ENCRYPTION_PASSWORD`, a new one (`change-passphrase`, `import-with-master-key`) from `PBS_NEW_ENCRYPTION_PASSWORD`, and the master key's password from `PBS_MASTER_KEY_PASSWORD`, each also in the `_FD`, `_FILE` and `_CMD` forms ([section 2](#2-connecting-to-pbs)).

**Recovering a lost key.** Give the backups the master public key:

```bash
salvanza-cli backup-folder -backupdir /home -keyfile /root/pbs.key -master-pubkey-file /root/master-public.pem
```

Each snapshot then also holds `rsa-encrypted.key.blob`, the key encrypted with the master key (the official client's `--master-pubkey-file` does the same). If the key is lost, on any computer with the master private key:

```bash
salvanza-cli restore host/laptop rsa-encrypted.key /tmp/encrypted.key
salvanza-cli key import-with-master-key /root/recovered.key -master-keyfile master-private.pem -encrypted-keyfile /tmp/encrypted.key
```

The copy restores without the key. The recovered key restores every snapshot made with it. A master private key made with OpenSSL (`openssl genpkey -algorithm RSA ... -aes-256-cbc`) is read too.

The app's Encryption tab and the text-mode window's Key tools do the same with the master key (create a pair, use a public key, recover a key from a snapshot's copy), sign-only backups and a new passphrase for a key that has one, through the same code ([GUI.md](GUI.md#encryption-tab), [TUI.md](TUI.md#6-servers-and-encryption-keys)). The keys they generate have no passphrase (the master private key they create is protected by one). The app also prints paper keys; the command line has no `key paperkey`.

## 15. The web interface

The background service can show the app's screens in a browser, over HTTPS, to the computer's administrators ([WEB.md](WEB.md)). It is off until it is turned on. `salvanza-cli webui` turns it on and off, as administrator (Windows, an elevated prompt) or root (`sudo`):

| Command | Does |
|---|---|
| `webui status` | Shows whether it is on, its port, where it listens, who may reach it (each range as first to last address and how many), the certificate, how people sign in, and whether it runs now with its address and certificate fingerprint; on Windows, with network access on, whether the service's Windows Firewall rule for the port is there, and a warning when the firewall would still keep other computers out (a group policy that ignores local rules, or all incoming connections blocked on the active network) |
| `webui on` | Turns it on. `-network` listens on every address, so the computers `webui allow` lets in can reach it: with nothing else chosen, those on the same network; `-local` goes back to this computer only (127.0.0.1, the default). `-port` changes the port (18766). `-cert` and `-key` give your own certificate and key (PEM files); `-self-signed` goes back to the service's own. `-auth password` signs in with the web password instead of the computer's administrators, in an application container only (Docker, Podman, Kubernetes, a Windows container; it is refused elsewhere, an LXC, LXD, Proxmox or systemd-nspawn container included, as those have accounts of their own), `-auth system` goes back; `-auth directory` signs in with the accounts of Active Directory or an LDAP directory, set with `webui directory`. `-hosts name1,name2` lists other host names browsers use to reach it, such as a reverse proxy's (`-hosts=` removes them). Options not given keep the value set before. Putting it on the network prints the same warnings as `webui allow` for what the allow list then lets in |
| `webui off` | Turns it off; the other settings are kept |
| `webui password` | Sets the web password, asked for twice (at least 12 characters), or from `SALVANZA_WEBUI_PASSWORD` in its `_FILE`, `_FD` and `_CMD` forms. `-remove` removes it. The service keeps only its hash, so it must be running |
| `webui allow` | Who may reach it on the network; with nothing more, or `list`, shows it. This computer always may (in an application container on the network, loopback only when listed: [WEB.md](WEB.md#3-who-may-reach-it)). `add <range or address>...` adds ranges (`192.168.10.0/24`, `fd00::/64`) and single addresses, `tailscale` adding Tailscale's two ranges; `remove <...>` takes them away. Same network, the range each network card is set to (followed as the cards change), is on by default; `same-network off` turns it off and `on` back on. Container and virtual machine networks (`docker0`, `virbr0` and the like), Tailscale's own card, other tunnels and VPNs (`tun0`, `wg0`, OpenVPN, WireGuard), public card ranges and card ranges wider than /8 (IPv6 /32) are listed but not part of it. `card <name or range> off` leaves one card, or one of its ranges, out; `on` puts it back, or takes in a card or range off by default (a public or very wide range only by its range: for a real card, `on` with its name leaves its public ranges out and says how to take one in). With same network off, `card ... on` says that nothing is included until it is on again. `any on` allows every address (not recommended). `local` is this computer only, nothing else. Allowing more than is allowed now (this computer only when it is not on the network) prints a warning, the strongest for every address and for public and very wide ranges |
| `webui admins` | More groups whose members may sign in, besides root and sudo, wheel and admin (Linux), admin (macOS) or Administrators (Windows); with nothing more, shows them. Give the groups as they are named, each in quotes when it has a space: `"domain admins"` matches the group in any domain (sssd's `domain admins@corp.example`, winbind's `CORP\domain admins`), `"CORP\Domain Admins"` or `"domain admins@corp.example"` only in that one; capitals do not matter. The list given replaces the one before; `-clear` removes it. `-sudo on` (Linux) also lets in the accounts sudo allows to run every command, `-sudo off` not (the default) |
| `webui deny` | Addresses and ranges that may never reach it, whatever `webui allow` says (this computer's own addresses too, when listed): the deny list wins. With nothing more, or `list`, shows it; `add <range or address>...` and `remove <...>` change it, `clear` empties it |
| `webui never-block` | Addresses and ranges never blocked automatically after repeated incorrect passwords, such as a trusted reverse proxy that every browser comes through (this computer's own addresses never are); they are paused for 10 minutes after 3 incorrect passwords in a row instead. `list`, `add`, `remove` and `clear` as for `webui deny` |
| `webui blocks` | Shows the addresses blocked now after repeated incorrect passwords (when each block ends, and why), how long a new block lasts, and on Linux pam_faillock as the web sign-in finds it. `-minutes <n>` sets how long a block lasts (1 to 10080; 0 for the default: twice pam_faillock's unlock time where it is used, else 20 minutes). An address is blocked at 3 incorrect passwords in a row (for any account names), or, with pam_faillock, when a browser that has not signed in here before is stopped one attempt short of the account's lock after incorrect passwords from that address, only that one address, IPv6 too. A blocked address cannot open the sign-in page or sign in; a browser already signed in from it carries on ([WEB.md](WEB.md#6-incorrect-passwords-and-blocked-addresses)) |
| `webui unblock` | Lifts a block: `webui unblock 203.0.113.7`, a range (every block in it) or `all`. The access log records it. The service must be running |
| `webui directory` | The directory of `-auth directory`; with nothing more, shows it. `-url` the servers, commas between (`ldaps://dc1.corp.example`, or `ldap://` for StartTLS; plain text is never used), `-ca` a PEM file of the certificate authorities to trust (the system's by default), `-base` where accounts and groups are searched, `-group` the group whose members may sign in (its name or DN; nested groups count on Active Directory), and either `-user`, the form an account is bound with (`{user}@corp.example`, `uid={user},ou=people,dc=corp,dc=example`), or `-bind-dn` with `-bind-password-file`, an account that may search for the others. `-clear` removes it |

With the service running, the change applies at once: the service restarts its web interface, and a browser signed in to it has to sign in again. With the service stopped, the setting is saved in the service's settings and used when it starts.

```bash
sudo salvanza-cli webui on                 # this computer only: https://localhost:18766/
sudo salvanza-cli webui on -network        # the network: the computers on this computer's own networks
sudo salvanza-cli webui allow card eth1 off      # but not those on eth1
salvanza-cli webui allow card "Ethernet 2" off   # Windows, elevated: a name with a space, quoted
sudo salvanza-cli webui allow add tailscale      # and Tailscale
sudo salvanza-cli webui status
sudo salvanza-cli webui deny add 203.0.113.0/24  # never these, whatever else is allowed
sudo salvanza-cli webui blocks                   # addresses blocked after incorrect passwords
sudo salvanza-cli webui unblock 192.168.0.66     # lift one
sudo salvanza-cli webui admins "CORP\Salvanza Admins"   # a directory group, with its domain
sudo salvanza-cli webui off
```

In a NAS or other application container on an Active Directory network:

```bash
salvanza-cli webui directory -url ldaps://dc1.corp.example -ca /config/corp-ca.pem \
  -user "{user}@corp.example" -base "DC=corp,DC=example" -group "Salvanza Admins"
salvanza-cli webui on -network -auth directory
```

On Linux, directory accounts (sssd or winbind) sign in through PAM with the computer's own setting, `-auth system`; with sssd, map the `salvanza` service in its group policy settings first ([WEB.md](WEB.md#5-signing-in)).

The Windows installer has the same choice ([WEB.md](WEB.md#2-turning-it-on)). On Linux and macOS the packages ask nothing: use this command. On Windows the service opens the port in Windows Firewall itself while the web interface is on the network, and closes it again; elsewhere open it yourself if a firewall runs, such as `sudo ufw allow 18766/tcp` or `sudo firewall-cmd --permanent --add-port=18766/tcp` with `sudo firewall-cmd --reload` (macOS asks when the application firewall is on). In a container the environment decides (`SALVANZA_WEBUI=on`, `SALVANZA_WEBUI_ALLOW` and the others in [WEB.md](WEB.md#2-turning-it-on)), over what is set here. To reach the web interface from outside, use WireGuard or Tailscale rather than port forwarding or a DMZ.

## 16. Debug logging and reporting a problem

### The background service's debug logging

```
salvanza-cli debug status
salvanza-cli debug on [-for 1d|7d|30d|forever]
salvanza-cli debug off
```

`debug on` writes detail for a problem report to the background service's debug log (`debug-service.log` in its log folder, kept a week after its last line, at most 50 MB of per-file lines a run); `-for` says how long it stays on (7 days when left out; any number of days such as `3d`, a time such as `2h`, or `forever` for until it is turned off). It turns itself off at that time, and the service's log says so. `debug off` turns it off, and `debug status` says whether it is on and until when. Run them as administrator (an elevated prompt on Windows) or root: with the service running the change goes through it and applies at once, and with it stopped the setting is written into its `config.json` (its owner and permissions kept) and used when it starts. If the service runs but does not answer, the file is left alone: restart the service and try again. `-token-file` names the service's token file when it is not in the usual place. It is the same setting as the app's Preferences, Message Log, Debug logging and the text-mode window's Backup options page ([GUI.md](GUI.md#debug-logging) says what the lines hold). In a container, `SALVANZA_DEBUG=1` in the service's environment keeps it on whatever the setting says.

### -debug on backup-folder, backup-disk and restore

`-debug` is for a run from the command line. It does what `-verbose` does (the protocol's trace on standard error) and adds lines starting `DEBUG:` on standard error; standard output is the same as without it, so a script that reads it is not upset:

* all three: the program's version, the operating system, kernel and architecture, whether it runs in a container, the Synology DSM or QNAP QTS version, the time zone and locale, and the run's options;
* `backup-folder`: the file system of each folder, each file backed up (read, or reused unchanged from the previous snapshot), each file or folder left out and why, and how long each stage took with the chunk counts;
* `backup-disk`: how long the backup took, with its chunk counts;
* `restore`: the target's file system and each restored file and folder: its mode, owner, time, the names of its extended attributes (not their values), ACL and attributes, and what was not put back.

Passwords, API token secrets, tickets and keys are never shown, with or without `-debug`. To keep it in a file: `salvanza-cli backup-folder ... -debug 2> debug.txt`.

### Reporting a problem

1. Turn debug logging on for a day: `salvanza-cli debug on -for 1d` (or in the app or the text-mode window).
2. Make the problem happen again, or wait for the scheduled run.
3. Save the logs: Save logs for a bug report in the app (Preferences, Message Log, or View Full Logs), or Save logs on the text-mode window's Settings file page. The zip has the logs and a `debug-info.txt` with the system, the settings and the Backup Sets, without passwords, tokens, keys, e-mail addresses or the commands a set runs (the service adds its settings and its debug log only for a program connected to it as administrator; for anyone else its part has the other logs and the system alone). For a run from the command line, attach its output with `-debug` instead.
4. Look through it before posting it in public: the logs name your folders, files, servers and datastores. Attach it to the issue with what you did, what you expected and what happened.
5. `salvanza-cli debug off`, or let it turn itself off.
