#!/usr/bin/env bash
# Smoke test for the Dapper OpenLDAP image (openldap/). Builds it, starts it on empty volumes and checks:
# first-start hand-off, TLS required, plain binds refused, overlay modules and schemas present, a
# database can be added through cn=config, and a restart keeps the data and the hand-off untouched.
# Usage: scripts/e2e-ldap-image.sh [image]   (builds dapper-ldap:test when no image is given)
set -u
IMG=${1:-}
if [ -z "$IMG" ]; then IMG=dapper-ldap:test; docker build -q -t "$IMG" "$(dirname "$0")/../openldap" >/dev/null || exit 1; fi
P=dapperldaptest$RANDOM; NET=$P-net; SRV=$P-srv
PASS=0; FAIL=0
cleanup() { docker rm -f "$SRV" >/dev/null 2>&1; docker network rm "$NET" >/dev/null 2>&1; docker volume rm "$P-c" "$P-d" "$P-t" "$P-h" "$P-b" >/dev/null 2>&1; }
trap cleanup EXIT
ok() { if [ "$2" = "$3" ]; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1 (got '$2', want '$3')"; fi; }
has() { if grep -q -- "$3" <<<"$2"; then PASS=$((PASS+1)); echo "ok   $1"; else FAIL=$((FAIL+1)); echo "FAIL $1 (no '$3' in: $(head -c 300 <<<"$2"))"; fi; }

docker network create "$NET" >/dev/null
start() {
  docker run -d --name "$SRV" --network "$NET" --network-alias ldap.test -e LDAP_HOSTNAME=ldap.test \
    -v "$P-c":/etc/ldap/slapd.d -v "$P-d":/var/lib/ldap -v "$P-t":/etc/ldap/tls -v "$P-h":/handoff -v "$P-b":/backups -e LDAP_BACKUP_INTERVAL_HOURS=0 "$IMG" >/dev/null
  for _ in $(seq 1 40); do [ "$(docker inspect -f '{{.State.Health.Status}}' "$SRV")" = healthy ] && return 0; sleep 1; done
  return 1
}
# cl <shell commands>: run LDAP tools in a client container that can read the hand-off file.
cl() {
  docker run --rm --network "$NET" --user 0 -v "$P-h":/h:ro --entrypoint bash "$IMG" -c '
    PW=$(sed -n "s/.*\"configPassword\": \"\(.*\)\",/\1/p" /h/bootstrap.json)
    sed -n "s/.*\"certificate\": \"\(.*\)\"/\1/p" /h/bootstrap.json | sed "s/\\\\n/\n/g" > /tmp/ca.pem
    export LDAPTLS_CACERT=/tmp/ca.pem; CFG="-x -D cn=config-admin,cn=config -w $PW"
    '"$1" 2>&1
}

start; ok "server starts and is healthy" "$?" 0
FILE=$(docker run --rm -v "$P-h":/h:ro --entrypoint sh "$IMG" -c 'ls -l /h/bootstrap.json | cut -c1-10,17-')
has "hand-off is readable by the owner and Dapper's group only" "$FILE" "^-rw-r-----"
has "hand-off names the configuration login" "$(cl 'cat /h/bootstrap.json')" 'cn=config-admin,cn=config'

has "plain bind is refused" "$(cl 'ldapwhoami $CFG -H ldap://ldap.test')" "onfidentiality required"
has "anonymous plain search is refused" "$(cl 'ldapsearch -x -H ldap://ldap.test -b "" -s base')" "onfidentiality required"
has "StartTLS and the configuration login work" "$(cl 'ldapwhoami $CFG -ZZ -H ldap://ldap.test')" "cn=config-admin,cn=config"
has "LDAPS works" "$(cl 'ldapwhoami $CFG -H ldaps://ldap.test')" "cn=config-admin,cn=config"
has "wrong password is refused" "$(cl 'ldapwhoami -x -D cn=config-admin,cn=config -w nope -ZZ -H ldap://ldap.test')" "nvalid credentials"
MODS=$(cl 'ldapsearch $CFG -LLL -ZZ -H ldap://ldap.test -b "cn=module{0},cn=config" olcModuleLoad')
for m in memberof refint ppolicy unique auditlog lastbind syncprov back_mdb; do has "module $m is loaded" "$MODS" "$m"; done
SCH=$(cl 'ldapsearch $CFG -LLL -ZZ -H ldap://ldap.test -b "cn=schema,cn=config" -s one dn')
for s in core cosine inetorgperson nis openssh-lpk dapper; do has "schema $s is present" "$SCH" "$s"; done

# Adding the directory database through cn=config is how Dapper's guided setup will create it.
cl 'ldapadd $CFG -ZZ -H ldap://ldap.test <<EOF
dn: olcDatabase={1}mdb,cn=config
objectClass: olcDatabaseConfig
objectClass: olcMdbConfig
olcDatabase: {1}mdb
olcDbDirectory: /var/lib/ldap
olcSuffix: dc=test,dc=lan
olcRootDN: cn=admin,dc=test,dc=lan
olcRootPW: adminpw
olcDbIndex: objectClass eq
EOF' >/dev/null
ADD=$(cl 'ldapadd -x -ZZ -H ldap://ldap.test -D cn=admin,dc=test,dc=lan -w adminpw <<EOF
dn: dc=test,dc=lan
objectClass: dcObject
objectClass: organization
dc: test
o: Test
EOF')
has "a directory can be added and filled" "$ADD" "adding new entry"

# Passwords: new ones are Argon2, and a hash made elsewhere ({SSHA}, as a migrated directory has) still signs in.
cl 'SSHA=$(slappasswd -h {SSHA} -s oldsecret)
ldapadd -x -ZZ -H ldap://ldap.test -D cn=admin,dc=test,dc=lan -w adminpw <<EOF
dn: cn=old,dc=test,dc=lan
objectClass: person
cn: old
sn: Old
userPassword: $SSHA

dn: cn=new,dc=test,dc=lan
objectClass: person
cn: new
sn: New
EOF
ldappasswd -x -ZZ -H ldap://ldap.test -D cn=admin,dc=test,dc=lan -w adminpw -s newsecret cn=new,dc=test,dc=lan' >/dev/null
has "a new password is stored as Argon2 (base64 of {ARGON2})" "$(cl 'ldapsearch -x -ZZ -LLL -H ldap://ldap.test -D cn=admin,dc=test,dc=lan -w adminpw -b cn=new,dc=test,dc=lan userPassword')" "e0FSR09OMn0"
has "the Argon2 password signs in" "$(cl 'ldapwhoami -x -ZZ -H ldap://ldap.test -D cn=new,dc=test,dc=lan -w newsecret')" "cn=new,dc=test,dc=lan"
has "an old {SSHA} password still signs in" "$(cl 'ldapwhoami -x -ZZ -H ldap://ldap.test -D cn=old,dc=test,dc=lan -w oldsecret')" "cn=old,dc=test,dc=lan"

CERT1=$(docker run --rm -v "$P-t":/t:ro --entrypoint sh "$IMG" -c 'sha256sum /t/tls.crt')
HAND1=$(docker run --rm -v "$P-h":/h:ro --entrypoint sh "$IMG" -c 'sha256sum /h/bootstrap.json')
docker restart "$SRV" >/dev/null
for _ in $(seq 1 40); do [ "$(docker inspect -f '{{.State.Health.Status}}' "$SRV")" = healthy ] && break; sleep 1; done
has "data survives a restart" "$(cl 'ldapsearch -x -ZZ -H ldap://ldap.test -D cn=admin,dc=test,dc=lan -w adminpw -b dc=test,dc=lan -s base dn')" "dn: dc=test,dc=lan"
ok "certificate is not remade on restart" "$(docker run --rm -v "$P-t":/t:ro --entrypoint sh "$IMG" -c 'sha256sum /t/tls.crt')" "$CERT1"
ok "hand-off is not rewritten on restart" "$(docker run --rm -v "$P-h":/h:ro --entrypoint sh "$IMG" -c 'sha256sum /h/bootstrap.json')" "$HAND1"
has "certificate has the server's name" "$(cl 'openssl x509 -in /tmp/ca.pem -noout -ext subjectAltName')" "ldap.test"


# Backups: Dapper (group 10001) asks for one by creating a request file; the server makes it and reports.
bk() { docker run --rm --user "${2:-0}" -v "$P-b":/b --entrypoint sh "$IMG" -c "$1" 2>&1; }
bk 'touch /b/request' 10001:10001; ok "Dapper's group can ask for a backup" "$?" 0
for _ in $(seq 1 30); do F=$(bk 'ls /b | grep "^dapper-ldap-manual-" | head -1'); [ -n "$F" ] && break; sleep 1; done
has "a backup appears after the request" "$F" "dapper-ldap-manual-"
has "status says when it last succeeded" "$(bk 'cat /b/status.json')" '"lastSuccess":"20'
has "status has no error" "$(bk 'cat /b/status.json')" '"lastError":""'
MAN=$(bk "tar -xzOf /b/$F ./manifest")
has "backup lists the directory" "$MAN" "database1=dc=test,dc=lan"
has "backup counts its entries" "$MAN" "entries1=3"
has "backup holds the configuration" "$(bk "tar -tzf /b/$F")" "config.ldif"
ok "the request file is removed" "$(bk 'ls /b/request 2>&1 | grep -c "No such"')" 1
ok "Dapper's group can read the backup" "$(bk "head -c 2 /b/$F | wc -c" 10001:10001)" 2

# Disaster: delete someone and change the configuration password, then restore.
cl 'ldapdelete -x -ZZ -H ldap://ldap.test -D cn=admin,dc=test,dc=lan -w adminpw cn=new,dc=test,dc=lan' >/dev/null
has "(damage done: the entry is gone)" "$(cl 'ldapsearch -x -ZZ -LLL -H ldap://ldap.test -D cn=admin,dc=test,dc=lan -w adminpw -b dc=test,dc=lan -s sub "(cn=new)" dn; echo')" "^$"
docker stop "$SRV" >/dev/null
bk 'echo hello > /b/dapper-ldap-manual-20300101-000000.tar.gz' 0 >/dev/null
BAD=$(docker run --rm -v "$P-c":/etc/ldap/slapd.d -v "$P-d":/var/lib/ldap -v "$P-b":/backups "$IMG" restore dapper-ldap-manual-20300101-000000.tar.gz 2>&1)
has "restoring something that isn't a backup says so plainly" "$BAD" "isn't a Dapper directory backup"
has "and changes nothing" "$BAD" "Nothing was changed"
NOF=$(docker run --rm -v "$P-c":/etc/ldap/slapd.d -v "$P-d":/var/lib/ldap -v "$P-b":/backups "$IMG" restore nothing.tar.gz 2>&1)
has "a missing backup is named, with the ones that exist" "$NOF" "No such backup"
bk 'rm -f /b/dapper-ldap-manual-20300101-000000.tar.gz' 0 >/dev/null
RES=$(docker run --rm -v "$P-c":/etc/ldap/slapd.d -v "$P-d":/var/lib/ldap -v "$P-t":/etc/ldap/tls -v "$P-h":/handoff -v "$P-b":/backups "$IMG" restore "$F" 2>&1)
has "restore reports the directory restored" "$RES" "restored dc=test,dc=lan"
has "restore saved the current state first" "$(bk 'ls /b')" "dapper-ldap-pre-restore-"
docker start "$SRV" >/dev/null
for _ in $(seq 1 40); do [ "$(docker inspect -f '{{.State.Health.Status}}' "$SRV")" = healthy ] && break; sleep 1; done
has "the deleted person is back" "$(cl 'ldapsearch -x -ZZ -LLL -H ldap://ldap.test -D cn=admin,dc=test,dc=lan -w adminpw -b dc=test,dc=lan "(cn=new)" dn')" "dn: cn=new,dc=test,dc=lan"
has "their password still works" "$(cl 'ldapwhoami -x -ZZ -H ldap://ldap.test -D cn=new,dc=test,dc=lan -w newsecret')" "cn=new,dc=test,dc=lan"
has "the old SSHA password still works" "$(cl 'ldapwhoami -x -ZZ -H ldap://ldap.test -D cn=old,dc=test,dc=lan -w oldsecret')" "cn=old,dc=test,dc=lan"
has "the configuration login still works" "$(cl 'ldapwhoami $CFG -ZZ -H ldap://ldap.test')" "cn=config-admin,cn=config"
has "overlays came back with the configuration" "$(cl 'ldapsearch $CFG -LLL -ZZ -H ldap://ldap.test -b "cn=module{0},cn=config" olcModuleLoad')" "memberof"
ok "restore left the certificate alone" "$(docker run --rm -v "$P-t":/t:ro --entrypoint sh "$IMG" -c 'sha256sum /t/tls.crt')" "$CERT1"

# Two directories on one server (3.0): a backup of one directory, a restore of one directory that leaves the other
# alone, and a whole-server restore that brings both back.
docker exec "$SRV" mkdir /var/lib/ldap/second
cl 'ldapadd $CFG -ZZ -H ldap://ldap.test <<EOF
dn: olcDatabase={2}mdb,cn=config
objectClass: olcDatabaseConfig
objectClass: olcMdbConfig
olcDatabase: {2}mdb
olcDbDirectory: /var/lib/ldap/second
olcSuffix: dc=second,dc=lan
olcRootDN: cn=admin,dc=second,dc=lan
olcRootPW: adminpw
olcDbIndex: objectClass eq
EOF' >/dev/null
cl 'ldapadd -x -ZZ -H ldap://ldap.test -D cn=admin,dc=second,dc=lan -w adminpw <<EOF
dn: dc=second,dc=lan
objectClass: dcObject
objectClass: organization
dc: second
o: Second

dn: cn=s1,dc=second,dc=lan
objectClass: person
cn: s1
sn: S1
EOF' >/dev/null
has "a second directory can be added on its own folder" "$(cl 'ldapsearch -x -ZZ -LLL -H ldap://ldap.test -D cn=admin,dc=second,dc=lan -w adminpw -b dc=second,dc=lan "(cn=s1)" dn')" "dn: cn=s1,dc=second,dc=lan"
waitfile() { for _ in $(seq 1 30); do R=$(bk "ls /b | grep '$1' | head -1"); [ -n "$R" ] && return 0; sleep 1; done; R=; }
bk 'printf "dc=second,dc=lan" > /b/request' 10001:10001; waitfile '^dapper-ldap-dir-.*-dc-second-dc-lan.tar.gz$'; DIRF=$R
has "a backup of one directory is named for it" "$DIRF" "dapper-ldap-dir-"
DM=$(bk "tar -xzOf /b/$DIRF ./manifest")
has "it says it holds one directory" "$DM" "scope=directory"
has "and which" "$DM" "database1=dc=second,dc=lan"
ok "and holds nothing of the other directory" "$(bk "tar -tzf /b/$DIRF | grep -c 'data-2'")" 0
sleep 6
bk 'rm -f /b/request; : > /b/request' 10001:10001; for _ in $(seq 1 30); do [ "$(bk 'ls /b | grep -c "^dapper-ldap-manual-"')" -ge 2 ] && break; sleep 1; done
ALL=$(bk 'ls -t /b | grep "^dapper-ldap-manual-" | head -1')
AM=$(bk "tar -xzOf /b/$ALL ./manifest")
has "a request with no name backs up the whole server" "$AM" "scope=server"
has "with the first directory" "$AM" "database1=dc=test,dc=lan"
has "and the second" "$AM" "database2=dc=second,dc=lan"
ok "the manifest is the first thing in the archive" "$(bk "tar -tzf /b/$ALL | head -1")" "./manifest"
ls1() { cl 'ldapsearch -x -ZZ -LLL -H ldap://ldap.test -D cn=admin,'"$1"' -w adminpw -b '"$1"' "('"$2"')" dn'; }
cl 'ldapadd -x -ZZ -H ldap://ldap.test -D cn=admin,dc=test,dc=lan -w adminpw <<EOF
dn: cn=late,dc=test,dc=lan
objectClass: person
cn: late
sn: Late
EOF' >/dev/null
cl 'ldapdelete -x -ZZ -H ldap://ldap.test -D cn=admin,dc=second,dc=lan -w adminpw cn=s1,dc=second,dc=lan' >/dev/null
docker stop "$SRV" >/dev/null
RV="-v $P-c:/etc/ldap/slapd.d -v $P-d:/var/lib/ldap -v $P-t:/etc/ldap/tls -v $P-h:/handoff -v $P-b:/backups"
NONAME=$(docker run --rm $RV "$IMG" restore "$DIRF" 2>&1)
has "a one-directory backup won't restore as a whole server" "$NONAME" "holds just one directory"
has "and changes nothing" "$NONAME" "Nothing was changed"
PRE0=$(bk 'ls /b | grep -c "^dapper-ldap-pre-restore-"' | tr -d ' ')
WRONG=$(docker run --rm $RV "$IMG" restore "$ALL" dc=nope,dc=lan 2>&1)
has "restoring a directory the backup doesn't have is refused" "$WRONG" "doesn't hold a directory called dc=nope,dc=lan"
ok "and no state is saved for a refused restore" "$(bk 'ls /b | grep -c "^dapper-ldap-pre-restore-"' | tr -d ' ')" "$PRE0"
ONE=$(docker run --rm $RV "$IMG" restore "$DIRF" dc=second,dc=lan 2>&1)
has "one directory is restored by name" "$ONE" "restored dc=second,dc=lan"
docker start "$SRV" >/dev/null
for _ in $(seq 1 40); do [ "$(docker inspect -f '{{.State.Health.Status}}' "$SRV")" = healthy ] && break; sleep 1; done
has "the restored directory has its person back" "$(ls1 dc=second,dc=lan cn=s1)" "dn: cn=s1,dc=second,dc=lan"
has "the other directory was not touched (its newer person is still there)" "$(ls1 dc=test,dc=lan cn=late)" "dn: cn=late,dc=test,dc=lan"
docker stop "$SRV" >/dev/null
WHOLE=$(docker run --rm $RV "$IMG" restore "$ALL" 2>&1)
has "a whole-server backup restores the first directory" "$WHOLE" "restored dc=test,dc=lan"
has "and the second, which has its own folder" "$WHOLE" "restored dc=second,dc=lan"
docker start "$SRV" >/dev/null
for _ in $(seq 1 40); do [ "$(docker inspect -f '{{.State.Health.Status}}' "$SRV")" = healthy ] && break; sleep 1; done
has "after it both directories answer" "$(ls1 dc=second,dc=lan cn=s1)" "dn: cn=s1,dc=second,dc=lan"
ok "and the first is back as it was at the backup (no late person)" "$(ls1 dc=test,dc=lan cn=late | grep -c '^dn:')" 0

echo; echo "passed $PASS, failed $FAIL"; [ "$FAIL" = 0 ]
