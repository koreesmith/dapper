# Upgrading and operating Dapper

## Upgrading

```sh
git pull                      # or pull the new image
docker compose up -d --build  # keeps your settings: they live in the dapper-data volume
```

or, with the published image, `docker pull ghcr.io/koreesmith/dapper:<version>` and restart the container with the
same `/data` volume. Your settings (`settings.yaml`, `policy.yaml`) are read by the new version as they are. Check
the version in the page footer, or with `dapper -version`.

Before upgrading, copy the data volume somewhere safe (it holds your settings, including the service account's
password, and saved server-configuration backups):

```sh
docker run --rm -v dapper-data:/data -v "$PWD":/backup alpine tar czf /backup/dapper-data.tgz -C /data .
```

Release notes are in [CHANGELOG.md](../CHANGELOG.md). Anything that needs your attention when upgrading is called
out there.

## From 1.0.0 to 2.0.0

Nothing needs to change. A 1.0.0 install keeps working with the same `docker-compose.yml`, the same data volume
and the same settings.

- **Back up the data volume first**, as above.
- **Settings file:** optional keys may appear in `settings.yaml` after you use the new features: `ldap.caFile` (the
  certificate Dapper trusts), `ldap.publicHost` (the name of a Dapper-run server) and, during a migration,
  `previousLDAP` (the old server's connection, **including its saved password**, kept so the switch can be rolled
  back; **Finish the migration** removes it). Nothing is added if you don't use them, and 1.0.0 ignores them if you
  ever go back.
- **New pages:** Service accounts (always shown), and Migrate (shown while Dapper manages a server it doesn't run, or
  while a migration is unfinished).
- **Running your own server?** You can ignore everything about the Dapper-run server. The new **Trusted
  certificate** section on the Settings page is useful if your server uses its own certificate, because it lets you
  turn "skip certificate checks" off.
- **Want Dapper to run a directory server?** That is a separate setup (a new server, not a conversion of yours);
  see [dapper-server.md](dapper-server.md). Moving an existing directory into it is not part of 2.0.0.
- **Behaviour changes you may notice:** people with a picture show it on the People page; an ended session sends you
  to the sign-in screen; searching for text that mixes letters and digits no longer matches phone numbers; the refint
  overlay writes one attribute name per value (older servers accept both).
- **The Dapper-run server image** upgrades separately; see "Upgrading the server image" in
  [dapper-server.md](dapper-server.md).

### The footer shows the wrong version, or "Dapper dev"

The footer shows the release you checked out: the version is read from the `VERSION` file in the repository when the
image is built, so `docker compose up -d --build` is all it takes. If you see "dev", the image was built from an older
checkout (before 2.1.0 the version came from `DAPPER_VERSION`), so update the checkout and build again. A
`DAPPER_VERSION` line left in your `.env` from earlier versions is no longer used and can be deleted. Images pulled from `ghcr.io/koreesmith/dapper:<version>` already carry their version.

## From 2.x to 3.0.0

Back up the data volume first (above). Nothing has to be done by hand, but know what changes:

- **Settings.** `settings.yaml` now holds a list of directories. A 2.x file is read as one directory, and rewritten in
  the new shape the first time Dapper saves settings. The file as it was is kept next to it as `settings.yaml.2x`, byte
  for byte. To go back to 2.x, stop Dapper, put that copy back as `settings.yaml`, and start the old version. Anything
  you changed after upgrading (a second directory, passkeys, end dates, email wording) is not in the old file, and 2.x
  ignores it.
- **Everyone is signed out once.** Sessions are kept in memory, so the restart ends them. Nothing else about sign-in
  changes with one directory: there is no directory picker and no new questions.
- **Administrators.** The members of your administrators group are the directory's administrators, and are also the
  **server administrators** (the first directory's administrators group is the designated group). Nothing changes for a
  one-directory install. If you add directories later, you can choose a different group under **Directories, Server
  administrators**.
- **The Dapper-run server image upgrades separately.** To add a second directory, or to back up one directory, the
  server needs the new helper scripts, and the schema that gives group members end dates. Rebuild and recreate only the
  server: `docker compose -f docker-compose.yml -f docker-compose.server.yml up -d --build openldap`. An existing
  server without the schema can add it from **Server, Schemas** instead; account end dates work without it. Backups made
  before 3.0.0 restore as they always did.
- **A server you run yourself** stays one directory per Dapper. The multi-directory pages do not appear.
- **New things that are off until you set them up:** passkeys (they need Dapper's web address, on https, under
  **Email**; see [passkeys.md](passkeys.md)), editable email wording, end dates and their reminders
  ([end-dates.md](end-dates.md)), and importing a domain from another server ([importing.md](importing.md)).
- **Activity records** made before 3.0.0 belong to the first directory.

This path is tested: `make e2e-directories` sets up a real 2.1.0 install, stops it, starts this version on the same data
volume, and checks the points above before going on to a second directory.

## Things to know when running it

- **One instance.** Sessions are kept in memory, so run a single copy. Restarting Dapper signs everyone out; nothing
  else is lost.
- **Large directories.** The People list loads up to 5,000 accounts per search and filters them in memory; the
  list warns you if your directory is bigger. Searches use paged results, so the server's own search size limit
  (500 by default on OpenLDAP) does not cut results short.
- **Units.** Only the people container and the units inside it are managed. A unit can be renamed or removed only while
  it is empty, because OpenLDAP can't rename a unit that has entries in it. Moving someone changes their name in the
  directory; Dapper updates their group memberships and ends their sessions, but other systems that store the old name
  need updating.
- **Pictures** are stored in `jpegPhoto`, re-encoded as JPEG, and limited to 2 MB (the browser shrinks them first).
  Whether people can change their own is controlled on the Settings page like any other detail.
- **Time.** Session timeouts and password expiry dates depend on the clock; keep the host's time correct.
- **Logs.** `docker compose logs dapper` shows startup, sign-in problems and every administrative action
  (`audit` lines). The same actions appear on the **Activity** page.
- **Recovering access.** If nobody can sign in as an administrator (for example the administrators group was emptied
  in the directory itself), remove the saved settings and run the setup wizard again:
  `docker compose down && docker volume rm dapper_dapper-data && docker compose up -d`, then read the new setup code
  from the log.
- **Rotating the service account's password:** change it in the directory, then enter the new one on the Settings page.
