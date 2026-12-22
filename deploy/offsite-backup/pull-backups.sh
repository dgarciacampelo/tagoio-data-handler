#!/bin/bash
# Runs on the collecting server, from cron: copies the backups it doesn't have yet, checks that each archive opens, and
# deletes the old ones. A set that fails leaves the others alone and makes the exit code 1.
#
# The server that has the backups can't reach this one, and the age of a copy is all that deletes it: whoever broke into
# the other server could add files here, but neither change nor remove the copies already made.
set -euo pipefail
umask 077
# shellcheck source=pull.conf.example
. "${1:-/etc/offsite-backup/pull.conf}"

log() { echo "pull-backups: $*"; }

# check_archive FILE: whether it opens and its checksums match
check_archive() {
	case "$1" in
		*.zip) unzip -tqq "$1" >/dev/null 2>&1 ;;
		*.gz) gzip -t "$1" 2>/dev/null ;;
		*) return 1 ;;
	esac
}

# pull_set SET INCOMING: collects the new files of a set, through the empty folder INCOMING
pull_set() {
	local set=$1 incoming=$2 folder=$DEST/$1 file name added=0 bad=0
	mkdir -p "$folder" || return 1

	find "$folder" -maxdepth 1 -type f -printf '%f\n' |
		ssh -i "$SSH_KEY" -p "${SSH_PORT:-22}" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes \
			-o ConnectTimeout=20 -o ServerAliveInterval=15 -o ServerAliveCountMax=4 "$SOURCE" "$set" |
		tar --extract --directory="$incoming" --no-same-owner --no-same-permissions || {
		log "$set: the transfer failed"
		return 1
	}

	while IFS= read -r -d '' file; do
		name=${file##*/}
		if [ -e "$folder/$name" ]; then
			continue # Never replaces a copy
		elif check_archive "$file" && mv "$file" "$folder/$name"; then
			added=$((added + 1))
		else
			log "$set: $name is damaged, not kept"
			bad=$((bad + 1))
		fi
	done < <(find "$incoming" -maxdepth 1 -type f -print0)

	prune_set "$folder" || return 1
	log "$set: $added new, $(count_files "$folder") kept"
	[ "$bad" -eq 0 ] || return 1
	touch "$DEST/.last-success-$set"
}

count_files() { find "$1" -maxdepth 1 -type f | wc -l; }

# prune_set FOLDER: deletes the copies older than KEEP_DAYS, but never the newest KEEP_MIN, so backups that stopped
# unnoticed don't empty the folder
prune_set() {
	local limit path modified
	limit=$(date -d "$KEEP_DAYS days ago" +%s)
	find "$1" -maxdepth 1 -type f -printf '%Ts %p\n' | sort -rn | tail -n "+$((KEEP_MIN + 1))" |
		while read -r modified path; do
			[ "$modified" -ge "$limit" ] || rm -f -- "$path"
		done
}

# write_metrics: how the copies are, for node_exporter's textfile collector
write_metrics() {
	local set newest tmp
	tmp=$(mktemp "$METRICS_FILE.XXXXXX")
	{
		echo "# TYPE offsite_backup_last_success_timestamp_seconds gauge"
		echo "# TYPE offsite_backup_newest_timestamp_seconds gauge"
		echo "# TYPE offsite_backup_files gauge"
		for set in $SETS; do
			[ ! -e "$DEST/.last-success-$set" ] ||
				echo "offsite_backup_last_success_timestamp_seconds{set=\"$set\"} $(stat -c %Y "$DEST/.last-success-$set")"
			[ -d "$DEST/$set" ] || continue
			newest=$(find "$DEST/$set" -maxdepth 1 -type f -printf '%Ts\n' | sort -n | tail -1)
			[ -z "$newest" ] || echo "offsite_backup_newest_timestamp_seconds{set=\"$set\"} $newest"
			echo "offsite_backup_files{set=\"$set\"} $(count_files "$DEST/$set")"
		done
	} >"$tmp"
	chmod 644 "$tmp"
	mv "$tmp" "$METRICS_FILE" # Atomic: node_exporter never reads half a file
}

cd "$DEST" # find fails in a folder this user can't enter, such as the /root of whoever runs it by hand
exec 9>"$DEST/.lock"
flock -n 9 || { log "already running"; exit 1; }

work=$(mktemp -d "$DEST/.incoming.XXXXXX")
trap 'rm -rf "$work"' EXIT
status=0
for set in $SETS; do
	mkdir "$work/$set"
	pull_set "$set" "$work/$set" || status=1
done
[ -z "${METRICS_FILE:-}" ] || write_metrics
exit "$status"
