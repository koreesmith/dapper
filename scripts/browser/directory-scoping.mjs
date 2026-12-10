// Browser test of the per-directory pieces: the Activity page shows each administrator their own directory's records
// (a server administrator can filter by directory or the server's own events), and the Server page names the directory
// it works on and lets a server administrator choose another. Needs a Dapper with two directories whose first
// administrator is the server administrator, with a few events recorded (sign in to both before running).
//   BASE=http://<dapper> ADMIN_USER=alice ADMIN_PASSWORD=... OTHER_USER=gina OTHER_PASSWORD=... OTHER_NAME=Gamma node directory-scoping.mjs
import { BASE, ok, start, scanThemes, signIn } from "./helpers.mjs";

const env = (k) => { if (!process.env[k]) { console.error("set " + k); process.exit(2); } return process.env[k]; };
const OTHER = env("OTHER_NAME");
const rowsOf = (p) => p.locator('table[aria-label="Activity"] tbody tr');

// the server administrator
const s = await start();
const a = s.page;
await a.goto(BASE + "/");
await signIn(a, env("ADMIN_USER"), env("ADMIN_PASSWORD"));
await a.getByRole("link", { name: "Activity" }).click();
const filter = a.getByRole("combobox", { name: "Directory", exact: true });
await filter.waitFor();
ok("a server administrator can filter by directory", true);
const options = await filter.locator("option").allTextContents();
ok("the filter offers all, each directory and the server itself", options.length === 4 && options[0].startsWith("All") && options.includes(OTHER) && options[3] === "The server itself", options);
ok("the list has a Directory column", (await a.locator('table[aria-label="Activity"] th', { hasText: "Directory" }).count()) === 1);
await scanThemes(a, "activity (server administrator)");

await filter.selectOption({ label: OTHER });
await a.waitForTimeout(500);
let cells = await rowsOf(a).locator("td:nth-child(2)").allTextContents();
ok(`choosing ${OTHER} shows only its records`, cells.length > 0 && cells.every((c) => c === OTHER), cells);
await filter.selectOption({ label: "The server itself" });
await a.waitForTimeout(500);
cells = await rowsOf(a).locator("td:nth-child(2)").allTextContents();
ok("choosing the server itself shows only server records", cells.length > 0 && cells.every((c) => c === "Server"), cells);
ok("the download follows the filter", (await a.getByRole("link", { name: "Download as CSV" }).getAttribute("href")).includes("directory=*"));

// the Server page
await a.getByRole("link", { name: "Server" }).click();
const pick = a.getByLabel("Directory to configure");
await pick.waitFor();
await a.getByText("Working on").first().waitFor();
const before = await a.getByText("Working on").first().innerText();
await pick.selectOption({ label: OTHER });
await a.getByText(`Working on ${OTHER}`).waitFor();
ok("the Server page names the directory it works on and can switch", before !== (await a.getByText("Working on").first().innerText()));
ok("the suffix of that directory is shown", (await a.getByText("Working on").first().innerText()).includes("dc=gamma"));
await scanThemes(a, "server page (two directories)");
await s.page.close();

// a directory administrator
const o = await start();
const g = o.page;
await g.goto(BASE + "/");
await g.getByLabel("Directory").selectOption({ label: OTHER });
await signIn(g, env("OTHER_USER"), env("OTHER_PASSWORD"));
await g.getByRole("link", { name: "Activity" }).click();
await g.locator('table[aria-label="Activity"]').waitFor();
await g.waitForTimeout(500);
ok("a directory administrator has no directory filter", (await g.getByRole("combobox", { name: "Directory", exact: true }).count()) === 0);
ok("nor a Directory column", (await g.locator('table[aria-label="Activity"] th', { hasText: "Directory" }).count()) === 0);
const text = (await rowsOf(g).allTextContents()).join("\n");
ok("they see their own sign-in", text.includes(env("OTHER_USER")));
ok("and nothing of the other directory or the server", !text.includes(env("ADMIN_USER")) && !/Server features|Directory added/.test(text), text.slice(0, 300));
await scanThemes(g, "activity (directory administrator)");
const unexpected = o.consoleErrors.filter((e) => !/status of (401|403)/.test(e));
ok("no unexpected console errors", unexpected.length === 0, unexpected);
await o.finish();
