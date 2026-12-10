// Browser test of the directory picker on the sign-in and forgot-password pages. It needs no directory server:
// the pages are checked before anyone signs in, and the sign-in request itself is inspected.
//   EXPECT=multi  BASE=http://localhost:8080 node directories.mjs   (Dapper holds two directories, "Alpha" and "Beta")
//   EXPECT=single BASE=http://localhost:8080 node directories.mjs   (one directory, for example a 2.x settings file)
import { BASE, ok, start, scanThemes, noHorizontalScroll } from "./helpers.mjs";

const multi = (process.env.EXPECT || "multi") === "multi";
const { page: p, ctx, finish, consoleErrors } = await start();

await p.goto(BASE + "/");
await p.getByRole("heading", { name: "Dapper" }).waitFor();
const picker = p.getByLabel("Directory");

if (!multi) {
  await p.getByLabel("Username or email").waitFor();
  ok("with one directory there is no picker", (await picker.count()) === 0);
  const who = await p.evaluate(async () => (await fetch("/api/directories")).json());
  ok("the directory list is empty with one directory", Array.isArray(who.directories) && who.directories.length === 0, who);
  await scanThemes(p, "sign-in (one directory)");
  await finish();
}

await picker.waitFor();
const options = await picker.locator("option").allTextContents();
ok("the picker offers both directories by name", JSON.stringify(options) === JSON.stringify(["Alpha", "Beta"]), options);
ok("nothing about the directories' domain names is on the page", !(await p.content()).includes("dc=alpha"));
ok("the first directory is chosen to begin with", (await picker.inputValue()) === "alpha");
await scanThemes(p, "sign-in (two directories)");

// The choice is sent with the sign-in, and remembered.
await picker.selectOption({ label: "Beta" });
let sent;
await p.route("**/api/login", async (route) => { sent = route.request().postDataJSON(); await route.continue(); });
await p.getByLabel("Username or email").fill("ann");
await p.getByLabel("Password").fill("not-her-password");
await p.getByRole("button", { name: "Sign in" }).click();
await p.locator("p.error").waitFor();
ok("the sign-in names the chosen directory", sent && sent.directory === "beta" && sent.username === "ann", sent);
ok("a failed sign-in says so without naming anything else", (await p.locator("p.error").innerText()).length > 0);
await p.reload();
await picker.waitFor();
ok("the choice is remembered on this device", (await picker.inputValue()) === "beta");

// A remembered directory that has gone falls back to the first.
await p.evaluate(() => localStorage.setItem("dapper-directory", "removed"));
await p.reload();
await picker.waitFor();
ok("a directory that no longer exists falls back to the first", (await picker.inputValue()) === "alpha");

// Forgot password asks which directory too.
await p.goto(BASE + "/#/forgot");
await p.getByRole("heading", { name: "Forgot your password?" }).waitFor();
await picker.waitFor();
ok("the forgot-password page has the picker", (await picker.locator("option").count()) === 2);
await picker.selectOption({ label: "Beta" });
let asked;
await p.route("**/api/password/forgot", async (route) => {
  if (route.request().method() === "POST") asked = route.request().postDataJSON();
  await route.continue();
});
await p.getByLabel("Username or email").fill("ann");
await p.getByRole("button", { name: "Email me a link" }).click();
await p.locator("[role=status]").waitFor();
ok("the request for a link names the chosen directory", asked && asked.directory === "beta", asked);
await scanThemes(p, "forgot password (two directories)");

// Phone width.
await ctx.pages()[0].setViewportSize({ width: 360, height: 700 });
await p.goto(BASE + "/");
await picker.waitFor();
ok("the sign-in page fits a phone", await noHorizontalScroll(p));

ok("no errors in the browser console", consoleErrors.filter((e) => !/Failed to load resource/.test(e)).length === 0, consoleErrors);
await finish();
