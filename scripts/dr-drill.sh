#!/usr/bin/env bash
# Disaster recovery drill of a whole installation (WBS S8-04): what is lost when a site is lost, and how
# long it takes until people work again, measured on this host.
#
#   scripts/dr-drill.sh run       the drill below; facts in $BRANT_DRILL_DIR/facts.tsv
#   scripts/dr-drill.sh remove    removes every container, volume, network and image the drill made
#
# Outside the installation, with a network, a volume and certificates of their own, stand the two things that
# are elsewhere in reality: an S3-compatible store (MinIO) and an identity provider (its published documents;
# the load generator signs the tokens of its people). Then:
#
#   1. Site A is installed from the release package as ops/runbook-deploy.md says. People work in it; at a
#      quiet moment its consistency facts are taken and the time is noted.
#   2. People write through nginx (tests/load -target), every acknowledged command goes to a log. After
#      BRANT_DRILL_WRITE_SECONDS site A is lost: every process is killed at the same moment and its
#      containers, volumes, networks, images and files are gone.
#   3. Site B is made from the package, the copy of the site's directory that was kept apart, and the store,
#      as ops/runbook-recovery.md says: a new key for the store, restore, the list of what the outside knows,
#      number counters moved on, doors open. The same people go on by themselves: their first acknowledged
#      command ends the outage.
#   4. What was lost is counted from the log. No number of a document may name two documents.
#   5. A file of the backup is changed and a segment of the archive removed: the agent has to notice both.
#   6. A third database is restored to the noted time and compared with the facts of the quiet moment.
#
# Environment: BRANT_DR_PACKAGE (make release VERSION=... WEB=...), BRANT_DR_PORT (25621: the first of six
# ports on 127.0.0.1), BRANT_DRILL_DIR, BRANT_DRILL_WRITERS (4), BRANT_DRILL_WRITE_SECONDS (240). Needs docker,
# go, openssl, jq and curl, and about 3 GB. Everything it makes begins with brant-dr-.
set -euo pipefail
cd "$(dirname "$0")/.."

NGINX_IMAGE=public.ecr.aws/nginx/nginx-unprivileged:stable-alpine@sha256:c3fc8fa482be50ef709c6438eb1bc98d50dbfe5a9b48be90711b8814f4dfd701
MINIO_IMAGE=quay.io/minio/minio:RELEASE.2025-09-07T16-13-09Z@sha256:14cea493d9a34af32f524e538b8346cf79f3321eff8e708c1e2960462bd8936e
PORT="${BRANT_DR_PORT:-25621}"
STORE_PORT=$((PORT + 2)) ID_PORT=$((PORT + 3)) DB_PORT=$((PORT + 4)) PROM_PORT=$((PORT + 5))
ORIGIN="https://localhost:$PORT"
ISSUER="https://id.brant-dr.test:8443"
WRITERS="${BRANT_DRILL_WRITERS:-4}"
WRITE_SECONDS="${BRANT_DRILL_WRITE_SECONDS:-240}"
DIR="${BRANT_DRILL_DIR:-bin/drill/dr-$(date -u +%Y%m%dT%H%M%SZ)}"
mkdir -p "$DIR"
DIR="$(cd "$DIR" && pwd)"
OUTSIDE="$DIR/outside"

log() { printf '%s %s\n' "$(date -u +%H:%M:%S)" "$*" | tee -a "$DIR/drill.log" >&2; }
fact() { printf '%s\t%s\n' "$1" "$2" >>"$DIR/facts.tsv"; log "$1 = $2"; }
fail() { log "FAILED: $*"; exit 1; }
now() { date -u +%s.%N; }
since() { awk -v a="$1" -v b="$(now)" 'BEGIN { printf "%.1f", b - a }'; }
host() { fact "$1.host" "$(uptime | sed 's/^ *//'); nproc $(nproc); MemAvailable $(awk '/MemAvailable/ { printf "%d MiB", $2 / 1024 }' /proc/meminfo)"; }
random() { od -An -v -tx1 -N"$1" /dev/urandom | tr -d ' \n'; }

# site NAME ARGUMENTS...: docker compose of site NAME, as its operator runs it.
site() {
  local name=$1
  shift
  "$DIR/$name"/idp-brant-*/deploy/compose/site.sh "$DIR/$name/site" "$@"
}
sql() { # sql NAME [psql arguments]: as the superuser inside the database's container
  local name=$1
  shift
  docker exec -i "brant-dr-$name-db-1" psql -U postgres -d brant -X -q -v ON_ERROR_STOP=1 -At -F $'\t' "$@"
}
mc() { docker exec brant-dr-store mc --insecure "$@"; }
wait_for() { # wait_for SECONDS WHAT COMMAND...: until the command succeeds
  local end=$((SECONDS + $1)) what=$2
  shift 2
  until "$@" >/dev/null 2>&1; do
    [ "$SECONDS" -lt "$end" ] || fail "$what: not within the time"
    sleep 0.5
  done
}

certificate() { # certificate NAME HOST: NAME.pem and NAME.key for HOST by the drill's authority
  openssl req -newkey rsa:2048 -nodes -subj "/CN=$2" -keyout "$OUTSIDE/$1.key" -out "$OUTSIDE/$1.csr" 2>/dev/null
  openssl x509 -req -in "$OUTSIDE/$1.csr" -CA "$OUTSIDE/ca.pem" -CAkey "$OUTSIDE/ca.key" -CAcreateserial -days 2 \
    -extfile <(printf 'subjectAltName=DNS:%s\nextendedKeyUsage=serverAuth\n' "$2") -out "$OUTSIDE/$1.pem" 2>/dev/null
  chmod 0644 "$OUTSIDE/$1.key" # read by the containers' own users; the directory is this drill's
}

# store_key NAME: a key for the bucket of the backups, for one site; it may do nothing else in the store.
store_key() {
  local secret
  secret=$(random 20)
  mc admin user add drill "brant-dr-$1" "$secret" >/dev/null
  mc admin policy attach drill brant-backup --user "brant-dr-$1" >/dev/null
  sed -i "s|^repo1-s3-key=.*|repo1-s3-key=brant-dr-$1|; s|^repo1-s3-key-secret=.*|repo1-s3-key-secret=$secret|" \
    "$DIR/$1/site/secrets/backup_repository.conf"
}

outside() {
  mkdir -p "$OUTSIDE"/{certs/CAs,id/.well-known}
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=brant-dr drill authority" -keyout "$OUTSIDE/ca.key" -out "$OUTSIDE/ca.pem" \
    -addext keyUsage=critical,keyCertSign 2>/dev/null
  certificate store store.brant-dr.test
  certificate id id.brant-dr.test
  certificate web localhost
  cp "$OUTSIDE/store.pem" "$OUTSIDE/certs/public.crt"
  cp "$OUTSIDE/store.key" "$OUTSIDE/certs/private.key"

  # The identity provider's published documents; the key's public half as a JSON web key.
  openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$OUTSIDE/issuer.key" 2>/dev/null
  local n
  n=$(openssl rsa -in "$OUTSIDE/issuer.key" -noout -modulus | sed 's/^Modulus=//' | tr -d '\n' | xxd -r -p | base64 -w0 | tr '+/' '-_' | tr -d '=')
  jq -n --arg n "$n" '{keys: [{kty: "RSA", kid: "load-key", alg: "RS256", use: "sig", e: "AQAB", n: $n}]}' >"$OUTSIDE/id/jwks"
  jq -n --arg i "$ISSUER" '{issuer: $i, jwks_uri: ($i + "/jwks")}' >"$OUTSIDE/id/.well-known/openid-configuration"
  cat >"$OUTSIDE/id.conf" <<'CONF'
server {
    listen 8443 ssl;
    ssl_certificate /certs/id.pem;
    ssl_certificate_key /certs/id.key;
    root /srv;
    default_type application/json;
}
CONF
  docker network create brant-dr-outside >/dev/null
  docker run -d --name brant-dr-id --network brant-dr-outside --network-alias id.brant-dr.test -p "127.0.0.1:$ID_PORT:8443" \
    -v "$OUTSIDE/id:/srv:ro" -v "$OUTSIDE/id.conf:/etc/nginx/conf.d/default.conf:ro" \
    -v "$OUTSIDE/id.pem:/certs/id.pem:ro" -v "$OUTSIDE/id.key:/certs/id.key:ro" "$NGINX_IMAGE" >/dev/null
  (umask 077 && printf 'MINIO_ROOT_USER=brant-dr-root\nMINIO_ROOT_PASSWORD=%s\n' "$(random 20)" >"$OUTSIDE/store.env")
  docker run -d --name brant-dr-store --network brant-dr-outside --network-alias store.brant-dr.test -p "127.0.0.1:$STORE_PORT:9000" \
    --env-file "$OUTSIDE/store.env" -v brant-dr-store-data:/data -v "$OUTSIDE/certs:/certs:ro" \
    "$MINIO_IMAGE" server --certs-dir /certs /data >/dev/null
  local password
  password=$(sed -n 's/^MINIO_ROOT_PASSWORD=//p' "$OUTSIDE/store.env")
  wait_for 60 "the store" mc alias set drill https://127.0.0.1:9000 brant-dr-root "$password"
  mc mb drill/idp-brant-backup >/dev/null
  jq -n '{Version: "2012-10-17", Statement: [
      {Effect: "Allow", Action: ["s3:ListBucket"], Resource: ["arn:aws:s3:::idp-brant-backup"]},
      {Effect: "Allow", Action: ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"], Resource: ["arn:aws:s3:::idp-brant-backup/*"]}]}' |
    docker exec -i brant-dr-store sh -c 'cat > /tmp/policy.json && mc --insecure admin policy create drill brant-backup /tmp/policy.json' >/dev/null
}

unpack() { # unpack NAME: the package, checked against its sums
  mkdir -p "$DIR/$1"
  tar -xzf "$PACKAGE" -C "$DIR/$1"
  (cd "$DIR/$1"/idp-brant-*/ && sha256sum --quiet -c SHA256SUMS)
}

# new_site NAME: the directory of an installation, filled in as site.env.example explains. Only the network
# of the outside services and a port of the database, for this drill's checks, are not what a site has.
new_site() {
  local dir="$DIR/$1/site" value
  "$DIR/$1"/idp-brant-*/deploy/compose/new-site.sh "$dir" >/dev/null
  for value in "BRANT_ORIGIN=$ORIGIN" "BRANT_HTTPS_PORT=127.0.0.1:$PORT" "BRANT_HTTP_PORT=127.0.0.1:$((PORT + 1))" \
    "BRANT_OIDC_ISSUER=$ISSUER" "BRANT_OIDC_ORIGIN=$ISSUER" "BRANT_DB_MAX_CONNECTIONS=150" \
    "BRANT_BACKUP_S3_ENDPOINT=store.brant-dr.test" BRANT_BACKUP_S3_PORT=9000 BRANT_BACKUP_S3_REGION=us-east-1 \
    BRANT_BACKUP_S3_URI_STYLE=path BRANT_BACKUP_CA_FILE=/etc/brant/ca/ca.pem "BRANT_PROMETHEUS_PORT=$PROM_PORT" \
    "COMPOSE_PROJECT_NAME=brant-dr-$1" "BRANT_IMAGES=brant-dr-$1"; do
    sed -i "s|^${value%%=*}=.*|$value|" "$dir/site.env"
  done
  cp "$OUTSIDE/ca.pem" "$dir/ca/ca.pem"
  cp "$OUTSIDE/web.pem" "$dir/tls/cert.pem"
  cp "$OUTSIDE/web.key" "$dir/tls/key.pem"
  cat >"$dir/compose.override.yaml" <<YAML
services:
  db: {networks: [outside], ports: ["127.0.0.1:$DB_PORT:5432"]}
  backup: {networks: [outside]}
  restore: {networks: [outside]}
  api: {networks: [outside]}
networks:
  outside: {name: brant-dr-outside, external: true}
YAML
}

# work TENANT SECONDS: PEOPLE becomes the process in which the people of one tenant of site A work through the
# front door for that long. It outlives the site.
work() {
  "$DIR/brant-load" -mode writes -target "$ORIGIN" -target-ca "$OUTSIDE/ca.pem" -issuer "$ISSUER" -issuer-key "$OUTSIDE/issuer.key" \
    -target-admin "$(echo "$DIR"/a/idp-brant-*/deploy/compose/site.sh) $DIR/a/site run --rm -T admin" \
    -tenant "$1" -vus "$WRITERS" -duration "${2}s" -ack-log "$DIR/$1.jsonl" -out "$DIR/$1" >"$DIR/$1.log" 2>&1 &
  PEOPLE=$!
}
PEOPLE=
trap '[ -z "$PEOPLE" ] || kill "$PEOPLE" 2>/dev/null || true' EXIT
delivered() { [ "$(sql "$1" -c "SELECT count(*) FROM bento.outbox WHERE status IN ('PENDING', 'LEASED')")" = 0 ]; }
facts_of() { BRANT_DRILL_DIR="$DIR" scripts/backup-restore.sh check "brant-dr-$1-db-1" "$DIR/$2" >/dev/null; }

remove_site() { # remove_site NAME: its containers, volumes, networks and images
  local project="label=com.docker.compose.project=brant-dr-$1"
  docker ps -aq --filter "$project" | xargs -r docker rm -f -v >/dev/null
  docker volume ls -q --filter "name=^brant-dr-$1_" | xargs -r docker volume rm >/dev/null
  docker network ls -q --filter "$project" | xargs -r docker network rm >/dev/null
  docker images -q "brant-dr-$1/*" | sort -u | xargs -r docker rmi -f >/dev/null
}

run() {
  : "${PACKAGE:?BRANT_DR_PACKAGE names the release package, made with WEB=}"
  [ -z "$(docker volume ls -q --filter 'name=^brant-dr-([abc]_|store-data)')" ] || fail "an earlier drill is still here: scripts/dr-drill.sh remove"
  log "facts and logs in $DIR"
  host drill
  fact drill.package "$(basename "$PACKAGE") sha256:$(sha256sum "$PACKAGE" | cut -d' ' -f1)"
  go build -o "$DIR/brant-load" ./tests/load
  outside

  # 1. Site A, installed as the runbook says. The copy of its directory is what is kept apart.
  local start
  start=$(now)
  unpack a
  new_site a
  store_key a
  cp -a "$DIR/a/site" "$OUTSIDE/envelope"
  site a build >"$DIR/a.build.log" 2>&1 || fail "site A: build, see a.build.log"
  fact a.build_s "$(since "$start")"
  site a up -d --wait >"$DIR/a.up.log" 2>&1 || fail "site A: start, see a.up.log"
  fact a.first_installation_s "$(since "$start")"
  # A page of the workbench asks for the names of 100 IDs at once: the address of 9 kB has to reach the API.
  local ids protocol code
  ids=$(printf 'id=%%3A%%3A%%3A%%3A%%3A%%3A%%3A%%3A%%3A%%3A%%3A%%3A%052d&' $(seq 100))
  for protocol in --http1.1 --http2; do
    code=$(curl --noproxy '*' -s "$protocol" --cacert "$OUTSIDE/ca.pem" -o /dev/null -w '%{http_code}' "$ORIGIN/api/brant/v1/pty/names?$ids")
    [[ $code =~ ^(200|401|404)$ ]] || fail "a request line of ${#ids} bytes ($protocol): HTTP $code"
  done
  fact a.long_request "HTTP $code from the API for an address of ${#ids} bytes"
  wait_for 180 "the first backup" sh -c "docker exec brant-dr-a-backup-1 cat /tmp/www/metrics.txt | grep -q 'type=\"full\"} [1-9]'"
  fact a.first_backup_s "$(since "$start")"
  work drill.quiet 30
  wait "$PEOPLE" || fail "work before the quiet moment, see drill.quiet.log"
  wait_for 120 "delivery of every event" delivered a
  site a exec -T backup /opt/brant/backup/agent.sh incr >"$DIR/a.backup.log" 2>&1 || fail "an incremental backup, see a.backup.log"
  sleep 5
  local quiet
  quiet=$(sql a -c "SELECT date_trunc('second', now())")
  facts_of a quiet
  fact quiet.at "$quiet"
  fact quiet.acknowledged "$(wc -l <"$DIR/drill.quiet.jsonl")"
  sleep 5

  # 2. People write until the site is lost, and keep trying from then on.
  local lost
  work drill.people 7200
  sleep "$WRITE_SECONDS"
  kill -0 "$PEOPLE" 2>/dev/null || fail "the people stopped, see drill.people.log"
  host loss
  fact a.database_bytes "$(sql a -c 'SELECT pg_database_size(current_database())')"
  sql a -c "SELECT tenant_id, document_type, document_number, business_ref FROM brant_pol.issued_number ORDER BY 1, 2, 3" >"$DIR/numbers.before"
  lost=$(now)
  docker ps -q --filter label=com.docker.compose.project=brant-dr-a | xargs docker kill >/dev/null
  fact loss.at "$(date -u -d "@$lost" +%FT%T.%3NZ)"
  fact loss.killed_within_s "$(since "$lost")"
  cp "$DIR/drill.people.jsonl" "$DIR/before-the-loss.jsonl"
  remove_site a
  rm -r "${DIR:?}/a"

  # 3. Site B from the package, the envelope and the store.
  local step
  step=$(now)
  mc admin user disable drill brant-dr-a >/dev/null # the lost site can no longer write into the archive
  unpack b
  cp -a "$OUTSIDE/envelope" "$DIR/b/site"
  sed -i 's/brant-dr-a/brant-dr-b/' "$DIR/b/site/site.env" # on a host of its own the names would stay
  store_key b
  site b build --no-cache >"$DIR/b.build.log" 2>&1 || fail "site B: build, see b.build.log"
  fact b.unpacked_and_built_s "$(since "$step")"
  step=$(now)
  site b run --rm restore >"$DIR/b.restore.log" 2>&1 || fail "site B: restore, see b.restore.log"
  fact b.restored_s "$(since "$step")"
  step=$(now)
  site b up -d --wait db >"$DIR/b.db.log" 2>&1 || fail "site B: the database does not start, see b.db.log"
  fact b.replayed_s "$(since "$step")"
  step=$(now)
  site b exec -T db psql -U postgres -d brant -f /opt/brant/postgres/after-restore.sql >"$DIR/after-restore.txt"
  local counter
  sed -n 's/.*brant-admin \(counter .* -to [0-9]*\) -reason.*/\1/p' "$DIR/after-restore.txt" >"$DIR/counters.txt"
  while read -r counter; do
    # shellcheck disable=SC2086 # the words of one command line
    site b run --rm -T admin $counter -reason "drill: site A was lost at $(date -u -d "@$lost" +%FT%TZ)" -apply </dev/null >>"$DIR/b.counters.log" 2>&1 ||
      fail "moving a counter on, see b.counters.log"
  done <"$DIR/counters.txt"
  fact b.listed_and_counters_moved_s "$(since "$step") ($(wc -l <"$DIR/counters.txt") counters)"
  step=$(now)
  site b up -d --wait >"$DIR/b.up.log" 2>&1 || fail "site B: start, see b.up.log"
  fact b.started_s "$(since "$step")"
  local first
  wait_for 120 "the first command after the loss" sh -c "[ \$(wc -l <'$DIR/drill.people.jsonl') -gt \$(wc -l <'$DIR/before-the-loss.jsonl') ]"
  first=$(tail -n +$(($(wc -l <"$DIR/before-the-loss.jsonl") + 1)) "$DIR/drill.people.jsonl" | head -1)
  fact outage.first_command "$(jq -r '.bc + " " + .command + " at " + .at' <<<"$first")"
  fact outage.s "$(awk -v a="$lost" -v b="$(date -u -d "$(jq -r .at <<<"$first")" +%s.%N)" 'BEGIN { printf "%.1f", b - a }')"
  sleep 60
  kill "$PEOPLE"
  wait "$PEOPLE" || true # it says that it was stopped
  PEOPLE=
  fact b.acknowledged_after_the_loss "$(($(wc -l <"$DIR/drill.people.jsonl") - $(wc -l <"$DIR/before-the-loss.jsonl")))"

  # 4. What was lost, and whether what is left holds together.
  local app
  app="postgres://brant_app:$(cat "$DIR/b/site/secrets/db_app_password")@127.0.0.1:$DB_PORT/brant?sslmode=disable"
  "$DIR/brant-load" -mode acks -dsn "$app" -tenant drill.people -ack-log "$DIR/before-the-loss.jsonl" >"$DIR/lost.json"
  fact lost.commands "$(jq -r '"\(.lost) of \(.acknowledged) acknowledged"' "$DIR/lost.json")"
  fact lost.seconds "$(jq -r .lost_window_s "$DIR/lost.json")"
  fact lost.before_a_kept_one "$(jq -r .lost_before_kept "$DIR/lost.json")"
  "$DIR/brant-load" -mode acks -dsn "$app" -tenant drill.people -ack-log <(tail -n +$(($(wc -l <"$DIR/before-the-loss.jsonl") + 1)) "$DIR/drill.people.jsonl") >"$DIR/after.json"
  [ "$(jq .lost "$DIR/after.json")" = 0 ] || fail "commands acknowledged after the restore are missing"
  sql b -c "SELECT tenant_id, document_type, document_number, business_ref FROM brant_pol.issued_number ORDER BY 1, 2, 3" >"$DIR/numbers.after"
  fact numbers.issued_in_the_lost_time "$(comm -23 <(cut -f1-3 "$DIR/numbers.before" | sort) <(cut -f1-3 "$DIR/numbers.after" | sort) | wc -l)"
  local twice
  twice=$(sort -u "$DIR/numbers.before" "$DIR/numbers.after" | cut -f1-3 | uniq -d | wc -l)
  fact numbers.naming_two_documents "$twice"
  [ "$twice" = 0 ] || fail "a document number was issued to two documents"
  wait_for 300 "delivery of every event" delivered b
  fact b.dead_letters "$(sql b -c 'SELECT count(*) FROM brant_msg.dead_letter')"
  facts_of b after
  awk -F'\t' '$2 != 0 { bad = 1; print } END { exit bad }' "$DIR/after.hashes" || fail "a stored hash does not fit its row"
  fact b.hash_checks "$(awk -F'\t' '{ n += $3 } END { print NR " constraints over " n " rows hold" }' "$DIR/after.hashes")"
  site b exec -T backup /opt/brant/backup/agent.sh full >"$DIR/b.backup.log" 2>&1 || fail "a full backup of site B, see b.backup.log"
  fact b.full_backup "made, and the store read back: $(grep -c 'status: valid' "$DIR/b.backup.log") backups and their archive are intact"

  # 5. Damage in the store is noticed.
  local store=drill/idp-brant-backup/brant file
  verify() { site b exec -T backup /opt/brant/backup/agent.sh verify >>"$DIR/b.verify.log" 2>&1; }
  file=$(mc ls -r "$store/backup/brant" | awk '/F\/pg_data\/.*\.pgbi$/ { print $NF }' | tail -1)
  docker exec brant-dr-store sh -c "mc --insecure cp -q $store/backup/brant/$file /tmp/kept && cp /tmp/kept /tmp/changed &&
    dd if=/dev/urandom of=/tmp/changed bs=1 seek=1000 count=16 conv=notrunc && mc --insecure cp -q /tmp/changed $store/backup/brant/$file" >/dev/null 2>&1
  ! verify || fail "16 changed bytes in $file were not noticed"
  docker exec brant-dr-store mc --insecure cp -q /tmp/kept "$store/backup/brant/$file" >/dev/null
  file=$(mc ls -r "$store/archive/brant" | awk '$NF ~ /\/[0-9A-F]+-/ { print $NF }' | sort | tail -3 | head -1)
  docker exec brant-dr-store sh -c "mc --insecure cp -q $store/archive/brant/$file /tmp/kept && mc --insecure rm $store/archive/brant/$file" >/dev/null
  ! verify || fail "the missing segment $file was not noticed"
  docker exec brant-dr-store mc --insecure cp -q /tmp/kept "$store/archive/brant/$file" >/dev/null
  verify || fail "the store is damaged after both files are back, see b.verify.log"
  fact store.damage "a changed file and a missing segment were noticed; intact again with both back"

  # 6. A copy restored to the quiet moment, which archives nothing.
  unpack c
  cp -a "$OUTSIDE/envelope" "$DIR/c/site"
  sed -i "s/^COMPOSE_PROJECT_NAME=.*/COMPOSE_PROJECT_NAME=brant-dr-c/; s/^BRANT_IMAGES=.*/BRANT_IMAGES=brant-dr-b/; s/^BRANT_DB_ARCHIVE_MODE=.*/BRANT_DB_ARCHIVE_MODE=off/" "$DIR/c/site/site.env"
  sed -i "s/:$DB_PORT:/:$((DB_PORT + 2)):/" "$DIR/c/site/compose.override.yaml"
  cp "$DIR/b/site/secrets/backup_repository.conf" "$DIR/c/site/secrets/backup_repository.conf"
  step=$(now)
  site c run --rm restore "$quiet" >"$DIR/c.restore.log" 2>&1 || fail "restore to a time, see c.restore.log"
  site c up -d --wait db >"$DIR/c.db.log" 2>&1 || fail "the copy does not start, see c.db.log"
  fact c.restored_to_the_quiet_moment_s "$(since "$step")"
  facts_of c copy
  cmp "$DIR/quiet.digest" "$DIR/copy.digest" || fail "the copy differs from the database at the quiet moment"
  fact c.equals_the_quiet_moment "$(wc -l <"$DIR/copy.digest") tables, $(awk -F'\t' '{ n += $2 } END { print n }' "$DIR/copy.digest") rows"
  host end
  log "done; scripts/dr-drill.sh remove removes what it made"
}

remove() {
  local name
  for name in c b a; do remove_site "$name"; done # the copy runs on the images of site B
  docker rm -f -v brant-dr-id brant-dr-store >/dev/null 2>&1 || true
  docker volume rm brant-dr-store-data >/dev/null 2>&1 || true
  docker network rm brant-dr-outside >/dev/null 2>&1 || true
}

PACKAGE="${BRANT_DR_PACKAGE:-}"
case "${1:-}" in
  run) run ;;
  remove) remove ;;
  *) echo "usage: scripts/dr-drill.sh run|remove" >&2; exit 2 ;;
esac
