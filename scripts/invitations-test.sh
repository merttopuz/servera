#!/usr/bin/env bash
# Workspace members and invitations (ADR 0043) end to end against the local dev stack: an
# invitation makes a new account or joins an existing one, only for its address and only once;
# roles decide who invites and changes whom; a workspace always keeps an owner.
#
# Usage: scripts/invitations-test.sh
set -euo pipefail

URL=${SERVERA_URL:-http://servera.localhost}
EMAIL=${SERVERA_EMAIL:-admin@example.com}
PASSWORD=${SERVERA_PASSWORD:-correct-horse-battery}
WORK=$(mktemp -d)
ADMIN=$WORK/admin
NEW=$WORK/new
OTHER=$WORK/other
STAMP=$(date +%H%M%S)
NEWMAIL="invited-$STAMP@example.com"
OTHERMAIL="existing-$STAMP@example.com"
FAILED=0

ok() { printf '\033[32m✔ %s\033[0m\n' "$*"; }
fail() { printf '\033[31m✖ %s\033[0m\n' "$*"; FAILED=1; }
step() { printf '\n\033[1;36m▸ %s\033[0m\n' "$*"; }
# req JAR METHOD PATH [JSON]: prints the body, then the status code on the last line.
req() { curl -sS -b "$1" -c "$1" -X "$2" "$URL/api/v1$3" -H "Content-Type: application/json" -H "Origin: $URL" ${4:+-d "$4"} -w '\n%{http_code}'; }
body() { req "$@" | sed '$d'; }
code() { req "$@" | tail -n1; }
json() { python3 -c "import sys,json; d=json.load(sys.stdin); print($1)"; }
psql() { docker exec -i servera-db psql -U servera -d servera -tAq "$@"; }
invite() { body "$ADMIN" POST "/workspaces/$W/invites" "$(printf '{"email":"%s","role":"%s"}' "$1" "$2")" | json 'd["token"]'; }

cleanup() {
  psql -c "DELETE FROM workspaces WHERE id IN (SELECT id FROM workspaces WHERE name LIKE 'Team $STAMP%');
           DELETE FROM users WHERE email IN ('$NEWMAIL','$OTHERMAIL');" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

code "$ADMIN" POST /auth/login "$(printf '{"email":"%s","password":"%s"}' "$EMAIL" "$PASSWORD")" >/dev/null
W=$(body "$ADMIN" POST /workspaces "{\"name\":\"Team $STAMP\"}" | json 'd["id"]')

step "A new account from an invitation"
T=$(invite "$NEWMAIL" viewer)
INFO=$(curl -sS "$URL/api/v1/invites/$T")
[ "$(echo "$INFO" | json '(d["state"], d["account"], d["role"])')" = "('pending', False, 'viewer')" ] && ok "the link shows the workspace, address and role to anyone holding it" || fail "invitation info: $INFO"
[ "$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$URL/api/v1/invites/$T/accept" -H 'Content-Type: application/json' -H 'Origin: https://evil.example' -d '{"name":"x","password":"correct-horse-battery"}')" = 403 ] && ok "accepting from another site is refused" || fail "a cross-site accept went through"
[ "$(code "$NEW" POST "/invites/$T/accept" '{"name":"New","password":"short"}')" = 422 ] && ok "a short password is refused" || fail "a short password was taken"
[ "$(code "$NEW" POST "/invites/$T/accept" '{"name":"New Person","password":"correct-horse-battery"}')" = 201 ] && ok "the account is made and signed in" || fail "accepting with a new account failed"
ME=$(body "$NEW" GET /me)
[ "$(echo "$ME" | json "(d['user']['email'], d['user']['admin'], [w['role'] for w in d['workspaces'] if w['id']=='$W'])")" = "('$NEWMAIL', False, ['viewer'])" ] && ok "it is a viewer of the workspace and not the administrator" || fail "/me after joining: $ME"
[ "$(code "$WORK/x" POST "/invites/$T/accept" '{"name":"Again","password":"correct-horse-battery"}')" = 409 ] && ok "the link works once" || fail "the link worked twice"

step "Roles"
[ "$(code "$NEW" POST "/workspaces/$W/invites" '{"email":"z@example.com","role":"viewer"}')" = 403 ] && ok "a viewer cannot invite" || fail "a viewer invited someone"
[ "$(body "$NEW" GET "/workspaces/$W/members" | json '(len(d["members"]), len(d["invites"]))')" = "(2, 0)" ] && ok "a viewer sees the members, not the invitations" || fail "a viewer's member list"
NEWID=$(echo "$ME" | json 'd["user"]["id"]')
[ "$(code "$ADMIN" PATCH "/workspaces/$W/members/$NEWID" '{"role":"admin"}')" = 204 ] && ok "an owner makes the viewer an admin" || fail "role change failed"
[ "$(code "$NEW" POST "/workspaces/$W/invites" '{"email":"z@example.com","role":"owner"}')" = 403 ] && ok "an admin cannot invite an owner" || fail "an admin invited an owner"
ADMINID=$(body "$ADMIN" GET /me | json 'd["user"]["id"]')
[ "$(code "$NEW" DELETE "/workspaces/$W/members/$ADMINID")" = 403 ] && ok "nor remove one" || fail "an admin removed an owner"
[ "$(code "$NEW" PATCH "/workspaces/$W/members/$ADMINID" '{"role":"member"}')" = 403 ] && ok "nor demote one" || fail "an admin demoted an owner"

step "A workspace keeps an owner"
[ "$(code "$ADMIN" PATCH "/workspaces/$W/members/$ADMINID" '{"role":"admin"}')" = 409 ] && ok "its only owner cannot step down" || fail "the last owner stepped down"
[ "$(code "$ADMIN" DELETE "/workspaces/$W/members/$ADMINID")" = 409 ] && ok "nor leave" || fail "the last owner left"
[ "$(code "$NEW" DELETE "/workspaces/$W/members/$NEWID")" = 204 ] && ok "anyone else can leave" || fail "leaving failed"
[ "$(body "$NEW" GET /me | json "sum(1 for w in d['workspaces'] if w['id']=='$W')")" = 0 ] && ok "and the workspace is gone from their list" || fail "the workspace is still listed after leaving"

step "An existing account"
psql -c "INSERT INTO users (id,email,name,password_hash,admin) SELECT gen_random_uuid(),'$OTHERMAIL','Existing',password_hash,false FROM users WHERE lower(email)=lower('$EMAIL');" >/dev/null
T2=$(invite "$OTHERMAIL" member)
[ "$(curl -sS "$URL/api/v1/invites/$T2" | json 'd["account"]')" = True ] && ok "the link says to sign in" || fail "the link did not see the account"
[ "$(code "$WORK/anon" POST "/invites/$T2/accept" '{"name":"Hijack","password":"correct-horse-battery"}')" = 409 ] && ok "no second account is made for the address" || fail "a second account was made"
[ "$(code "$NEW" POST "/invites/$T2/accept")" = 403 ] && ok "another signed-in account cannot use it" || fail "another account used the invitation"
code "$OTHER" POST /auth/login "$(printf '{"email":"%s","password":"%s"}' "$OTHERMAIL" "$PASSWORD")" >/dev/null
[ "$(code "$OTHER" POST "/invites/$T2/accept")" = 200 ] && [ "$(body "$OTHER" GET /me | json "[w['role'] for w in d['workspaces'] if w['id']=='$W']")" = "['member']" ] && ok "signed in as the address, it joins as a member" || fail "the existing account did not join"

step "Revoking"
T3=$(invite "late-$STAMP@example.com" viewer)
IID=$(body "$ADMIN" GET "/workspaces/$W/members" | json "[i['id'] for i in d['invites'] if i['email']=='late-$STAMP@example.com'][0]")
[ "$(code "$ADMIN" DELETE "/workspaces/$W/invites/$IID")" = 204 ] && [ "$(curl -sS "$URL/api/v1/invites/$T3" | json 'd["state"]')" = revoked ] && ok "a revoked link says so" || fail "revoking failed"
[ "$(curl -sS -o /dev/null -w '%{http_code}' "$URL/api/v1/invites/not-a-real-token")" = 404 ] && ok "an unknown link is not found" || fail "an unknown link answered"
[ "$(code "$ADMIN" POST "/workspaces/$W/invites" "$(printf '{"email":"%s","role":"viewer"}' "$OTHERMAIL")")" = 409 ] && ok "a member is not invited again" || fail "a member was invited again"

if [ "$FAILED" = 0 ]; then printf '\n\033[1;32mInvitations passed.\033[0m\n'; else printf '\n\033[1;31mInvitations failed.\033[0m\n'; exit 1; fi
