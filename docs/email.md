# Email

Dapper can send email through a mail server you already have (your own, or a service such as your provider's SMTP
relay). It sends mail only for things people ask for or need to know, starting with password reset links.

Set it up under **Email** in the top bar (administrators only).

| Setting | What to enter |
|---|---|
| Mail server and port | Your provider's SMTP address, for example `smtp.example.org` and `587`. |
| Connection | **STARTTLS** (port 587) or **TLS from the start** (port 465). *No encryption* is accepted only for a mail server on the same machine. |
| Username and password | Leave empty if the server needs none. The password is stored in Dapper's data volume and never shown again; leaving the box empty keeps it, unless you change the server, port or username. |
| Send from | The address the mail comes from. Some providers only allow addresses they host. |
| Dapper's web address | What people type in a browser, such as `https://dapper.example.org`. Links in emails are built from it, never from the incoming request. |

Use **Send test message** before turning email on. It tries what is on the page, even if unsaved, and says what is
wrong in plain words (can't reach the server, wrong password, certificate not trusted, address refused).

If your mail server uses a certificate your computer does not trust, fix the certificate; the "accept a certificate that
isn't trusted" box is there for emergencies only.

Changes are recorded on the Activity page (settings saved, test messages sent or failed). Passwords are never recorded.

## Making sure the mail arrives

Mail from a small server often lands in spam, however correct Dapper is. What helps, in order of effect:

- **Send from an address on a domain you control, through that domain's own mail server,** and publish **SPF, DKIM and DMARC** for the domain. DKIM in particular: without a signature, big providers are quick to distrust a message with a link in it. Most hosting panels have a switch for it (often called "Email Deliverability").
- **Allow the sender** where you receive the mail: in Google Workspace, add the sending domain to the allowlist under Apps > Google Workspace > Gmail > Spam, phishing and malware. Marking one message "Not spam" also helps for a while.
- **Use the real web address.** Dapper greets the mail server with the host name from "Dapper's web address" (not "localhost"), and names that host in each message.
- **Choose a clear sender name.** The name you enter under "Sender name" appears in the From line, the subject ("Reset your <name> password") and the signature.

If a message never shows up, the Activity page says whether Dapper handed it to your mail server (`link sent`) or not. After that, the mail server's own log and the receiving provider's message trace are the places to look.

## Forgotten passwords

Once email is on, the sign-in page shows **Forgot your password?**. The person enters their username or email address
and Dapper emails a link to the address stored in their directory entry. The link:

- works once and expires after an hour (a newer request replaces it, and restarting Dapper cancels outstanding links);
- opens a page where they choose a new password, which has to follow the password rules;
- ends every session that account had, anywhere.

Dapper answers the same way whether or not the name exists or has an email address, so the page can't be used to find
out who has an account. People without an email address, and suspended people, can't use it: an administrator resets
those passwords from the People page, as before. Requests are limited per account and per address.

After any password change (a reset by link, someone changing their own password, or an administrator resetting it)
the person gets a "Your password was changed" email, so a change they didn't make is noticed. It never contains the
password.

## Welcome emails

When you add a person who has an email address, the **New person** page offers "Email them a welcome message with a link
to choose their own password" (on by default once email is set up). The message gives their username, Dapper's web
address and a one-time link, valid for 7 days, where they choose their own password. No password is ever sent by email.

If the message can't be sent (email is off, the person has no address, or the mail server refuses it), the account is
still created and the page says why, so you can pass on the temporary password as before. A link that never reached the
person is cancelled straight away.

## Password expiry reminders

If your directory's password rules include a maximum age (turn them on from the **Server** page), passwords expire.
Dapper then emails people who have an address **14, 7 and 1 days before** theirs expires: one message per reminder
point, never repeated for the same expiry, and a person first noticed with 5 days left gets one message, not three.
Dapper checks a minute after it starts and then every six hours, and remembers what it has sent in its data volume
(`reminders.json`), so a restart doesn't repeat anything. Changing the password starts a fresh cycle.

Nothing is sent to suspended or locked people, to people without an email address, or for a password that has already
expired (those people can use "Forgot your password?"). Turn the whole thing off with "Remind people by email before
their password expires" on the Email page. **Check now** on that page runs a check immediately and says how many
messages it sent, which is the easy way to test it.

## Changing what the emails say

Under **Email, Email wording** you can change the words of the four messages Dapper sends: the password reset link, the
password-changed notice, the welcome message and the expiry reminder. Each directory has its own wording and its own
sender name, so a server with several directories can speak to each group of people in its own voice. Only server
administrators can change it; with more than one directory, choose which one at the top of the panel.

- The text is plain text. Parts in curly braces, such as `{link}`, `{username}`, `{site}` or `{greeting}`, are filled in
  when the message is sent. Click a value under the message to put it at the cursor; **What each value means** lists them
  all. Each message can use only the values that make sense for it, and anything else is refused with the allowed list.
- A message that can't work without a link (the reset link and the welcome message) must contain `{link}`. Nothing can
  put a password in an email, and the link is always built from Dapper's own web address.
- **Preview** shows the message with made-up values. **Send me a test** sends it, marked `[Test]`, with made-up values
  and a link that goes nowhere, to your own address in the directory you are signed in to.
- **Restore default** puts back the built-in wording; saving a message that equals the built-in one stores nothing, so
  later improvements to the built-in wording still reach everyone who hasn't changed it.
- A name left empty uses the **Sender name** set above for the server. Values coming from the directory (a first name or
  a username) are cut to one line, so they can't add headers or other lines to a message.

If a saved message can ever no longer be used (for example after a downgrade), Dapper sends the built-in wording instead
of a message nobody can act on. Saves are recorded on the Activity page (`mail.templates`, `mail.templates.test`).
