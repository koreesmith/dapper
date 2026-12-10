# Importing a domain from another server

A directory server that Dapper runs can hold several directories ([directories.md](directories.md)). **Directories,
Import from another server** adds an existing domain from any other LDAP server as a new one, with its people, groups
and passwords. The other server is only **read**, never changed, and can keep running while you test.

This is different from [migrating](migrating.md), which replaces the server Dapper manages with a new one. An import
adds a directory **next to** the ones the server already holds.

## Before you start

- A Dapper-run server, and you are a **server administrator** with the server settings unlocked (Server page).
- The other server's address and its **directory manager** (the root account, for example `cn=admin,dc=old,dc=lan`) and
  password. Dapper needs the manager to read password hashes. It uses them for the check and the copy and never saves
  them.
- Dapper's server must be able to reach the other one (ports 389 or 636), and trust its certificate or you tick the
  option to skip the check.
- The domain's name must not already be on this server.

## Steps

1. **Check.** Enter the address and manager. If the server holds several domains you choose one. Dapper reads it and
   shows what it found: how many entries, where people, groups and units live, which group looks like the
   administrators, the Linux account settings in use, and anything the new server can't hold (schema it doesn't know).
2. **Confirm the layout** Dapper worked out, choose who the first administrator is, and approve.
3. **Copy.** Dapper creates the database, copies every entry, then reads the new directory back and compares it with
   the original, entry by entry. Only if they match is the directory added to Dapper's sign-in. The page shows the
   progress and the result: added, already the same, left out, and any that differ.
4. **Copy again** as often as you like: it adds and updates only what changed, so you can catch up right before the
   switch.
5. **Save the manager password** shown at the end. If you asked to keep the old manager account, its password is the
   old one and nothing new is shown.

People sign in to the new directory with the passwords they had. If the other server stored passwords in a scheme this
server can't verify, the check lists them before anything is copied.

## Cutover checklist

When the copy is verified, the page ends with a generated checklist for moving your machines and applications over:
run the copy once more and stop changes on the old server, point machines at the new address, trust the new
certificate, update `sssd.conf` or `ldap.conf` (the directory name is unchanged, so every name and Linux account
setting stays valid), decide what happens to applications that used the old manager, review the access rules, test
one person per kind of machine, and keep the old server switched off or read-only for a few days. Because an import
changes nothing on the old server, going back is just pointing machines at it again.

## What is not copied

The old server's access rules, overlays, indexes and database settings are not copied, only the entries. Review them
under **Server, Directory to configure**. Entries that use schema the new server doesn't have are listed and can be
left out, or you can add the schema first.

## How it is tested

`scripts/e2e-import.sh` (`make e2e-import`, needs only docker) starts two real OpenLDAP servers, imports a domain with
its own layout into a server that already holds another directory, and checks that the copy is identical, old
passwords still sign in, the first directory and the old server are exactly as they were, a repeat copy only brings
the changes, and the checklist is produced.
