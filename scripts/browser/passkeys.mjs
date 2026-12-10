// Browser test of passkeys with a virtual authenticator: add one (asking for the password), sign in with it, see it in
// the list, remove it, an administrator removing a person's passkeys, a suspended person being refused, and the page
// saying why when the browser or the address can't use passkeys.
//
// Passkeys need a secure page and a web address that is a name. Chromium treats any name ending in .localhost as
// secure, so the test maps one to the machine running Dapper:
//   HOST_IP=<dapper's ip> PORT=8080 \
//   CHROMIUM_ARGS="--host-resolver-rules=MAP dapper.localhost $HOST_IP" ...
// Dapper's web address (Email page) must be http://dapper.localhost:8080. People: ADMIN_USER (an administrator) and
// PERSON_USER (an ordinary person), with their passwords.
//   BASE=http://dapper.localhost:8080 ADMIN_USER=alice ADMIN_PASSWORD=... PERSON_USER=pat PERSON_PASSWORD=... node passkeys.mjs
import { BASE, ok, start, scanThemes, signIn, noHorizontalScroll } from "./helpers.mjs";

const env = (k) => { if (!process.env[k]) { console.error("set " + k); process.exit(2); } return process.env[k]; };
const ADMIN = [env("ADMIN_USER"), env("ADMIN_PASSWORD")], PERSON = [env("PERSON_USER"), env("PERSON_PASSWORD")];

/** A browser with a virtual authenticator that remembers passkeys and always confirms the person is present and verified. */
async function browser() {
  const b = await start();
  const cdp = await b.ctx.newCDPSession(b.page);
  await cdp.send("WebAuthn.enable");
  const { authenticatorId } = await cdp.send("WebAuthn.addVirtualAuthenticator", { options: {
    protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });
  b.credentials = async () => (await cdp.send("WebAuthn.getCredentials", { authenticatorId })).credentials;
  b.setVerified = (v) => cdp.send("WebAuthn.setUserVerified", { authenticatorId, isUserVerified: v });
  b.clear = () => cdp.send("WebAuthn.clearCredentials", { authenticatorId });
  b.presence = (on) => cdp.send("WebAuthn.setAutomaticPresenceSimulation", { authenticatorId, enabled: on });
  // The virtual device answers the browser's autofill request at once, where a real browser waits for the person to
  // pick. So that a test decides when a passkey is used, the device is off while the sign-in page loads.
  b.toSignIn = async () => {
    await b.presence(false);
    await b.page.getByRole("button", { name: "Sign out" }).click();
    await b.page.getByRole("button", { name: "Sign in with a passkey" }).waitFor();
    await b.page.waitForTimeout(300);
    await b.presence(true);
  };
  return b;
}

const real = (errs) => errs.filter((e) => !/status of (400|401|403|409)/.test(e));
const a = await browser();
const p = a.page;
try {
  // ---- a person adds a passkey ----
  await p.goto(BASE + "/");
  await p.getByRole("button", { name: "Sign in with a passkey" }).waitFor();
  ok("the sign-in page offers a passkey", await p.getByRole("button", { name: "Sign in with a passkey" }).isEnabled());
  ok("the username box is ready for autofill", (await p.getByLabel("Username or email").getAttribute("autocomplete")) === "username webauthn");
  await scanThemes(p, "sign-in page with passkeys");
  await signIn(p, ...PERSON);
  await p.getByRole("link", { name: "My account" }).click();
  const panel = p.locator("#passkeys");
  await panel.waitFor();
  ok("no passkey yet", await panel.getByText("You haven't added a passkey yet.").isVisible());
  await panel.getByLabel("Name it, so you can tell them apart").fill("Work laptop");
  ok("adding needs the password", await panel.getByRole("button", { name: "Add a passkey" }).isDisabled());
  await panel.getByLabel("Your password, to confirm it is you").fill("not the password");
  await panel.getByRole("button", { name: "Add a passkey" }).click();
  await panel.getByText("That password isn't right.").waitFor();
  ok("a wrong password is refused in plain words", (await a.credentials()).length === 0);
  await panel.getByLabel("Your password, to confirm it is you").fill(PERSON[1]);
  await panel.getByRole("button", { name: "Add a passkey" }).click();
  await panel.getByText("The passkey was added.").waitFor();
  ok("the passkey is listed with its name", await panel.getByText("Work laptop").isVisible());
  ok("it says it hasn't been used yet", await panel.getByText(/Not used yet/).isVisible());
  ok("the device holds one passkey", (await a.credentials()).length === 1);
  ok("it holds a discoverable credential tied to the web address", (await a.credentials())[0].isResidentCredential && (await a.credentials())[0].rpId === "dapper.localhost");
  await scanThemes(p, "my account (passkeys)");

  // ---- signing in with it ----
  await a.toSignIn();
  await p.getByRole("button", { name: "Sign in with a passkey" }).waitFor();
  await p.getByRole("button", { name: "Sign in with a passkey" }).click();
  await p.getByRole("button", { name: "Sign out" }).waitFor();
  ok("the passkey signs in without a password", true);
  await p.getByRole("link", { name: "My account" }).click();
  await p.locator("#passkeys").getByText(/Last used/).waitFor();
  ok("the list now shows when it was last used", true);
  const me = await p.evaluate(async () => (await fetch("/api/me")).json());
  ok("the session is the person's own", me.dn.startsWith("uid=" + PERSON[0] + ","), me);
  const mine = await p.evaluate(async () => (await fetch("/api/me/passkeys")).json());
  ok("the stored passkey has a counter and no secret", mine.passkeys.length === 1 && !JSON.stringify(mine).includes("publicKey"), mine);

  // ---- removing it ----
  await p.locator("#passkeys").getByRole("button", { name: "Remove Work laptop" }).click();
  await p.getByRole("dialog", { name: "Remove this passkey?" }).getByRole("button", { name: "Cancel" }).click();
  ok("cancelling keeps it", await p.locator("#passkeys").getByText("Work laptop").isVisible());
  await p.locator("#passkeys").getByRole("button", { name: "Remove Work laptop" }).click();
  await p.getByRole("dialog", { name: "Remove this passkey?" }).getByRole("button", { name: "Remove", exact: true }).click();
  await p.locator("#passkeys").getByText("You haven't added a passkey yet.").waitFor();
  ok("removing it empties the list", true);
  await a.toSignIn();
  await p.getByRole("button", { name: "Sign in with a passkey" }).click();
  await p.getByText(/That passkey couldn't be used to sign in/).waitFor();
  ok("a removed passkey no longer signs in, and says so plainly", true);
  ok("the password form is still there", await p.getByLabel("Password").isVisible());
  await signIn(p, ...PERSON);
  ok("the password still works", true);

  // ---- an administrator removes everything (a lost device), and a suspended person is refused ----
  await p.getByRole("link", { name: "My account" }).click();
  const pc = p.locator("#passkeys");
  await pc.getByLabel("Name it, so you can tell them apart").fill("Phone");
  await pc.getByLabel("Your password, to confirm it is you").fill(PERSON[1]);
  await pc.getByRole("button", { name: "Add a passkey" }).click();
  await pc.getByText("The passkey was added.").waitFor();
  await a.toSignIn();

  const admin = await start();
  const ap = admin.page;
  await ap.goto(BASE + "/");
  await signIn(ap, ...ADMIN);
  await ap.getByRole("link", { name: "People" }).click();
  await ap.getByRole("link", { name: new RegExp(PERSON[0], "i") }).first().click();
  const pp = ap.locator("#person-passkeys");
  await pp.waitFor();
  ok("the person's page says how many passkeys they have", await pp.getByText("1 passkey.").isVisible());
  await scanThemes(ap, "person page (passkeys)");
  await ap.getByRole("button", { name: "Suspend account" }).click();
  await ap.getByRole("button", { name: "Restore account" }).waitFor();

  await p.getByRole("button", { name: "Sign in with a passkey" }).click();
  await p.getByText(/That passkey couldn't be used to sign in/).waitFor();
  ok("a suspended person's passkey is refused", true);

  await ap.getByRole("button", { name: "Restore account" }).click();
  await ap.getByRole("button", { name: "Suspend account" }).waitFor();
  await p.getByRole("button", { name: "Sign in with a passkey" }).click();
  await p.getByRole("button", { name: "Sign out" }).waitFor();
  ok("after restoring them it works again", true);
  const adminCall = await p.evaluate(async () => (await fetch("/api/admin/users")).status);
  ok("and a passkey session can't use administrator calls it shouldn't", adminCall === 403, adminCall);
  await a.toSignIn();

  await pp.getByRole("button", { name: "Remove all passkeys…" }).click();
  await ap.getByRole("dialog", { name: "Remove all passkeys?" }).getByRole("button", { name: "Remove all" }).click();
  await pp.getByText("No passkeys.").waitFor();
  ok("an administrator can remove all of a person's passkeys", true);
  await p.getByRole("button", { name: "Sign in with a passkey" }).click();
  await p.getByText(/That passkey couldn't be used to sign in/).waitFor();
  ok("the removed passkeys no longer sign in", true);
  await admin.browser.close();

  // ---- an administrator signs in with a passkey and keeps their access ----
  await a.clear(); // the device forgets the earlier passkeys, so only the administrator's is offered below
  await p.getByLabel("Username or email").fill(ADMIN[0]);
  await p.getByLabel("Password").fill(ADMIN[1]);
  await p.getByRole("button", { name: "Sign in", exact: true }).click();
  await p.getByRole("button", { name: "Sign out" }).waitFor();
  await p.getByRole("link", { name: "My account" }).click();
  const ac = p.locator("#passkeys");
  await ac.getByLabel("Your password, to confirm it is you").fill(ADMIN[1]);
  await ac.getByRole("button", { name: "Add a passkey" }).click();
  await ac.getByText("The passkey was added.").waitFor();
  ok("a blank name gets a plain default", await ac.getByText("My passkey").isVisible());
  await p.setViewportSize({ width: 375, height: 800 });
  ok("my account with passkeys fits a phone", await noHorizontalScroll(p));
  await a.toSignIn();
  ok("the sign-in page with the passkey button fits a phone", await noHorizontalScroll(p));
  await p.getByRole("button", { name: "Sign in with a passkey" }).click();
  await p.getByRole("button", { name: "Sign out" }).waitFor();
  ok("an administrator's passkey opens an administrator session", await p.getByRole("link", { name: "People" }).isVisible());
  const srv = await p.evaluate(async () => (await fetch("/api/me")).json());
  ok("including server administrator", srv.isAdmin === true && srv.serverAdmin === true, srv);
  const users = await p.evaluate(async () => (await fetch("/api/admin/users")).status);
  ok("and it can use administrator calls", users === 200, users);
  // Autofill: with the device answering the browser's offer, opening the sign-in page is enough.
  await p.getByRole("button", { name: "Sign out" }).click();
  await p.getByLabel("Username or email").waitFor();
  await p.getByRole("button", { name: "Sign out" }).waitFor({ timeout: 15000 });
  ok("the browser's autofill offer signs in when the person picks the passkey", true);
  await a.toSignIn();

  // ---- a device that won't confirm the person is refused ----
  await a.setVerified(false);
  await p.getByRole("button", { name: "Sign in with a passkey" }).click();
  await p.getByText(/No passkey was used|That passkey couldn't be used/).waitFor();
  ok("a device that doesn't verify the person can't sign in", await p.getByRole("button", { name: "Sign out" }).count() === 0);
  await a.setVerified(true);

  // ---- an address passkeys can't be used at says why, and the password still works ----
  const ip = new URL(BASE).host; // replaced below by the plain address when HOST_IP is given
  if (process.env.HOST_IP) {
    const other = await start();
    await other.page.goto(`http://${process.env.HOST_IP}:${process.env.PORT || 8080}/`);
    await other.page.getByRole("button", { name: "Sign in with a passkey" }).waitFor();
    ok("an insecure address explains itself", await other.page.getByText(/only work on a secure page/).isVisible());
    ok("the passkey button is off there", await other.page.getByRole("button", { name: "Sign in with a passkey" }).isDisabled());
    await signIn(other.page, ...PERSON);
    ok("and the password still signs in there", true);
    await other.browser.close();
  }
  ok("no unexpected console errors", real(a.consoleErrors).length === 0, real(a.consoleErrors));
} catch (e) {
  ok("the test ran to the end: " + String(e.message).split("\n").slice(0, 6).join(" | "), false);
  console.log("page text at the failure:", (await p.locator("body").innerText().catch(() => "?")).replace(/\n+/g, " | ").slice(0, 400));
}
finally { await a.finish(); }
