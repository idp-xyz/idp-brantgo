#!/bin/bash
# Restores the database of an installation from the store into its empty volume; the database replays the
# archive when it starts next (ops/runbook-recovery.md):
#
#   site.sh <site> run --rm restore                              up to the last change the archive holds
#   site.sh <site> run --rm restore '2026-12-22 19:05:00+08'     up to this moment
set -euo pipefail
if [ -n "$(ls -A "$PGDATA")" ]; then
  echo "restore: the database's volume is not empty; nothing was changed" >&2
  exit 1
fi
if [ $# -gt 0 ]; then
  set -- --type=time "--target=$1" --target-action=promote
fi
exec pgbackrest --stanza=brant "$@" restore
