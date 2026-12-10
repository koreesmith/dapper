# Passkeys

A passkey lets people sign in with a fingerprint, their face, a screen lock or a security key instead of typing a
password. Their password keeps working, and nothing about the directory changes: passkeys are kept by Dapper, not
stored in LDAP.

## Turning it on

Passkeys are on as soon as Dapper knows its own web address:

1. Open **Email** and set **Dapper's web address** to the address people type, such as `https://dapper.example.org`.
   (Email itself does not have to be turned on.)
2. That's it. The sign-in page now offers **Sign in with a passkey**, and **My account** has a **Passkeys** section.

Requirements, in plain words:

- The address has to be **a name, not a number** (`dapper.example.org`, not `192.0.2.5`), and the page has to be
  **secure** (https). Browsers refuse passkeys on plain http pages, except on `localhost`.
- People have to open Dapper at **that same address**. A passkey belongs to the address it was made at. At any other
  address the sign-in page says so and offers the password form instead.
- The directory has to give every person an id that never changes (`entryUUID`). OpenLDAP, including the server Dapper
  runs, does. If yours doesn't, **My account** says passkeys can't be used.
- The address comes only from this setting, never from what a request claims, so another address can't be used to
  register or use a passkey.

## What people do

- **Add one:** My account, Passkeys. Give it a name (such as "Work laptop"), type your password to confirm it is you,
  then use your fingerprint, face or screen lock when the device asks. Up to ten per person.
- **Sign in:** on the sign-in page choose **Sign in with a passkey**, or pick the passkey your browser offers in the
  username box. Choose the directory first if the page asks for one.
- **Remove one:** My account, Passkeys, Remove. The list shows when each was added and last used.

Passkeys have to check that it is you (fingerprint, face, PIN or screen lock). A device that can't is refused.

## What administrators do

- A person's page shows how many passkeys they have. **Remove all passkeys** is for a lost or stolen device. It does not
  change their password; to lock someone out entirely, suspend them. Resetting a password does not remove passkeys.
- A **suspended or locked** person can't sign in with a passkey, the same as with a password.
- A passkey session is an ordinary Dapper session: the same timeouts, the same administrator and server administrator
  roles, the same Activity record (a passkey sign-in is marked "via passkey").

## How it is kept safe

- The server side uses a maintained WebAuthn library. Dapper stores each passkey's public half, its name, when it was made
  and last used, and a counter. There is no secret to steal.
- Each sign-in or registration challenge is single use, lasts five minutes and is tied to the browser that asked. Adding
  a passkey is also tied to the signed-in session that asked for it.
- Adding a passkey asks for the password again, and wrong guesses count against the same limit as changing the password.
- If a passkey's counter goes backwards (a sign it may have been copied) the sign-in is refused and recorded on the
  Activity page; remove that passkey and add a new one. Passkeys that never count (many phones and laptops) are fine.
- The file is `passkeys.json` in Dapper's data directory (mode 0600, written atomically). Back it up with the data volume
  (`settings.yaml` is there too). Removing a directory removes its passkeys.
- Passkeys belong to a person by the directory's own id for them, so renaming or moving someone (including suspending and
  restoring them) keeps their passkeys, and a new person given an old name does not inherit any.

## If something doesn't work

| What people see | Why |
|---|---|
| "An administrator needs to set Dapper's web address" | The Email page's web address is empty. |
| "Passkeys need Dapper to be reached by a name" | The web address is a number. Use a name. |
| "Passkeys only work on a secure page" | The page is plain http. Put Dapper behind https. |
| "Passkeys are tied to https://…" | They opened Dapper at a different address from the one in settings. |
| "That passkey couldn't be used to sign in" | It was removed, the person is suspended or locked, the check on the device failed, or the address differs. The Activity page has the exact reason for administrators. |

## How it is tested

Go tests drive the real library with a software authenticator (registration, sign-in, replay, wrong address, expired and
borrowed challenges, copied passkeys, suspended people, removed passkeys, two directories, who may call what).
`scripts/browser/passkeys.mjs` runs a real browser with a virtual authenticator against a real directory: adding with a
password check, signing in, last-used time, removing, an administrator removing all, a suspended person refused, an
administrator keeping their roles, autofill, an insecure address explaining itself, phone width and the three themes.
