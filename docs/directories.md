# Several directories on one server

A directory server that Dapper runs can hold more than one directory (for example `dc=example,dc=org` and
`dc=example,dc=com`). Each one has its own people, groups, directory manager, service account and settings, and people
choose theirs on the sign-in page. A server you run yourself is still one directory per Dapper.

## Two kinds of administrator

| | Can do |
|---|---|
| **Directory administrator** | Manage the people, groups, service accounts and settings of the directory they sign in to, and nothing in any other directory. |
| **Server administrator** | Everything a directory administrator can, plus add, import and remove directories, and use the Server, Email, Migrate and backup pages, the certificate settings, and the server address and sign-in timeouts that every directory shares. |

A server administrator is a member of one **designated group** in one directory, and is also an administrator of that
directory. Out of the box the designated group is the **first directory's administrators group**, so a one-directory
install has only the one kind of administrator, as before, and the person who ran setup is both.

To change it, a server administrator opens **Directories, Server administrators**, picks a directory and a group in it,
and saves. Dapper checks that the group exists and that you are in it (so you can't lock yourself out). Everyone else's
server access ends until they sign in again, and then only members of the new group have it. A server administrator signs
in to the directory the group is in, so that is where the server pages are reached.

The server pages and calls refuse directory administrators in the browser and in the API.

## The sign-in page and the directory list

With two or more directories the sign-in and forgot-password pages list the directories by name, so people can choose
theirs. The list is public: anyone who can open the page can read it (names only, never domains or counts). That suits
one organisation with several domains. If the directories belong to different organisations, a server administrator can
turn the list off under **Directories, Sign-in page**. People then type the name of their directory instead. They can
use its name as shown on the Directories page, its id, or its base name (`dc=example,dc=org`), in any letter case. The
server answers a wrong name exactly as it answers a wrong password, the typed name is not remembered on the device, and
the public endpoint says only that a name is needed. With one directory nothing is shown either way. Tell people the
name of their directory when you hide the list. Note that a wrong name is still answered a little faster than a wrong
password, as before, so the list is kept private from casual visitors, not from someone who measures response times.

## What belongs to which directory

- **Activity.** Every record carries its directory. An administrator sees only their own directory's records (and the
  download follows the same rule). A server administrator sees everything, and can filter by directory or by the server's
  own events (adding or removing a directory, backups, email, certificates, the server configuration, migration). Records
  made before 3.0 belong to the first directory, which is the only one that existed.
- **Service accounts** are created in the directory you are signed in to, under that directory's `ou=services`. Letting
  service accounts read the directory adds a clause to that directory's database only.
- **The Server page** (features such as memberOf and password rules, indexes, access rules, certificates) works on one
  directory's database. A server administrator picks which under **Directory to configure**; every preview begins with
  the directory it will change, and no other directory is touched.
- **Password reset links and expiry reminders** follow the account: a link finds the directory its account is in, and
  reminders run, and are recorded, per directory.

## Adding a directory

**Directories, Add a directory** works only on a server Dapper runs, and needs the server settings unlocked on the Server
page (the same login as for features and certificates). Dapper shows what it will do, then creates the database in a data
folder of its own, a directory manager with a generated password (shown once), the containers, the first administrator
and the chosen features.

## Importing a domain from another server

**Directories, Import from another server** reads an existing directory with its manager's name and password (used for the
check and the copy only, never stored), shows what it found, works out where people, groups and administrators live for
you to confirm, copies everything, and checks every entry. The directory is added to Dapper only if the check passes. The
copy can be run again to catch up before you switch over, and nothing is ever deleted on either side.

## Removing a directory

Removing deletes everything in the directory after you type its name, and refuses the directory you are signed in to and
the last one. The empty database stays on the server (deleting a database from a running OpenLDAP 2.6 crashed the server
in testing, so Dapper never does it); adding the same domain later reuses it. The old directory manager password is
changed when a directory is removed.

## Backups and restore

The server's backup holds the configuration and every directory, one file of data per directory. **Server, Backups**
lists what each backup holds. **Back up** can be the whole server or just one directory; a one-directory backup is
named for the directory, is kept and pruned on its own, and restores only that directory. The three restore commands
the page shows gain the directory's base name when you choose to bring back one directory, and every other directory is
left exactly as it is. Backups made before 3.0 restore as they always did. Details and a test plan are in
[testing-backups.md](testing-backups.md).

## Exporting a directory

**Server, Backups, Export a directory** has two ways to take a directory out.

- **As a file.** Choose **Only** that directory under **Back up**, press **Back up now**, unlock the server settings, and
  use **Export as LDIF** on the new row. The file holds the directory's entries and password hashes as of that backup
  (the directory itself is not changed), is streamed out of the backup so a large directory is never held in memory, and
  is recorded on the Activity page. It needs the same unlock as downloading a backup, because it holds every password
  hash: keep it private and delete it when you are done. To load it into an empty database, create the database with the
  same base name and run `slapadd -b <base name> -l <file>` with the server stopped. The result is identical to the
  original, entry for entry.
- **To another Dapper server.** The panel shows the three values to type into the other server's **Directories, Import
  from another server** page: the address (`ldaps://<this server>:<port>`), the manager account (`cn=admin,<base name>`)
  and the base name. The password is the directory manager's, shown once when the directory was created. The import only
  reads from this server, can be repeated to catch up before you switch over, and verifies every entry.
