// Browser test of the Backups panel on a server with two directories: the backup list shows what each holds, a backup
// can be made of one directory, and the restore commands name the directory when only one is brought back.
// Needs a Dapper with two directories and at least a whole-server backup and a one-directory backup in the list.
//   BASE=http://<dapper> ADMIN_USER=alice ADMIN_PASSWORD=... SECOND_NAME=Gamma node backups.mjs
import { BASE, ok, start, scanThemes, signIn } from "./helpers.mjs";

const env = (k) => { if (!process.env[k]) { console.error("set " + k); process.exit(2); } return process.env[k]; };
const { page: p, finish, consoleErrors } = await start();
await p.goto(BASE + "/");
await signIn(p, env("ADMIN_USER"), env("ADMIN_PASSWORD"));
await p.getByRole("link", { name: "Server" }).click();
const panel = p.locator("#backups");
await panel.getByRole("table", { name: "Backups" }).waitFor();

const rows = panel.locator("tbody tr");
const text = await rows.allTextContents();
ok("the list says what each backup holds", text.some((t) => t.includes(env("SECOND_NAME"))), text);
ok("a whole-server backup lists both directories", text.some((t) => t.includes("Made on request") && t.includes(env("SECOND_NAME")) && t.includes("dc=")), text);
ok("a one-directory backup is labelled so", text.some((t) => t.includes("One directory")), text);

const what = panel.getByLabel("Back up");
ok("there is a choice of what to back up", await what.isVisible());
const choices = await what.locator("option").allTextContents();
ok("the whole server and each directory are offered", choices.length === 3 && choices[0].startsWith("The whole server"), choices);

// ask for just the second directory
let sent = null;
await p.route("**/api/admin/backups", async (route) => {
  if (route.request().method() === "POST") { sent = route.request().postDataJSON(); await route.fulfill({ status: 202, contentType: "application/json", body: '{"requested":true}' }); }
  else await route.continue();
});
await what.selectOption({ label: "Only " + env("SECOND_NAME") });
await panel.getByRole("button", { name: "Back up now" }).click();
await p.waitForTimeout(300);
ok("the request names the directory", sent && sent.directory && sent.directory !== "", sent);
await p.unroute("**/api/admin/backups");

// export and copy to another server
await panel.getByText("Export a directory, or copy it to another server").click();
ok("the export warns that it holds password hashes", await panel.getByText("An export holds every password hash").isVisible());
ok("export links are not offered while the server settings are locked", (await panel.getByRole("link", { name: /as LDIF/ }).count()) === 0);
await panel.getByRole("combobox", { name: "Directory", exact: true }).selectOption({ label: env("SECOND_NAME") });
const conn = await panel.locator("pre.code").first().textContent();
ok("the connection values for another server's import page are shown", /ldaps:\/\/\S+:\d+/.test(conn) && /Manager account: cn=admin,dc=/.test(conn) && /Base name:\s+dc=/.test(conn), conn);

// restore commands
await panel.getByText("Restore from a backup").click();
const pre = panel.locator("pre.code").last();
const whole = panel.getByLabel("Backup to restore");
const opts = await whole.locator("option").allTextContents();
const serverOpt = opts.findIndex((o) => o.includes("Made on request"));
await whole.selectOption({ index: serverOpt });
ok("a whole backup offers to bring back everything", (await panel.getByLabel("Bring back").locator("option").first().textContent()).startsWith("Everything"));
ok("and the command has no directory", !(await pre.textContent()).includes('"dc='), await pre.textContent());
await panel.getByLabel("Bring back").selectOption({ index: 1 });
ok("choosing one directory adds its base name to the command", /restore \S+ "dc=[^"]+"/.test(await pre.textContent()), await pre.textContent());
ok("and says the others stay as they are", await panel.getByText("Only this directory is replaced").isVisible());
const dirOpt = opts.findIndex((o) => o.includes("One directory"));
await whole.selectOption({ index: dirOpt });
ok("a one-directory backup can only bring back that directory", await panel.getByLabel("Bring back").isDisabled());
ok("and its command names the directory", /restore \S+ "dc=[^"]+"/.test(await pre.textContent()), await pre.textContent());
await scanThemes(p, "backups panel");
const unexpected = consoleErrors.filter((e) => !/status of (401|403)/.test(e));
ok("no unexpected console errors", unexpected.length === 0, unexpected);
await finish();
