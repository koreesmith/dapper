// Browser test of hiding the directory list: a server administrator turns the list off on the Directories page, the
// sign-in and forgot-password pages then ask for the directory name to be typed (and do not name any directory), a
// typed name signs in, and turning the list back on restores the picker. Needs a Dapper with two directories.
//   BASE=http://<dapper> ADMIN_USER=alice ADMIN_PASSWORD=... OTHER_USER=gina OTHER_PASSWORD=... OTHER_NAME=Gamma node directories-typed.mjs
import { BASE, ok, start, scanThemes, signIn } from "./helpers.mjs";

const env = (k) => { if (!process.env[k]) { console.error("set " + k); process.exit(2); } return process.env[k]; };
const OTHER = env("OTHER_NAME");

// turn the list off, as a server administrator
const admin = await start();
const a = admin.page;
await a.goto(BASE + "/");
await signIn(a, env("ADMIN_USER"), env("ADMIN_PASSWORD"));
await a.getByRole("link", { name: "Directories" }).click();
await a.getByText("Sign-in page").first().click();
const box = a.getByLabel("Show the list of directories on the sign-in page");
ok("the list is shown to begin with", await box.isChecked());
await box.uncheck();
await a.getByText("The list is hidden.").waitFor();
ok("turning it off is saved and explained", !(await box.isChecked()));
await a.reload();
await a.getByRole("link", { name: "Directories" }).click();
await a.getByText("Sign-in page").first().click();
ok("it stays off after a reload", !(await a.getByLabel("Show the list of directories on the sign-in page").isChecked()));

// a visitor
{
  const v = await start();
  const p = v.page;
  await p.goto(BASE + "/");
  const field = p.getByLabel("Directory");
  await field.waitFor();
  ok("the sign-in page has a text box, not a list", (await field.evaluate((e) => e.tagName)) === "INPUT");
  ok("no directory is named anywhere on the page", !(await p.content()).includes(OTHER));
  const api = await p.evaluate(async () => (await fetch("/api/directories")).json());
  ok("the public list is empty and says a name is needed", api.directories.length === 0 && api.typed === true, api);
  await scanThemes(p, "sign-in (typed directory)");

  await field.fill("no such directory");
  await p.getByLabel("Username or email").fill(env("OTHER_USER"));
  await p.getByLabel("Password").fill(env("OTHER_PASSWORD"));
  await p.getByRole("button", { name: "Sign in" }).click();
  await p.locator("p.error").waitFor();
  ok("a wrong name is just an incorrect password", (await p.locator("p.error").innerText()).includes("Incorrect username or password"), await p.locator("p.error").innerText());
  await p.reload();
  ok("the typed name is not remembered on this device", (await p.getByLabel("Directory").inputValue()) === "");

  await p.getByLabel("Directory").fill(OTHER.toUpperCase());
  await p.getByLabel("Username or email").fill(env("OTHER_USER"));
  await p.getByLabel("Password").fill(env("OTHER_PASSWORD"));
  await p.getByRole("button", { name: "Sign in" }).click();
  await p.getByRole("link", { name: "People" }).waitFor();
  ok("the right name, in any letter case, signs in to that directory", true);

  const f = await start();
  await f.page.goto(BASE + "/#/forgot");
  await f.page.getByRole("heading", { name: "Forgot your password?" }).waitFor();
  ok("the forgot-password page asks for the name too", (await f.page.getByLabel("Directory").evaluate((e) => e.tagName)) === "INPUT");
  await scanThemes(f.page, "forgot password (typed directory)");
  await f.page.close(); await v.page.close();
}

// turn it back on
await a.getByLabel("Show the list of directories on the sign-in page").check();
await a.waitForTimeout(500);
{
  const v = await start();
  await v.page.goto(BASE + "/");
  await v.page.getByLabel("Directory").waitFor();
  ok("with the list back on, the picker returns", (await v.page.getByLabel("Directory").evaluate((e) => e.tagName)) === "SELECT" && (await v.page.content()).includes(OTHER));
  await v.page.close();
}
const unexpected = admin.consoleErrors.filter((e) => !/status of (401|403)/.test(e));
ok("no unexpected console errors", unexpected.length === 0, unexpected);
await admin.finish();
