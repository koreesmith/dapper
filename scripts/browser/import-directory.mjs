// Browser test of the Import wizard on the Directories page. It needs a Dapper that runs its own server, set up with
// one directory, and a second directory server to import from.
//   BASE=http://<dapper> ADMIN_USER=alice ADMIN_PASSWORD=... CONFIG_DN=cn=config-admin,cn=config CONFIG_PASSWORD=...
//   SOURCE_URL=ldaps://oldldap:636 SOURCE_DN=cn=admin,dc=acme,dc=com SOURCE_PASSWORD=... EXPECT_ENTRIES=305 node import-directory.mjs
import { BASE, ok, start, scanThemes, signIn, noHorizontalScroll } from "./helpers.mjs";

const env = (k) => { if (!process.env[k]) { console.error("set " + k); process.exit(2); } return process.env[k]; };
const { page: p, finish, consoleErrors } = await start();

await p.goto(BASE + "/");
await signIn(p, env("ADMIN_USER"), env("ADMIN_PASSWORD"));
await p.getByRole("link", { name: "Directories" }).click();
await p.getByRole("heading", { name: "Directories" }).waitFor();
await p.evaluate(async ([dn, pw]) => {
  await fetch("/api/admin/overlays/unlock", { method: "POST", headers: { "X-Requested-With": "dapper", "Content-Type": "application/json" }, body: JSON.stringify({ dn, password: pw }) });
}, [env("CONFIG_DN"), env("CONFIG_PASSWORD")]);
await p.reload();
await p.getByRole("button", { name: "Import from another server…" }).click();
await p.getByRole("heading", { name: "Import a domain from another server" }).waitFor();
await scanThemes(p, "import: source form");

// a wrong password is explained, nothing is created
await p.getByLabel("Old server's address").fill(env("SOURCE_URL"));
await p.getByLabel("Don't check its certificate").check();
await p.getByLabel("Its directory manager's name").fill(env("SOURCE_DN"));
await p.getByLabel("Password").fill("wrong");
await p.getByRole("button", { name: "Check" }).click();
await p.getByText("didn't accept that name and password").waitFor();
ok("a wrong password is explained", true);

await p.getByLabel("Password").fill(env("SOURCE_PASSWORD"));
await p.getByRole("button", { name: "Check" }).click();
await p.getByText("What was found in").waitFor({ timeout: 60000 });
ok("the check counts the entries", (await p.getByText(/entries: .* people/).innerText()).startsWith(env("EXPECT_ENTRIES") + " entries"));
ok("the layout is filled in from the data", (await p.getByLabel("People are in").inputValue()).startsWith("ou=Staff"));
ok("the existing administrators group is recognised", (await p.getByText("This group exists already.").count()) === 1);
ok("copy is disabled until approved", await p.getByRole("button", { name: "Copy the directory" }).isDisabled());
await p.getByLabel("First administrator (a person in the imported data)").fill("user001");
await scanThemes(p, "import: review");
ok("no horizontal scroll", await noHorizontalScroll(p));
await p.getByLabel("I approve these changes").check();
await p.getByRole("button", { name: "Copy the directory" }).click();
await p.getByText(/Copied and checked/).waitFor({ timeout: 90000 });
ok("the copy is verified", (await p.getByText(/Copied and checked/).innerText()).includes(env("EXPECT_ENTRIES")));
ok("the new directory is on the sign-in page", (await p.getByText(/is now on Dapper's sign-in page/).count()) === 1);
ok("the manager password is shown once", (await p.getByText("Save this password now").count()) === 1);
await scanThemes(p, "import: result");
await p.getByRole("button", { name: "Done" }).click();
await p.getByRole("cell", { name: "Acme Corporation" }).waitFor();
ok("the directory is listed", true);
const unexpected = consoleErrors.filter((e) => !/status of (401|400|403)/.test(e));
ok("no unexpected console errors", unexpected.length === 0, unexpected);
await finish();
