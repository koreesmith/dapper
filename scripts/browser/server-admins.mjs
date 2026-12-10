// Browser test of what a server administrator and a directory-only administrator see.
// Needs a Dapper with two directories: the first one's administrators are the server administrators, and a person who
// administers only the second directory.
//   BASE=http://<dapper> SERVER_USER=alice SERVER_PASSWORD=... DIR_USER=gina DIR_PASSWORD=... DIR_NAME=Gamma node server-admins.mjs
import { BASE, ok, start, scanThemes, signIn, setTheme } from "./helpers.mjs";

const env = (k) => { if (!process.env[k]) { console.error("set " + k); process.exit(2); } return process.env[k]; };
const tabs = (p) => p.locator("header nav a.tab").allTextContents();

// a server administrator
{
  const { page: p, finish, consoleErrors } = await start();
  await p.goto(BASE + "/");
  await signIn(p, env("SERVER_USER"), env("SERVER_PASSWORD"));
  const t = await tabs(p);
  for (const name of ["Server", "Email", "Directories"]) ok(`a server administrator sees ${name}`, t.includes(name), t);
  await p.getByRole("link", { name: "Directories" }).click();
  await p.getByText("Server administrators").first().waitFor();
  ok("and can see who the server administrators are", true);
  await p.getByRole("link", { name: "Settings" }).click();
  await p.getByLabel("Server address").waitFor();
  ok("the server address can be edited", await p.getByLabel("Server address").isEnabled());
  await scanThemes(p, "settings as server administrator");
  await p.close();
}

// a directory administrator
{
  const { page: p, finish, consoleErrors } = await start();
  await p.goto(BASE + "/");
  await p.getByLabel("Directory").selectOption({ label: env("DIR_NAME") });
  await signIn(p, env("DIR_USER"), env("DIR_PASSWORD"));
  const t = await tabs(p);
  ok("a directory administrator sees People", t.includes("People"), t);
  for (const name of ["Server", "Email", "Directories", "Migrate"]) ok(`but not ${name}`, !t.includes(name), t);
  for (const route of ["server", "email", "directories", "migrate"]) {
    await p.goto(`${BASE}/#/${route}`);
    await p.waitForTimeout(400);
    ok(`opening #/${route} by hand goes back to People`, p.url().endsWith("#/people"), p.url());
  }
  await p.getByRole("link", { name: "Settings" }).click();
  await p.getByLabel("Server address").waitFor();
  ok("the shared server address can't be edited", await p.getByLabel("Server address").isDisabled());
  ok("nor the sign-in timeouts", await p.getByLabel("Sign people out after", { exact: true }).isDisabled());
  ok("but the people container still can", await p.getByLabel("Where people are").isEnabled());
  await scanThemes(p, "settings as directory administrator");
  const unexpected = consoleErrors.filter((e) => !/status of (401|403)/.test(e));
  ok("no unexpected console errors", unexpected.length === 0, unexpected);
  await finish();
}
