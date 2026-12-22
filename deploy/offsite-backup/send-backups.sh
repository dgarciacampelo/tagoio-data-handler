#!/bin/bash
# Runs on the server that has the backups, as the forced command of the collecting server's SSH key (README.md).
#
# The client names one set of send.conf and writes on stdin the files it already has, one per line; it gets a tar with
# the others. The name is only compared with the configured ones, and nothing is written here: the key can do no more
# than read the backups.
set -euo pipefail
conf=${OFFSITE_BACKUP_CONF:-/etc/offsite-backup/send.conf}
wanted=${SSH_ORIGINAL_COMMAND:-}

while IFS='|' read -r name folder pattern; do
	[[ -n "$name" && "$name" != \#* && "$name" == "$wanted" ]] || continue
	cd "$folder"
	have=$(head -c 1048576)
	find . -maxdepth 1 -type f -name "$pattern" -printf '%f\n' | { grep -vxF -e "$have" || true; } | sort |
		tar --create --no-recursion --verbatim-files-from --files-from=-
	exit 0
done <"$conf"

echo "send-backups: unknown set" >&2
exit 1
