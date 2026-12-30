#!/bin/sh
# Entry point of the Salvanza image (packaging/docker, docs/manual/DOCKER.md).
#
#   serve (default)  the background service (Backup Sets, timetables,
#                    restores); with UI_PASSWORD or UI_PASSWORD_FILE set, the
#                    text window in a web browser too, on port UI_PORT (7681),
#                    on every interface or only on UI_INTERFACE (lo, say)
#   tui              the text window in this terminal (docker exec is simpler:
#                    docker exec -it salvanza salvanza-cli tui)
#   demo             the text window with invented data, no service needed
#   <anything else>  passed to salvanza-cli as is (backup-folder, restore...)
#
# The web window can do anything the service can, as root: it starts only
# with a password, and the login is kept out of the container log.
set -eu

log() { printf '%s [salvanza] %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*" >&2; }

SVC=/usr/libexec/salvanza/salvanza-svc

serve() {
	# Backup Sets without a backup ID use SALVANZA_BACKUP_ID, else the
	# hostname: one Docker picked would change with every new container.
	# Spaces around it are dropped, as the service does, so spaces alone
	# count as unset. PBS takes only its own form of ID: a wrong one is
	# refused here, at once, rather than by every backup.
	id=$(printf '%s' "${SALVANZA_BACKUP_ID:-}" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')
	if [ -n "$id" ]; then
		nl='
'
		case $id in *"$nl"*) id_ok= ;; *) id_ok=1 ;; esac
		if [ -z "$id_ok" ] || ! printf '%s' "$id" | grep -qx '[A-Za-z0-9_][A-Za-z0-9._-]*'; then
			log "SALVANZA_BACKUP_ID='$id' is not a backup ID PBS accepts: use letters, digits, '_', '.' and '-' only (no spaces or '/'), not starting with '.' or '-'"
			exit 1
		fi
	elif hostname | grep -qx '[0-9a-f]\{12\}'; then
		log "warning: the hostname $(hostname) looks like one Docker picked at random; set SALVANZA_BACKUP_ID (or hostname:) so the backups keep the same backup group when the container is recreated"
	fi
	if [ -n "${UI_PASSWORD_FILE:-}" ]; then
		[ -r "$UI_PASSWORD_FILE" ] || { log "cannot read UI_PASSWORD_FILE=$UI_PASSWORD_FILE"; exit 1; }
		UI_PASSWORD=$(cat "$UI_PASSWORD_FILE")
	fi
	if [ -z "${UI_PASSWORD:-}" ]; then
		# The service alone: it takes the stop signal itself.
		exec "$SVC"
	fi
	user=${UI_USER:-admin} port=${UI_PORT:-7681}

	"$SVC" &
	svc=$! ui=
	# docker stop: the service gets its own shutdown, so a running backup
	# ends cleanly, also while the window below is still starting.
	trap 'kill -TERM ${ui:+"$ui"} "$svc" 2>/dev/null; wait "$svc" 2>/dev/null; exit 0' TERM INT
	# The service writes its API token when it starts; the window needs it.
	i=0
	while [ ! -s /var/lib/salvanza/api-token ] && [ $i -lt 30 ]; do
		kill -0 "$svc" 2>/dev/null || { log "the service stopped while starting"; exit 1; }
		sleep 1; i=$((i + 1))
	done

	log "web text window on port $port${UI_INTERFACE:+ of $UI_INTERFACE only} (user '$user')"
	# -W: the browser may type (ttyd is read-only otherwise). Each browser
	# tab gets its own text window; closing it leaves the backups running.
	# -d 3: errors and warnings only: ttyd's notices print the login
	# (base64) into the container log, which the NAS shows.
	# -i: one interface only; lo keeps it to the NAS itself (host networking),
	# for the NAS's reverse proxy to serve over HTTPS.
	# ttyd takes the login only on its command line, so the NAS's process
	# list shows it to its administrators: see DOCKER.md.
	TERM=xterm-256color COLORTERM=truecolor \
	ttyd -W -d 3 -p "$port" ${UI_INTERFACE:+-i "$UI_INTERFACE"} -c "$user:$UI_PASSWORD" \
		-t titleFixed=Salvanza -t disableLeaveAlert=true \
		salvanza-cli tui &
	ui=$!
	unset UI_PASSWORD

	# If either one dies, the container stops (and restarts).
	while kill -0 "$svc" 2>/dev/null && kill -0 "$ui" 2>/dev/null; do
		sleep 5 & wait $!
	done
	if kill -0 "$svc" 2>/dev/null; then log "the web window exited"; else log "the service exited"; fi
	kill -TERM "$ui" "$svc" 2>/dev/null || true
	wait 2>/dev/null || true
	exit 1
}

case "${1:-serve}" in
	serve) serve ;;
	tui) shift; exec salvanza-cli tui "$@" ;;
	demo) shift; exec salvanza-cli tui -demo "$@" ;;
	*) exec salvanza-cli "$@" ;;
esac
