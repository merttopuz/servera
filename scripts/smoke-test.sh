#!/usr/bin/env bash
# End-to-end smoke test against a running Servera (default: the local dev stack).
#
# It signs in (or completes first-run setup), creates a project and then:
#   1. deploys a Docker image with a generated domain and checks it answers over HTTP
#   2. creates a PostgreSQL database, writes a row, takes a backup, deletes the row,
#      restores the backup and checks the row is back
#   3. builds an app from a Git repository with Railpack, wires DATABASE_URL by reference
#      and checks it answers over HTTP
#   4. lets two services crash, deletes one and the other's project, and checks neither still
#      counts on its server (a deployment left crashed kept the server from being removed)
#   5. pauses Postgres so its final backup fails, and checks that deleting it, or the project,
#      stops with the code final_backup_failed and deletes nothing; then that deleting it with
#      skipFinalBackup removes it
#
# Usage: SERVERA_URL=http://servera.localhost SERVERA_EMAIL=... SERVERA_PASSWORD=... scripts/smoke-test.sh
set -euo pipefail

URL=${SERVERA_URL:-http://servera.localhost}
EMAIL=${SERVERA_EMAIL:-admin@example.com}
PASSWORD=${SERVERA_PASSWORD:-correct-horse-battery}
REPO=${SMOKE_REPO:-railwayapp/railpack}
ROOT_DIR=${SMOKE_ROOT_DIR:-examples/python-flask}
# Pin the example to the Railpack release Servera embeds, so builder and example agree.
BRANCH=${SMOKE_BRANCH:-v0.45.0}
JAR=$(mktemp)
# Projects this test creates are deleted at the end; SERVERA_KEEP_TEST_PROJECTS=1 keeps them to
# look at after a failure.
CREATED=() # "id|name"
delete_created() {
  [ "${SERVERA_KEEP_TEST_PROJECTS:-0}" = 1 ] && return
  local p
  for p in "${CREATED[@]:-}"; do
    [ -n "$p" ] || continue
    curl -sS -o /dev/null -b "$JAR" -X DELETE "$URL/api/v1/projects/${p%%|*}" -H "Content-Type: application/json" \
      -H "Origin: $URL" -d "{\"confirmName\":\"${p#*|}\"}" || true
  done
}
trap 'delete_created; rm -f "$JAR"' EXIT

api() { # method path [json]
  local method=$1 path=$2 body=${3:-}
  curl -sS --fail-with-body -b "$JAR" -c "$JAR" -X "$method" "$URL/api/v1$path" \
    -H "Content-Type: application/json" -H "Origin: $URL" ${body:+-d "$body"}
}
json() { python3 -c "import sys,json; d=json.load(sys.stdin); print($1)"; }
# svc_docker <service-id> <docker command> [args...]: runs `docker <command> <container> args...` on
# the service's container, on whichever node runs it (the host, or a simulated node from
# scripts/dev-node.sh).
svc_docker() {
  local sid=$1 cmd=$2 ct
  shift 2
  ct=$(docker ps --filter "label=dev.servera.service=$sid" --format '{{.Names}}' | head -1)
  if [ -n "$ct" ]; then docker "$cmd" "$ct" "$@"; return; fi
  local node
  for node in $(docker ps --format '{{.Names}}' -f name='^servera-node[0-9]+$'); do
    ct=$(docker exec "$node" docker ps --filter "label=dev.servera.service=$sid" --format '{{.Names}}' | head -1)
    if [ -n "$ct" ]; then docker exec "$node" docker "$cmd" "$ct" "$@"; return; fi
  done
  echo "no running container for service $sid" >&2
  return 1
}
# svc_exec <service-id> <cmd...>: runs a command in the service's container.
svc_exec() { local sid=$1; shift; svc_docker "$sid" exec "$@"; }
# on_agents <cmd...>: runs a shell command in every node's agent container.
on_agents() {
  docker exec servera-agent sh -c "$1"
  if [ -n "$(docker ps -q -f name='^servera-node2$')" ]; then docker exec servera-node2 docker exec servera-agent sh -c "$1"; fi
}
step() { printf '\n\033[1;36m▸ %s\033[0m\n' "$*"; }
ok() { printf '\033[32m✔ %s\033[0m\n' "$*"; }
fail() { printf '\033[31m✖ %s\033[0m\n' "$*"; exit 1; }

wait_deploy() { # service env → waits until the newest deployment is final
  local sid=$1 env=$2 status
  for _ in $(seq 1 180); do
    status=$(api GET "/services/$sid/deployments?environment=$env&limit=1" | json 'd[0]["status"]+"|"+d[0]["statusDetail"]')
    case ${status%%|*} in
      active) ok "deployment active"; return 0 ;;
      failed|crashed|cancelled) echo "deployment ${status}"; return 1 ;;
    esac
    sleep 2
  done
  echo "timed out waiting for deployment ($status)"; return 1
}

step "Sign in"
if [ "$(api GET /setup | json 'd["needsSetup"]')" = "True" ]; then
  # The dev stack's token is in deploy/dev/.env; without one, the server generated it.
  SETUP_TOKEN=${SERVERA_SETUP_TOKEN:-$(sed -n 's/^SERVERA_SETUP_TOKEN=//p' "$(dirname "$0")/../deploy/dev/.env" 2>/dev/null)}
  [ -n "$SETUP_TOKEN" ] || SETUP_TOKEN=$(docker exec servera-server cat /var/lib/servera-server/setup-token)
  api POST /setup "{\"email\":\"$EMAIL\",\"name\":\"Admin\",\"password\":\"$PASSWORD\",\"setupToken\":\"$SETUP_TOKEN\"}" >/dev/null
else
  api POST /auth/login "{\"email\":\"$EMAIL\",\"password\":\"$PASSWORD\"}" >/dev/null
fi
ok "signed in as $EMAIL"

step "Create project"
NAME="smoke $(date +%H%M%S)"
P=$(api POST /projects "{\"name\":\"$NAME\"}")
PID=$(echo "$P" | json 'd["project"]["id"]'); ENV=$(echo "$P" | json 'd["environment"]["id"]')
CREATED+=("$PID|$NAME")
ok "project $PID"

step "1. Deploy a Docker image with a generated domain"
SID=$(api POST "/projects/$PID/services" '{"name":"whoami","source":{"type":"image","image":"traefik/whoami:latest"}}' | json 'd["id"]')
api PUT "/services/$SID/config?environment=$ENV" '{"source":{"type":"image","image":"traefik/whoami:latest"},"build":{},"deploy":{},"networking":{"port":80},"backup":{}}' >/dev/null
HOST=$(api POST "/services/$SID/domains?environment=$ENV" '{}' | json 'd["hostname"]')
api POST "/services/$SID/deployments?environment=$ENV" >/dev/null
wait_deploy "$SID" "$ENV"
for _ in $(seq 1 15); do grep -q "Hostname" <<<"$(curl -sf "http://$HOST/" || true)" && break; sleep 1; done
grep -q "Hostname" <<<"$(curl -sf "http://$HOST/" || true)" || { echo "image service did not answer"; exit 1; }
ok "http://$HOST answers"

step "2. PostgreSQL with backup and restore"
DB=$(api POST "/projects/$PID/services" '{"template":"postgres","name":"Postgres"}' | json 'd["id"]')
wait_deploy "$DB" "$ENV"
psql() { svc_exec "$DB" sh -c "PGPASSWORD=\$POSTGRES_PASSWORD psql -h 127.0.0.1 -U postgres -d app -tAc \"$1\""; }
for _ in $(seq 1 30); do psql "select 1" >/dev/null 2>&1 && break; sleep 1; done
psql "create table smoke(v text); insert into smoke values ('kept')" >/dev/null
B=$(api POST "/services/$DB/backups?environment=$ENV&wait=true")
[ "$(echo "$B" | json 'd["status"]')" = "succeeded" ] && ok "backup $(echo "$B" | json 'd["location"]') ($(echo "$B" | json 'd["sizeBytes"]') bytes)"
psql "delete from smoke" >/dev/null
[ "$(psql 'select count(*) from smoke')" = "0" ] && ok "row deleted" || fail "row deleted"
api POST "/backups/$(echo "$B" | json 'd["id"]')/restore" >/dev/null
[ "$(psql 'select v from smoke')" = "kept" ] && ok "row restored from backup" || fail "row restored from backup"

step "3. Build $REPO/$ROOT_DIR with Railpack"
APP=$(api POST "/projects/$PID/services" "{\"name\":\"web\",\"source\":{\"type\":\"repo\",\"repo\":\"$REPO\",\"branch\":\"$BRANCH\",\"rootDir\":\"$ROOT_DIR\"}}" | json 'd["id"]')
api PATCH "/services/$APP/variables?environment=$ENV" '{"set":{"DATABASE_URL":"${{Postgres.DATABASE_URL}}"}}' >/dev/null
RESOLVED=$(api GET "/services/$APP/variables?environment=$ENV" | json 'd["resolved"]["DATABASE_URL"]')
[[ "$RESOLVED" == postgresql://postgres:*@postgres.servera.internal:5432/app ]] && ok "DATABASE_URL reference resolves" || fail "DATABASE_URL reference resolves"
AHOST=$(api POST "/services/$APP/domains?environment=$ENV" '{}' | json 'd["hostname"]')
api POST "/services/$APP/deployments?environment=$ENV" >/dev/null
wait_deploy "$APP" "$ENV"
for _ in $(seq 1 15); do curl -sf "http://$AHOST/" >/dev/null && break; sleep 1; done
curl -sf "http://$AHOST/" >/dev/null || { echo "app did not answer"; exit 1; }
ok "http://$AHOST answers: $(curl -s "http://$AHOST/" | head -c 60)"

step "4. A crashed service, deleted with its project or alone, no longer counts on its server"
# Each runs for 20 seconds, past the 5 that make it healthy, then exits with an error and is not
# restarted: its deployment goes active, then crashed.
CNAME="smoke crash $(date +%H%M%S)"
P=$(api POST /projects "{\"name\":\"$CNAME\"}")
CPID=$(echo "$P" | json 'd["project"]["id"]'); CENV=$(echo "$P" | json 'd["environment"]["id"]')
CREATED+=("$CPID|$CNAME")
CRASHERS=()
for name in alone with-project; do
  sid=$(api POST "/projects/$CPID/services" "{\"name\":\"$name\",\"source\":{\"type\":\"image\",\"image\":\"busybox:1.37\"}}" | json 'd["id"]')
  api PUT "/services/$sid/config?environment=$CENV" '{"source":{"type":"image","image":"busybox:1.37"},"build":{},"deploy":{"startCommand":"sh -c \"sleep 20; exit 3\"","restartPolicy":"never"},"backup":{}}' >/dev/null
  api POST "/services/$sid/deployments?environment=$CENV" >/dev/null
  CRASHERS+=("$sid")
done
for sid in "${CRASHERS[@]}"; do
  st=""
  for _ in $(seq 1 60); do
    st=$(api GET "/services/$sid/deployments?environment=$CENV&limit=1" | json 'd[0]["status"]')
    case $st in crashed | failed | cancelled) break ;; esac
    sleep 2
  done
  [ "$st" = crashed ] || { echo "the service did not crash: $st"; exit 1; }
done
ok "both services crashed"
# A server counts a deployment until it is removed (deleting a node checks this).
left() { docker exec servera-db psql -U servera -d servera -Atc "select count(*) from deployments where service_id='$1' and status <> 'removed'"; }
api DELETE "/services/${CRASHERS[0]}" '{"confirmName":"alone"}' >/dev/null
[ "$(left "${CRASHERS[0]}")" = 0 ] || { echo "the deleted service still has a deployment that is not removed"; exit 1; }
ok "deleting the service removed its deployment"
api DELETE "/projects/$CPID" "{\"confirmName\":\"$CNAME\"}" >/dev/null
[ "$(left "${CRASHERS[1]}")" = 0 ] || { echo "the deleted project's service still has a deployment that is not removed"; exit 1; }
ok "deleting the project removed its service's deployment"

step "5. A failed final backup stops a delete, and says so with its code"
# A paused container refuses the backup's exec, so the final backup fails at once.
svc_docker "$DB" pause >/dev/null
delete() { # path json → the body, then the status on the last line
  curl -sS -b "$JAR" -w '\n%{http_code}' -X DELETE "$URL/api/v1$1" -H "Content-Type: application/json" \
    -H "Origin: $URL" -d "$2"
}
for target in "/services/$DB|{\"confirmName\":\"Postgres\"}" "/projects/$PID|{\"confirmName\":\"$NAME\"}"; do
  out=$(delete "${target%%|*}" "${target#*|}")
  status=${out##*$'\n'} body=${out%$'\n'*}
  if [ "$status" != 409 ] || [ "$(echo "$body" | json 'd.get("code")')" != final_backup_failed ]; then
    svc_docker "$DB" unpause >/dev/null
    echo "DELETE ${target%%|*} answered $status $body"; exit 1
  fi
  ok "DELETE ${target%%|*} stopped with final_backup_failed"
done
svc_docker "$DB" unpause >/dev/null
[ "$(psql 'select v from smoke')" = "kept" ] || { echo "Postgres lost its row"; exit 1; }
ok "nothing was deleted"
svc_docker "$DB" pause >/dev/null
out=$(delete "/services/$DB" '{"confirmName":"Postgres","skipFinalBackup":true}')
svc_docker "$DB" unpause >/dev/null 2>&1 || true # its container goes with it
[ "${out##*$'\n'}" = 204 ] || fail "DELETE /services/$DB with skipFinalBackup answered ${out//$'\n'/ }"
[ "$(curl -s -o /dev/null -w '%{http_code}' -b "$JAR" "$URL/api/v1/services/$DB")" = 404 ] || fail "Postgres is still there"
ok "deleting it with skipFinalBackup removes it"

printf '\n\033[1;32mSmoke test passed.\033[0m Project %s was left running for inspection.\n' "$PID"
