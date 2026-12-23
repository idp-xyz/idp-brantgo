#!/bin/bash
# The backup agent of an installation (deploy/compose, service backup).
#
#  - Every day at BRANT_BACKUP_HOUR (time zone TZ) it backs the database up: in full when the last full
#    backup is a week old, else what changed since the last backup. One that was due while the agent was
#    down is made when it starts. After each full backup it reads the whole store back and checks every
#    file. What is older than the retention of pgbackrest.conf expires with a backup.
#  - Every minute it writes a record into the write-ahead log and ends the segment, which is then archived.
#    So about a minute of work is lost with the host, and the age of the last archived segment says how far
#    behind the archive is, on an idle database too. PostgreSQL's archive_timeout is the second line, for
#    when the agent is down: after a start it takes effect only with the first checkpoint, minutes later.
#  - http://<container>:9187/metrics.txt says how all this stands, and how full the database's disk is, in
#    the Prometheus text format (rules in deploy/monitoring/rules/brant-database.yml).
#
# Out of turn, before an upgrade or after a restore; the exit status says whether it went well:
#
#   site.sh <site> exec backup /opt/brant/backup/agent.sh incr      or full, or verify
set -uo pipefail
state=/var/lib/brant-backup
www=/tmp/www
hour=$((10#$BRANT_BACKUP_HOUR))

sql() { psql -qAtX -U postgres -d brant -c "$1"; }

# due prints the last moment at which the hour of the backups struck.
due() {
  local at now
  now=$(date +%s)
  at=$(date -d "$(date +%F) $(printf %02d "$hour"):00" +%s)
  if [ "$at" -gt "$now" ]; then at=$((at - 86400)); fi
  echo "$at"
}

# last prints when the last backup without an error started or stopped: last <any|full> <start|stop>.
last() {
  jq -r --arg type "$1" --arg edge "$2" '[.[0].backup[]? | select(.error | not) | select($type == "any" or .type == $type) | .timestamp[$edge]] | max // 0' "$state/info.json"
}

read_store() {
  if pgbackrest --stanza=brant --log-level-console=error info --output=json > "$state/info.new"; then
    mv "$state/info.new" "$state/info.json"
  fi
}

back_up() { # back_up <full|incr>
  pgbackrest --stanza=brant --type="$1" backup || return
  read_store
  [ "$1" != full ] || verify
}

# verify reads the store back. pgBackRest (2.60.1) exits with 0 for a damaged store too: its report has to be
# read. It tries a file that was cut short again and again, which could take days, hence the time limit.
verify() {
  local report
  report=$(timeout 43200 pgbackrest --stanza=brant --log-level-console=warn --output=text --verbose verify)
  echo "$report"
  if grep -qx 'status: ok' <<< "$report" && gapless; then
    date +%s > "$state/verified"
  else
    date +%s > "$state/verify-failed"
    echo "The store is damaged, or could not be read in twelve hours."
    return 1
  fi
}

# gapless looks for write-ahead log segments that are missing: verify does not. The segments of a timeline
# have consecutive numbers (24 hexadecimal digits: the timeline and the number, whose last eight digits
# count to FF only).
gapless() {
  local segment number timeline='' last=0 seen=0 gaps=0
  while read -r segment; do
    number=$((16#${segment:8:8} * 256 + 16#${segment:16:8}))
    if [ "${segment:0:8}" = "$timeline" ] && [ "$number" -ne $((last + 1)) ]; then
      echo "archive: $((number - last - 1)) segments are missing before $segment"
      gaps=1
    fi
    timeline=${segment:0:8} last=$number seen=1
  done < <(pgbackrest --stanza=brant --log-level-console=warn --recurse repo-ls archive/brant | grep -oE '/[0-9A-F]{24}-' | tr -d '/-' | sort -u)
  [ "$seen$gaps" = 10 ]
}

gauge() { printf '# HELP %s %s\n# TYPE %s gauge\n' "$1" "$2" "$1"; }

metrics() {
  local archived failures waiting
  if IFS='|' read -r archived failures waiting < <(sql "SELECT coalesce(extract(epoch FROM last_archived_time), 0)::bigint, failed_count,
      (SELECT count(*) FROM pg_ls_archive_statusdir() WHERE name LIKE '%.ready') FROM pg_stat_archiver") && [ -n "$archived" ]; then
    gauge brant_archive_last_archived_timestamp_seconds 'When the last write-ahead log segment reached the store; 0 while none did since the statistics began.'
    echo "brant_archive_last_archived_timestamp_seconds $archived"
    gauge brant_archive_waiting_segments 'Write-ahead log segments that wait for the store.'
    echo "brant_archive_waiting_segments $waiting"
    printf '# HELP brant_archive_failures_total Attempts to archive a segment that failed.\n# TYPE brant_archive_failures_total counter\n'
    echo "brant_archive_failures_total $failures"
  fi
  gauge brant_backup_last_success_timestamp_seconds 'When the last backup of a type ended; any is the later of all. 0 while there is none.'
  echo "brant_backup_last_success_timestamp_seconds{type=\"any\"} $(last any stop)"
  echo "brant_backup_last_success_timestamp_seconds{type=\"full\"} $(last full stop)"
  gauge brant_backup_last_verify_timestamp_seconds 'When the store was last read back, by result.'
  echo "brant_backup_last_verify_timestamp_seconds{result=\"intact\"} $(cat "$state/verified" 2>/dev/null || echo 0)"
  echo "brant_backup_last_verify_timestamp_seconds{result=\"failed\"} $(cat "$state/verify-failed" 2>/dev/null || echo 0)"
  df -P -k "$PGDATA" | awk 'NR == 2 { print $2 * 1024, $4 * 1024 }' | {
    read -r size free
    gauge brant_database_disk_size_bytes "Size of the file system of the database's volume."
    echo "brant_database_disk_size_bytes $size"
    gauge brant_database_disk_free_bytes 'What of it is free.'
    echo "brant_database_disk_free_bytes $free"
  }
}

case ${1-} in
full | incr) back_up "$1"; exit ;;
verify) verify; exit ;;
esac

mkdir -p "$www"
trap 'exit 0' TERM INT
[ -s "$state/info.json" ] || echo '[]' > "$state/info.json"
httpd -f -p 9187 -h "$www" &
job='' ready=0
while :; do
  if [ "$ready" = 0 ] && pgbackrest --stanza=brant stanza-create; then ready=1; fi
  sql "SELECT pg_logical_emit_message(true, 'brant-backup', 'archive')" > /dev/null
  sql "SELECT pg_switch_wal()" > /dev/null
  if [ "$ready" = 1 ] && { [ -z "$job" ] || ! kill -0 "$job" 2>/dev/null; }; then
    read_store
    if [ "$(last any start)" -lt "$(due)" ]; then
      type=incr
      if [ "$(last full start)" -lt $(($(due) - 6 * 86400 - 43200)) ]; then type=full; fi
      back_up "$type" &
      job=$!
    fi
  fi
  metrics > "$www/metrics.new" && mv "$www/metrics.new" "$www/metrics.txt"
  sleep 60 &
  wait $!
done
