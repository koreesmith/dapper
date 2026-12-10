#!/bin/bash
# One backup, in one archive on /backups: the server's configuration and every directory's data, as LDIF (one file per
# directory). With a directory's base name as the second argument the archive holds just that directory (and the
# configuration), and is named for it, so it can be kept and restored on its own.
# Usage: backup.sh [scheduled|manual|pre-restore] [directory base name]
set -euo pipefail
KIND=${1:-manual}
ONLY=${2:-}
OUT=${BACKUP_DIR:-/backups}
CONF=/etc/ldap/slapd.d
umask 0037
TS=$(date -u +%Y%m%d-%H%M%S)
WORK=$(mktemp -d); trap 'rm -rf "$WORK"' EXIT

slapcat -n 0 -F "$CONF" -l "$WORK/config.ldif"
: > "$WORK/manifest"
{
  echo "created=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "kind=$KIND"
  echo "image=${DAPPER_LDAP_VERSION:-dev}"
  echo "slapd=$(slapd -VV 2>&1 | sed -n 's/.*slapd \([0-9.]*[^ ]*\).*/\1/p' | head -1)"
} >> "$WORK/manifest"
SUFFIXES=$(sed -n 's/^olcSuffix: //p' "$WORK/config.ldif")
if [ -n "$ONLY" ]; then
  ONLY=$(printf '%s\n' "$SUFFIXES" | grep -ixF -- "$ONLY" | head -1 || true)
  [ -n "$ONLY" ] || { echo "This server has no directory with that base name." >&2; exit 1; }
  SUFFIXES=$ONLY
  echo "scope=directory" >> "$WORK/manifest"
else
  echo "scope=server" >> "$WORK/manifest"
fi
n=0
while IFS= read -r suffix; do
  [ -z "$suffix" ] && continue
  n=$((n+1))
  slapcat -F "$CONF" -b "$suffix" -l "$WORK/data-$n.ldif"
  echo "database$n=$suffix" >> "$WORK/manifest"
  echo "entries$n=$(grep -c '^dn:' "$WORK/data-$n.ldif" || true)" >> "$WORK/manifest"
done <<< "$SUFFIXES"

if [ -n "$ONLY" ]; then
  SLUG=$(printf '%s' "$ONLY" | tr 'A-Z' 'a-z' | sed 's/[^a-z0-9]\+/-/g; s/^-//; s/-$//')
  NAME="dapper-ldap-dir-$TS-$SLUG.tar.gz"
else
  NAME="dapper-ldap-$KIND-$TS.tar.gz"
fi
# The manifest goes first so Dapper can read what is in an archive without unpacking all of it.
tar -czf "$OUT/.$NAME.partial" -C "$WORK" ./manifest ./config.ldif $(cd "$WORK" && ls data-*.ldif | sed 's#^#./#')
mv "$OUT/.$NAME.partial" "$OUT/$NAME"   # only ever listed once complete
echo "$NAME"
