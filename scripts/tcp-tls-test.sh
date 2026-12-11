#!/usr/bin/env bash
# TLS at the TCP proxy (ADR 0037), with each database's command-line client and with Node and
# Python drivers. Needs the dev stack (make dev), whose edge issues the proxy's certificate from its
# internal CA.
#
#   1. Postgres, MySQL, MariaDB, Valkey and MongoDB each get a TCP proxy, which requires TLS
#   2. each client connects with TLS, verifying the certificate and its host name, using the
#      public connection string where there is one
#   3. MySQL and MariaDB see a secure connection behind the proxy
#   4. plaintext is refused with an explanation
#   5. Node and Python drivers connect with the public connection strings as they are
#   6. with Require TLS off, plaintext works again; on again, the old public URL becomes the TLS one
#
# Usage: scripts/tcp-tls-test.sh
set -euo pipefail

URL=${SERVERA_URL:-http://servera.localhost}
EMAIL=${SERVERA_EMAIL:-admin@example.com}
PASSWORD=${SERVERA_PASSWORD:-correct-horse-battery}
JAR=$(mktemp)
WORK=$(mktemp -d)
PID=""
PAUSED=() # nodes this test stopped from taking work
NAME="tcp tls $(date +%H%M%S)"
cleanup() {
  if [ -n "$PID" ] && [ "${KEEP:-0}" != 1 ]; then
    curl -sS -o /dev/null -b "$JAR" -X DELETE "$URL/api/v1/projects/$PID" -H "Content-Type: application/json" \
      -H "Origin: $URL" -d "{\"confirmName\":\"$NAME\",\"skipFinalBackup\":true}" || true
  fi
  local n
  for n in "${PAUSED[@]:-}"; do
    [ -n "$n" ] && api PATCH "/nodes/$n" '{"schedulable":true}' >/dev/null 2>&1 || true
  done
  rm -rf "$JAR" "$WORK"
}
trap cleanup EXIT

api() {
  curl -sS --fail-with-body -b "$JAR" -c "$JAR" -X "$1" "$URL/api/v1$2" -H "Content-Type: application/json" \
    -H "Origin: $URL" ${3:+-d "$3"}
}
json() { python3 -c "import sys,json; d=json.load(sys.stdin); print($1)"; }
step() { printf '\n\033[1;36m▸ %s\033[0m\n' "$*"; }
ok() { printf '\033[32m✔ %s\033[0m\n' "$*"; }
fail() { printf '\033[31m✖ %s\033[0m\n' "$*"; exit 1; }
var() { api GET "/services/$1/variables?environment=$ENV" | json "d['resolved'].get('$2', '')"; }
wait_active() {
  for _ in $(seq 1 150); do
    case $(api GET "/services/$1/deployments?environment=$ENV&limit=1" | json 'd[0]["status"] if d else "none"') in
      active) return 0 ;;
      failed | crashed | cancelled) fail "deployment of $1 failed" ;;
    esac
    sleep 2
  done
  fail "$1 did not become active"
}
# client <port> <image> <cmd...>: a database client in a container, with the edge's CA at /ca.pem,
# for which the proxy's host name is the address of the proxy publishing <port> on Docker's bridge.
# (Docker Desktop's port forwarding on macOS now and then drops connections to a published port;
# on Linux, published ports are forwarded by the kernel.)
client() {
  local port=$1 image=$2 ip
  shift 2
  ip=$(docker inspect -f '{{.NetworkSettings.Networks.bridge.IPAddress}}' "$(docker ps -q --filter "name=-$port\$")")
  docker run --rm --add-host "$HOST:$ip" -v "$WORK/ca.pem:/ca.pem:ro" --entrypoint "" "$image" "$@"
}

api POST /auth/login "{\"email\":\"$EMAIL\",\"password\":\"$PASSWORD\"}" >/dev/null
# The databases run on this machine's node, whose proxy host the clients here can reach.
for n in $(api GET /nodes | json "' '.join(n['id'] for n in d if n['name']!='local' and n.get('schedulable'))"); do
  api PATCH "/nodes/$n" '{"schedulable":false}' >/dev/null
  PAUSED+=("$n")
done
P=$(api POST /projects "{\"name\":\"$NAME\"}")
PID=$(echo "$P" | json 'd["project"]["id"]')
ENV=$(echo "$P" | json 'd["environment"]["id"]')

step "1. Five databases with a TCP proxy each"
# svc_<template> and port_<template> hold each database's service id and public port (set with
# printf -v below: bash 3.2, macOS's, has no associative arrays).
svc_postgres="" svc_mysql="" svc_mariadb="" svc_valkey="" svc_mongo=""
port_postgres="" port_mysql="" port_mariadb="" port_valkey="" port_mongo=""
for t in postgres mysql mariadb valkey mongo; do
  id=$(api POST "/projects/$PID/services" "{\"template\":\"$t\"}" | json 'd["id"]')
  printf -v "svc_$t" '%s' "$id"
  api POST "/services/$id/deployments?environment=$ENV" >/dev/null
done
for t in postgres mysql mariadb valkey mongo; do
  id_var="svc_$t"
  wait_active "${!id_var}"
  px=$(api POST "/services/${!id_var}/tcp-proxies?environment=$ENV" '{}')
  printf -v "port_$t" '%s' "$(echo "$px" | json 'd["publicPort"]')"
  [ "$(echo "$px" | json 'd["requireTls"]')" = True ] || fail "$t: a new proxy should require TLS"
  HOST=$(echo "$px" | json 'd["domain"]')
done
ok "proxies on $HOST: postgres:$port_postgres mysql:$port_mysql mariadb:$port_mariadb valkey:$port_valkey mongo:$port_mongo"
docker exec servera-edge cat /data/caddy/pki/authorities/local/root.crt >"$WORK/ca.pem"

step "2. Each client connects over TLS and verifies the certificate"
PG_URL=$(var "$svc_postgres" DATABASE_PUBLIC_URL)
[[ "$PG_URL" == *"sslmode=require" ]] || fail "DATABASE_PUBLIC_URL does not ask for TLS: $PG_URL"
for _ in $(seq 1 45); do # the agent copies the certificate on its next pass
  out=$(client "$port_postgres" postgres:18 psql "$PG_URL&sslrootcert=/ca.pem" -Atc 'select 1' 2>&1 || true)
  [ "$out" = 1 ] && break
  sleep 2
done
[ "$out" = 1 ] || fail "psql over TLS: $out"
out=$(client "$port_postgres" postgres:18 psql "${PG_URL/sslmode=require/sslmode=verify-full}&sslrootcert=/ca.pem" -Atc 'select current_user' 2>&1 || true)
[ "$out" = postgres ] || fail "psql verify-full: $out"
out=$(client "$port_postgres" postgres:18 psql "${PG_URL/sslmode=require/sslmode=verify-full}&sslrootcert=/ca.pem&sslnegotiation=direct" -Atc 'select 2' 2>&1 || true)
[ "$out" = 2 ] || fail "psql direct TLS: $out"
ok "Postgres: psql with sslmode=verify-full, and with Postgres 17's direct TLS"

MY_PW=$(var "$svc_mysql" MYSQL_ROOT_PASSWORD)
for _ in $(seq 1 45); do # MySQL creates its users after the deployment counts as running
  out=$(client "$port_mysql" mysql:9.7 mysql -h "$HOST" -P "$port_mysql" -uroot "-p$MY_PW" --ssl-mode=VERIFY_IDENTITY --ssl-ca=/ca.pem \
    -N -e "SELECT CONCAT('cipher=', VARIABLE_VALUE) FROM performance_schema.session_status WHERE VARIABLE_NAME='Ssl_cipher'" 2>&1 | grep -v Warning || true)
  [[ "$out" == cipher=TLS* ]] && break
  sleep 2
done
[[ "$out" == cipher=TLS* ]] || fail "mysql over TLS: $out"
ok "MySQL: mysql with ssl-mode=VERIFY_IDENTITY; the database sees TLS too ($out)"

MA_PW=$(var "$svc_mariadb" MYSQL_ROOT_PASSWORD)
for _ in $(seq 1 45); do
  out=$(client "$port_mariadb" mariadb:12.3 mariadb -h "$HOST" -P "$port_mariadb" -uroot "-p$MA_PW" --ssl --ssl-verify-server-cert --ssl-ca=/ca.pem \
    -N -e "SHOW STATUS LIKE 'Ssl_cipher'" 2>&1 || true)
  [[ "$out" == *TLS* ]] && break
  sleep 2
done
[[ "$out" == *TLS* ]] || fail "mariadb over TLS: $out"
ok "MariaDB: mariadb with --ssl-verify-server-cert; the database sees TLS too"

RD_URL=$(var "$svc_valkey" REDIS_PUBLIC_URL)
[[ "$RD_URL" == rediss://* ]] || fail "REDIS_PUBLIC_URL is not rediss://: $RD_URL"
out=$(client "$port_valkey" valkey/valkey:9 valkey-cli --no-auth-warning -u "$RD_URL" --cacert /ca.pem PING 2>&1 || true)
[ "$out" = PONG ] || fail "valkey-cli over TLS: $out"
ok "Valkey: valkey-cli with rediss:// and the certificate checked"

MG_URL=$(var "$svc_mongo" MONGO_PUBLIC_URL)
[[ "$MG_URL" == *"tls=true"* ]] || fail "MONGO_PUBLIC_URL does not ask for TLS: $MG_URL"
out=$(client "$port_mongo" mongo:8 mongosh "$MG_URL&tlsCAFile=/ca.pem" --quiet --eval 'db.runCommand({ping:1}).ok' 2>&1 || true)
[ "$out" = 1 ] || fail "mongosh over TLS: $out"
ok "MongoDB: mongosh with tls=true and the certificate checked"

step "3. Plaintext is refused, with an explanation"
out=$(client "$port_postgres" postgres:18 psql "${PG_URL/sslmode=require/sslmode=disable}" -Atc 'select 1' 2>&1 || true)
[[ "$out" == *"requires TLS"* ]] || fail "psql plaintext: $out"
out=$(client "$port_mysql" mysql:9.7 mysql -h "$HOST" -P "$port_mysql" -uroot "-p$MY_PW" --ssl-mode=DISABLED -e 'select 1' 2>&1 || true)
[[ "$out" == *"requires TLS"* ]] || fail "mysql plaintext: $out"
out=$(client "$port_valkey" valkey/valkey:9 valkey-cli --no-auth-warning -u "${RD_URL/rediss:/redis:}" PING 2>&1 || true)
[[ "$out" == *"requires TLS"* ]] || fail "valkey-cli plaintext: $out"
out=$(client "$port_mongo" mongo:8 mongosh "${MG_URL/tls=true/tls=false}" --quiet --eval 'db.runCommand({ping:1}).ok' 2>&1 || true)
[ "$out" != 1 ] || fail "mongosh plaintext was let in"
ok "psql, mysql and valkey-cli are told the port requires TLS; mongosh is disconnected"

step "4. Drivers: node-postgres, mysql2, ioredis, the MongoDB driver and psycopg"
docker build -q -t servera/tcp-tls-clients:dev "$(dirname "$0")/tcp-tls-clients" >/dev/null
drv() { # drv <port> <cmd...>: a driver check with the edge's CA trusted
  local port=$1
  shift
  # The checks print their result or error on stdout; node-postgres warns on stderr that it reads
  # sslmode=require as verify-full, which is what this proves.
  client "$port" servera/tcp-tls-clients:dev env NODE_EXTRA_CA_CERTS=/ca.pem "$@" 2>/dev/null || true
}
MY_URL=$(var "$svc_mysql" MYSQL_PUBLIC_URL)
out=$(drv "$port_postgres" node check.mjs pg "$PG_URL")
[ "$out" = 1 ] || fail "node-postgres with DATABASE_PUBLIC_URL as it is: $out"
out=$(drv "$port_mysql" node check.mjs mysql2 "$MY_URL")
[ "$out" = 1 ] || fail "mysql2 with ssl: {}: $out"
out=$(drv "$port_valkey" node check.mjs ioredis "$RD_URL")
[ "$out" = 1 ] || fail "ioredis with REDIS_PUBLIC_URL: $out"
out=$(drv "$port_mongo" node check.mjs mongodb "$MG_URL")
[ "$out" = 1 ] || fail "the MongoDB driver with MONGO_PUBLIC_URL: $out"
out=$(drv "$port_postgres" python3 check.py "$PG_URL")
[ "$out" = 1 ] || fail "psycopg with DATABASE_PUBLIC_URL: $out"
ok "each driver connects with the public URL as it is and verifies the certificate (psycopg encrypts, as libpq's require does)"

step "5. Require TLS off and on again"
PGP=$(api GET "/services/$svc_postgres/tcp-proxies?environment=$ENV" | json 'd[0]["id"]')
api PATCH "/tcp-proxies/$PGP" '{"requireTls":false}' >/dev/null
for _ in $(seq 1 45); do
  out=$(client "$port_postgres" postgres:18 psql "${PG_URL/sslmode=require/sslmode=disable}" -Atc 'select 3' 2>&1 || true)
  [ "$out" = 3 ] && break
  sleep 2
done
[ "$out" = 3 ] || fail "plaintext with Require TLS off: $out"
ok "with Require TLS off, a plaintext client connects"
# An older proxy's connection string, as created before this release, moves to TLS when required.
plain=$(api GET "/services/$svc_postgres/variables?environment=$ENV" | json "[v['value'] for v in d['variables'] if v['key']=='DATABASE_PUBLIC_URL'][0]")
api PATCH "/services/$svc_postgres/variables?environment=$ENV" "{\"set\":{\"DATABASE_PUBLIC_URL\":\"${plain%\?sslmode=require}\"}}" >/dev/null
api PATCH "/tcp-proxies/$PGP" '{"requireTls":true}' >/dev/null
now=$(api GET "/services/$svc_postgres/variables?environment=$ENV" | json "[v['value'] for v in d['variables'] if v['key']=='DATABASE_PUBLIC_URL'][0]")
[ "$now" = "$plain" ] || fail "the old public URL was not moved to TLS: $now"
ok "turning it on moves an old default DATABASE_PUBLIC_URL to sslmode=require"

printf '\n\033[1;32mTLS at the TCP proxy works for every database.\033[0m\n'
