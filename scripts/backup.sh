#!/usr/bin/env sh
# Create or list verified snapshots from the host.
#
#   ./scripts/backup.sh          one snapshot now
#   ./scripts/backup.sh --list   show existing snapshots
set -eu

CONTAINER="${NEWBORN_CONTAINER:-newborn-tracker}"

if ! docker inspect -f '{{.State.Running}}' "$CONTAINER" >/dev/null 2>&1; then
  echo "container $CONTAINER is not running" >&2
  exit 1
fi

exec docker exec "$CONTAINER" /app/newborn backup "$@"
