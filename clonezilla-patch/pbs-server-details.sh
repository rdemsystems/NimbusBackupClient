#!/bin/bash
# pbs-server-details.sh - the server details file on a USB stick, for the
# recovery ISO's two wizards (ocs-pbs-bare-metal-restore and
# ocs-pbs-full-computer-backup), which source this file.
#
# The file, salvanza-server.json in the top folder of a stick (or any disk),
# holds the backup server's address, the user name, the datastore (with its
# namespace), the server's certificate fingerprint and, when the person
# chooses, the password. It is read and written by salvanza-cli
# server-details, which protects it with a password (scrypt, AES-256-GCM)
# unless the person chooses not to. The values pass through the environment,
# never as arguments, which ps shows to everyone.
#
# The stick can be the one the ISO started from when that is a Ventoy stick:
# its data partition holds the ISO, which Ventoy hands to Linux through a
# device-mapper device that keeps the stick's partition from being mounted.
# The partition is then reached through a loop device over the same sectors
# of the disk (sd_mount). A stick made with dd (the ISO itself) has no room
# for a file and is not offered.
#
# Needs from the wizard: dia, box_hw, menu_hw, yes_no_labels, DIA_TMP, TITLE,
# $msg_nchc_free_software_labs, and VENTOY_DISKS when it found them.
# Sets SD_SERVER, SD_USER, SD_DSNS, SD_FP, SD_PASS (each empty when not
# loaded) and SD_FROM_DISK (the disk the file was read from).

SALVANZA_CLI="${SALVANZA_CLI:-/usr/local/sbin/salvanza-cli}"
SD_NAME="salvanza-server.json"
SD_MNT="/run/pbs-details"
SD_SERVER=""; SD_USER=""; SD_DSNS=""; SD_FP=""; SD_PASS=""; SD_FROM_DISK=""; SD_FROM_DEV=""

# sd_ventoy_disks: the disks Ventoy serves the ISO from (a device-mapper
# device named "ventoy" over them, or a VTOYEFI partition).
sd_ventoy_disks() {
  local dm s
  for dm in /sys/block/dm-*; do
    [ "$(cat "$dm/dm/name" 2>/dev/null)" = "ventoy" ] || continue
    for s in "$dm"/slaves/*; do
      [ -e "$s" ] || continue
      s="$(basename "$s")"
      if [ -f "/sys/class/block/$s/partition" ]; then
        echo "/dev/$(basename "$(dirname "$(readlink -f "/sys/class/block/$s")")")"
      else
        echo "/dev/$s"
      fi
    done
  done
  lsblk -nrpo NAME,PKNAME,LABEL 2>/dev/null | awk '$3=="VTOYEFI" && $2!=""{print $2}'
}

# sd_iso_disks: the disks the live system started from that are not Ventoy
# sticks: a stick written with the ISO itself, or a disc. Nothing is saved
# there (its small FAT start-up partition is part of the ISO).
sd_iso_disks() {
  local mm sys s v
  v=" $(sd_ventoy_disks | tr '\n' ' ') "
  for mm in $(findmnt -nro MAJ:MIN /run/live/medium 2>/dev/null); do
    sys="$(readlink -f "/sys/dev/block/$mm" 2>/dev/null)"
    [ -n "$sys" ] || continue
    [ -n "$(ls -A "$sys/slaves" 2>/dev/null)" ] && continue
    [ -f "$sys/partition" ] && sys="$(dirname "$sys")"
    s="/dev/$(basename "$sys")"
    case "$v" in *" $s "*) ;; *) echo "$s" ;; esac
  done
}

# sd_is_stick DISK: true for a USB disk or one that calls itself removable.
sd_is_stick() {
  local tran rm
  read -r tran rm <<<"$(lsblk -dno TRAN,RM "$1" 2>/dev/null)"
  [ "$tran" = usb ] || [ "$rm" = 1 ]
}

# sd_partitions [EXCLUDE_DISKS] [sticks]: the partitions (or whole disks
# with a file system on them) a details file can be on, one per line:
# "DEV FSTYPE SIZE DISK LABEL". Disks named in EXCLUDE_DISKS (" /dev/sda ")
# and the live system's own devices are left out. With "sticks", only USB or
# removable disks: a file is never saved onto the computer's own disks,
# which the restore may be about to overwrite.
sd_partitions() {
  local ex=" ${1:-} " only="${2:-}" name fs size type pk label
  # The label is read per device, not as the last column of this listing: a
  # whole disk with a file system and no partition table (a stick formatted
  # "superfloppy" style) has an empty PKNAME, and read would then take the
  # label as the PKNAME and show no label.
  while read -r name fs size type pk; do
    [ -n "$fs" ] || continue
    case "$fs" in vfat|exfat|ntfs|ext2|ext3|ext4|xfs|btrfs) ;; *) continue ;; esac
    case "$type" in part) ;; disk) pk="$name" ;; *) continue ;; esac
    label="$(lsblk -dno LABEL "$name" 2>/dev/null)"
    case "$pk" in /dev/nbd*|/dev/loop*|/dev/sr*|/dev/zram*|/dev/ram*|/dev/dm-*|"") continue ;; esac
    case "$ex" in *" $pk "*) continue ;; esac
    # Ventoy's own small start-up partition is Ventoy's, not the person's.
    [ "$label" = VTOYEFI ] && continue
    [ "$only" = sticks ] && ! sd_is_stick "$pk" && continue
    echo "$name $fs $size $pk ${label:-}"
  done < <(lsblk -lnpo NAME,FSTYPE,SIZE,TYPE,PKNAME 2>/dev/null)
}

# sd_mount DEV FSTYPE ro|rw: DEV mounted on SD_MNT. Returns 1 when it cannot
# be mounted.
#
# The data partition of a Ventoy stick the ISO started from is held by
# Ventoy's device-mapper device, so mounting it fails ("Can't open
# blockdev"), and so does a second device-mapper device over it (the disk is
# claimed). A loop device over the same sectors of the whole disk is not an
# exclusive claim: the partition is mounted through that (tested 29/11/2026
# with Ventoy 1.0.99, exFAT, read and write). The ISO file itself is never
# written.
SD_LOOP=""
sd_mount() {
  local dev="$1" fs="$2" mode="$3" opts disk start size lo_ro=""
  sd_umount
  mkdir -p "$SD_MNT"
  opts="$mode"
  [ "$mode" = ro ] && case "$fs" in
    ext2|ext3|ext4) opts=ro,noload ;;
    xfs) opts=ro,norecovery ;;
  esac
  mount -o "$opts" "$dev" "$SD_MNT" >/dev/null 2>&1 && return 0
  # Held by Ventoy: through a loop device of our own.
  [ -f "/sys/class/block/${dev#/dev/}/partition" ] || return 1
  disk="/dev/$(basename "$(dirname "$(readlink -f "/sys/class/block/${dev#/dev/}")")")"
  start="$(cat "/sys/class/block/${dev#/dev/}/start" 2>/dev/null)"
  size="$(cat "/sys/class/block/${dev#/dev/}/size" 2>/dev/null)"
  [ -n "$start" ] && [ -n "$size" ] || return 1
  [ "$mode" = ro ] && lo_ro="-r"
  SD_LOOP="$(losetup $lo_ro -f --show -o $((start * 512)) --sizelimit $((size * 512)) "$disk" 2>/dev/null)"
  [ -n "$SD_LOOP" ] || return 1
  mount -o "$opts" "$SD_LOOP" "$SD_MNT" >/dev/null 2>&1 && return 0
  losetup -d "$SD_LOOP" >/dev/null 2>&1
  SD_LOOP=""
  return 1
}
sd_umount() {
  sync
  umount "$SD_MNT" >/dev/null 2>&1 || umount -l "$SD_MNT" >/dev/null 2>&1
  if [ -n "$SD_LOOP" ]; then
    losetup -d "$SD_LOOP" >/dev/null 2>&1
    SD_LOOP=""
  fi
  return 0
}

# sd_find [EXCLUDE_DISKS]: the partitions holding a details file, each line
# "DEV FSTYPE SIZE DISK LABEL", in SD_FOUND. Each partition is mounted read
# only for a moment; nothing is written.
sd_find() {
  local dev fs size disk label
  SD_FOUND=()
  while read -r dev fs size disk label; do
    if sd_mount "$dev" "$fs" ro; then
      [ -f "$SD_MNT/$SD_NAME" ] && SD_FOUND+=("$dev $fs $size $disk $label")
      sd_umount
    fi
  done < <(sd_partitions "${1:-}")
}

# sd_label LINE: a found partition as the menus show it:
# "/dev/sdb1  exFAT 29.3G  VENTOY, the start-up stick".
sd_label() {
  local dev fs size disk label s
  read -r dev fs size disk label <<<"$1"
  case "$fs" in vfat) fs=FAT ;; exfat) fs=exFAT ;; ntfs) fs=NTFS ;; esac
  s="$dev  $fs $size${label:+  $label}"
  case " ${VENTOY_DISKS:-} $(sd_ventoy_disks | tr '\n' ' ') " in *" $disk "*) s+=", the start-up stick" ;; esac
  printf '%s' "$s"
}

# sd_read DEV FSTYPE: the file on DEV opened (asking for its password when it
# has one, three tries) into the SD_* values. Returns 1 when it was not read
# (the person chose to type the details in instead).
sd_read() {
  local dev="$1" fs="$2" kind tries=1 out rc t key val pw=""
  sd_mount "$dev" "$fs" ro || return 1
  cp "$SD_MNT/$SD_NAME" /tmp/pbs-details.json 2>/dev/null
  sd_umount
  kind="$("$SALVANZA_CLI" server-details info -file /tmp/pbs-details.json 2>/dev/null)"
  if [ -z "$kind" ]; then
    t="The file ${SD_NAME} on ${dev} is not a server details file this version can read.\n\nThe details will be typed in instead."
    dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - saved server details" --msgbox "$t" 0 0
    rm -f /tmp/pbs-details.json
    return 1
  fi
  while true; do
    if [ "$kind" = protected ]; then
      if [ "$tries" = 1 ]; then
        t="The saved server details on ${dev} are protected by a password.\n\nEnter the password of the file (the one chosen when it was saved):"
      else
        t="That password did not open the file (attempt $((tries - 1)) of 3).\n\nEnter the password of the file again:"
      fi
      dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - saved server details" \
        --passwordbox "$t" $(box_hw "$t") 2> "$DIA_TMP" || { rm -f /tmp/pbs-details.json; return 1; }
      pw="$(cat "$DIA_TMP")"
      : > "$DIA_TMP"
    fi
    out="$(SALVANZA_FILE_PASSWORD="$pw" "$SALVANZA_CLI" server-details load -file /tmp/pbs-details.json 2>/dev/null)"
    rc=$?
    [ "$rc" = 0 ] && break
    if [ "$rc" = 3 ] && [ "$tries" -lt 3 ]; then
      tries=$((tries + 1))
      continue
    fi
    if [ "$rc" = 3 ]; then
      t="The password did not open the saved server details, three times.\n\nThe details will be typed in instead."
    else
      t="The saved server details on ${dev} could not be read.\n\nThe details will be typed in instead."
    fi
    dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - saved server details" --msgbox "$t" 0 0
    rm -f /tmp/pbs-details.json
    return 1
  done
  pw=""
  rm -f /tmp/pbs-details.json
  while IFS=$'\t' read -r key val; do
    case "$key" in
      server) SD_SERVER="$val" ;;
      username) SD_USER="$val" ;;
      datastore) SD_DSNS="$val" ;;
      fingerprint) SD_FP="$val" ;;
      password) SD_PASS="$val" ;;
    esac
  done <<<"$out"
  out=""
  SD_FROM_DEV="$dev"
  SD_FROM_DISK="$(lsblk -dnpo PKNAME "$dev" 2>/dev/null)"
  [ -n "$SD_FROM_DISK" ] || SD_FROM_DISK="$dev"
  echo "Server details  : loaded from ${dev}/${SD_NAME}"
  return 0
}

# sd_offer_load: at the start of a wizard, before the server boxes. Looks
# for a details file on every stick and disk, and offers to use it. Returns
# 0 with the SD_* values set when one was read, 1 when the details are to be
# typed in (also on Cancel or Esc).
sd_offer_load() {
  local menu i c t lbl
  [ -x "$SALVANZA_CLI" ] || return 1
  while true; do
    t="Looking for saved server details (${SD_NAME}) on USB sticks and disks ..."
    dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - saved server details" --infobox "$t" $(box_hw "$t")
    udevadm settle --timeout=10 >/dev/null 2>&1
    sd_find
    menu=(); i=1
    for c in "${SD_FOUND[@]}"; do
      menu+=("$i" "Use the details saved on $(sd_label "$c")")
      i=$((i + 1))
    done
    menu+=(t "Type in the server details")
    menu+=(l "Look again (plug in the USB stick first)")
    if [ "${#SD_FOUND[@]}" -gt 0 ]; then
      t="Saved server details were found. Use them, so they need not be typed in?"
    else
      t="No saved server details (${SD_NAME}) were found on a USB stick or disk.\n\nTo use details saved earlier, plug in the stick that holds them and choose Look again."
    fi
    # Cancel or Esc here types the details in, as before this question
    # existed: it never stops the wizard.
    dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - saved server details" \
      --menu "$t" $(menu_hw "$t" "${menu[@]}") "${menu[@]}" 2> "$DIA_TMP" || return 1
    c="$(cat "$DIA_TMP")"
    case "$c" in
      t) return 1 ;;
      l) sleep 2; continue ;;
      ''|*[!0-9]*) return 1 ;;
    esac
    read -r -a lbl <<<"${SD_FOUND[$((c - 1))]}"
    sd_read "${lbl[0]}" "${lbl[1]}" && return 0
    return 1
  done
}

# sd_offer_save SERVER USER PASSWORD DSNS FINGERPRINT EXCLUDE_DISKS: after the
# sign-in has worked, offers to save the details to a stick (not to a disk in
# EXCLUDE_DISKS, the disks being backed up or restored onto). A password for
# the file is asked by default; without one, the server password is kept
# out of the file unless the person confirms twice that it goes in.
sd_offer_save() {
  local server="$1" user="$2" pass="$3" dsns="$4" fp="$5" ex="$6"
  local t menu devs fss i c dev fs size disk label pw pw2 savepw="" lbl prot rc mode
  [ -x "$SALVANZA_CLI" ] || return 0
  # What is saved, said for what was typed in: a password or a token's secret.
  local what="backup server's password" word="password" seen="that user may see" who="user name"
  if [[ "$user" == *'!'* ]]; then
    what="API token's secret" word="secret" seen="the token may see" who="API token ID"
  fi
  # The same details read from a file: nothing new to save.
  if [ -n "$SD_FROM_DEV" ] && [ "$server" = "$SD_SERVER" ] && [ "$user" = "$SD_USER" ] && \
     [ "$dsns" = "$SD_DSNS" ] && { [ -z "$fp" ] || [ "$fp" = "$SD_FP" ]; }; then
    return 0
  fi
  # Saved (or offered and declined) earlier in this session, before a
  # "Start again": not offered again for the same details.
  [ "${PBS_SD_DONE:-}" = "$server|$user|$dsns" ] && return 0
  export PBS_SD_DONE="$server|$user|$dsns"
  mapfile -t lbl < <(yes_no_labels "Save" "Do not save")
  local ulabel="User     "
  [[ "$user" == *'!'* ]] && ulabel="API token"
  t="Save these server details to a USB stick, so they need not be typed in next time?\n\nServer    : ${server}\n${ulabel} : ${user}\nDatastore : ${dsns}\n\nThe file is protected by a password you choose."
  dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - save the server details" "${lbl[@]}" \
    --defaultno --yesno "$t" $(box_hw "$t") || return 0
  while true; do
    menu=(); devs=(); fss=(); i=1
    while read -r dev fs size disk label; do
      [ "$fs" = xfs ] && continue
      devs+=("$dev"); fss+=("$fs")
      menu+=("$i" "$(sd_label "$dev $fs $size $disk $label")")
      i=$((i + 1))
    done < <(sd_partitions "$ex" sticks)
    menu+=(l "Look again (plug in the USB stick first)")
    if [ "${#devs[@]}" -eq 0 ]; then
      t="No USB stick with a usable partition (FAT, exFAT, NTFS or ext4) was found. The computer's own disks are not offered.\n\nPlug in a USB stick and choose Look again, or Cancel to go on without saving."
    else
      t="Where should the details be saved? The file ${SD_NAME} goes in the top folder; nothing else there is touched."
    fi
    dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - save the server details" \
      --menu "$t" $(menu_hw "$t" "${menu[@]}") "${menu[@]}" 2> "$DIA_TMP" || return 0
    c="$(cat "$DIA_TMP")"
    if [ "$c" = l ]; then sleep 2; udevadm settle --timeout=10 >/dev/null 2>&1; continue; fi
    dev="${devs[$((c - 1))]}"; fs="${fss[$((c - 1))]}"
    [ -n "$dev" ] && break
  done
  # The file's password, asked twice; empty means none, after a warning.
  while true; do
    t="Choose a password for the file. It is asked for when the details are loaded.\n\nLeave it empty to save the file without a password."
    dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - password for the file" \
      --passwordbox "$t" $(box_hw "$t") 2> "$DIA_TMP" || return 0
    pw="$(cat "$DIA_TMP")"; : > "$DIA_TMP"
    if [ -n "$pw" ]; then
      t="Enter the password for the file again:"
      dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - password for the file" \
        --passwordbox "$t" $(box_hw "$t") 2> "$DIA_TMP" || return 0
      pw2="$(cat "$DIA_TMP")"; : > "$DIA_TMP"
      if [ "$pw" != "$pw2" ]; then
        t="The two passwords are not the same. Please enter them again."
        dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - password for the file" --msgbox "$t" 0 0
        continue
      fi
      pw2=""
      savepw="$pass"
      break
    fi
    mapfile -t lbl < <(yes_no_labels "Choose a password" "No password")
    t="Without a password, anyone who has this stick can read the file: the server's address, the ${who} and the datastore.\n\nChoose a password for the file?"
    dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - no password" "${lbl[@]}" \
      --yesno "$t" $(box_hw "$t") && continue
    # No password on the file: the server password stays out of it, unless
    # the person says twice that it goes in.
    mapfile -t lbl < <(yes_no_labels "Save it" "Do not save it")
    t="The file has no password. Save the ${what} for ${user} in it too?\n\nIf not, it is asked for each time, as now."
    if dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - server credentials" "${lbl[@]}" \
         --defaultno --yesno "$t" $(box_hw "$t"); then
      mapfile -t lbl < <(yes_no_labels "Save it anyway" "Do not save it")
      t="SECURITY RISK\n\nThe ${word} would be on the stick as plain text, with no password on the file. ANYONE who has this stick, or a copy of the file, can then sign in to the backup server as ${user} and read every backup ${seen}, and may be able to delete them.\n\nSave the ${what} in the file anyway?"
      if dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - security risk" "${lbl[@]}" \
           --defaultno --yesno "$t" $(box_hw "$t"); then
        savepw="$pass"
      fi
    fi
    break
  done
  mode=rw
  if ! sd_mount "$dev" "$fs" "$mode"; then
    t="${dev} could not be opened for writing, so the details were not saved.\n\nAn NTFS disk from a Windows computer that was not shut down fully (Fast Startup or hibernation) cannot be written to; a stick formatted as FAT32 or exFAT can."
    dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - save the server details" --msgbox "$t" 0 0
    pw=""; savepw=""
    return 0
  fi
  SALVANZA_SERVER_URL="$server" SALVANZA_SERVER_USER="$user" SALVANZA_SERVER_DATASTORE="$dsns" \
  SALVANZA_SERVER_FINGERPRINT="$fp" SALVANZA_SERVER_PASSWORD="$savepw" SALVANZA_FILE_PASSWORD="$pw" \
    "$SALVANZA_CLI" server-details save -file "$SD_MNT/$SD_NAME" > /tmp/pbs-details-save.log 2>&1
  rc=$?
  sd_umount
  prot="The file has no password of its own: keep the stick safe."
  [ -n "$pw" ] && prot="The file is protected by the password you chose."
  pw=""
  if [ "$rc" = 0 ]; then
    if [ -n "$savepw" ]; then
      t="The server details, with the ${what}, were saved to ${dev} as ${SD_NAME}. ${prot}\n\nNext time, choose them at the start of either wizard."
    else
      t="The server details were saved to ${dev} as ${SD_NAME}. ${prot} The ${what} is not in the file: it is asked for each time.\n\nNext time, choose them at the start of either wizard."
    fi
  else
    t="The details could not be saved to ${dev}:\n\n$(tail -n 2 /tmp/pbs-details-save.log | cut -c1-200)"
  fi
  savepw=""
  dia --backtitle "$msg_nchc_free_software_labs" --title "$TITLE - save the server details" --msgbox "$t" 0 0
  return 0
}
