#!/bin/bash
# Restores a backup. Run it as a one-off container with the directory server STOPPED:
#   docker compose ... stop openldap
#   docker compose ... run --rm openldap restore dapper-ldap-manual-20261109-120000.tar.gz
#   docker compose ... up -d
# To bring back just one directory, give its base name too; every other directory and the server's configuration are
# left exactly as they are (the directory must exist on this server already):
#   docker compose ... run --rm openldap restore dapper-ldap-manual-20261109-120000.tar.gz dc=example,dc=org
# The current state is saved first as a "pre-restore" backup. Certificates are left as they are.
set -euo pipefail
OUT=${BACKUP_DIR:-/backups}
CONF=/etc/ldap/slapd.d
FILE=${1:-}
ONLY=${2:-}
[ -n "$FILE" ] || { echo "Usage: restore <backup file name> [directory base name]" >&2; exit 2; }
case "$FILE" in */*|*..*) echo "Give the backup's file name only, without a path." >&2; exit 2;; esac
[ -f "$OUT/$FILE" ] || { echo "No such backup: $OUT/$FILE" >&2; ls -1 "$OUT" | grep '^dapper-ldap-' >&2 || true; exit 1; }

WORK=$(mktemp -d); trap 'rm -rf "$WORK"' EXIT
tar -xzf "$OUT/$FILE" -C "$WORK" 2>/dev/null || { echo "$FILE isn't a Dapper directory backup (it can't be opened as one). Nothing was changed." >&2; exit 1; }
[ -f "$WORK/config.ldif" ] && [ -f "$WORK/manifest" ] || { echo "$FILE isn't a Dapper directory backup. Nothing was changed." >&2; exit 1; }

# A backup of one directory can only bring that directory back; restoring it as a whole server would leave the others empty.
if grep -q '^scope=directory$' "$WORK/manifest" && [ -z "$ONLY" ]; then
  only=$(sed -n 's/^database1=//p' "$WORK/manifest")
  echo "$FILE holds just one directory ($only). To restore it, give its base name too:" >&2
  echo "  restore $FILE \"$only\"" >&2
  echo "Nothing was changed." >&2
  exit 1
fi

if [ -n "$ONLY" ]; then
  n=""
  while IFS='=' read -r key suffix; do
    case "$key" in database*) [ "$(printf '%s' "$suffix" | tr 'A-Z' 'a-z')" = "$(printf '%s' "$ONLY" | tr 'A-Z' 'a-z')" ] && n=${key#database};; esac
  done < "$WORK/manifest"
  [ -n "$n" ] || { echo "$FILE doesn't hold a directory called $ONLY. Nothing was changed." >&2; exit 1; }
fi

if [ -f "$CONF/cn=config.ldif" ]; then
  echo "Saving the current state first..."
  /usr/local/bin/backup.sh pre-restore
fi

# the data folder of the database with this base name, from a configuration LDIF
folder_of() { # folder_of <config ldif> <suffix>
  awk -v want="$(printf '%s' "$2" | tr 'A-Z' 'a-z')" 'BEGIN{RS="";FS="\n"} {s="";d=""; for(i=1;i<=NF;i++){ if($i ~ /^olcSuffix: /){s=tolower(substr($i,12))} if($i ~ /^olcDbDirectory: /){d=substr($i,17)} } if(s==want && d!="") {print d; exit}}' "$1"
}

if [ -n "$ONLY" ]; then
  slapcat -n 0 -F "$CONF" -l "$WORK/current.ldif"
  folder=$(folder_of "$WORK/current.ldif" "$ONLY")
  [ -n "$folder" ] || { echo "This server has no directory called $ONLY, so there is nowhere to restore it to. Add it in Dapper first, or restore the whole backup. Nothing was changed." >&2; exit 1; }
  echo "Restoring only $ONLY from $FILE ..."
  # Only this database's own files: the first database's folder also holds the other databases' folders.
  rm -f "$folder/data.mdb" "$folder/lock.mdb"
  mkdir -p "$folder"
  slapadd -F "$CONF" -b "$ONLY" -l "$WORK/data-$n.ldif"
  echo "  restored $ONLY"
  echo "Done. Start the server again."
  exit 0
fi

echo "Restoring $FILE ..."
rm -rf "${CONF:?}"/* /var/lib/ldap/*
# slapd refuses a configuration whose database folders don't exist, so make them first (each directory has its own)
sed -n 's/^olcDbDirectory: //p' "$WORK/config.ldif" | while IFS= read -r d; do mkdir -p "$d"; done
slapadd -n 0 -F "$CONF" -l "$WORK/config.ldif" || { echo "The configuration in $FILE couldn't be loaded. The state from before the restore was saved as the newest dapper-ldap-pre-restore-* backup." >&2; exit 1; }
n=0
while IFS='=' read -r key suffix; do
  case "$key" in database*)
    n=${key#database}
    slapadd -F "$CONF" -b "$suffix" -l "$WORK/data-$n.ldif"
    echo "  restored $suffix"
  ;; esac
done < "$WORK/manifest"
echo "Done. Start the server again."
