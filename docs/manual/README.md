# User manuals

These manuals apply to version 2.1 of Salvanza for Proxmox Backup Server, formerly Proxmox Backup Client ([salvanza.org](https://salvanza.org/), source and releases on [GitHub](https://github.com/salvanza/salvanza_client); see the [changelog](../../CHANGELOG.md)). The Linux packages install them in `/usr/share/doc/salvanza/manual/`.

Salvanza backs up Windows and Linux computers to a Proxmox Backup Server (PBS). It backs up folders as browsable file archives and whole disks as bootable images, at set times, when something happens on the computer, when the backup server can be reached, or on demand, with optional client-side encryption. Folder backups can use change detection, so a repeat backup of a large, mostly unchanged folder reads and sends only what changed: on a 480.9 GB share of 761,866 files, the first run took 4 h 17 min and each later run about 10 minutes. Restores range from a single file, through the app, the text window or the command line (from folder and machine backups alike), to a whole machine onto bare metal, through a bootable Clonezilla-based ISO. Undelete and Roll back bring back what went missing from a Backup Set's folders, or put the folders back as they were at a chosen backup.

| Manual | For | Covers |
|---|---|---|
| [GUI.md](GUI.md) | Anyone using the graphical client on Windows or Linux | Install (Windows MSI; Linux .deb, .rpm, Arch package or `.tar.gz` archive), PBS servers and encryption keys (master key, sign-only backups, new passphrase), one-off backups, Backup Sets and their triggers (set times, computer events, the server coming into reach), what a Linux folder backup walks, several backups at once, incremental (change detection) backups, the progress card with Pause and Resume, restore with every restore option (also single files from machine backups, and owners mapped to other numbers), Undelete, Roll back (also from the command line), managing the backups on a server (Manage), Reports, logs, Preferences, the background service on Windows and Linux (also from the command line), troubleshooting |
| [TUI.md](TUI.md) | Servers and SSH sessions, or anyone who prefers a terminal | `salvanza-cli tui`, the app in a terminal: Backup Sets for folders and whole disks, one-off backups, Restore with every restore option, Undelete and Roll back, servers and encryption keys (key tools, master key, sign-only), managing the backups on a server (Manage), network shares, preferences, settings export and import, every key, and what it does not do |
| [WEB.md](WEB.md) | Looking after a computer without a desktop (a server, a NAS, a container) from a browser on another one | The background service's web interface: where it runs (Windows, Linux, macOS and application containers), turning it on, who may reach it, host names and certificates, signing in (each system's accounts, Active Directory and LDAP, more administrator groups, a container's web password or directory), incorrect passwords and blocked addresses, sessions and the access log, what asks for the password again, what the page greys out, troubleshooting; the screens themselves are those of GUI.md |
| [CLI.md](CLI.md) | Scripting, servers without a desktop, scheduled tasks | `salvanza-cli` and its commands `backup-folder`, `backup-disk` and `attach-nbd` (and their earlier names), and the official client's `restore`, listing, snapshot and group management, prune, namespace, task and `key` commands: every flag, config files, environment variables, encryption and the master key, email reports, exit codes, Task Scheduler and cron |
| [DOCKER.md](DOCKER.md) | A NAS (Synology, QNAP) or any Docker host | The Docker image: the background service in a container, managed with the text window (through docker exec, or in a web browser behind a login); the compose file, Container Manager and Container Station steps, restores into a mounted folder, NAS snapshots for consistent backups, what a backup keeps, one-shot runs from the NAS's scheduler |
| [BMR.md](BMR.md) | Recovering a machine whose disk or system is gone | Making the boot media, the automated restore, restoring onto a smaller disk, the manual pbs-nbd entry, restoring `vm` snapshots onto Proxmox VE, different hardware, troubleshooting, backing up a whole computer from the ISO (for Windows XP and others that cannot run the client), server details on a USB stick, the 32-bit ISO |

For a quick decision on which restore to use, see [Restore scenarios](../RESTORE_GUIDE.md). For the systems each part runs on and how far each is tested, see [Supported systems](../COMPATIBILITY.md).

## Why use this client

The official `proxmox-backup-client` is a command-line tool for Linux. This client works with the same server and the same backup formats, and adds:

* **Windows.** There is no official client for Windows. Here there are a command line tool and an app, folder backups through VSS snapshots, and live whole-disk backups.
* **An app for Windows and Linux**: Backup Sets that run at set times, when the computer starts, wakes, is signed in to or left idle, or when their server can be reached, run by a background service so nobody needs to be signed in, Restore with search, Undelete and Roll back, Reports and e-mail.
* **Whole machines**: bootable disk images, single files back from them, and a guided bare-metal restore ISO, onto the same computer, new hardware or a Proxmox VE virtual machine.
* **Windows file details kept**: NTFS permissions, attributes, alternate data streams, extended attributes and creation times are recorded with each folder backup, and this client's Restore puts them back.
* **No lock-in**: see the next section.

## Compatible with the official Proxmox client, in both directions

This client and the official `proxmox-backup-client` read each other's backups (verified with `proxmox-backup-client` 3.4.9 and PBS 4.2):

* Legacy, Data and Metadata snapshots made by this client (on Windows or Linux) restore byte-identically with the official client, and PBS's own file browser opens them.
* Legacy, Data and Metadata snapshots made by the official client restore byte-identically with this client.
* Both use the same split archive format (pxar version 2), the same change-detection modes and the same encryption key file format.

So you are not locked in: every backup made with this client can be restored with Proxmox's own tools, and anything the official client makes can be restored with this one.

Two extras ride alongside the standard archives in a folder snapshot, and the official client restores the files as normal without them: `.proxmox_backup_client_meta.json` (the original path), restored as an ordinary file, and `proxmox-client-acls.json.gz.blob`, the permissions and other file details (on Windows the NTFS permissions, attributes, creation times, alternate data streams and extended attributes; on Linux the extended attributes and POSIX ACLs), which only this client's Restore puts back. On Linux the official client keeps extended attributes, ACLs, file capabilities, file attributes, hard links and special files inside the archive itself; from version 2.1 this client writes and reads them the same way, so they carry between the two clients in both directions ([CLI.md, Permissions, attributes and dates](CLI.md#permissions-attributes-and-dates)). The extended attributes of macOS, and the extended attributes and POSIX ACLs of FreeBSD, NetBSD, Solaris and illumos, go in the archive too.
