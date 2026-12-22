# Off-server copy of the backups

A second server collects the backups over SSH. The one that has them holds no credentials of the other, and the key the
collector uses can only read them: `send-backups.sh` is its forced command, takes nothing but the name of a set, and
writes nothing.

| File | Server | Installed as |
|---|---|---|
| `send-backups.sh`, `send.conf.example` | The one that has the backups | `/usr/local/bin/send-backups.sh`, `/etc/offsite-backup/send.conf` |
| `pull-backups.sh`, `pull.conf.example` | The collector | `/usr/local/bin/pull-backups.sh`, `/etc/offsite-backup/pull.conf` |

A set is a folder and a file pattern, so other dated dumps (PostgreSQL's, for example) can travel the same way. The
archives of this service hold the TagoIO device tokens: the copies are only readable by the collector's user.

## Install

It needs bash, GNU tar and find on both servers, and OpenSSH, `unzip`, `gzip` and `flock` on the collector.

1. On the collector, a user of its own and its key:

   ```bash
   useradd -r -m -d /var/lib/offsite-backup -s /usr/sbin/nologin offsite-backup
   chmod 755 /var/lib/offsite-backup   # node_exporter reads the metrics; the key and the copies are in 700 folders
   cd /var/lib/offsite-backup
   sudo -u offsite-backup mkdir -p -m 700 .ssh copies
   sudo -u offsite-backup mkdir -p metrics
   sudo -u offsite-backup ssh-keygen -t ed25519 -N '' -C offsite-backup -f .ssh/id_ed25519
   ```

2. On the server with the backups: the script, its `send.conf`, and this line in `~/.ssh/authorized_keys`, with the
   collector's address and public key:

   ```
   restrict,from="<collector address>",command="/usr/local/bin/send-backups.sh" ssh-ed25519 AAAA... offsite-backup
   ```

3. On the collector: the script, its `pull.conf`, and the other server's host key in
   `/var/lib/offsite-backup/.ssh/known_hosts` (compare its fingerprint with the server's own).

4. A first run by hand, then `/etc/cron.d/offsite-backup`:

   ```bash
   sudo -u offsite-backup /usr/local/bin/pull-backups.sh
   ```

   ```
   40 */6 * * * offsite-backup /usr/local/bin/pull-backups.sh 2>&1 | logger -t offsite-backup
   ```

   A run only copies what is missing, so running it often costs nothing and makes up for a failed one.

## Watch it

`METRICS_FILE` gives node_exporter's textfile collector, per set:

- `offsite_backup_last_success_timestamp_seconds`: the last run that finished well. Alert when it is over 26 hours old.
- `offsite_backup_newest_timestamp_seconds`: the newest copy. This service writes no backup on a day without changes, so
  its limit needs some days of margin.
- `offsite_backup_files`: the copies kept.
