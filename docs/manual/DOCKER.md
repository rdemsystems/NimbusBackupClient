# Salvanza in Docker (Synology, QNAP and other NAS)

The Salvanza image runs the background service in a container, so a NAS can back
its shares up to a Proxmox Backup Server (PBS) with no desktop and nothing installed on
the NAS itself. The service runs the Backup Sets on their own timetables and
triggers, and you manage it from a web browser, with the app's own screens
([section 2](#2-set-it-up-in-the-web-page)), or with the text window, which
is the whole app in a terminal ([TUI.md](TUI.md)):

```sh
docker exec -it salvanza salvanza-cli tui
```

The text window can be shown in a web browser too ([section 4](#4-the-text-window-in-a-web-browser)).

The image is `ghcr.io/salvanza/salvanza`, for `linux/amd64` (NAS with an Intel
or AMD processor, such as the Synology Plus models) and `linux/arm64` (NAS with a
64-bit ARM processor). 32-bit ARM NAS are not covered yet.

## Contents

1. [Start it](#1-start-it)
2. [Set it up in the web page](#2-set-it-up-in-the-web-page)
3. [Set it up with the text window](#3-set-it-up-with-the-text-window)
4. [The text window in a web browser](#4-the-text-window-in-a-web-browser)
5. [Synology: Container Manager](#5-synology-container-manager)
6. [QNAP: Container Station](#6-qnap-container-station)
7. [Restore](#7-restore)
8. [Consistent backups: snapshots](#8-consistent-backups-snapshots)
9. [What a backup keeps](#9-what-a-backup-keeps)
10. [One backup and exit (the NAS's own scheduler)](#10-one-backup-and-exit-the-nass-own-scheduler)
11. [Update, logs, and what it does not do](#11-update-logs-and-what-it-does-not-do)

## 1. Start it

Save [`docker-compose.yml`](../../packaging/docker/docker-compose.yml) in a folder
of its own (for example `/volume1/docker/salvanza`), change the lines marked
`CHANGE`, then:

```sh
docker compose up -d
```

What to change:

* **`SALVANZA_BACKUP_ID`**: the name your backups get on the PBS (the
  backup ID of every Backup Set that leaves its own empty, as a computer's
  name would be). Letters, digits, `_`, `.` and `-` only, as PBS requires:
  the container does not start with another one, and says why in its log.
  Keep it the same when you recreate the container.
* **`network_mode: host`** (keep it): the container uses the NAS's own
  network and name. The web page then sees each browser's real address,
  which its sign-in limits and blocks go by ([section 2](#2-set-it-up-in-the-web-page)).
  The ports 18765 (the service's API, on the NAS's loopback only, behind
  its token), 18766 (the web page) and 7681 (the text window in a browser)
  must be free on the NAS. On a bridge network instead, set `hostname:` or
  `SALVANZA_BACKUP_ID`: Docker gives every new container a random name, so
  each update would start a new backup group (the container log and the
  text window warn about it).
* **`TZ`**: the NAS's time zone. The timetables follow it.
* **The data volume**: what to back up, read-only, at the same path as on
  the NAS (`/volume1` on Synology, `/share/CACHEDEV1_DATA` on QNAP), so the
  folders in a Backup Set read like the NAS's own.
* **The restore volume**: the only folder the container may write to, apart
  from its own settings and logs.
* **The web page** (optional, uncomment it): see [section 2](#2-set-it-up-in-the-web-page).

Keep `./config` and `./logs`: the settings, Backup Sets and keys are in
`./config` (root's alone). Without it, a new container starts from nothing.
**Export the encryption key** (text window, screen 5 Servers) and keep it
somewhere else than on the NAS: without it, encrypted backups cannot be read.

## 2. Set it up in the web page

The background service serves the app's own screens over HTTPS, at
`https://<nas>:18766`: Backup Sets and their runs, Restore, Undelete and
Roll back, Reports, servers and Preferences ([WEB.md](WEB.md)). In a
container you sign in as `admin` with a web password of its own, as the
container cannot check the NAS's accounts.

1. Next to the compose file, a file `web-password` with the password alone,
   12 characters or more, readable by root only (`chmod 600 web-password`).
2. In the compose file, uncomment the four `SALVANZA_WEBUI` lines and the
   `web-password` volume, then `docker compose up -d`.
3. Open `https://<nas>:18766`. The service makes its own certificate, so the
   browser warns: compare the fingerprint it shows with the one from
   `docker exec salvanza salvanza-cli webui status` before going on.
4. Sign in as `admin`, then set it up as in the app ([GUI.md](GUI.md)): the
   server and its key, then a Backup Set for the NAS folders
   (`/volume1/photos`). As in the text window, a new set starts with its
   snapshot option off ([section 8](#8-consistent-backups-snapshots)).

The password is set from the file on the first start, when none is set yet,
and the service keeps only a hash of it. Change it later in the text window
(Preferences) or with `docker exec -it salvanza salvanza-cli webui password`.

What else to know:

* **Who may reach it**: the NAS's own network, by default. Add ranges with
  `SALVANZA_WEBUI_ALLOW` (`tailscale`, say). With a bridge network instead of
  `network_mode: host`, every browser can seem to come from Docker's
  gateway, which the service refuses unless it is listed, and then three
  typing mistakes would block everyone: keep host networking.
* **Incorrect passwords**: the third for one account locks it on the page
  for 10 minutes, and three from one address block that address for 20.
  One session at a time; every sign-in and change goes to the access log
  ([WEB.md, sections 6 and 7](WEB.md#6-incorrect-passwords-and-blocked-addresses)).
* **Behind the NAS's reverse proxy**: add its host name with
  `SALVANZA_WEBUI_HOSTS`, and its address to the never-block list
  (`salvanza-cli webui never-block`).
* **Your own accounts**: with an Active Directory or LDAP server,
  `SALVANZA_WEBUI_AUTH: directory` lets the members of one group sign in with
  their own accounts instead ([WEB.md, section 5](WEB.md#5-signing-in)).
* **Greyed out**: the web interface's own settings (who may reach it, its
  password) cannot be changed from the page: use the text window or
  `salvanza-cli webui` ([WEB.md, section 10](WEB.md#10-what-the-page-greys-out-and-why)).

## 3. Set it up with the text window

```sh
docker exec -it salvanza salvanza-cli tui
```

Then, as on any computer ([TUI.md](TUI.md)):

1. **Servers** (screen 5): add the PBS, check its certificate fingerprint,
   and make or import an encryption key ([TUI.md, section 6](TUI.md#6-servers-and-encryption-keys)).
2. **Backup Sets** (screen 2): a folder set with the NAS folders
   (`/volume1/photos`), a timetable, and the server. In the container, a new
   set starts with its snapshot option ("Use VSS snapshot") off: there is
   no snapshot module, and the NAS's own snapshots do that job
   ([section 8](#8-consistent-backups-snapshots)). A set with it on (one
   imported from another computer, say) fails and says so.
3. `r` runs a set now; the Dashboard (screen 1) shows its progress.

`q` leaves the text window. The service keeps running in the container.

The server, its key and the Backup Sets cannot be given through
environment variables or `_FILE` secrets yet: set them up in the web page or
the text window. They are kept in `./config`, so this is done once.

Over SSH: `sudo docker exec -it salvanza salvanza-cli tui` (on Synology,
enable SSH in Control Panel, Terminal & SNMP).

## 4. The text window in a web browser

With a password, the container also serves the text window to a web browser
(ttyd), at `http://<nas>:7681`, behind a login: no SSH needed. Each browser tab
gets its own window, and closing it leaves the backups running.

1. Next to the compose file, a file `ui-password` with the password alone,
   readable by root only (`chmod 600 ui-password`).
2. In the compose file, uncomment `UI_USER`, `UI_PASSWORD_FILE` and the
   `ui-password` volume.
3. `docker compose up -d`, then open `http://<nas>:7681` and sign in.

The window can do anything the service can, as root: change the Backup Sets,
restore over files, export the keys. Unlike the web page
([section 2](#2-set-it-up-in-the-web-page)), it is plain HTTP, on every
interface of the NAS (host networking), with no limit on incorrect
passwords. So:

* Keep port 7681 off the internet, and use a long password.
* For HTTPS, add `UI_INTERFACE: lo`: the window then answers only on the
  NAS itself, and the NAS's reverse proxy serves it over HTTPS (Synology:
  Control Panel, Login Portal, Advanced, Reverse Proxy, destination
  `http://localhost:7681`, with the WebSocket headers; QNAP: its Reverse
  Proxy, QTS 5.1 and later).
* ttyd takes the login only on its command line, so the NAS's process list
  shows it to anyone who can list the NAS's processes (its administrators,
  over SSH). Use a password of its own, not one used elsewhere.

The login never goes to the container log. `UI_PASSWORD` works too, but the
NAS then shows the password in the container's settings.

Without a password, there is no web window and the port stays closed.

## 5. Synology: Container Manager

DSM 7.2 and later, with Container Manager installed from the Package Center.

1. In File Station, make the folder `docker/salvanza` (for its settings).
   Make the restore folder a shared folder (Control Panel, Shared Folder,
   **Create**, named `salvanza-restore` as in the compose file), or a folder
   inside one in File Station. Not with `mkdir` over SSH, nor left for Docker
   to make: such a folder is in Linux mode, and the files restored into it
   cannot get their Synology permissions back ([section 9](#9-what-a-backup-keeps)).
2. Container Manager, **Project**, **Create**: name `salvanza`, path
   `/docker/salvanza`, source **Create docker-compose.yml**, and paste the
   file, with your changes.
3. **Next**, **Done**: the project starts.
4. Set it up in the web page ([section 2](#2-set-it-up-in-the-web-page)) or
   over SSH ([section 3](#3-set-it-up-with-the-text-window)). Container
   Manager's own terminal (container, **Terminal**, **Create**, command
   `salvanza-cli tui`) works too.

## 6. QNAP: Container Station

Container Station 3 (QTS 5, QuTS hero 5).

1. Make the settings and restore folders in File Station.
2. Container Station, **Applications**, **Create**: name `salvanza`, and
   paste the compose file, with `/share/CACHEDEV1_DATA` (or your volume) as
   the data path.
3. **Create**: the application starts.
4. Set it up in the web page ([section 2](#2-set-it-up-in-the-web-page)) or
   over SSH ([section 3](#3-set-it-up-with-the-text-window)).

## 7. Restore

Restore from the web page (Restore, Undelete or Roll back, [WEB.md](WEB.md))
or the text window (screen Restore, [TUI.md](TUI.md#5-restore)), into
`/restore` in the container, which is the restore folder on the NAS.
Then move the files where they belong with File Station.

The service runs as root in the container, so a restore puts back the
files' owners and permissions as they were backed up ("Restore owners", on
by default), with the same user and group numbers as on the NAS. With it
off, the files belong to root: change their owner in File Station, or
with `chown` over SSH.

The data volume is read-only, so a restore cannot overwrite the shares
by mistake. To restore in place, mount the share read-write, for the time of
the restore.

The Salvanza app on another computer, the official `proxmox-backup-client`
and PBS's own file browser read the same backups.

## 8. Consistent backups: snapshots

A backup reads the files while the NAS goes on using them. For a copy of
one moment, back up a snapshot the NAS has taken:

* **Synology** (Btrfs volumes, Snapshot Replication): make the snapshots
  visible (shared folder, Snapshot Replication, **Make snapshot visible**),
  then back up `/volume1/photos/#snapshot/<the snapshot>`, or mount the
  `#snapshot` folder instead of the share.
* **QNAP QuTS hero** (ZFS): the same, from the snapshot folder that
  Snapshot Manager shows.

The image does not take snapshots itself.

## 9. What a backup keeps

A Linux folder backup: the file contents, Linux permissions, owners and
groups, times, extended attributes and POSIX ACLs ([CLI.md, Permissions,
attributes and dates](CLI.md#permissions-attributes-and-dates)).

On a Synology NAS with an x86_64 processor, a shared folder's Synology
permissions (the Windows-style ACLs set in DSM or from Windows on an SMB
share) are kept as well, and a restore onto a Synology volume puts them back,
inherited ones included ([CLI.md, section 12](CLI.md#12-restore-and-the-listings)).
Restore into a shared folder or a folder made in one with File Station, as
`/restore` is here ([section 5](#5-synology-container-manager)): a restored
file that only inherited then takes its permissions from the folder it lands
in. In a folder in Linux mode (made with `mkdir` over SSH, or by Docker when
the folder to mount was missing), such files are left closed (mode 000) and
the restore lists them. On
models with an ARM processor the backup keeps the ACLs, but a restore cannot
put them back yet: set them again in DSM.

## 10. One backup and exit (the NAS's own scheduler)

To run the NAS's scheduler (DSM Task Scheduler, QTS cron) rather than the
service, run the command line once and let it exit:

```sh
docker run --rm --hostname my-nas \
  -v /volume1/photos:/volume1/photos:ro \
  -v /volume1/docker/salvanza/secrets:/secrets:ro \
  --entrypoint salvanza-cli ghcr.io/salvanza/salvanza:latest \
  backup-folder -config /secrets/config.json -backupdir /volume1/photos -novss
```

`config.json` holds the server, its fingerprint and the API token secret
(readable by root only). The flags, the config file and the exit codes are those of [CLI.md](CLI.md). The task
fails when the backup does, so the NAS reports it.

## 11. Update, logs, and what it does not do

* **Update**: `docker compose pull && docker compose up -d` (Synology: project,
  **Action**, **Build**). The settings stay in `./config`.
* **Tags**: `latest` is the newest release, `2.2.0` (say) a given one, and
  `develop` the development branch, built at each change, to try a fix
  before its release. `latest` and `develop` move: with a version in the
  compose file, an update happens only when you change it.
* **Health**: the container checks every minute that the service answers
  (`salvanza-cli tui -check`). Container Manager and Container Station show
  it as unhealthy when it does not.
* **Logs**: `docker logs salvanza`, the files in `./logs`, and the text
  window's Reports.
* **Not in the image**: whole-disk backups and the NAS's own system (use
  Hyper Backup or HBS for DSM and QTS settings), sleeping or shutting the NAS down after a
  backup, and the desktop app. The app runs on Windows and Linux computers
  ([GUI.md](GUI.md)) and reads the same backups.
