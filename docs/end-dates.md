# End dates

An account can have a last day, and so can a person's place in a group. Contractors, interns, students and temporary
access are the usual cases. On the day after, Dapper does the tidying so nobody has to remember.

## What happens

- **Account end date.** The day after it, Dapper **suspends** the account the way the directory is set to suspend people:
  moved to the suspended container, or locked in place by the password rules. Anyone signed in is signed out. Nothing is
  deleted, and the person can be restored from their page like anyone else suspended.
- **Membership end date.** The day after it, Dapper **removes the person from that group**. Nothing else changes.
- **Never the last administrator.** An account or membership that would leave the directory with nobody able to
  administer it is skipped, and the check says so on the Email page (Activity counts it).
- **Restoring** someone whose end date has passed also clears the old date. Otherwise the next check would suspend them
  again, and Linux machines would still refuse them. A date still in the future is kept.

Days are counted in **UTC**. An account that ends on the 15th works until 23:59 UTC that day and is suspended by the
first check after midnight UTC.

## Setting dates

- **A person:** their page, **Account end date**. Not available for your own account.
- **A new person:** **Account ends on** on the New person form.
- **A membership:** the group page, **Membership ends on** before choosing the person, or **Set end date** beside an
  existing member. A person's page has the same for **Add to group**, and shows each membership's date.
- **Several people:** select them on the People page and choose **Set end date**, or **Add to group** with a date. An
  empty date removes it.
- **A CSV import:** an optional **end date** column (`2027-01-31`). A date that has passed makes that row an error.

A date has to be today or later, and not more than 50 years away.

## The check

Dapper checks every directory every six hours (first check two minutes after it starts), so a restart never loses a
date: dates live in the directory, not in Dapper. **Email, Account end dates** shows the last check, lists what is
coming up and has **Check now**. Every suspension and removal is recorded on **Activity**, by "Scheduled end date check".

### Reminders

Both are off until you turn them on under **Email, Account end dates**, and need email set up:

- **Email people 7 days before their account ends.** One message each; the wording can be changed under **Email
  wording** ("Account ending reminder").
- **Email the administrators** a list of what ends in the next 7 days (accounts and memberships), once for each item
  ("Ending soon, for administrators").

Memory of what has been sent is kept in `end-reminders.json` in the data directory, so a restart does not repeat a
reminder.

## Where the dates are kept

In LDAP, so they travel with backups, restores and a directory import:

- An account's date is the standard Linux **`shadowExpire`** attribute (days since 1 January 1970, the first day the
  account is no longer valid), on the person's entry. The `shadowAccount` class is added to the entry when needed. Linux
  machines that read it (through sssd or nslcd) will also refuse the account from that day.
- A membership's date is a value on the **group**, `dapperMemberEnd`, written `2027-01-31 ann` (the day, a space, the
  username). It comes from a small schema, **`dapper`**, which the Dapper-run server loads from version 3.0.0. A server
  created before that can add it from **Server, Schemas, Add member end date support** (adding a schema is permanent,
  but it only adds new names). Account end dates work without it.
- Importing a directory into a server that doesn't have the `dapper` schema shows the groups with member end dates as
  unsupported, the same way as any other unknown attribute, and you can add the schema first.

## Limits

- A group kept as a list of usernames (a Linux `posixGroup`) works the same way: the username is what is stored.
- The check never deletes anything. Accounts stay suspended until someone restores or deletes them.
