// Browser test of the Directories page (add and remove a directory). It needs a Dapper that runs its own server
// (the bundled OpenLDAP) and is already set up with one directory and an administrator.
//   BASE=http://<dapper> ADMIN_USER=alice ADMIN_PASSWORD=... CONFIG_DN=cn=config-admin,cn=config CONFIG_PASSWORD=... node directories-admin.mjs
import { BASE, ok, start, scanThemes, signIn, noHorizontalScroll } from "./helpers.mjs";

const env = (k) => { if (!process.env[k]) { console.error("set " + k); process.exit(2); } return process.env[k]; };
const { page: p, finish, consoleErrors } = await start();

await p.goto(BASE + "/");
await signIn(p, env("ADMIN_USER"), env("ADMIN_PASSWORD"));
ok("the Directories tab is there on a server Dapper runs", (await p.getByRole("link", { name: "Directories" }).count()) === 1);
await p.getByRole("link", { name: "Directories" }).click();
await p.getByRole("heading", { name: "Directories" }).waitFor();
ok("the signed-in directory is marked", (await p.getByText("You are here").count()) === 1);
ok("while locked the page says why", (await p.getByText("Unlock the server settings").count()) === 1);
await scanThemes(p, "directories");

// Unlock the way the Server page does, then reload the page.
await p.evaluate(async ([dn, pw]) => {
  await fetch("/api/admin/overlays/unlock", { method: "POST", headers: { "X-Requested-With": "dapper", "Content-Type": "application/json" }, body: JSON.stringify({ dn, password: pw }) });
}, [env("CONFIG_DN"), env("CONFIG_PASSWORD")]);
await p.reload();
await p.getByRole("heading", { name: "Directories" }).waitFor();
ok("once unlocked the warning is gone", (await p.getByText("Unlock the server settings").count()) === 0);

await p.getByRole("button", { name: "Add a directory…" }).click();
await p.getByLabel("Organization name").fill("Delta Works");
await p.getByLabel("Domain").fill("delta.test");
await p.getByLabel("Username").fill("dora");
await p.getByLabel("First name").fill("Dora");
await p.getByLabel("Last name").fill("Dee");
await p.getByLabel("Password").fill("correct horse battery");
await scanThemes(p, "add form");
await p.getByRole("button", { name: "Review" }).click();
await p.getByText("I approve these changes").waitFor();
ok("the plan names the new folder and domain", (await p.content()).includes("dc=delta,dc=test") && (await p.content()).includes("/var/lib/ldap/delta-test"));
ok("create is disabled until approved", await p.getByRole("button", { name: "Create the directory" }).isDisabled());
await p.getByLabel("I approve these changes").check();
await p.getByRole("button", { name: "Create the directory" }).click();
await p.getByText("is ready").waitFor({ timeout: 60000 });
ok("the manager password is shown once", (await p.getByText("Save this password now").count()) === 1);
await scanThemes(p, "created");
await p.getByRole("button", { name: "Close" }).click();
ok("the new directory is listed", (await p.getByRole("cell", { name: "Delta Works" }).count()) === 1);
ok("no horizontal scroll", await noHorizontalScroll(p));

await p.getByRole("row", { name: /Delta Works/ }).getByRole("button", { name: "Remove…" }).click();
await p.getByText("permanently deletes").waitFor();
ok("removal shows counts", (await p.getByText("permanently deletes").innerText()).includes("1 people"));
ok("delete is disabled until a name is typed", await p.getByRole("button", { name: "Delete the directory" }).isDisabled());
await p.getByLabel(/Type .* to confirm/).fill("Delta");
await p.getByRole("button", { name: "Delete the directory" }).click();
await p.getByText("Type the directory's name exactly").waitFor();
ok("a wrong name is refused", true);
await p.getByLabel(/Type .* to confirm/).fill("Delta Works");
await p.getByRole("button", { name: "Delete the directory" }).click();
await p.getByText(/was deleted/).waitFor({ timeout: 60000 });
ok("the directory is gone from the list", (await p.getByRole("cell", { name: "Delta Works" }).count()) === 0);
// the 401 before sign-in and the 400 for the deliberately wrong name are expected
const unexpected = consoleErrors.filter((e) => !/status of (401|400)/.test(e));
ok("no unexpected console errors", unexpected.length === 0, unexpected);
await finish();
