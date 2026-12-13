#!/usr/bin/env bash
# Point-in-time recovery for MySQL and MariaDB (ADR 0036) end to end against the local dev stack. For
# each: a backup records its binary log position; writes before and after a target second, with a log
# rotation among them; a restore to that second makes a new database holding exactly what was committed
# by then; a time before the first backup is refused; the source is unchanged; deleting the new MySQL
# database while it is restored ends the restore at once.
#
# Usage: scripts/mysql-pitr-test.sh [mysql|mariadb]...   (both by default)
set -euo pipefail

URL=${SERVERA_URL:-http://servera.localhost}
EMAIL=${SERVERA_EMAIL:-admin@example.com}
PASSWORD=${SERVERA_PASSWORD:-correct-horse-battery}
ENGINES=("${@:-mysql mariadb}")
[ $# -eq 0 ] && ENGINES=(mysql mariadb)
WORK=$(mktemp -d)
JAR=$WORK/cookies
P=""

ok() { printf '\033[32m✔ %s\033[0m\n' "$*"; }
fail() { printf '\033[31m✖ %s\033[0m\n' "$*"; exit 1; }
step() { printf '\n\033[1;36m▸ %s\033[0m\n' "$*"; }
api() { curl -sS --fail-with-body -b "$JAR" -c "$JAR" -X "$1" "$URL/api/v1$2" -H "Content-Type: application/json" -H "Origin: $URL" ${3:+-d "$3"}; }
status() { curl -s -o "$WORK/body" -w '%{http_code}' -b "$JAR" -X "$1" "$URL/api/v1$2" -H "Content-Type: application/json" -H "Origin: $URL" ${3:+-d "$3"}; }
json() { python3 -c "import sys,json; d=json.load(sys.stdin); print($1)"; }
expect() { [ "$2" = "$3" ] && ok "$1" || fail "$1: got '$2', want '$3'"; }
q() { python3 -c "import json,sys; print(json.dumps({'query': sys.argv[1], 'write': sys.argv[2] == 'w'}))" "$1" "${2:-r}"; }
sql() { api POST "/services/$1/database/query?environment=$ENV" "$(q "$2" "${3:-r}")"; }

cleanup() {
  [ -n "$P" ] && api DELETE "/projects/$P" '{"confirmName":"mysql-pitr-test","skipFinalBackup":true}' >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

api POST /auth/login "{\"email\":\"$EMAIL\",\"password\":\"$PASSWORD\"}" >/dev/null
RES=$(api POST /projects '{"name":"mysql-pitr-test"}')
P=$(echo "$RES" | json 'd["project"]["id"]')
ENV=$(echo "$RES" | json 'd["environment"]["id"]')

for engine in "${ENGINES[@]}"; do
  step "$engine: a database with a backup"
  DB=$(api POST "/projects/$P/services" "{\"template\":\"$engine\",\"deploy\":true}" | json 'd["id"]')
  for _ in $(seq 1 90); do [ "$(status POST "/services/$DB/database/query?environment=$ENV" "$(q 'select 1')")" = 200 ] && break; sleep 2; done
  sql "$DB" "create table t (id int primary key, v text); insert into t values (1, 'base')" w >/dev/null
  B=$(api POST "/services/$DB/backups?environment=$ENV&wait=true")
  expect "the backup succeeds" "$(echo "$B" | json 'd["status"]')" "succeeded"
  BACKUP_AT=$(echo "$B" | json 'd["createdAt"]')
  expect "and starts the restorable window" "$(api GET "/services/$DB/recovery?environment=$ENV" | json 'd["earliest"] is not None')" "True"

  step "$engine: writes around a target second"
  sleep 2
  sql "$DB" "insert into t values (2, 'after the backup')" w >/dev/null
  sql "$DB" "FLUSH BINARY LOGS" w >/dev/null # the target spans two log files
  sql "$DB" "update t set v = 'changed' where id = 1" w >/dev/null
  sleep 2
  TARGET=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  sleep 2
  sql "$DB" "insert into t values (3, 'after the target'); delete from t where id = 2" w >/dev/null
  expect "the source has moved on" "$(sql "$DB" "select group_concat(id order by id) from t" | json 'd["rows"][0][0]')" "1,3"

  step "$engine: restore to $TARGET"
  NEW=$(api POST "/services/$DB/pitr?environment=$ENV" "{\"targetTime\":\"$TARGET\"}")
  NID=$(echo "$NEW" | json 'd["id"]')
  expect "a new database holds what was committed by then" "$(sql "$NID" "select group_concat(concat(id, ':', v) order by id) from t" | json 'd["rows"][0][0]')" "1:changed,2:after the backup"
  expect "the source is unchanged" "$(sql "$DB" "select group_concat(id order by id) from t" | json 'd["rows"][0][0]')" "1,3"
  BEFORE=$(python3 -c "import datetime,sys; import re; t=datetime.datetime.fromisoformat(re.sub(r'\\.\\d+', '', sys.argv[1]).replace('Z','+00:00')); print((t-datetime.timedelta(minutes=5)).strftime('%Y-%m-%dT%H:%M:%SZ'))" "$BACKUP_AT")
  expect "a time before the first backup is refused" "$(status POST "/services/$DB/pitr?environment=$ENV" "{\"targetTime\":\"$BEFORE\"}")" "422"

  # MySQL only: a MariaDB database runs within seconds, often before the test can delete it.
  if [ "$engine" = mysql ]; then
    step "$engine: deleting the new database while it is restored ends the restore"
    status POST "/services/$DB/pitr?environment=$ENV" "{\"targetTime\":\"$TARGET\"}" >"$WORK/pitr-code" &
    PITR=$!
    RESTORING=""
    for _ in $(seq 1 120); do
      RESTORING=$(api GET "/projects/$P/canvas?environment=$ENV" | json "next((s['service']['id'] + ' ' + s['service']['name'] for s in d['services'] if '(restored' in s['service']['name'] and s['service']['id'] != '$NID'), '')")
      [ -n "$RESTORING" ] && break
      sleep 0.5
    done
    [ -n "$RESTORING" ] || fail "the restore made no new database"
    api DELETE "/services/${RESTORING%% *}" "$(python3 -c 'import json,sys; print(json.dumps({"confirmName": sys.argv[1]}))' "${RESTORING#* }")" >/dev/null
    for _ in $(seq 1 30); do kill -0 "$PITR" 2>/dev/null || break; sleep 1; done
    if kill -0 "$PITR" 2>/dev/null; then
      kill "$PITR"
      fail "the restore still waits 30 s after its database was deleted"
    fi
    expect "the restore ends, saying its database is gone" "$(cat "$WORK/pitr-code") $(json 'd["error"]' <"$WORK/body" | grep -o removed)" "409 removed"
  fi
done

printf '\n\033[1;32mMySQL point-in-time recovery test passed.\033[0m\n'
