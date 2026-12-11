#!/usr/bin/env bash
# Workspaces (ADR 0042) end to end against the local dev stack: create, rename and delete a
# workspace, project slugs unique across workspaces, moving a project, and an installation
# administrator apart from owning a workspace (a second user, made in the database, owns a
# workspace and still cannot administer the installation).
#
# Usage: scripts/workspaces-test.sh
set -euo pipefail

URL=${SERVERA_URL:-http://servera.localhost}
EMAIL=${SERVERA_EMAIL:-admin@example.com}
PASSWORD=${SERVERA_PASSWORD:-correct-horse-battery}
WORK=$(mktemp -d)
JAR=$WORK/admin
JAR2=$WORK/other
STAMP=$(date +%H%M%S)
OTHER="ws-user-$STAMP@example.com"
PROJECTS=()
FAILED=0

ok() { printf '\033[32m✔ %s\033[0m\n' "$*"; }
fail() { printf '\033[31m✖ %s\033[0m\n' "$*"; FAILED=1; }
step() { printf '\n\033[1;36m▸ %s\033[0m\n' "$*"; }
# req JAR METHOD PATH [JSON]: prints the body, then the status code on the last line.
req() { curl -sS -b "$1" -c "$1" -X "$2" "$URL/api/v1$3" -H "Content-Type: application/json" -H "Origin: $URL" ${4:+-d "$4"} -w '\n%{http_code}'; }
api() { local out; out=$(req "$JAR" "$@"); [[ $(tail -n1 <<<"$out") == 2* ]] || { echo "$1 $2: $out" >&2; return 1; }; sed '$d' <<<"$out"; }
code() { req "$@" | tail -n1; }
json() { python3 -c "import sys,json; d=json.load(sys.stdin); print($1)"; }
psql() { docker exec -i servera-db psql -U servera -d servera -tAq "$@"; }

cleanup() {
  for p in ${PROJECTS[@]+"${PROJECTS[@]}"}; do
    name=$(api GET "/projects/$p" 2>/dev/null | json 'd["project"]["name"]' 2>/dev/null || true)
    [ -n "$name" ] && api DELETE "/projects/$p" "{\"confirmName\":\"$name\",\"skipFinalBackup\":true}" >/dev/null 2>&1 || true
  done
  psql -c "UPDATE workspaces SET deleted_at=now() WHERE deleted_at IS NULL AND (name='Mine' OR id IN (SELECT workspace_id FROM workspace_members m JOIN users u ON u.id=m.user_id WHERE u.email='$OTHER'));
           DELETE FROM users WHERE email='$OTHER';" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

api POST /auth/login "{\"email\":\"$EMAIL\",\"password\":\"$PASSWORD\"}" >/dev/null

step "The administrator"
[ "$(api GET /me | json 'd["user"]["admin"]')" = True ] && ok "the user created at setup administers the installation" || fail "/me does not say admin"
FIRST=$(api GET /me | json 'd["workspaces"][0]["id"]')

step "Create and rename a workspace"
W=$(api POST /workspaces "{\"name\":\"Hobby $STAMP\"}" | json 'd["id"]')
[ "$(api GET /me | json "[w['role'] for w in d['workspaces'] if w['id']=='$W'][0]")" = owner ] && ok "created, owned by its creator" || fail "not owner of the new workspace"
api PATCH "/workspaces/$W" "{\"name\":\"Side projects $STAMP\"}" >/dev/null
[ "$(api GET /me | json "[w['name'] for w in d['workspaces'] if w['id']=='$W'][0]")" = "Side projects $STAMP" ] && ok "renamed" || fail "rename not seen"
[ "$(code "$JAR" PATCH "/workspaces/$W" '{"name":"  "}')" = 422 ] && ok "an empty name is refused" || fail "an empty name was taken"

step "A square logo"
python3 - "$WORK" <<'PY'
import struct, sys, zlib
def png(w, h):
    raw = b"".join(b"\x00" + bytes([30, 120, 220, 255]) * w for _ in range(h))
    def ch(t, d): return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
    return b"\x89PNG\r\n\x1a\n" + ch(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 6, 0, 0, 0)) + ch(b"IDAT", zlib.compress(raw)) + ch(b"IEND", b"")
open(sys.argv[1] + "/square.png", "wb").write(png(64, 64))
open(sys.argv[1] + "/wide.png", "wb").write(png(80, 40))
open(sys.argv[1] + "/logo.svg", "w").write('<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>')
PY
put() { curl -sS -o /dev/null -w '%{http_code}' -b "$JAR" -X PUT "$URL/api/v1/workspaces/$W/logo" -H "Content-Type: $2" -H "Origin: $URL" --data-binary "@$WORK/$1"; }
[ "$(api GET /me | json "[w.get('logo','') for w in d['workspaces'] if w['id']=='$W'][0]")" = "" ] && ok "no logo until one is uploaded" || fail "a logo before any upload"
[ "$(put square.png image/png)" = 204 ] && ok "a square PNG is taken" || fail "a square PNG was refused"
LOGO=$(api GET /me | json "[w.get('logo','') for w in d['workspaces'] if w['id']=='$W'][0]")
[ "$(curl -sS -o /dev/null -w '%{content_type}' -b "$JAR" "$URL$LOGO")" = image/png ] && ok "and served at its address" || fail "the logo is not served"
[ "$(put wide.png image/png)" = 422 ] && ok "a wide image is refused" || fail "a wide image was taken"
[ "$(put logo.svg image/svg+xml)" = 422 ] && ok "an SVG is refused" || fail "an SVG was taken"
[ "$(code "$JAR" DELETE "/workspaces/$W/logo")" = 204 ] && [ "$(api GET /me | json "[w.get('logo','') for w in d['workspaces'] if w['id']=='$W'][0]")" = "" ] && ok "and removed" || fail "the logo was not removed"

step "GitHub accounts given to workspaces"
if [ "$(api GET /github | json 'bool(d.get("installations"))')" = True ]; then
  ACCOUNT=$(api GET /github | json 'd["installations"][0]["account"]')
  WG=$(api POST /workspaces "{\"name\":\"Granted $STAMP\",\"github\":[\"$ACCOUNT\"]}" | json 'd["id"]')
  WN=$(api POST /workspaces "{\"name\":\"Not granted $STAMP\",\"github\":[]}" | json 'd["id"]')
  [ "$(api GET "/github/repos?workspace=$WG" | json 'len(d) > 0')" = True ] && ok "a workspace given $ACCOUNT lists its repositories" || fail "a granted workspace lists no repositories"
  [ "$(api GET "/github/repos?workspace=$WN" | json 'len(d)')" = 0 ] && ok "one not given it lists none" || fail "a workspace without the account lists its repositories"
  PRIV=$(api GET "/github/repos?workspace=$WG" | json 'next((r["fullName"] for r in d if r["private"]), "")')
  if [ -n "$PRIV" ]; then
    [ "$(code "$JAR" GET "/github/branches?repo=$PRIV&workspace=$WN")" = 404 ] && ok "nor reads a private repository's branches" || fail "a workspace without the account read a private repository"
  fi
  api PUT "/workspaces/$WN/github" "{\"accounts\":[\"$ACCOUNT\"]}" >/dev/null
  [ "$(api GET "/github/repos?workspace=$WN" | json 'len(d) > 0')" = True ] && ok "until the administrator gives it" || fail "giving the account did not take"
  code "$JAR" DELETE "/workspaces/$WG" >/dev/null; code "$JAR" DELETE "/workspaces/$WN" >/dev/null
else
  ok "no GitHub App on this stack: skipped"
fi

step "Project slugs are unique across workspaces"
R1=$(api POST /projects "{\"name\":\"wst $STAMP\",\"workspaceId\":\"$FIRST\"}"); P1=$(echo "$R1" | json 'd["project"]["id"]'); PROJECTS+=("$P1")
R2=$(api POST /projects "{\"name\":\"wst $STAMP\",\"workspaceId\":\"$W\"}"); P2=$(echo "$R2" | json 'd["project"]["id"]'); PROJECTS+=("$P2")
S1=$(echo "$R1" | json 'd["project"]["slug"]'); S2=$(echo "$R2" | json 'd["project"]["slug"]')
[ "$S1" != "$S2" ] && ok "the same name in two workspaces: $S1 and $S2" || fail "both projects got the slug $S1"
[ "$(echo "$R2" | json 'd["project"]["workspaceId"]')" = "$W" ] && ok "created in the workspace asked for" || fail "created in the wrong workspace"

step "Delete and move"
OUT=$(req "$JAR" DELETE "/workspaces/$W")
[ "$(tail -n1 <<<"$OUT")" = 409 ] && ok "a workspace with projects is kept: $(sed '$d' <<<"$OUT" | json 'd["error"]')" || fail "deleting a workspace with a project: $OUT"
api POST "/projects/$P2/move" "{\"workspaceId\":\"$FIRST\"}" >/dev/null
[ "$(api GET "/projects/$P2" | json 'd["project"]["workspaceId"]')" = "$FIRST" ] && ok "moved to the first workspace" || fail "the move did not happen"
[ "$(code "$JAR" DELETE "/workspaces/$W")" = 204 ] && ok "an empty workspace is deleted" || fail "an empty workspace was not deleted"
[ "$(api GET /me | json "sum(1 for w in d['workspaces'] if w['id']=='$W')")" = 0 ] && ok "and no longer listed" || fail "the deleted workspace is still listed"

step "Owning a workspace is not administering the installation"
# A second user with the same password, not an administrator, member of no workspace.
psql -c "INSERT INTO users (id,email,name,password_hash,admin)
         SELECT gen_random_uuid(),'$OTHER','Other',password_hash,false FROM users WHERE lower(email)=lower('$EMAIL');" >/dev/null
LOGIN=$(printf '{"email":"%s","password":"%s"}' "$OTHER" "$PASSWORD")
[ "$(code "$JAR2" POST /auth/login "$LOGIN")" = 200 ] || fail "the second user cannot sign in"
[ "$(code "$JAR2" POST /workspaces '{"name":"Mine"}')" = 403 ] && ok "only the administrator creates workspaces" || fail "a user who is not the administrator created a workspace"
# The administrator makes one and hands it over: the second user owns it.
OW=$(api POST /workspaces '{"name":"Mine"}' | json 'd["id"]')
psql -c "INSERT INTO workspace_members (workspace_id,user_id,role) SELECT '$OW',id,'owner' FROM users WHERE email='$OTHER';
         DELETE FROM workspace_members WHERE workspace_id='$OW' AND user_id=(SELECT id FROM users WHERE lower(email)=lower('$EMAIL'));" >/dev/null
[ "$(req "$JAR2" GET /me | sed '$d' | json 'd["user"]["admin"]')" = False ] && ok "the second user owns a workspace and is not the administrator" || fail "the second user became the administrator"
[ "$(code "$JAR2" POST /nodes '{"name":"nope"}')" = 403 ] && ok "and cannot add a server" || fail "a workspace owner could add a server"
[ "$(code "$JAR2" GET "/projects/$P1")" = 404 ] && ok "nor see a project of a workspace it is not in" || fail "a project of another workspace was visible"
[ "$(code "$JAR2" POST "/projects/$P1/move" "{\"workspaceId\":\"$OW\"}")" = 404 ] && ok "nor move it into its own" || fail "a project was taken from another workspace"
[ "$(code "$JAR" POST "/projects/$P1/move" "{\"workspaceId\":\"$OW\"}")" = 404 ] && ok "the administrator cannot move a project into a workspace it is not in" || fail "moved into a workspace without membership"
[ "$(code "$JAR2" DELETE "/workspaces/$OW")" = 409 ] && ok "a user's only workspace is kept" || fail "a user's only workspace was deleted"
[ "$(code "$JAR2" GET "/workspaces/$FIRST/logo")" = 404 ] && ok "nor fetch another workspace's logo" || fail "another workspace's logo was readable"

if [ "$FAILED" = 0 ]; then printf '\n\033[1;32mWorkspaces passed.\033[0m\n'; else printf '\n\033[1;31mWorkspaces failed.\033[0m\n'; exit 1; fi
