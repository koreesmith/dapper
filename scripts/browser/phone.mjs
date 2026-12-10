// Every page an administrator uses, at phone width (360 pixels): nothing runs off the side of the screen, and the pages
// have no serious accessibility problems in the three themes. Needs a signed-in-able administrator of a server Dapper
// runs (so the server pages exist); a second directory makes the Directories page more interesting but isn't needed.
//   BASE=http://<dapper> ADMIN_USER=alice ADMIN_PASSWORD=... node phone.mjs
import { BASE, ok, start, scanThemes, signIn, noHorizontalScroll } from "./helpers.mjs";

const env = (k) => { if (!process.env[k]) { console.error("set " + k); process.exit(2); } return process.env[k]; };
const { page: p, finish, consoleErrors } = await start({ width: 360, height: 740 });
await p.goto(BASE + "/");
await signIn(p, env("ADMIN_USER"), env("ADMIN_PASSWORD"));
consoleErrors.length = 0;

try {
  const me = await p.evaluate(async () => (await fetch("/api/me", { headers: { "X-Requested-With": "dapper" } })).json());
  const routes = ["/people", "/people/new", "/people/import", "/groups", "/units", "/service-accounts", "/settings", "/activity",
    "/email", "/server", "/directories", "/migrate", "/advanced", "/me", "/person/" + encodeURIComponent(me.dn)];
  for (const r of routes) {
    await p.goto(BASE + "/#" + r);
    await p.locator("h2, h1").first().waitFor();
    await p.waitForLoadState("networkidle");
    ok(`${r}: nothing runs off the side at phone width`, await noHorizontalScroll(p));
    await scanThemes(p, `${r} (phone)`);
  }
  ok("no console errors", consoleErrors.length === 0, consoleErrors);
} catch (e) {
  console.log("FAIL unexpected", String(e).split("\n").slice(0, 4).join(" | "));
}
await finish();
