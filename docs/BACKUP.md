# Backup and restore

Backups are automatic, verified, and boring — which is what you want at 3 a.m.

## What happens automatically

* `newborn serve` writes a snapshot **on every container start** and then every
  `NEWBORN_BACKUP_INTERVAL` (default 24 h).
* A snapshot is produced with `VACUUM INTO`, which writes a consistent, compact copy
  while the database keeps serving reads/writes (WAL).
* Each snapshot is opened and checked with `PRAGMA integrity_check` **before** it is
  kept. A snapshot that fails the check is deleted and the error is logged.
* Old snapshots are pruned to `NEWBORN_BACKUP_RETENTION` (default 14).

Location inside the container: `/backup`, bind-mounted to `deploy/backups/` on the
host. So the files survive `docker compose down -v`, which would otherwise take the
`newborn-tracker-data` volume with it.

```
deploy/backups/newborn-20261122-031000.db
```

Names sort chronologically. `newborn backup --list` prints them newest first.

## Manual snapshot

```bash
docker exec newborn-tracker /app/newborn backup
docker exec newborn-tracker /app/newborn backup --list
```

or, from the host, the wrapper:

```bash
./scripts/backup.sh            # one snapshot + print the path
./scripts/backup.sh --list
```

## Restore

Restoring replaces the live database. Do it while the service is stopped so no writer
can race the file swap.

```bash
cd deploy

# 1. Pick the snapshot (names sort by time).
ls -lh backups/

# 2. Stop the service (keeps the volume).
docker compose stop tracker

# 3. Verify the snapshot before trusting it (integrity_check + expected tables).
docker compose run --rm --entrypoint /app/newborn tracker \
  verify --path /backup/newborn-20261122-031000.db

# 4. Copy it over the live database, inside the volume, with sqlite-safe copies.
docker compose run --rm --entrypoint sh tracker -c '
  set -e
  test -f /backup/newborn-20261122-031000.db
  cp -a /data/newborn.db /data/newborn.db.pre-restore.$(date +%Y%m%d%H%M%S) 2>/dev/null || true
  rm -f /data/newborn.db-wal /data/newborn.db-shm
  cp /backup/newborn-20261122-031000.db /data/newborn.db
  chmod 600 /data/newborn.db
'

# 5. Start and verify.
docker compose up -d tracker
docker exec newborn-tracker /app/newborn profile show
docker exec newborn-tracker /app/newborn healthcheck && echo RESTORE_OK
```

Notes:

* Deleting `-wal` and `-shm` is required: leaving them next to a replaced main file
  makes SQLite replay a stale WAL over the restored data.
* `scripts/restore.sh <snapshot-name>` does steps 2–5 with the checks above.

## Off-host copy (recommended)

The host has one disk. A nightly copy elsewhere is cheap insurance:

```bash
# in deploy/, after the container wrote its snapshot
rsync -av --delete backups/ user@other-host:/srv/newborn-backups/
```

A one-line cron entry on the host is enough:

```
15 3 * * * cd /root/newborn-tracker/deploy && rsync -a backups/ backup-host:/srv/newborn-backups/
```

## What is *not* in a snapshot

Nothing else exists. The service is stateless apart from this SQLite file: no object
storage, no cache, no queue. Rebuilding the container from this repo plus a snapshot
fully restores the installation.
