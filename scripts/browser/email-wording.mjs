// Browser test of the email wording panel on the Email page: edit, refuse a bad template, preview, save, reload,
// restore the default, choose another directory, send a test. Needs a Dapper with mail turned on (a mail server that
// accepts anything on this machine) and, for the directory part, a second directory whose reset wording is customised.
//   BASE=http://<dapper> ADMIN_USER=alice ADMIN_PASSWORD=... OTHER_NAME="Beta Co" node email-wording.mjs
import { BASE, ok, start, scanThemes, signIn } from "./helpers.mjs";

const env = (k) => { if (!process.env[k]) { console.error("set " + k); process.exit(2); } return process.env[k]; };
const { page: p, finish, consoleErrors } = await start();
await p.goto(BASE + "/");
await signIn(p, env("ADMIN_USER"), env("ADMIN_PASSWORD"));
consoleErrors.length = 0;

try {
  await p.getByRole("link", { name: "Email" }).click();
  const panel = p.locator("#email-wording");
  await panel.waitFor();
  await panel.getByRole("heading", { name: "Email wording" }).waitFor();
  const kind = (title) => panel.locator("details.panel", { has: p.locator("summary", { hasText: title }) }).first();
  const reset = kind("Password reset link");
  await reset.locator(":scope > summary").click();
  const subject = reset.locator("input");
  const body = reset.locator("textarea");
  const update = panel.getByRole("button", { name: "Update email wording" });
  const defaultSubject = await subject.inputValue();
  ok("the built-in subject is shown, with its placeholder", defaultSubject.includes("{site}"), defaultSubject);
  ok("nothing to save yet", await update.isDisabled());
  ok("restore default is off while it is the default", await reset.getByRole("button", { name: "Restore default" }).isDisabled());
  await scanThemes(p, "email wording (open)");

  // a template with no link can't be saved, and the reason is plain
  await subject.fill("Reset {username}");
  await body.fill("Hello, no link here.");
  ok("editing turns saving on", await update.isEnabled());
  await update.click();
  await panel.getByText(/has to contain \{link\}/).waitFor();
  ok("a template without {link} is refused in plain words", true);
  await body.fill("{greeting}\n\nGo to {link} {password}");
  await update.click();
  await panel.getByText(/isn't something Dapper can fill in/).waitFor();
  ok("an unknown value is refused and the allowed ones are listed", await panel.getByText(/You can use:/).isVisible());

  // a good one: preview, then save
  await subject.fill("Reset {username} at {site}");
  await body.fill("{greeting}\n\nGo to {link}\n\nThanks, {site}");
  await reset.getByRole("button", { name: "Preview" }).click();
  const prev = reset.getByLabel("Preview of Password reset link");
  await prev.waitFor();
  const text = await prev.innerText();
  ok("the preview fills in made-up values", /Reset alex at /.test(text) && /Hello Alex,/.test(text) && text.includes("EXAMPLE-ONLY-NOT-A-REAL-LINK"), text);
  ok("the preview says the values are made up", /made-up/.test(text));
  await update.click();
  await panel.getByText(/Saved for /).waitFor();
  ok("the wording is saved", true);
  await reset.locator(":scope > summary").getByText("Changed").waitFor();
  ok("a changed message is marked", true);
  await p.reload();
  await p.getByRole("link", { name: "Email" }).click();
  await panel.waitFor();
  await reset.locator(":scope > summary").click();
  ok("it is still there after a reload", (await subject.inputValue()) === "Reset {username} at {site}");

  // a test message goes to the administrator's own address
  await reset.getByRole("button", { name: "Send me a test" }).click();
  await reset.getByText(/A test was sent to /).waitFor();
  ok("a test message is sent to the signed-in administrator", true);

  // restore
  await reset.getByRole("button", { name: "Restore default" }).click();
  ok("restore brings the built-in wording back", (await subject.inputValue()) === defaultSubject);
  await update.click();
  await panel.getByText(/Saved for /).waitFor();
  ok("and saving it stores nothing custom", (await reset.locator(":scope > summary").getByText("Changed").count()) === 0);

  // another directory has its own
  const other = process.env.OTHER_NAME;
  if (other) {
    const sel = panel.locator("select");
    await sel.selectOption({ label: other });
    await panel.getByText(new RegExp(`Name to send as, for ${other}`)).waitFor();
    ok("the other directory's sender name is its own", (await panel.getByLabel(/Name to send as/).inputValue()) !== "");
    ok("the other directory's custom message is marked", (await kind("Password reset link").locator(":scope > summary").getByText("Changed").count()) === 1);
    await sel.selectOption({ index: 0 });
    await panel.getByText(/Name to send as, for (?!.*Beta)/).waitFor();
    ok("the first directory is untouched by it", (await kind("Password reset link").locator(":scope > summary").getByText("Changed").count()) === 0);
  }
  const real = consoleErrors.filter((e) => !/status of 400/.test(e)); // the two refusals above are on purpose
  ok("no console errors", real.length === 0, real);
} catch (e) { ok("the test ran to the end: " + String(e.message).split("\n").slice(0,6).join(" | "), false); } finally { await finish(); }
