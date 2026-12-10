#!/bin/bash
# Runs next to slapd. The one thing Dapper can't do over LDAP is give a new database a data folder of its own (every
# database needs one), so Dapper asks by leaving a file in /handoff:
#   db-create-<name>   make /var/lib/ldap/<name>
# The answer is <request>.done (the folder) or <request>.failed (what went wrong); Dapper reads and removes it.
# Folders are never deleted here: a database is never removed from the running server (see Dapper's directory removal).
# Only plain names are accepted, so a request can never reach outside the data folder.
H=${HANDOFF_DIR:-/handoff}
DATA=${DATA_DIR:-/var/lib/ldap}
NAME_RE='^[a-z0-9][a-z0-9-]{0,39}$'
umask 0007   # Dapper is in the group that owns /handoff

answer() { printf '%s' "$2" > "$1.tmp" && mv "$1.tmp" "$1"; }

handle() { # handle <request file>
  local req=$1 name msg
  name=${req##*/}; name=${name#db-create-}
  if ! [[ "$name" =~ $NAME_RE ]]; then answer "$req.failed" "That isn't a usable name."; return; fi
  if msg=$(mkdir -p -- "$DATA/$name" 2>&1); then answer "$req.done" "$DATA/$name"; else answer "$req.failed" "$msg"; fi
}

while true; do
  for req in "$H"/db-create-*; do
    [ -f "$req" ] || continue
    case "$req" in *.done|*.failed|*.tmp) continue ;; esac
    handle "$req"
    rm -f -- "$req"
  done
  sleep 1
done
