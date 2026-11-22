#!/usr/bin/env sh
# Restore the live database from a snapshot. Stops the service, verifies the
# snapshot, keeps a copy of the current database, swaps the file and starts again.
#
#   ./scripts/restore.sh newborn-20261122-031000.db
set -eu

SNAPSHOT="${1:-}"
CONTAINER="${NEWBORN_CONTAINER:-newborn-tracker}"

if [ -z "$SNAPSHOT" ]; then
  echo "usage: $0 <snapshot-filename>   (see scripts/backup.sh --list)" >&2
  exit 2
fi

case "$SNAPSHOT" in
  newborn-*.db) ;;
  *) echo "refusing: snapshot name must look like newborn-YYYYmmdd-HHMMSS.db" >&2; exit 2 ;;
esac

echo "==> stopping $CONTAINER"
docker stop "$CONTAINER" >/dev/null

echo "==> verifying /backup/$SNAPSHOT"
docker run --rm -v newborn-tracker-data:/data -v "$(pwd)/backups:/backup" \
  --entrypoint /app/newborn newborn-tracker:1.0.0 verify --path "/backup/$SNAPSHOT"

echo "==> swapping database (previous one kept as *.pre-restore.*)"
docker run --rm -v newborn-tracker-data:/data -v "$(pwd)/backups:/backup" \
  --entrypoint sh newborn-tracker:1.0.0 -ec "
    set -e
    test -f /backup/$SNAPSHOT
    if [ -f /data/newborn.db ]; then
      cp -a /data/newborn.db /data/newborn.db.pre-restore.\$(date +%Y%m%d%H%M%S)
    fi
    rm -f /data/newborn.db-wal /data/newborn.db-shm
    cp /backup/$SNAPSHOT /data/newborn.db
    chmod 600 /data/newborn.db
  "

echo "==> starting $CONTAINER"
docker start "$CONTAINER" >/dev/null

sleep 2
docker exec "$CONTAINER" /app/newborn verify --path /data/newborn.db
docker exec "$CONTAINER" /app/newborn profile show
echo "RESTORE_OK"
