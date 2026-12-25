#!/usr/bin/env bash
# Upgrade-path test (ADR 0021) on a fresh Ubuntu 26.04 VM (Lima, macOS):
#
#   1. builds an earlier version from a git ref (default: the last commit) and the current tree,
#      and installs the earlier one with its own installer
#   2. fills it: owner, a project with a variable, an app with a generated domain
#   3. upgrades to the current tree the way that version's users would (its upgrade.sh when it can
#      hand over to the new one, otherwise the new installer), while requesting the app every
#      200 ms: no request may fail unless the upgrade said the edge restarts
#   4. checks the data, that a visitor over IPv6 comes with their own address (ADR 0136), the
#      pre-upgrade backup, and that the earlier version still starts on the new schema
#      (expand/contract)
#   5. upgrades again to a version whose upgrade script and edge definition differ: the script must
#      hand over, warn about the edge, and the app may go at most 3 s without an answer; an edge
#      recreated outside an upgrade must reach the apps again as soon
#   6. upgrades to a broken version that also changes the stack: it must roll back the database,
#      the stack files and the images
#   7. `upgrade.sh --check` reports the installed version as the newest
#   8. the dashboard's Upgrade button (ADR 0022), through the API: a wrong password is refused, the
#      upgrader upgrades to a release found in a release feed with its images.txt (a registry and a
#      feed in the VM stand in for GHCR and GitHub), a second start is refused while it runs, and
#      a release that never becomes healthy goes back on its own; the dashboard reads each result
#      after Servera restarted
#
# Needs Lima (brew install lima). Usage: scripts/upgrade-path-test.sh [--from REF] [--keep]
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
VM=servera-pathvm
FROM_REF=HEAD
KEEP=0
while [ $# -gt 0 ]; do
  case $1 in
    --from) FROM_REF=$2; shift 2 ;;
    --keep) KEEP=1; shift ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done
REG=ghcr.io/servera-build/servera
V0=v0.0.0-path.0 # the earlier version
V1=v0.0.0-path.1 # the current tree
V2=v0.0.0-path.2 # V1 with a different upgrade script and edge definition
V3=v0.0.0-path.3 # broken
V4=v0.0.0-path.4 # V1, upgraded to with the Upgrade button
V5=v0.0.0-path.5 # broken, upgraded to with the Upgrade button
WORK=$(mktemp -d)
ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')

step() { printf '\n\033[1;36m▸ %s\033[0m\n' "$*"; }
ok() { printf '\033[32m✔ %s\033[0m\n' "$*"; }
fail() { printf '\033[31m✖ %s\033[0m\n' "$*"; exit 1; }
vm() { limactl shell --workdir / "$VM" "$@"; }
vmsh() { vm sudo bash -c "$1"; }
check() { # DESC NEEDLE SHELL-COMMAND
  local out
  out=$(vmsh "$3" 2>&1 || true)
  if grep -qF -- "$2" <<<"$out"; then ok "$1"; else fail "$1: expected '$2' in: $(tail -c 400 <<<"$out")"; fi
}

cleanup() {
  if [ "$KEEP" -eq 0 ]; then limactl delete -f "$VM" >/dev/null 2>&1 || true; else echo "VM kept: limactl shell $VM"; fi
  git -C "$ROOT" worktree remove --force "$WORK/from" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT
command -v limactl >/dev/null || fail "install Lima first: brew install lima"

build() { # VERSION SOURCE-DIR [REGISTRY]
  for t in server agent; do
    docker build -q -f "$2/deploy/docker/Dockerfile" --target "$t" --platform "linux/$ARCH" \
      --build-arg VERSION="$1" -t "${3:-$REG}-$t:$1" "$2" >/dev/null
  done
}

step "Build $V0 from $FROM_REF and $V1 from the working tree"
git -C "$ROOT" worktree add --detach "$WORK/from" "$FROM_REF" >/dev/null 2>&1
# The registry the earlier version's own scripts name: before the move to servera-build (ADR 0074)
# it was another, and its installation keeps settings that name it.
REG0=$(sed -n 's/^REGISTRY=//p' "$WORK/from/scripts/install.sh" | head -1)
REG0=${REG0:-$REG}
build "$V0" "$WORK/from" "$REG0"
build "$V1" "$ROOT"
# V2: the same programs; an upgrade script and an edge definition that differ from V1's.
mkdir -p "$WORK/v2" "$WORK/v3"
cp "$ROOT/scripts/upgrade.sh" "$WORK/v2/upgrade.sh" && echo "# $V2" >>"$WORK/v2/upgrade.sh"
sed 's|^    container_name: servera-edge$|    container_name: servera-edge\n    labels: { dev.servera.test: "'"$V2"'" }|' \
  "$ROOT/deploy/production/compose.yaml" >"$WORK/v2/compose.yaml"
grep -q "dev.servera.test" "$WORK/v2/compose.yaml" || fail "could not change the edge definition for $V2"
printf 'FROM %s\nLABEL org.opencontainers.image.version=%s\nCOPY upgrade.sh compose.yaml /usr/local/share/servera/\n' "$REG-agent:$V1" "$V2" |
  docker build -q --platform "linux/$ARCH" -t "$REG-agent:$V2" -f - "$WORK/v2" >/dev/null
docker tag "$REG-server:$V1" "$REG-server:$V2"
# V3: a stack change and a control plane that never becomes healthy.
sed "s|$V2|$V3|" "$WORK/v2/compose.yaml" >"$WORK/v3/compose.yaml"
cp "$WORK/v2/upgrade.sh" "$WORK/v3/upgrade.sh"
printf 'FROM %s\nLABEL org.opencontainers.image.version=%s\nCOPY compose.yaml /usr/local/share/servera/\n' "$REG-agent:$V2" "$V3" |
  docker build -q --platform "linux/$ARCH" -t "$REG-agent:$V3" -f - "$WORK/v3" >/dev/null
printf 'FROM alpine:3.22\nLABEL org.opencontainers.image.version=%s\nENTRYPOINT ["sh", "-c", "sleep 2; exit 1"]\n' "$V3" |
  docker build -q --platform "linux/$ARCH" -t "$REG-server:$V3" - >/dev/null
# V4: the working tree built as another version; V5: V4's agent with a control plane that never
# becomes healthy. Both reach the VM through a registry, as releases do.
build "$V4" "$ROOT" # the programs report their version: the health check waits for V4's
printf 'FROM %s\nLABEL org.opencontainers.image.version=%s\n' "$REG-agent:$V4" "$V5" | docker build -q --platform "linux/$ARCH" -t "$REG-agent:$V5" - >/dev/null
printf 'FROM alpine:3.22\nLABEL org.opencontainers.image.version=%s\nENTRYPOINT ["sh", "-c", "sleep 2; exit 1"]\n' "$V5" |
  docker build -q --platform "linux/$ARCH" -t "$REG-server:$V5" - >/dev/null
docker save -o "$WORK/servera-$V0.tar" "$REG0-server:$V0" "$REG0-agent:$V0"
for v in "$V1" "$V2" "$V3" "$V4" "$V5"; do docker save -o "$WORK/servera-$v.tar" "$REG-server:$v" "$REG-agent:$v"; done
ok "images built"

step "Fresh Ubuntu 26.04 VM with $V0, installed by its own installer"
limactl delete -f "$VM" >/dev/null 2>&1 || true
limactl create --name "$VM" --cpus 4 --memory 6 --disk 40 --mount-none --tty=false template://ubuntu-26.04 >/dev/null 2>&1
limactl start "$VM" >/dev/null 2>&1
limactl copy "$WORK/from/scripts/install.sh" "$VM:/tmp/install-$V0.sh"
limactl copy "$ROOT/scripts/install.sh" "$VM:/tmp/install-$V1.sh"
for v in "$V0" "$V1" "$V2" "$V3" "$V4" "$V5"; do limactl copy "$WORK/servera-$v.tar" "$VM:/tmp/servera-$v.tar"; done
vmsh "bash /tmp/install-$V0.sh --version $V0 --images /tmp/servera-$V0.tar --panel-domain servera.test --apps-domain apps.servera.test --tls internal --yes" 2>&1 | tail -3
check "control plane on $V0" "\"$V0\"" "curl -fsS http://127.0.0.1:8080/healthz"

step "Data: owner, project, variable, app"
API="curl -fsSk --resolve servera.test:443:127.0.0.1 -c /tmp/jar -b /tmp/jar -H Content-Type:application/json -H Origin:https://servera.test https://servera.test/api/v1"
OWNER='"email":"owner@example.com","name":"Owner","password":"path-test-password-123"'
TOKEN=$(vmsh "sed -n 's/^SERVERA_SETUP_TOKEN=//p' /opt/servera/.env")
vmsh "$API/setup -d '{$OWNER${TOKEN:+,\"setupToken\":\"$TOKEN\"}}' >/dev/null" || fail "owner setup"
login() { vmsh "$API/auth/login -d '{\"email\":\"owner@example.com\",\"password\":\"path-test-password-123\"}' >/dev/null"; }
PROJECT=$(vmsh "$API/projects -d '{\"name\":\"pathtest\"}'" | python3 -c 'import sys,json; print(json.load(sys.stdin)["project"]["id"])')
ENV=$(vmsh "$API/projects/$PROJECT" | python3 -c 'import sys,json; print(json.load(sys.stdin)["environments"][0]["id"])')
SVC=$(vmsh "$API/projects/$PROJECT/services -d '{\"name\":\"hello\",\"source\":{\"type\":\"image\",\"image\":\"traefik/whoami:v1.10\"},\"deploy\":true}'" | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])')
vmsh "$API/services/$SVC/variables?environment=$ENV -X PATCH -d '{\"set\":{\"PATH_TEST\":\"kept-across-upgrades\"}}' >/dev/null" || fail "set a variable"
HOST=$(vmsh "$API/services/$SVC/domains?environment=$ENV -d '{}'" | python3 -c 'import sys,json; print(json.load(sys.stdin)["hostname"])')
APP="curl -fsSk --max-time 10 --resolve $HOST:443:127.0.0.1 https://$HOST/"
for _ in $(seq 1 60); do grep -q Hostname <<<"$(vmsh "$APP" 2>/dev/null)" && break; sleep 3; done
check "app answers on $HOST" "Hostname" "$APP"

# A public IPv6 address for the VM, and a visitor who comes over it from a network of their own (ADR 0136).
vmsh "ip netns add v6 && ip link add v6h type veth peer name v6p netns v6 && ip link set v6h up && ip addr add 2001:db8:6::1/64 dev v6h nodad &&
  ip -n v6 link set v6p up && ip -n v6 addr add 2001:db8:6::2/64 dev v6p nodad && ip -6 route add default via 2001:db8:6::2 metric 4000" || fail "give the VM an IPv6 address"
ipv6_visitor() { # DESC
  local visit="ip netns exec v6 curl -sk --max-time 5 --resolve '$HOST:443:[2001:db8:6::1]' https://$HOST/"
  for _ in $(seq 1 20); do grep -q 'X-Forwarded-For: 2001:db8:6::2' <<<"$(vmsh "$visit" 2>/dev/null)" && break; sleep 1; done
  check "$1: a visitor over IPv6 has their own address" "X-Forwarded-For: 2001:db8:6::2" "$visit"
}

# probe_start/probe_stop request the app every 200 ms during an upgrade and count failures.
probe_start() {
  vmsh "rm -f /tmp/probe.log; nohup bash -c 'while :; do echo \$(date +%s.%N) \$(curl -sk -o /dev/null -w \"%{http_code}\" --max-time 2 --resolve $HOST:443:127.0.0.1 https://$HOST/) >>/tmp/probe.log; sleep 0.2; done' >/dev/null 2>&1 & echo \$! >/tmp/probe.pid"
}
# probe_stop prints "failed total gap": gap is the longest time in milliseconds between two
# answered requests, which counts a request that waited as long as it waited (a count of failed
# requests does not: each one may have waited its two seconds).
probe_stop() {
  vmsh "kill \$(cat /tmp/probe.pid) 2>/dev/null; sleep 0.3; awk '{ n++; if (\$2 != 200) { f++; next } if (last) { g = \$1 - last; if (g > max) max = g } last = \$1 } END { printf \"%d %d %d\\n\", f, n, max * 1000 }' /tmp/probe.log"
}
data_kept() {
  login
  check "$1: project kept" "pathtest" "$API/projects/$PROJECT"
  check "$1: variable kept" "kept-across-upgrades" "$API/services/$SVC/variables?environment=$ENV"
  check "$1: domain kept" "$HOST" "$API/services/$SVC/domains?environment=$ENV"
}

step "Upgrade $V0 → $V1 the way $V0's users would"
if [ "$REG0" != "$REG" ]; then
  # The release that moves publishes the edge in the new registry too; here the VM's copy stands in.
  EV=$(sed -n 's|.*servera-edge:\([^}]*\)}.*|\1|p' "$ROOT/deploy/production/compose.yaml" | head -1)
  vmsh "docker tag $REG0-edge:$EV $REG-edge:$EV" || fail "no $REG0-edge:$EV on the VM to stand in for the new registry's"
fi
probe_start
if vmsh "grep -q SERVERA_UPGRADE_HANDOFF /opt/servera/upgrade.sh"; then
  # An upgrade script from before the move looks in its own registry; people are told to name the
  # new one (ADR 0074), as here.
  MOVED=""; [ "$REG0" = "$REG" ] || MOVED="--registry $REG"
  OUT=$(vmsh "docker load -q -i /tmp/servera-$V1.tar >/dev/null && /opt/servera/upgrade.sh --version $V1 --no-pull $MOVED" 2>&1) || { echo "$OUT"; fail "upgrade to $V1"; }
else
  OUT=$(vmsh "bash /tmp/install-$V1.sh --version $V1 --images /tmp/servera-$V1.tar --yes" 2>&1) || { echo "$OUT"; fail "upgrade to $V1"; }
fi
read -r FAILED TOTAL GAP <<<"$(probe_stop)"
echo "$OUT" | tail -4
check "control plane on $V1" "\"$V1\"" "curl -fsS http://127.0.0.1:8080/healthz"
if [ "$REG0" != "$REG" ]; then
  check "new databases' image is in the new registry" "$REG-postgres" "grep SERVERA_POSTGRES_IMAGE /opt/servera/.env"
fi
if grep -q "edge (Caddy)" <<<"$OUT"; then
  ok "the edge restarted (announced): $FAILED of $TOTAL requests failed, the longest gap $GAP ms"
else
  [ "$FAILED" -eq 0 ] && ok "the app answered all $TOTAL requests during the upgrade" || fail "$FAILED of $TOTAL requests failed while the edge did not change"
fi
data_kept "$V1"
ipv6_visitor "$V1"
# ADR 0042: the installation's administrator became a flag on the user; whoever owned a workspace
# before the upgrade administers the installation after it.
check "the owner still administers the installation" '"admin":true' "$API/me"
check "and reaches its settings" '"connected"' "$API/settings/cloudflare"
check "pre-upgrade backup written" "before-upgrade.dump" "ls /var/lib/servera/upgrade-backups/"
check "the stack definition is $V1's" "same" "cmp /opt/servera/compose.yaml <(docker run --rm --entrypoint cat $REG-agent:$V1 /usr/local/share/servera/compose.yaml) && echo same"

step "$V0 still starts on $V1's schema"
vmsh "set -a; . /opt/servera/.env; set +a; docker run -d --name path-old --network servera-system -p 127.0.0.1:8090:8080 \
  -e SERVERA_DATABASE_URL=postgres://servera:\$SERVERA_DB_PASSWORD@servera-db:5432/servera?sslmode=disable \
  -e SERVERA_SECRET_KEY=\$SERVERA_SECRET_KEY -e SERVERA_BASE_DOMAIN=\$SERVERA_BASE_DOMAIN -e SERVERA_PANEL_DOMAIN=\$SERVERA_PANEL_DOMAIN \
  -e SERVERA_STORAGE_ADMIN_TOKEN=\$SERVERA_STORAGE_ADMIN_TOKEN -e SERVERA_TLS_MODE=internal $REG0-server:$V0 >/dev/null"
for _ in $(seq 1 20); do vmsh "curl -fsS http://127.0.0.1:8090/healthz" >/dev/null 2>&1 && break; sleep 1; done
check "$V0 healthy on the new schema" "\"$V0\"" "curl -fsS http://127.0.0.1:8090/healthz"
OLDAPI="curl -fsS -c /tmp/oldjar -b /tmp/oldjar -H Content-Type:application/json -H Origin:http://127.0.0.1:8090 http://127.0.0.1:8090/api/v1"
vmsh "$OLDAPI/auth/login -d '{\"email\":\"owner@example.com\",\"password\":\"path-test-password-123\"}' >/dev/null" || fail "$V0 cannot sign in on the new schema"
check "$V0 reads the project and its variables" "kept-across-upgrades" "$OLDAPI/services/$SVC/variables?environment=$ENV"
vmsh "docker rm -f path-old >/dev/null"

step "Upgrade $V1 → $V2: a new upgrade script and a new edge"
vmsh "docker load -q -i /tmp/servera-$V2.tar >/dev/null"
probe_start
OUT=$(vmsh "/opt/servera/upgrade.sh --version $V2 --no-pull" 2>&1) || { echo "$OUT"; fail "upgrade to $V2"; }
read -r FAILED TOTAL GAP <<<"$(probe_stop)"
echo "$OUT" | tail -5
grep -q "Handing over" <<<"$OUT" && ok "handed over to $V2's upgrade script" || fail "no hand-over to the new upgrade script"
grep -q "edge (Caddy)" <<<"$OUT" && ok "the edge restart was announced" || fail "the edge changed without a warning"
check "the edge runs $V2's definition" "$V2" "docker inspect -f '{{index .Config.Labels \"dev.servera.test\"}}' servera-edge"
check "upgrade.sh is $V2's" "# $V2" "tail -1 /opt/servera/upgrade.sh"
ok "edge restart: $FAILED of $TOTAL requests failed, the longest gap $GAP ms"
[ "$GAP" -le 3000 ] || fail "the app went $GAP ms without an answer across the edge restart"
check "app answers after the edge restart" "Hostname" "$APP"
ipv6_visitor "after the edge restart"

step "An edge recreated outside an upgrade reaches the apps at once"
# Its new container starts on servera-system alone: the agent joins it to the environment
# networks when it starts, not at its next reconcile, 30 s later.
probe_start
vmsh "cd /opt/servera && docker compose --env-file .env up -d --force-recreate --no-deps servera-edge >/dev/null 2>&1"
sleep 6
read -r FAILED TOTAL GAP <<<"$(probe_stop)"
check "the edge is on the app's network again" "servera-env-" "docker inspect -f '{{range \$n, \$_ := .NetworkSettings.Networks}}{{\$n}} {{end}}' servera-edge"
ok "edge recreated: the longest gap $GAP ms ($FAILED of $TOTAL requests failed)"
[ "$GAP" -le 3000 ] || fail "the app went $GAP ms without an answer after the edge was recreated"
ipv6_visitor "after the edge was recreated"

step "Upgrade $V2 → $V3, which never becomes healthy"
vmsh "docker load -q -i /tmp/servera-$V3.tar >/dev/null"
set +e
OUT=$(vmsh "/opt/servera/upgrade.sh --version $V3 --no-pull --timeout 45" 2>&1)
RC=$?
set -e
echo "$OUT" | tail -4
[ $RC -ne 0 ] && grep -q "rolled back" <<<"$OUT" && ok "the upgrade failed and rolled back" || fail "no rollback: $OUT"
check "control plane back on $V2's images" "$REG-server:$V2" "grep SERVERA_SERVER_IMAGE /opt/servera/.env"
check "stack files restored" "$V2" "grep dev.servera.test /opt/servera/compose.yaml"
check "the edge runs $V2's definition again" "$V2" "docker inspect -f '{{index .Config.Labels \"dev.servera.test\"}}' servera-edge"
check "control plane healthy" "\"status\":\"ok\"" "curl -fsS http://127.0.0.1:8080/healthz"
check "app answers" "Hostname" "$APP"
data_kept "after the rollback"

step "upgrade.sh --check"
# From a release feed of the test's own: GitHub's would name the newest release there is.
vmsh "cp /opt/servera/.env /tmp/env.check
  printf '[{\"tag_name\":\"%s\",\"prerelease\":true}]' $V2 >/tmp/check.json; echo SERVERA_RELEASES_URL=file:///tmp/check.json >>/opt/servera/.env"
check "--check reports the newest version and changes nothing" "up to date" "/opt/servera/upgrade.sh --check"
# Without a feed, from the registry's latest image.
vmsh "docker tag $REG-agent:$V2 $REG-agent:latest; sed -i 's|^SERVERA_RELEASES_URL=.*|SERVERA_RELEASES_URL=file:///nowhere|' /opt/servera/.env"
check "and from the registry where the feed is out of reach" "up to date" "/opt/servera/upgrade.sh --check --no-pull"
vmsh "cat /tmp/env.check >/opt/servera/.env; rm /tmp/env.check /tmp/check.json"

step "The Upgrade button: a registry and a release feed in the VM"
# GHCR and GitHub's release feed, played by a registry on :5000 and a static feed on :8099.
vmsh "docker run -d --name path-registry --restart always -p 127.0.0.1:5000:5000 registry:2 >/dev/null"
for _ in $(seq 1 30); do vmsh "curl -fsS http://127.0.0.1:5000/v2/" >/dev/null 2>&1 && break; sleep 1; done
publish() { # VERSION → writes /tmp/feed/images-VERSION.txt from the images pushed by digest
  vmsh "docker load -q -i /tmp/servera-$1.tar >/dev/null
    mkdir -p /tmp/feed; : >/tmp/feed/images-$1.txt
    for t in server agent; do
      docker tag $REG-\$t:$1 localhost:5000/servera-\$t:$1 && docker push -q localhost:5000/servera-\$t:$1 >/dev/null
      echo \"\$t \$(docker image inspect -f '{{range .RepoDigests}}{{println .}}{{end}}' localhost:5000/servera-\$t:$1 | grep '^localhost:5000/')\" >>/tmp/feed/images-$1.txt
    done"
}
feed() { # VERSION: the feed lists it as the newest release
  vmsh "printf '[{\"tag_name\":\"%s\",\"prerelease\":true,\"html_url\":\"https://example.com\",\"body\":\"Test release.\",\"published_at\":\"2026-12-09T00:00:00Z\",\"assets\":[{\"name\":\"images.txt\",\"browser_download_url\":\"http://%s:8099/images-%s.txt\"}]}]' $1 \$(cat /tmp/feed/gw) $1 >/tmp/feed/releases.json"
}
publish "$V4"
publish "$V5"
GW=$(vmsh "docker network inspect servera-system -f '{{(index .IPAM.Config 0).Gateway}}'")
NET=$(vmsh "docker network inspect servera-system -f '{{(index .IPAM.Config 0).Subnet}}'")
vmsh "echo $GW >/tmp/feed/gw; ufw allow from $NET to any port 8099 >/dev/null 2>&1 || true
  pkill -f '^python3 -m http[.]server 8099' || true
  cd /tmp/feed && setsid -f python3 -m http.server 8099 --bind 0.0.0.0 </dev/null >/tmp/feed.log 2>&1"
feed "$V4"
vmsh "cd /opt/servera && sed -i '/^SERVERA_RELEASES_URL=/d; /^SERVERA_ALLOW_PRIVATE_DESTINATIONS=/d' .env &&
  printf 'SERVERA_RELEASES_URL=http://$GW:8099/releases.json\nSERVERA_ALLOW_PRIVATE_DESTINATIONS=true\nSERVERA_UPGRADE_REGISTRY=localhost:5000/servera\n' >>.env &&
  docker compose --env-file .env up -d servera-server servera-agent >/dev/null 2>&1"
for _ in $(seq 1 30); do vmsh "curl -fsS http://127.0.0.1:8080/healthz" >/dev/null 2>&1 && break; sleep 2; done
login
check "the feed's release is found" "\"updateAvailable\":true" "$API/system/version/check -X POST"
# The server just restarted: its agent reconnects within seconds.
for _ in $(seq 1 30); do vmsh "$API/system/upgrade" 2>/dev/null | grep '"available":true' >/dev/null && break; sleep 2; done
check "and the button can upgrade to it" "\"available\":true" "$API/system/upgrade"

upgrade_status() { vmsh "$API/system/upgrade" 2>/dev/null | python3 -c 'import sys,json; d=json.load(sys.stdin); s=d.get("status") or {}; print(s.get("state",""), s.get("version",""), "stale" if d.get("stale") else "", "|", s.get("detail",""))' 2>/dev/null || echo "restarting"; }
wait_upgrade() { # VERSION → the final state
  local st
  for _ in $(seq 1 200); do
    st=$(upgrade_status)
    case "$st" in "succeeded $1"* | "rolled-back $1"* | "failed $1"* | *stale*) echo "$st"; return ;; esac
    if [ "$st" = restarting ]; then login >/dev/null 2>&1 || true; fi
    sleep 3
  done
  echo "timeout: $st"
}

step "Upgrade $V2 → $V4 with the button"
check "a wrong password is refused" "password is not" "curl -sk --resolve servera.test:443:127.0.0.1 -c /tmp/jar -b /tmp/jar -H Content-Type:application/json -H Origin:https://servera.test https://servera.test/api/v1/system/upgrade -d '{\"version\":\"$V4\",\"password\":\"wrong\"}'"
probe_start
vmsh "$API/system/upgrade -d '{\"version\":\"$V4\",\"password\":\"path-test-password-123\"}'" >/dev/null || fail "the Upgrade button's request was refused"
check "a second start is refused while it runs" "already running" "curl -sk --resolve servera.test:443:127.0.0.1 -c /tmp/jar -b /tmp/jar -H Content-Type:application/json -H Origin:https://servera.test https://servera.test/api/v1/system/upgrade -d '{\"version\":\"$V4\",\"password\":\"path-test-password-123\"}'"
R=$(wait_upgrade "$V4")
read -r FAILED TOTAL GAP <<<"$(probe_stop)"
case "$R" in "succeeded $V4"*) ok "the dashboard reads: now on $V4" ;; *) vmsh "cat /var/lib/servera/upgrade/upgrade.log" | tail -30; fail "button upgrade: $R" ;; esac
check "control plane on $V4" "\"$V4\"" "curl -fsS http://127.0.0.1:8080/healthz"
check "running $V4's images by digest" "localhost:5000/servera-server@sha256:" "grep SERVERA_SERVER_IMAGE /opt/servera/.env"
ok "the app during the button upgrade: the longest gap $GAP ms ($FAILED of $TOTAL requests failed)"
[ "$GAP" -le 3000 ] || fail "the app went $GAP ms without an answer during the button upgrade"
data_kept "$V4"

step "Upgrade $V4 → $V5 with the button: it never becomes healthy"
feed "$V5"
login
check "the next release is found" "\"$V5\"" "$API/system/version/check -X POST"
# The one before is closed a few seconds after the page says it succeeded: only that is waited for.
for i in $(seq 1 20); do
  OUT=$(vmsh "${API/-fsSk/-sSk}/system/upgrade -d '{\"version\":\"$V5\",\"password\":\"path-test-password-123\"}'")
  grep -q "already running" <<<"$OUT" || break
  [ "$i" -lt 20 ] || fail "the update to $V4 is never closed: $OUT"
  sleep 3
done
[ -z "$OUT" ] && ok "$V5 starts, at try $i" || fail "start $V5: $OUT"
R=$(wait_upgrade "$V5")
case "$R" in "rolled-back $V5"*) ok "the dashboard reads: went back ($R)" ;; *) vmsh "cat /var/lib/servera/upgrade/upgrade.log" | tail -30; fail "no rollback: $R" ;; esac
check "control plane back on $V4" "\"$V4\"" "curl -fsS http://127.0.0.1:8080/healthz"
check "app answers" "Hostname" "$APP"
data_kept "after the button's rollback"

printf '\n\033[1;32mUpgrade-path test passed (from %s).\033[0m\n' "$FROM_REF"
