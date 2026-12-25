#!/usr/bin/env bash
# Upgrade (or downgrade) a Servera installation, safely (ADR 0015, ADR 0021):
#
#   1. resolves the version (the newest release unless one is given) and checks its images exist,
#      pulling them if needed
#   2. takes the new version's stack definition and upgrade script from its agent image; when that
#      script differs from this one, hands over to it, so each release upgrades itself
#   3. backs up the control-plane database (pg_dump, verified), the current images and stack files;
#      when the new version's database is a newer PostgreSQL major, moves the data to it once Servera
#      has stopped, every table's rows counted on both sides (ADR 0071)
#   4. installs the new stack files, switches the images in .env and restarts the stack, an agent of
#      v0.1.0-rc.45 or before ahead of the control plane (ADR 0117). Running apps keep serving; when the
#      edge's own definition changes it restarts too, which is said first
#   5. waits until the control plane is healthy and reports the expected version, and the agent
#      has reconnected
#   6. if that does not happen in time, rolls back: restores the database from the backup (the new
#      version may have written data the old one does not expect), the previous stack files and
#      images, and waits until they are healthy again
#
# Installed as /opt/servera/upgrade.sh; the installer calls it for upgrades.
#
#   sudo /opt/servera/upgrade.sh                    # to the newest release
#   sudo /opt/servera/upgrade.sh --check            # only show installed and newest version
#   sudo /opt/servera/upgrade.sh --version v0.4.0
#   sudo /opt/servera/upgrade.sh --agent-only       # worker nodes, after the control plane
#
# Flags:
#   --version V          use <registry>-{server,agent}:V (default: the newest release)
#   --check              print the installed and the newest version, change nothing
#   --registry PREFIX    image prefix (default ghcr.io/servera-build/servera)
#   --server-image IMG   control-plane image (overrides --version)
#   --agent-image IMG    agent image (overrides --version)
#   --dir DIR            installation directory (default /opt/servera)
#   --compose-file F     compose file (default DIR/compose.yaml)
#   --env-file F         env file holding SERVERA_*_IMAGE (default DIR/.env)
#   --backup-dir DIR     where pre-upgrade backups go (default /var/lib/servera/upgrade-backups)
#   --health-url URL     control-plane health URL (default http://127.0.0.1:8080/healthz)
#   --timeout SECONDS    how long to wait for health (default 180)
#   --no-pull            the images are already present locally
#   --agent-only         nodes without a control plane: switch the agent image only
#   --keep-stack         keep the current stack files (development and tests)
set -euo pipefail

DIR=/opt/servera
COMPOSE_FILE=""
ENV_FILE=""
BACKUP_DIR=/var/lib/servera/upgrade-backups
HEALTH_URL=http://127.0.0.1:8080/healthz
TIMEOUT=180
REGISTRY=ghcr.io/servera-build/servera
VERSION=""
NEW_SERVER=""
NEW_AGENT=""
PULL=1
AGENT_ONLY=0
CHECK=0
KEEP_STACK=0
PASS=() # options handed to the new version's script unchanged

log()  { printf '\033[1;36m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case $1 in
    --version)      VERSION=$2; shift 2 ;;
    --check)        CHECK=1; shift ;;
    --registry)     REGISTRY=$2; PASS+=("$1" "$2"); shift 2 ;;
    --server-image) NEW_SERVER=$2; shift 2 ;;
    --agent-image)  NEW_AGENT=$2; shift 2 ;;
    --dir)          DIR=$2; PASS+=("$1" "$2"); shift 2 ;;
    --compose-file) COMPOSE_FILE=$2; PASS+=("$1" "$2"); shift 2 ;;
    --env-file)     ENV_FILE=$2; PASS+=("$1" "$2"); shift 2 ;;
    --backup-dir)   BACKUP_DIR=$2; PASS+=("$1" "$2"); shift 2 ;;
    --health-url)   HEALTH_URL=$2; PASS+=("$1" "$2"); shift 2 ;;
    --timeout)      TIMEOUT=$2; PASS+=("$1" "$2"); shift 2 ;;
    --no-pull)      PULL=0; shift ;;
    --agent-only)   AGENT_ONLY=1; PASS+=("$1"); shift ;;
    --keep-stack)   KEEP_STACK=1; PASS+=("$1"); shift ;;
    -h|--help)      awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
done
COMPOSE_FILE=${COMPOSE_FILE:-$DIR/compose.yaml}
ENV_FILE=${ENV_FILE:-$DIR/.env}
[ -f "$COMPOSE_FILE" ] || die "no compose file at $COMPOSE_FILE"
[ -f "$ENV_FILE" ] || die "no env file at $ENV_FILE"

compose() { docker compose --project-directory "$DIR" -f "$COMPOSE_FILE" --env-file "$ENV_FILE" "$@"; }
# up runs `compose up -d` quietly and shows compose's output only when it fails.
up() {
  local out
  if ! out=$(compose up -d "$@" 2>&1); then
    printf '%s\n' "$out" >&2
    return 1
  fi
}
env_get() { sed -n "s/^$1=//p" "$ENV_FILE" | tail -1; }
# move_registry points image settings that name the registry Servera published to before its
# repository moved to the servera-build organization (ADR 0074) at the organization's registry:
# new databases, functions and the edge would otherwise look there for versions that exist only
# in the new one. Containers that run keep the image they were made with; the old images stay.
#
# An installation built from source names images its servers built (servera/postgres:…). Moved to a
# published version it has none of that version's, and nothing builds them any more: they come from the
# registry then too, the edge as the new stack file names it.
move_registry() {
  local k v from=""
  case $NEW_AGENT in
    local/*) ;; # copied to a witness, which runs none of them
    */servera-agent[:@]*) from=${NEW_AGENT%-agent[:@]*} ;;
  esac
  if [ -n "$from" ]; then
    for k in SERVERA_POSTGRES_IMAGE SERVERA_FUNCTION_IMAGE SERVERA_EDGE_IMAGE; do
      case $(env_get "$k" | tr -d "\"'") in
        servera/postgres:*) env_set "$k" "'$from-postgres:<major>-<version>'" ;;
        servera/function-*) env_set "$k" "'$from-function-<runtime>:<version>'" ;;
        servera/edge:*) env_unset "$k" ;;
      esac
    done
  fi
  for k in SERVERA_POSTGRES_IMAGE SERVERA_FUNCTION_IMAGE SERVERA_EDGE_IMAGE; do
    v=$(env_get "$k")
    case $v in
      *ghcr.io/tayfunerbilen/servera-*) env_set "$k" "$(printf '%s' "$v" | sed 's#ghcr\.io/tayfunerbilen/#ghcr.io/servera-build/#')" ;;
    esac
  done
}
env_set() { # key value
  if grep -q "^$1=" "$ENV_FILE"; then
    local tmp
    tmp=$(mktemp "$ENV_FILE.XXXXXX") # six X: busybox's mktemp (the upgrader's) wants them
    awk -v k="$1" -v v="$2" 'BEGIN{FS=OFS="="} $1==k {print k"="v; next} {print}' "$ENV_FILE" >"$tmp"
    chmod --reference="$ENV_FILE" "$tmp" 2>/dev/null || chmod 600 "$tmp"
    mv "$tmp" "$ENV_FILE"
  else
    echo "$1=$2" >>"$ENV_FILE"
  fi
}
env_unset() { # key…: without them, the file keeps its place and its rights
  local tmp k
  tmp=$(mktemp "$ENV_FILE.XXXXXX")
  cat "$ENV_FILE" >"$tmp"
  for k in "$@"; do sed -i.old "/^$k=/d" "$tmp"; done
  rm -f "$tmp.old"
  chmod --reference="$ENV_FILE" "$tmp" 2>/dev/null || chmod 600 "$tmp"
  mv "$tmp" "$ENV_FILE"
}
image_version() { docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.version"}}' "$1" 2>/dev/null || true; }

# on_exit runs however the script ends. Once the switch has begun (SWITCHING=1), an unexpected
# failure (a command that fails under set -e) must not leave the stack half switched: the previous
# stack files, images and database come back, as when the new version does not become healthy.
CLEANUP_STACK=0
SWITCHING=0
on_exit() {
  local rc=$?
  trap - EXIT
  if [ "$rc" -ne 0 ] && [ "$SWITCHING" = 1 ]; then
    SWITCHING=0
    warn "the upgrade stopped half way (exit $rc); going back to the previous version"
    if roll_back; then
      printf '\033[1;31merror:\033[0m %s\n' "the upgrade stopped half way and was rolled back to ${OLD_SERVER:-$OLD_AGENT}" >&2
    else
      printf '\033[1;31merror:\033[0m %s\n' "the upgrade stopped half way and going back did not become healthy; see docker logs servera-server" >&2
    fi
  fi
  [ "$CLEANUP_STACK" = 0 ] || rm -rf "$STACK_NEW"
  exit "$rc"
}
trap on_exit EXIT

OLD_SERVER=$(env_get SERVERA_SERVER_IMAGE)
OLD_AGENT=$(env_get SERVERA_AGENT_IMAGE)
OLD_IMAGES=$(grep -E '^SERVERA_(POSTGRES|FUNCTION|EDGE)_IMAGE=' "$ENV_FILE" || true)
# restore_images puts back the settings that move_registry changed.
restore_images() {
  env_unset SERVERA_POSTGRES_IMAGE SERVERA_FUNCTION_IMAGE SERVERA_EDGE_IMAGE
  [ -z "$OLD_IMAGES" ] || printf '%s\n' "$OLD_IMAGES" >>"$ENV_FILE"
}

# ---- 1. version and images ---------------------------------------------------------------------

# newest_release prints the newest release this installation can move to, as the dashboard offers
# it (ADR 0069): final releases, and release candidates too when the installed version is one. It
# reads the release feed the control plane reads (SERVERA_RELEASES_URL in .env, GitHub's list of
# releases by default), which lists them newest first. Prints nothing when the feed is out of reach.
newest_release() { # installed version
  local feed list pairs
  feed=$(env_get SERVERA_RELEASES_URL | tr -d "\"'")
  feed=${feed:-https://api.github.com/repos/servera-build/servera/releases?per_page=30}
  command -v curl >/dev/null || return 0
  list=$(curl -fsSL -m 20 -H 'Accept: application/vnd.github+json' "$feed" 2>/dev/null) || return 0
  # One "tag prerelease" pair per line, in the list's order (as get.sh reads it).
  pairs=$(printf '%s' "$list" | tr ',' '\n' | sed -n 's/.*"tag_name": *"\([^"]*\)".*/T \1/p; s/.*"prerelease": *\([a-z]*\).*/P \1/p' |
    awk '$1=="T"{t=$2} $1=="P"{print t, $2}')
  case $1 in
    *-*) printf '%s\n' "$pairs" | awk '$1 ~ /^v[0-9]/ && NF==2 {print $1; exit}' ;;
    *)   printf '%s\n' "$pairs" | awk '$1 ~ /^v[0-9]/ && $2=="false" {print $1; exit}' ;;
  esac
}

# Without --version, the newest release from the feed. Where the feed is out of reach (no
# internet but a registry mirror), the version label of the registry's `latest` image, which only
# final releases move. The exact version is what gets pinned in .env.
if [ -z "$VERSION" ] && [ -z "$NEW_SERVER$NEW_AGENT" ]; then
  VERSION=$(newest_release "$(image_version "$OLD_AGENT")")
  if [ -z "$VERSION" ]; then
    if [ "$PULL" -eq 1 ]; then
      docker pull -q "$REGISTRY-agent:latest" >/dev/null ||
        die "cannot find the newest release: the release feed is out of reach and $REGISTRY-agent:latest could not be pulled; pass --version"
    fi
    VERSION=$(image_version "$REGISTRY-agent:latest")
    [ -n "$VERSION" ] || die "$REGISTRY-agent:latest carries no version; pass --version"
  fi
fi
if [ "$CHECK" -eq 1 ]; then
  installed=$(image_version "$OLD_AGENT")
  printf 'Installed: %s\nNewest:    %s\n' "${installed:-${OLD_AGENT:-unknown}}" "${VERSION:-$NEW_AGENT}"
  if [ -n "$VERSION" ] && [ "${installed#v}" = "${VERSION#v}" ]; then
    echo "Servera is up to date."
  else
    echo "Upgrade with: sudo $DIR/upgrade.sh${VERSION:+ --version $VERSION}"
  fi
  exit 0
fi
if [ -n "$VERSION" ]; then
  NEW_SERVER=${NEW_SERVER:-$REGISTRY-server:$VERSION}
  NEW_AGENT=${NEW_AGENT:-$REGISTRY-agent:$VERSION}
fi
[ -n "$NEW_AGENT" ] || die "pass --version or --agent-image"
[ "$AGENT_ONLY" -eq 1 ] || [ -n "$NEW_SERVER" ] || die "pass --version or --server-image"
[ "$AGENT_ONLY" -eq 0 ] || NEW_SERVER=""

for img in $NEW_SERVER $NEW_AGENT; do
  if [ "$PULL" -eq 1 ]; then
    log "Pulling $img"
    docker pull -q "$img" >/dev/null || die "cannot pull $img (for a private registry: docker login ghcr.io)"
  else
    docker image inspect "$img" >/dev/null 2>&1 || die "image $img is not present"
  fi
done

# One change of this server at a time: an update never runs beside another one, nor while Servera is
# moving to or from this server (ADR 0115). Descriptor 9 stays open across the handover below, and
# upgrader.sh has taken the lock already.
if [ -z "${SERVERA_UPGRADE_LOCKED:-}" ] && command -v flock >/dev/null; then
  mkdir -p /var/lib/servera/upgrade
  exec 9>/var/lib/servera/upgrade/lock
  flock -n 9 || die "another update is running, or Servera is moving to or from this server; try again when it has finished"
  export SERVERA_UPGRADE_LOCKED=1
fi
# Between the old secrets and the new ones (ADR 0116) there is no database to go back to. Once .env and
# the database go together there is, even when that run could not finish: an update may be what helps.
[ "$AGENT_ONLY" -eq 1 ] || [ ! -d /var/lib/servera/rotate-secrets/unfinished ] ||
  [ -e /var/lib/servera/rotate-secrets/unfinished/together ] ||
  die "Servera's secrets are being replaced, and that is not finished: run sudo $DIR/rotate-secrets.sh first"

agent_connected_since() { # RFC 3339 time
  docker logs --since "$1" servera-agent 2>&1 | grep -c '"connected to control plane"' >/dev/null
}
wait_healthy() { # expected-version-or-empty since
  local deadline=$((SECONDS + TIMEOUT)) body
  while [ $SECONDS -lt $deadline ]; do
    if [ "$AGENT_ONLY" -eq 0 ]; then
      body=$(curl -fsS "$HEALTH_URL" 2>/dev/null || true)
      # Compare versions without a leading "v" (v1.2.3 and 1.2.3 are the same release).
      if [ -n "$body" ] && { [ -z "$1" ] || grep -qE "\"version\":\"v?$(sed 's/[.]/\\./g' <<<"${1#v}")\"" <<<"$body"; } && agent_connected_since "$2"; then
        return 0
      fi
    elif agent_connected_since "$2"; then
      return 0
    fi
    sleep 3
  done
  return 1
}

# Nothing to do when the running containers already use exactly these images (for example the
# installer run again with the same version): restarting nothing means no agent reconnect to
# wait for, and rolling back would only restore a needless backup.
running_image() { docker inspect -f '{{.Image}}' "$1" 2>/dev/null || true; }
image_id() { docker image inspect -f '{{.Id}}' "$1" 2>/dev/null || echo "none:$1"; }
if [ "$(running_image servera-agent)" = "$(image_id "$NEW_AGENT")" ] &&
  { [ "$AGENT_ONLY" -eq 1 ] || [ "$(running_image servera-server)" = "$(image_id "$NEW_SERVER")" ]; }; then
  [ "$AGENT_ONLY" -eq 1 ] || env_set SERVERA_SERVER_IMAGE "$NEW_SERVER"
  env_set SERVERA_AGENT_IMAGE "$NEW_AGENT"
  up --remove-orphans
  log "Already running these images; nothing to upgrade"
  exit 0
fi

# ---- 2. the new version's stack and upgrade script -----------------------------------------------

STACK_NEW=""
if [ "$KEEP_STACK" -eq 0 ]; then
  if [ -n "${SERVERA_UPGRADE_STACK:-}" ]; then
    STACK_NEW=$SERVERA_UPGRADE_STACK # handed over: the caller already took it from the image
    [ -z "${SERVERA_UPGRADE_STACK_TEMP:-}" ] || CLEANUP_STACK=1
  else
    STACK_NEW=$(mktemp -d)
    CLEANUP_STACK=1
    cid=$(docker create "$NEW_AGENT")
    docker cp -q "$cid:/usr/local/share/servera/." "$STACK_NEW/" || { docker rm -f "$cid" >/dev/null; die "cannot read the stack definition from $NEW_AGENT"; }
    docker rm -f "$cid" >/dev/null
  fi
  [ -f "$STACK_NEW/compose.yaml" ] && [ -f "$STACK_NEW/upgrade.sh" ] || die "$NEW_AGENT carries no stack definition"
  if [ -z "${SERVERA_UPGRADE_HANDOFF:-}" ] && ! cmp -s "$STACK_NEW/upgrade.sh" "$0"; then
    log "Handing over to the upgrade script of ${VERSION:-$NEW_AGENT}"
    images=(--agent-image "$NEW_AGENT")
    [ -z "$NEW_SERVER" ] || images+=(--server-image "$NEW_SERVER")
    SERVERA_UPGRADE_HANDOFF=1 SERVERA_UPGRADE_STACK="$STACK_NEW" SERVERA_UPGRADE_STACK_TEMP=1 exec bash "$STACK_NEW/upgrade.sh" "${PASS[@]}" "${images[@]}" --no-pull
  fi
fi

STAMP=$(date -u +%Y%m%dT%H%M%SZ)
STACK_OLD="$BACKUP_DIR/$STAMP-stack"
mkdir -p "$BACKUP_DIR"
chmod 700 "$BACKUP_DIR"

# install_stack keeps the current stack files in STACK_OLD and installs the new version's.
install_stack() {
  [ -n "$STACK_NEW" ] || return 0
  mkdir -p "$STACK_OLD"
  cp -p "$COMPOSE_FILE" "$STACK_OLD/compose.yaml"
  [ ! -f "$DIR/upgrade.sh" ] || cp -p "$DIR/upgrade.sh" "$STACK_OLD/upgrade.sh"
  [ ! -f "$DIR/rotate-secrets.sh" ] || cp -p "$DIR/rotate-secrets.sh" "$STACK_OLD/rotate-secrets.sh"
  [ ! -f "$DIR/garage.toml" ] || cp -p "$DIR/garage.toml" "$STACK_OLD/garage.toml"
  if [ "$AGENT_ONLY" -eq 1 ]; then
    install -m 0644 "$STACK_NEW/node-compose.yaml" "$COMPOSE_FILE"
  else
    install -m 0644 "$STACK_NEW/compose.yaml" "$COMPOSE_FILE"
    [ ! -f "$STACK_NEW/garage.toml" ] || install -m 0644 "$STACK_NEW/garage.toml" "$DIR/garage.toml"
  fi
  [ -f "$DIR/caddy.json" ] || [ ! -f "$STACK_NEW/caddy.json" ] || install -m 0644 "$STACK_NEW/caddy.json" "$DIR/caddy.json"
  cmp -s "$STACK_NEW/upgrade.sh" "$DIR/upgrade.sh" 2>/dev/null || install -m 0755 "$STACK_NEW/upgrade.sh" "$DIR/upgrade.sh"
  # On every server: Servera may move there.
  [ ! -f "$STACK_NEW/rotate-secrets.sh" ] || install -m 0755 "$STACK_NEW/rotate-secrets.sh" "$DIR/rotate-secrets.sh"
}
restore_stack() {
  [ -n "$STACK_NEW" ] && [ -d "$STACK_OLD" ] || return 0
  install -m 0644 "$STACK_OLD/compose.yaml" "$COMPOSE_FILE"
  [ ! -f "$STACK_OLD/garage.toml" ] || install -m 0644 "$STACK_OLD/garage.toml" "$DIR/garage.toml"
  [ ! -f "$STACK_OLD/upgrade.sh" ] || install -m 0755 "$STACK_OLD/upgrade.sh" "$DIR/upgrade.sh"
  if [ -f "$STACK_OLD/rotate-secrets.sh" ]; then
    install -m 0755 "$STACK_OLD/rotate-secrets.sh" "$DIR/rotate-secrets.sh"
  else
    rm -f "$DIR/rotate-secrets.sh"
  fi
}
# edge_restarts tells whether the edge's definition differs from the running edge: then compose
# recreates it, and public requests are refused while it restarts.
edge_restarts() {
  local now new
  now=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.config-hash"}}' servera-edge 2>/dev/null) || return 1
  new=$(compose config --hash servera-edge 2>/dev/null | awk '{print $2}')
  [ -n "$new" ] && [ "$now" != "$new" ]
}
announce_edge() {
  if edge_restarts; then
    warn "this version changes the edge (Caddy): it restarts, and public requests are refused for about a second"
    # On its own and first: within the whole stack, compose would start it only once every old
    # container has stopped, the control plane included (ADR 0063). The old edge is stopped with
    # one second's grace first: Docker would give it the 10 s it was created with (before
    # stop_grace_period existed), waiting on open WebSockets while nothing answers.
    # The environment networks it is on go with it: the new container starts on servera-system
    # alone and reaches no workload until the agent joins it to them again, which during an
    # upgrade waits for the new control plane (7 s without an answer, measured on staging).
    # Its image is there before the old one stops: nothing answers for as long as it is fetched.
    local nets
    compose pull -q --policy missing servera-edge >/dev/null 2>&1 || true
    nets=$(docker inspect -f '{{range $n, $_ := .NetworkSettings.Networks}}{{$n}} {{end}}' servera-edge 2>/dev/null | tr ' ' '\n' | grep -e '^servera-env-' -e '^servera-edge6$' || true)
    docker stop -t 1 servera-edge >/dev/null 2>&1 || true
    up --no-deps servera-edge
    rejoin_edge "$nets"
  fi
}
# rejoin_edge joins the edge to the given networks, its default route kept on its own network as
# the agent does. Docker before 28 has no --gw-priority: the agent joins it then.
rejoin_edge() {
  local n
  for n in $1; do
    docker network connect --gw-priority -1 "$n" servera-edge >/dev/null 2>&1 || true
  done
}

# ---- Servera's names (ADR 0117) -----------------------------------------------------------------

# Up to v0.1.0-rc.45 the agent and the edge found Servera's containers by names that a service could
# have too.

# warn_own_names names the containers of services that are called like one of Servera's own.
warn_own_names() {
  local ids found
  ids=$(docker ps -aq 2>/dev/null) || return 0
  [ -n "$ids" ] || return 0
  # shellcheck disable=SC2086 # one word for each id
  found=$(docker inspect -f '{{.Name}}{{range $n, $e := .NetworkSettings.Networks}}{{range $e.Aliases}} {{$n}}/{{.}}{{end}}{{end}}' $ids 2>/dev/null |
    awk '$1 !~ /^\/servera-/ { for (i = 2; i <= NF; i++) if ($i ~ /^servera-env-[^\/]*\/servera-(server|agent|edge|storage)$/) { print substr($1, 2); next } }' | tr '\n' ' ') || true
  [ -z "$found" ] || warn "a service on this server has a name of Servera's own containers (${found% }). If nobody you know chose that name, read \"A service with one of Servera's names\" in docs/guides/upgrading.md"
}

# edge_uses_bare_names tells whether the edge still dials such a name. Caddy keeps the configuration it
# runs in this file, where a domain behind sign-in has the name in places that are not dialled too.
edge_uses_bare_names() {
  docker exec servera-edge grep -qE '"(dial|endpoint)": *"(http://)?servera-(server|agent|storage):[0-9]' /config/caddy/autosave.json 2>/dev/null
}

# agent_uses_bare_names tells whether this server's agent does. The stack of every release that does not
# gives it this variable.
agent_uses_bare_names() {
  ! docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' servera-agent 2>/dev/null | grep -c '^SERVERA_UPGRADE_REGISTRY=' >/dev/null
}

# agent_first replaces this server's agent while the control plane still runs, and waits until it has
# given the edge its new configuration: from then on neither takes another container for the control
# plane while that is stopped.
agent_first() {
  log "Updating this server's agent"
  BUILDING=$(docker exec servera-db psql -U servera -d servera -Atc "SELECT string_agg(quote_literal(id), ',') FROM deployments WHERE status='building'" 2>/dev/null || true)
  env_set SERVERA_AGENT_IMAGE "$NEW_AGENT"
  up --no-deps servera-agent
  # Without a control plane there is nobody to give the agent what the edge serves.
  [ "$(docker inspect -f '{{.State.Running}}' servera-server 2>/dev/null)" = true ] || return 0
  local deadline=$((SECONDS + 60))
  while edge_uses_bare_names; do
    if [ $SECONDS -ge $deadline ]; then
      warn "the edge has not taken its new configuration within a minute; going on"
      return 0
    fi
    sleep 1
  done
}

BUILDING="" # the deployments under way when agent_first replaced the agent, for SQL
# start_over puts those that this broke off back in the queue: the control plane that ran calls them
# failed. One with a newer deployment after it stays as it is.
start_over() {
  [ -n "$BUILDING" ] || return 0
  docker exec servera-db psql -U servera -d servera -qc "UPDATE deployments d
    SET status='queued', status_detail='', build_finished_at=NULL, finished_at=NULL, updated_at=now()
    WHERE id IN ($BUILDING) AND status='failed' AND status_detail ~ '(the agent restarted|agent disconnected|context canceled|the server is offline)'
      AND NOT EXISTS (SELECT 1 FROM deployments n WHERE n.service_id=d.service_id AND n.environment_id=d.environment_id AND n.created_at > d.created_at)" >/dev/null ||
    warn "a deploy that was under way may have to be started again"
}

# server_run identifies the control plane's container and its start.
server_run() { docker inspect -f '{{.Id}} {{.State.StartedAt}}' servera-server 2>/dev/null || true; }

# ---- agent-only (worker nodes) ------------------------------------------------------------------

STARTED=0 # the new control plane ran, so it may have written to the database
DB_MOVED=0 # the database moved to a new PostgreSQL major: the old one's files are untouched (ADR 0071)
# roll_back puts the previous stack files, images and (when the new control plane ran) database
# back, and waits for them; it fails when they do not become healthy.
roll_back() {
  set +e
  if [ "$AGENT_ONLY" -eq 1 ]; then
    restore_stack
    restore_images
    env_set SERVERA_AGENT_IMAGE "$OLD_AGENT"
    up --remove-orphans
    return
  fi
  if [ "$DB_MOVED" = 1 ]; then
    # The previous major's cluster was left as it was when Servera stopped: the previous stack
    # starts on it again, and nothing needs restoring.
    log "Going back to the PostgreSQL $OLD_PG database, untouched since Servera stopped"
    compose stop servera-server servera-db >/dev/null 2>&1
  elif [ "$STARTED" = 1 ]; then
    docker logs --tail 30 servera-server >&2 2>&1
    compose stop servera-server >/dev/null 2>&1
    log "Restoring the control-plane database from $DUMP"
    docker exec servera-db psql -U servera -d postgres -qc "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='servera' AND pid <> pg_backend_pid()" >/dev/null
    docker exec servera-db dropdb -U servera servera
    docker exec servera-db createdb -U servera servera
    if ! docker exec -i servera-db pg_restore -U servera -d servera --no-owner --exit-on-error <"$DUMP"; then
      warn "restoring $DUMP failed: restore it by hand before starting Servera again"
      return 1
    fi
  fi
  restore_stack
  restore_images
  env_set SERVERA_SERVER_IMAGE "$OLD_SERVER"
  env_set SERVERA_AGENT_IMAGE "$OLD_AGENT"
  local at
  at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  up --remove-orphans
  start_over
  wait_healthy "" "$at"
}

warn_own_names

if [ "$AGENT_ONLY" -eq 1 ]; then
  since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  SWITCHING=1
  install_stack
  move_registry
  announce_edge
  env_set SERVERA_AGENT_IMAGE "$NEW_AGENT"
  up --remove-orphans
  if wait_healthy "" "$since"; then
    SWITCHING=0
    log "Agent upgraded to $NEW_AGENT"
    exit 0
  fi
  SWITCHING=0
  warn "the agent did not reconnect; rolling back to $OLD_AGENT"
  roll_back
  die "upgrade failed and was rolled back"
fi

# ---- 3. backup -----------------------------------------------------------------------------------

DUMP="$BACKUP_DIR/$STAMP-before-upgrade.dump"
log "Backing up the control-plane database to $DUMP"
docker exec servera-db pg_dump -U servera -d servera -Fc >"$DUMP.partial" || die "database backup failed; nothing was changed"
[ -s "$DUMP.partial" ] || die "database backup is empty; nothing was changed"
docker exec -i servera-db pg_restore --list >/dev/null <"$DUMP.partial" || die "database backup is not readable; nothing was changed"
mv "$DUMP.partial" "$DUMP"
printf 'server=%s\nagent=%s\ndump=%s\n' "$OLD_SERVER" "$OLD_AGENT" "$DUMP" >"$BACKUP_DIR/$STAMP-state"
# keep the last 10 pre-upgrade backups
ls -1t "$BACKUP_DIR"/*-before-upgrade.dump 2>/dev/null | tail -n +11 | while read -r f; do
  rm -rf "$f" "${f%-before-upgrade.dump}-state" "${f%-before-upgrade.dump}-stack"
done

# ---- 4. switch -----------------------------------------------------------------------------------

# A new PostgreSQL major for the control plane's database (ADR 0071). Its image keeps each major's
# files in a folder of its own (/var/lib/postgresql/<major>/docker), so the new major would start
# empty and Servera with it: the data is moved across by a dump taken once Servera has stopped,
# restored into the new major and checked table by table. The previous major's folder is left as
# it was, which is also the rollback.
db_image() { compose config 2>/dev/null | awk '/^  servera-db:$/{f=1; next} f && /^  [^ ]/{f=0} f && /^    image:/{print $2; exit}'; }
pg_major_of() { docker run --rm --entrypoint sh "$1" -c 'echo "$PG_MAJOR"' 2>/dev/null | cut -d. -f1; }
# table_counts prints each table of the database with its exact row count.
table_counts() {
  docker exec servera-db psql -U servera -d servera -AtqF ' ' -c "SELECT table_schema||'.'||table_name,
    (xpath('/row/c/text()', query_to_xml(format('SELECT count(*) AS c FROM %I.%I', table_schema, table_name), false, true, '')))[1]::text
    FROM information_schema.tables WHERE table_type='BASE TABLE' AND table_schema NOT IN ('pg_catalog','information_schema') ORDER BY 1"
}
db_ready() { # seconds
  for _ in $(seq 1 "$1"); do
    docker exec servera-db pg_isready -U servera -d servera >/dev/null 2>&1 && return 0
    sleep 1
  done
  return 1
}
move_database() {
  local dump="$BACKUP_DIR/$STAMP-postgres-$OLD_PG.dump" before="$BACKUP_DIR/$STAMP-counts-before" after="$BACKUP_DIR/$STAMP-counts-after"
  log "Moving the control-plane database from PostgreSQL $OLD_PG to $NEW_PG"
  compose stop servera-server >/dev/null 2>&1
  DB_MOVED=1
  docker exec servera-db pg_dump -U servera -d servera -Fc >"$dump" && [ -s "$dump" ] || { warn "the database could not be dumped"; return 1; }
  table_counts >"$before" || { warn "the database's tables could not be counted"; return 1; }
  # The image refuses to initialize a new major next to another major's files (it takes them for a
  # forgotten upgrade), so the new cluster is made here, as its entrypoint would: owned by
  # postgres, the password from .env, password logins from the network.
  local vol
  vol=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/var/lib/postgresql"}}{{.Name}}{{end}}{{end}}' servera-db)
  [ -n "$vol" ] || { warn "the database's volume was not found"; return 1; }
  compose stop servera-db >/dev/null 2>&1
  docker run --rm -e PW="$(env_get SERVERA_DB_PASSWORD)" -v "$vol:/var/lib/postgresql" --entrypoint sh "$NEW_DB_IMAGE" -c '
    set -e
    d=/var/lib/postgresql/$PG_MAJOR/docker
    [ -s "$d/PG_VERSION" ] && exit 0
    rm -rf "$d"; mkdir -p "$d"; chown -R postgres:postgres "/var/lib/postgresql/$PG_MAJOR"; chmod 700 "$d"
    printf "%s" "$PW" >/tmp/pw; chown postgres /tmp/pw
    run() { if command -v su-exec >/dev/null; then su-exec postgres "$@"; else gosu postgres "$@"; fi; }
    run initdb -D "$d" --username=servera --pwfile=/tmp/pw --auth-local=trust --auth-host=scram-sha-256 >/dev/null
    echo "host all all all scram-sha-256" >>"$d/pg_hba.conf"
    rm -f /tmp/pw' || { warn "PostgreSQL $NEW_PG's cluster could not be made"; return 1; }
  up --no-deps servera-db || return 1
  db_ready 120 || { warn "PostgreSQL $NEW_PG did not start"; return 1; }
  # A folder left by an earlier attempt starts with its data: begin from an empty database.
  docker exec servera-db psql -U servera -d postgres -qc "DROP DATABASE IF EXISTS servera WITH (FORCE)" >/dev/null &&
    docker exec servera-db createdb -U servera servera || { warn "the new database could not be created"; return 1; }
  docker exec -i servera-db pg_restore -U servera -d servera --no-owner --exit-on-error <"$dump" || { warn "the dump did not restore into PostgreSQL $NEW_PG"; return 1; }
  docker exec servera-db psql -U servera -d servera -qc "ANALYZE" >/dev/null 2>&1 || true
  table_counts >"$after" || { warn "the restored tables could not be counted"; return 1; }
  if ! cmp -s "$before" "$after"; then
    warn "the restored database differs from the old one:"
    diff "$before" "$after" | head -20 >&2
    return 1
  fi
  log "Moved: $(wc -l <"$after" | tr -d ' ') tables, every row counted. PostgreSQL $OLD_PG's files stay in the servera-db volume until removed"
}

EXPECTED=$(image_version "$NEW_SERVER")
since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
log "Switching to $NEW_SERVER${EXPECTED:+ ($EXPECTED)}"
SWITCHING=1
install_stack
OLD_PG=$(docker exec servera-db printenv PG_MAJOR 2>/dev/null | cut -d. -f1 || true)
NEW_DB_IMAGE=$(db_image)
NEW_PG=""
if [ -n "$NEW_DB_IMAGE" ]; then
  docker image inspect "$NEW_DB_IMAGE" >/dev/null 2>&1 || docker pull -q "$NEW_DB_IMAGE" >/dev/null || die "cannot pull $NEW_DB_IMAGE"
  NEW_PG=$(pg_major_of "$NEW_DB_IMAGE")
fi
if [ -n "$OLD_PG" ] && [ -n "$NEW_PG" ] && [ "$NEW_PG" -lt "$OLD_PG" ]; then
  die "this version's database is PostgreSQL $NEW_PG, older than the running $OLD_PG: it cannot open the data"
fi
if agent_uses_bare_names || edge_uses_bare_names; then
  agent_first
fi
was=$(server_run)
if [ -n "$OLD_PG" ] && [ -n "$NEW_PG" ] && [ "$NEW_PG" -gt "$OLD_PG" ]; then
  move_database || die "moving the database to PostgreSQL $NEW_PG failed"
fi
move_registry
announce_edge
env_set SERVERA_SERVER_IMAGE "$NEW_SERVER"
env_set SERVERA_AGENT_IMAGE "$NEW_AGENT"
STARTED=1
up --remove-orphans
start_over
# The agent may have connected to the previous control plane until this one started: only this counts.
run=$(server_run)
[ -z "$run" ] || [ "$run" = "$was" ] || since=${run#* }

# ---- 5. verify ------------------------------------------------------------------------------------

if wait_healthy "$EXPECTED" "$since"; then
  SWITCHING=0
  log "Servera is healthy on ${EXPECTED:-$NEW_SERVER}; the pre-upgrade backup is $DUMP"
  exit 0
fi
SWITCHING=0

# ---- 6. roll back ----------------------------------------------------------------------------------

warn "the new version did not become healthy within ${TIMEOUT}s; rolling back"
if roll_back; then
  die "upgrade to $NEW_SERVER failed and was rolled back to $OLD_SERVER; the database is as it was before the upgrade"
fi
die "rollback did not become healthy either; see docker logs servera-server. The pre-upgrade backup is $DUMP"
