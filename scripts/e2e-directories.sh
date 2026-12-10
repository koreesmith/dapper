#!/usr/bin/env bash
# Several directories on one Dapper-run server, end to end, starting from a real 2.1.0 install. Needs only docker, curl
# and python3. It builds three images (this checkout's Dapper and directory server, and Dapper as released in v2.1.0),
# sets up a 2.1.0 install through its own API, stops it, starts this version on the same data volume (the upgrade),
# then adds a second directory and checks that each directory is separate, that the right people can do the right
# things, and that a directory can be removed and added again. With E2E_BROWSER=1 (or when scripts/browser has its
# modules installed) it also runs the browser checks that need two directories.
# Usage: scripts/e2e-directories.sh [dapper-image [ldap-image]]   (builds dapper-e2e-dirs and dapper-ldap:e2e when not given)
set -u
cd "$(dirname "$0")/.."
DIMG=${1:-}; LIMG=${2:-}
if [ -z "$LIMG" ]; then LIMG=dapper-ldap:e2e; docker build -q -t "$LIMG" openldap >/dev/null || exit 1; fi
if [ -z "$DIMG" ]; then DIMG=dapper-e2e-dirs; docker build -q -t "$DIMG" . >/dev/null || exit 1; fi
OLD=dapper-e2e-v210
if ! git rev-parse -q --verify refs/tags/v2.1.0 >/dev/null; then echo "tag v2.1.0 is needed for the upgrade test (git fetch --tags)"; exit 1; fi
git archive refs/tags/v2.1.0 | docker build -q -t "$OLD" - >/dev/null || exit 1
P=dapperdir$RANDOM
PASS=0; FAIL=0
J=$(mktemp -d)
cleanup() {
  docker rm -f "$P-ldap" "$P-app" "$P-old" >/dev/null 2>&1
  for v in "$P"-{d,c,t,h,b,data}; do docker volume rm "$v" >/dev/null 2>&1; done
  docker network rm "$P-n" >/dev/null 2>&1
  rm -rf "$J"
}
trap cleanup EXIT
ok() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1 (got '$2', want '$3') ${BODY:0:300}"; fi; }
has() { if grep -q -- "$3" <<<"$2"; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1 (no '$3' in: ${2:0:300})"; fi; }
hasnt() { if grep -q -- "$3" <<<"$2"; then FAIL=$((FAIL+1)); echo "FAIL $1 (found '$3' in: ${2:0:300})"; else PASS=$((PASS+1)); echo "ok   $1"; fi; }
req() { # req <jar> <method> <path> [json]
  local out; out=$(curl -s -w '\n%{http_code}' -b "$J/$1" -c "$J/$1" -X "$2" -H 'X-Requested-With: dapper' \
    -H "X-Setup-Code: ${CODE:-x}" -H 'Content-Type: application/json' ${4:+-d "$4"} "$BASE$3")
  HTTP=${out##*$'\n'}; BODY=${out%$'\n'*}
}
jq_() { python3 -c "import sys,json;d=json.load(sys.stdin);print(eval(sys.argv[1]))" "$1" <<<"$BODY"; }
healthy() { for _ in $(seq 1 60); do [ "$(docker inspect -f '{{.State.Health.Status}}' "$1" 2>/dev/null)" = healthy ] && return 0; sleep 1; done; return 1; }
waitup() { for _ in $(seq 1 40); do curl -sf "$BASE/healthz" >/dev/null && return 0; sleep 1; done; return 1; }
ip_of() { docker inspect -f '{{(index .NetworkSettings.Networks "'"$P"'-n").IPAddress}}' "$1"; }
setup_json() { # setup_json <organization> <domain> <admin> <given> <password>
  python3 - "$@" <<'PY'
import json,sys
org,dom,user,given,pw=sys.argv[1:6]
print(json.dumps({"organization":org,"domain":dom,"admin":{"mode":"new","username":user,"givenName":given,"sn":"Admin","password":pw},
 "features":{"memberOf":True,"refint":True},"confirmed":True,
 "settings":{"ldap":{"url":"","startTLS":False,"skipVerify":False,"bindDN":"","bindPasswordSet":False},
 "users":{"baseDN":"","loginAttributes":["uid"],"suspendedBaseDN":"","objectClasses":["inetOrgPerson"],"rdnAttribute":"uid"},
 "groups":{"baseDN":"","objectClass":"groupOfNames","memberAttribute":"member"},"admin":{"groupDN":""},
 "password":{"minLength":8,"policyDN":""},"session":{"idleMinutes":30,"maxHours":12},
 "unix":{"enabled":False,"uidMin":10000,"uidMax":60000,"homePattern":"/home/{uid}","defaultShell":"/bin/bash","shadow":False,"sshKeys":False}}}))
PY
}

docker network create "$P-n" >/dev/null
for v in "$P"-{d,c,t,h,b,data}; do docker volume create "$v" >/dev/null; done
docker run -d --name "$P-ldap" --network "$P-n" --network-alias openldap -e LDAP_HOSTNAME=openldap -e LDAP_BACKUP_INTERVAL_HOURS=0 \
  -v "$P-d":/var/lib/ldap -v "$P-c":/etc/ldap/slapd.d -v "$P-t":/etc/ldap/tls -v "$P-h":/handoff -v "$P-b":/backups "$LIMG" >/dev/null
healthy "$P-ldap"; ok "the directory server starts" "$?" 0

# ---- 2.1.0: a real install, set up through its own API ----
docker run -d --name "$P-old" --network "$P-n" -e DAPPER_LISTEN=:8080 -v "$P-h":/handoff -v "$P-b":/backups -v "$P-data":/data "$OLD" >/dev/null
sleep 3
BASE=http://$(ip_of "$P-old"):8080
waitup; ok "Dapper 2.1.0 starts" "$?" 0
CODE=$(docker logs "$P-old" 2>&1 | grep -o "code when asked:  [A-Za-z0-9]*" | awk '{print $NF}')
req a POST /api/setup/bundled/apply "$(setup_json Acme acme.lan alice Alice 'correct horse battery')"; ok "2.1.0 is set up with its server" "$HTTP" 200
CFGPW=$(jq_ "d['configPassword']")
CODE=
req a POST /api/login '{"username":"alice","password":"correct horse battery"}'; ok "its administrator signs in" "$HTTP" 200
OLDCOOKIE=$(awk '$6=="dapper_session"{print $7}' "$J/a")
req a POST /api/admin/users '{"username":"bob","attrs":{"givenName":["Bob"],"sn":["Acme"],"mail":["bob@acme.lan"]},"password":"bobs old password"}'; ok "a person is added" "$HTTP" 200
req a POST /api/admin/groups '{"name":"staff","kind":"standard"}'; ok "a group is added" "$HTTP" 200
req a GET /api/admin/settings; OLD_SETTINGS=$(docker exec "$P-old" cat /data/settings.yaml | sha256sum | cut -c1-16)
docker stop "$P-old" >/dev/null; docker rm "$P-old" >/dev/null

# ---- the upgrade: this version on the same data volume ----
docker run -d --name "$P-app" --network "$P-n" -e DAPPER_LISTEN=:8080 -v "$P-h":/handoff -v "$P-b":/backups -v "$P-data":/data "$DIMG" >/dev/null
sleep 3
BASE=http://$(ip_of "$P-app"):8080
waitup; ok "this version starts on the 2.1.0 data" "$?" 0
SAVED=$(docker exec "$P-app" sh -c 'ls /data' | tr '\n' ' ')
has "the old settings file is kept as a copy" "$SAVED" "settings.yaml.2x"
ok "and the copy is exactly the old file" "$(docker exec "$P-app" cat /data/settings.yaml.2x | sha256sum | cut -c1-16)" "$OLD_SETTINGS"
curl -s -o /dev/null -w '%{http_code}' -H 'X-Requested-With: dapper' -H "Cookie: dapper_session=$OLDCOOKIE" "$BASE/api/me" >"$J/code"; ok "a session from 2.1.0 has ended" "$(cat "$J/code")" 401
req a GET /api/directories; ok "one directory shows no picker" "$(jq_ "len(d['directories'])")" 0
req a POST /api/login '{"username":"alice","password":"correct horse battery"}'; ok "the administrator signs in again" "$HTTP" 200
ok "and is a server administrator" "$(jq_ "d['serverAdmin']")" True
req b POST /api/login '{"username":"bob","password":"bobs old password"}'; ok "a person keeps their password" "$HTTP" 200
req a GET '/api/admin/users?q=&page=1&pageSize=25'; has "the people are all there" "$BODY" '"bob"'
req a GET '/api/admin/groups?q='; has "and the groups" "$BODY" '"staff"'

# ---- browser checks (need node and the Playwright modules; E2E_BROWSER=0 skips them) ----
BROWSE=0
if [ "${E2E_BROWSER:-}" = 1 ] || { [ -z "${E2E_BROWSER:-}" ] && [ -d scripts/browser/node_modules ] && command -v node >/dev/null; }; then BROWSE=1; fi
runb() { # runb <script> VAR=value...
  [ "$BROWSE" = 1 ] || return 0
  local name=$1; shift
  if env BASE="$BASE" "$@" node "scripts/browser/$name" >"$J/b.out" 2>&1; then PASS=$((PASS+1)); echo "ok   browser: $name ($(tail -1 "$J/b.out"))"
  else FAIL=$((FAIL+1)); echo "FAIL browser: $name"; tail -15 "$J/b.out"; fi
}
runb directories.mjs EXPECT=single

# ---- a second directory, added to the upgraded install ----
req a POST /api/admin/overlays/unlock "{\"dn\":\"cn=config-admin,cn=config\",\"password\":\"$CFGPW\"}"; ok "the server settings unlock" "$HTTP" 200
GAMMA=$(setup_json Gamma gamma.lan gina Gina 'gina is long enough')
req a POST /api/admin/directories/preview "$GAMMA"; ok "the second directory can be previewed" "$HTTP" 200
req a POST /api/admin/directories "$GAMMA"; ok "and added" "$HTTP" 200
has "the settings now hold a list of directories" "$(docker exec "$P-app" cat /data/settings.yaml)" "directories:"
req a GET /api/directories; ok "two directories now show a picker" "$(jq_ "len(d['directories'])")" 2
GID=$(jq_ "[x['id'] for x in d['directories'] if x['name']=='Gamma'][0]")
req g POST /api/login "{\"username\":\"gina\",\"password\":\"gina is long enough\",\"directory\":\"$GID\"}"; ok "its administrator signs in to it" "$HTTP" 200
ok "and sees its name" "$(jq_ "d['directory']['name']")" Gamma
ok "but is not a server administrator" "$(jq_ "d['serverAdmin']")" False
req g POST /api/login '{"username":"gina","password":"gina is long enough"}'; ok "gina is unknown to the first directory" "$HTTP" 401
req a POST /api/login '{"username":"alice","password":"correct horse battery"}'; ok "the first administrator still signs in" "$HTTP" 200

# ---- separation ----
req g POST /api/admin/users '{"username":"bob","attrs":{"givenName":["Bob"],"sn":["Gamma"],"mail":["bob@gamma.lan"]},"password":"bobs gamma password"}'; ok "the same username can exist in the second directory" "$HTTP" 200
req gb POST /api/login "{\"username\":\"bob\",\"password\":\"bobs gamma password\",\"directory\":\"$GID\"}"; ok "and signs in there" "$HTTP" 200
req z POST /api/login "{\"username\":\"bob\",\"password\":\"bobs old password\",\"directory\":\"$GID\"}"; ok "the first directory's password does not work in the second" "$HTTP" 401
req z POST /api/login '{"username":"bob","password":"bobs gamma password"}'; ok "nor the second's in the first" "$HTTP" 401
req g GET '/api/admin/users?q=&page=1&pageSize=25'; has "the second directory lists its own people" "$BODY" '"gina"'; hasnt "and not the first's" "$BODY" 'acme'
req a GET '/api/admin/users?q=&page=1&pageSize=25'; hasnt "the first lists none of the second's" "$BODY" '"gina"'
BOBDN=$(docker exec "$P-ldap" ldapsearch -Y EXTERNAL -H ldapi:/// -b dc=acme,dc=lan -LLL '(uid=bob)' dn 2>/dev/null | awk '/^dn:/{print $2}')
req g GET "/api/admin/user?dn=$(python3 -c "import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1]))" "$BOBDN")"; ok "another directory's person can't be read" "$HTTP" 400
req g POST "/api/admin/user/suspend?dn=$(python3 -c "import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1]))" "$BOBDN")"; ok "or suspended" "$HTTP" 400
req g GET /api/admin/directories; ok "a directory administrator can't manage directories" "$HTTP" 403
req g GET /api/admin/server/config; ok "or the server settings" "$HTTP" 403
req g GET /api/admin/audit; hasnt "the second directory's activity has none of the first's" "$BODY" 'alice'
req a GET /api/admin/directories; ok "a server administrator can" "$HTTP" 200
req z POST /api/login '{"username":"alice","password":"correct horse battery","directory":"nowhere"}'; ok "an unknown directory is refused like a wrong password" "$HTTP" 401
req g PUT /api/admin/lifecycle '{"remindPerson":true,"remindAdmins":false}'; ok "end date reminders are chosen per directory" "$HTTP" 200
req a GET /api/admin/lifecycle; ok "and the first directory is unchanged" "$(jq_ "d['remindPerson']")" False
req g GET "/api/admin/lifecycle"; ok "the second has its own choice" "$(jq_ "d['remindPerson']")" True

ACME=dc=acme,dc=lan
runb directories.mjs EXPECT=multi FIRST_NAME="$ACME" SECOND_NAME=Gamma FIRST_ID=default SECOND_ID=gamma-lan
runb directories-typed.mjs ADMIN_USER=alice ADMIN_PASSWORD="correct horse battery" OTHER_USER=gina OTHER_PASSWORD="gina is long enough" OTHER_NAME=Gamma
runb directory-scoping.mjs ADMIN_USER=alice ADMIN_PASSWORD="correct horse battery" OTHER_USER=gina OTHER_PASSWORD="gina is long enough" OTHER_NAME=Gamma
runb server-admins.mjs SERVER_USER=alice SERVER_PASSWORD="correct horse battery" DIR_USER=gina DIR_PASSWORD="gina is long enough" DIR_NAME=Gamma
for u in ann carl pat; do
  req a POST /api/admin/users "{\"username\":\"$u\",\"attrs\":{\"givenName\":[\"${u^}\"],\"sn\":[\"Test\"],\"mail\":[\"$u@acme.lan\"]},\"password\":\"$u is long enough\"}"
done
ok "people for the browser checks are added" "$HTTP" 200
runb end-dates.mjs ADMIN_USER=alice ADMIN_PASSWORD="correct horse battery"
req a PUT /api/admin/mail '{"enabled":false,"host":"","port":587,"security":"starttls","username":"","from":"","fromName":"","publicURL":"http://dapper.localhost:8080"}'; ok "Dapper's web address is set for passkeys" "$HTTP" 200
runb passkeys.mjs BASE=http://dapper.localhost:8080 CHROMIUM_ARGS="--host-resolver-rules=MAP dapper.localhost $(ip_of "$P-app")" ADMIN_USER=alice ADMIN_PASSWORD="correct horse battery" PERSON_USER=pat PERSON_PASSWORD="pat is long enough"
runb phone.mjs ADMIN_USER=alice ADMIN_PASSWORD="correct horse battery"
runb directories-admin.mjs ADMIN_USER=alice ADMIN_PASSWORD="correct horse battery" CONFIG_DN=cn=config-admin,cn=config CONFIG_PASSWORD="$CFGPW"

# ---- removing a directory and adding it again ----
req a POST /api/admin/overlays/unlock "{\"dn\":\"cn=config-admin,cn=config\",\"password\":\"$CFGPW\"}"; ok "the server settings unlock again" "$HTTP" 200
req a GET "/api/admin/directories/remove?id=$GID"; ok "the removal preview works" "$HTTP" 200
req a DELETE /api/admin/directories "{\"id\":\"$GID\",\"confirm\":\"wrong\"}"; ok "removal needs the name typed" "$HTTP" 400
req a DELETE /api/admin/directories "{\"id\":\"$GID\",\"confirm\":\"Gamma\"}"; ok "the second directory is removed" "$HTTP" 200
req a GET /api/directories; ok "the picker goes away again" "$(jq_ "len(d['directories'])")" 0
req z POST /api/login "{\"username\":\"gina\",\"password\":\"gina is long enough\",\"directory\":\"$GID\"}"; ok "its people can no longer sign in" "$HTTP" 401
req g GET /api/me; ok "an open session of theirs has ended" "$HTTP" 401
req b GET /api/me; ok "the first directory's sessions were not touched" "$HTTP" 200
req a POST /api/admin/directories "$GAMMA"; ok "the same domain can be added again" "$HTTP" 200
req a POST /api/admin/directories/preview "$(setup_json Acme acme.lan x X 'x is long enough')"; ok "a directory overlapping the first is refused" "$HTTP" 400
req a POST /api/login '{"username":"alice","password":"correct horse battery"}'; ok "the first directory is as it was" "$HTTP" 200
req a GET '/api/admin/users?q=&page=1&pageSize=25'; has "with its people" "$BODY" '"bob"'


echo; echo "passed $PASS, failed $FAIL"
[ "$FAIL" = 0 ]
