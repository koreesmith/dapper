#!/usr/bin/env bash
# Importing a domain from another server into a Dapper-run server that already holds a directory, end to end through
# Dapper's API with two real OpenLDAP servers. Needs only docker, curl and python3: it builds the two images, starts a
# "source" server with its own layout and passwords and a target Dapper server with a directory of its own, imports,
# and checks that the copy is identical, old passwords still sign in, the target's first directory and the source
# are exactly as they were, a repeat copy only brings the changes, and the cutover checklist is produced.
# Usage: scripts/e2e-import.sh [dapper-image [ldap-image]]   (builds dapper-e2e-import and dapper-ldap:e2e when not given)
set -u
cd "$(dirname "$0")/.."
DIMG=${1:-}; LIMG=${2:-}
if [ -z "$LIMG" ]; then LIMG=dapper-ldap:e2e; docker build -q -t "$LIMG" openldap >/dev/null || exit 1; fi
if [ -z "$DIMG" ]; then DIMG=dapper-e2e-import; docker build -q -t "$DIMG" . >/dev/null || exit 1; fi
P=dapperimp$RANDOM
PASS=0; FAIL=0
J=$(mktemp -d)
cleanup() {
  docker rm -f "$P-src" "$P-tldap" "$P-tapp" >/dev/null 2>&1
  for v in "$P"-s-{d,c,t} "$P"-t-{d,c,t,h,b,data}; do docker volume rm "$v" >/dev/null 2>&1; done
  docker network rm "$P-s" "$P-t" >/dev/null 2>&1
  rm -rf "$J"
}
trap cleanup EXIT
ok() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1 (got '$2', want '$3') ${BODY:0:300}"; fi; }
has() { if grep -q -- "$3" <<<"$2"; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1 (no '$3' in: ${2:0:300})"; fi; }
req() { # req <jar> <method> <path> [json]
  local out; out=$(curl -s -w '\n%{http_code}' -b "$J/$1" -c "$J/$1" -X "$2" -H 'X-Requested-With: dapper' \
    -H "X-Setup-Code: ${CODE:-x}" -H 'Content-Type: application/json' ${4:+-d "$4"} "$BASE$3")
  HTTP=${out##*$'\n'}; BODY=${out%$'\n'*}
}
jq_() { python3 -c "import sys,json;d=json.load(sys.stdin);print(eval(sys.argv[1]))" "$1" <<<"$BODY"; }
ldap() { docker exec -i "$1" "${@:2}"; }
EXT="ldapi://%2Frun%2Fslapd%2Fldapi"
healthy() { for _ in $(seq 1 60); do [ "$(docker inspect -f '{{.State.Health.Status}}' "$1" 2>/dev/null)" = healthy ] && return 0; sleep 1; done; return 1; }

docker network create "$P-s" >/dev/null; docker network create "$P-t" >/dev/null
for v in "$P"-s-{d,c,t} "$P"-t-{d,c,t,h,b,data}; do docker volume create "$v" >/dev/null; done

# ---- the old server: its own domain and layout (people under ou=staff, groups under ou=teams), hashed passwords ----
docker run -d --name "$P-src" --network "$P-s" --network-alias src-ldap -e LDAP_HOSTNAME=src-ldap -e LDAP_BACKUP_INTERVAL_HOURS=0 \
  -v "$P-s-d":/var/lib/ldap -v "$P-s-c":/etc/ldap/slapd.d -v "$P-s-t":/etc/ldap/tls "$LIMG" >/dev/null
healthy "$P-src"; ok "the old server starts" "$?" 0
ldap "$P-src" ldapadd -Q -Y EXTERNAL -H $EXT >/dev/null <<'LDIF'
dn: olcDatabase={1}mdb,cn=config
objectClass: olcDatabaseConfig
objectClass: olcMdbConfig
olcDatabase: {1}mdb
olcDbDirectory: /var/lib/ldap
olcSuffix: dc=old,dc=lan
olcRootDN: cn=admin,dc=old,dc=lan
olcRootPW: srcadminpw
olcDbIndex: objectClass eq
LDIF
SEED=$(
  printf 'dn: dc=old,dc=lan\nobjectClass: dcObject\nobjectClass: organization\ndc: old\no: Old Co\n\n'
  printf 'dn: ou=staff,dc=old,dc=lan\nobjectClass: organizationalUnit\nou: staff\n\ndn: ou=teams,dc=old,dc=lan\nobjectClass: organizationalUnit\nou: teams\n\n'
  for u in carol dave erin frank gina heidi; do
    h=$(docker exec "$P-src" slappasswd -h '{SSHA}' -s "pw-$u")
    printf 'dn: uid=%s,ou=staff,dc=old,dc=lan\nobjectClass: inetOrgPerson\nuid: %s\ncn: %s Old\nsn: Old\nmail: %s@old.lan\nuserPassword: %s\n\n' "$u" "$u" "$u" "$u" "$h"
  done
  printf 'dn: cn=admins,ou=teams,dc=old,dc=lan\nobjectClass: groupOfNames\ncn: admins\nmember: uid=carol,ou=staff,dc=old,dc=lan\n\n'
  printf 'dn: cn=ops,ou=teams,dc=old,dc=lan\nobjectClass: groupOfNames\ncn: ops\nmember: uid=dave,ou=staff,dc=old,dc=lan\nmember: uid=erin,ou=staff,dc=old,dc=lan\n'
)
ldap "$P-src" ldapadd -x -H $EXT -D cn=admin,dc=old,dc=lan -w srcadminpw <<<"$SEED" >/dev/null; ok "the old server is filled" "$?" 0
SRC_ENTRIES=$(ldap "$P-src" slapcat -F /etc/ldap/slapd.d -b dc=old,dc=lan | grep -c '^dn:')
snap() { ldap "$1" slapcat -F /etc/ldap/slapd.d -b "$2" | grep -v '^#' | sha256sum | cut -c1-16; }
SRC_BEFORE=$(snap "$P-src" dc=old,dc=lan)

# ---- the new server: Dapper with a directory of its own (acme) ----
docker run -d --name "$P-tldap" --network "$P-t" --network-alias openldap -e LDAP_HOSTNAME=openldap -e LDAP_BACKUP_INTERVAL_HOURS=0 \
  -v "$P-t-d":/var/lib/ldap -v "$P-t-c":/etc/ldap/slapd.d -v "$P-t-t":/etc/ldap/tls -v "$P-t-h":/handoff -v "$P-t-b":/backups "$LIMG" >/dev/null
docker run -d --name "$P-tapp" --network "$P-t" -e DAPPER_LISTEN=:8080 -v "$P-t-h":/handoff -v "$P-t-b":/backups -v "$P-t-data":/data "$DIMG" >/dev/null
docker network connect "$P-s" "$P-tapp"
healthy "$P-tldap"; ok "the new server starts" "$?" 0
sleep 3
BASE=http://$(docker inspect -f '{{(index .NetworkSettings.Networks "'"$P"'-t").IPAddress}}' "$P-tapp"):8080
CODE=$(docker logs "$P-tapp" 2>&1 | grep -o "code when asked:  [A-Za-z0-9]*" | awk '{print $NF}')
SETUP='{"organization":"Acme","domain":"acme.lan","settings":{"ldap":{"url":"","startTLS":false,"skipVerify":false,"bindDN":"","bindPasswordSet":false},"users":{"baseDN":"","loginAttributes":["uid"],"suspendedBaseDN":"","objectClasses":["inetOrgPerson"],"rdnAttribute":"uid"},"groups":{"baseDN":"","objectClass":"groupOfNames","memberAttribute":"member"},"admin":{"groupDN":""},"password":{"minLength":8,"policyDN":""},"session":{"idleMinutes":30,"maxHours":12},"unix":{"enabled":false,"uidMin":10000,"uidMax":60000,"homePattern":"/home/{uid}","defaultShell":"/bin/bash","shadow":false,"sshKeys":false}},"admin":{"mode":"new","username":"alice","givenName":"Alice","sn":"Admin","password":"correct horse battery"},"features":{"memberOf":true,"refint":true},"confirmed":true}'
req a POST /api/setup/bundled/apply "$SETUP"; ok "the new server is set up with its own directory" "$HTTP" 200
CFGPW=$(jq_ "d['configPassword']"); MGR=$(jq_ "d['managerPassword']")
CODE=
req a POST /api/login '{"username":"alice","password":"correct horse battery"}'; ok "its administrator signs in" "$HTTP" 200
req a POST /api/admin/overlays/unlock "{\"dn\":\"cn=config-admin,cn=config\",\"password\":\"$CFGPW\"}"; ok "and unlocks the server settings" "$HTTP" 200
# give the first directory some people of its own, with passwords, so that "nothing changed there" means something
ANN=$(docker exec "$P-tldap" slappasswd -h '{SSHA}' -s ann-secret)
ldap "$P-tldap" ldapadd -x -H $EXT -D cn=admin,dc=acme,dc=lan -w "$MGR" >/dev/null <<LDIF
dn: uid=ann,ou=people,dc=acme,dc=lan
objectClass: inetOrgPerson
uid: ann
cn: Ann Acme
sn: Acme
mail: ann@acme.lan
userPassword: $ANN
LDIF
ok "the first directory has its own people" "$?" 0
ACME_BEFORE=$(snap "$P-tldap" dc=acme,dc=lan)

# ---- check, then import ----
SRCJ='{"url":"ldaps://src-ldap:636","skipVerify":true,"dn":"cn=admin,dc=old,dc=lan","password":"srcadminpw","suffix":"dc=old,dc=lan"}'
req a POST /api/admin/directories/import/check '{"source":{"url":"ldaps://src-ldap:636","skipVerify":true,"dn":"cn=admin,dc=old,dc=lan","password":"wrong"}}'; ok "a wrong manager password is refused" "$HTTP" 400
req a POST /api/admin/directories/import/check "{\"source\":$SRCJ}"; ok "the check works" "$HTTP" 200
ok "it finds the people container" "$(jq_ "d['settings']['users']['baseDN']")" "ou=staff,dc=old,dc=lan"
ok "and the groups container" "$(jq_ "d['settings']['groups']['baseDN']")" "ou=teams,dc=old,dc=lan"
ok "and counts the entries" "$(jq_ "d['entries']")" "$SRC_ENTRIES"
has "and offers the administrator candidates" "$(jq_ "d['adminCandidates']")" carol
python3 -c "
import json,sys
d=json.loads(sys.argv[1]); src=json.loads(sys.argv[2])
print(json.dumps({'source':src,'name':d['name'],'settings':d['settings'],'adminUsername':'carol','features':{'memberOf':True,'refint':True},'confirmed':True}))" "$BODY" "$SRCJ" > "$J/start.json"
waitjob() { for _ in $(seq 1 120); do req a GET /api/admin/directories/import; [ "$(jq_ "d['running']")" = False ] && return; sleep 1; done; }
req a POST /api/admin/directories/import "$(cat "$J/start.json")"; ok "the import starts" "$HTTP" 202
waitjob
ok "it finishes without an error" "$(jq_ "d.get('error','')")" ""
RES=$BODY; BODY=$(python3 -c "import sys,json;print(json.dumps(json.loads(sys.argv[1])['result']))" "$RES")
ok "every entry was read" "$(jq_ "d['sourceEntries']")" "$SRC_ENTRIES"
ok "every entry was added to the new directory" "$(jq_ "d['added']")" "$SRC_ENTRIES"
ok "none failed or differ" "$(jq_ "d['failed'], d['mismatched'], d['extras']")" "(0, 0, 0)"
ok "the copy is verified identical" "$(jq_ "d['verified'], d['identical']")" "(True, $SRC_ENTRIES)"
ok "the directory is registered with Dapper" "$(jq_ "d['registered']")" True
NEWID=$(jq_ "d['id']"); NEWMGR=$(jq_ "d['managerPassword']")
ok "a new directory manager password is shown once" "$([ -n "$NEWMGR" ] && echo yes)" yes
CL=$(jq_ "'\n'.join(d.get('checklist') or [])")
has "the cutover checklist names the address and base name" "$CL" "dc=old,dc=lan"
has "and says to trust the certificate" "$CL" "certificate"
has "and to review the access rules" "$CL" "access rules"
has "and to update sssd" "$CL" "sssd"
has "and what happens to the old manager" "$CL" "directory manager"
BODY=$RES

# ---- both directories intact, passwords carried over, isolation ----
req p GET /api/directories; ok "the sign-in page now lists two directories" "$(jq_ "len(d['directories'])")" 2
req c POST /api/login "{\"username\":\"carol\",\"password\":\"pw-carol\",\"directory\":\"$NEWID\"}"; ok "an imported person signs in with the old password" "$HTTP" 200
ok "and the chosen administrator is an administrator" "$(jq_ "d['isAdmin']")" True
req c2 POST /api/login "{\"username\":\"erin\",\"password\":\"pw-erin\",\"directory\":\"$NEWID\"}"; ok "so does an ordinary person" "$HTTP" 200
ok "who is not an administrator" "$(jq_ "d['isAdmin']")" False
req c3 POST /api/login "{\"username\":\"dave\",\"password\":\"wrong\",\"directory\":\"$NEWID\"}"; ok "a wrong password is refused" "$HTTP" 401
req c4 POST /api/login '{"username":"ann","password":"ann-secret"}'; ok "the first directory's person still signs in" "$HTTP" 200
req c5 POST /api/login "{\"username\":\"ann\",\"password\":\"ann-secret\",\"directory\":\"$NEWID\"}"; ok "but not in the imported directory" "$HTTP" 401
req c6 POST /api/login '{"username":"carol","password":"pw-carol"}'; ok "and the imported person not in the first" "$HTTP" 401
req c GET /api/admin/users; has "the imported directory's administrator sees its people" "$BODY" erin
ok "and none of the first directory's" "$(grep -c '"ann"' <<<"$BODY")" 0
ok "the first directory is exactly as it was" "$(snap "$P-tldap" dc=acme,dc=lan)" "$ACME_BEFORE"
ok "the old server is exactly as it was" "$(snap "$P-src" dc=old,dc=lan)" "$SRC_BEFORE"

# ---- a repeat copy only brings what changed ----
ldap "$P-src" ldapmodify -x -H $EXT -D cn=admin,dc=old,dc=lan -w srcadminpw >/dev/null <<'LDIF'
dn: uid=dave,ou=staff,dc=old,dc=lan
changetype: modify
replace: mail
mail: dave.new@old.lan

dn: uid=ivan,ou=staff,dc=old,dc=lan
changetype: add
objectClass: inetOrgPerson
uid: ivan
cn: Ivan Old
sn: Old
LDIF
req a POST /api/admin/directories/import "$(cat "$J/start.json")"; ok "the copy can be run again" "$HTTP" 202
waitjob
BODY=$(python3 -c "import sys,json;print(json.dumps(json.loads(sys.argv[1])['result']))" "$BODY")
ok "it adds the new person and updates the changed one" "$(jq_ "d['added'], d['updated']")" "(1, 1)"
ok "and leaves the rest alone" "$(jq_ "d['unchanged']")" "$((SRC_ENTRIES-1))"
ok "still verified" "$(jq_ "d['verified']")" True
req a DELETE /api/admin/directories/import; ok "the finished result can be acknowledged" "$HTTP" 200
ok "the first directory is still exactly as it was" "$(snap "$P-tldap" dc=acme,dc=lan)" "$ACME_BEFORE"
req a GET /api/admin/audit; has "the import is on the Activity page" "$BODY" directory.import

echo; echo "passed $PASS, failed $FAIL"; [ "$FAIL" = 0 ]
