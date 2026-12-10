// Browser test of end dates: on a person, on a group membership, when adding a person, in bulk, and the status panel
// on the Email page. Needs a Dapper whose directory has the member end date schema, people "carl" and "hal" absent,
// a group "staff", and people "ann" and "carl" (named "Ann Test" and "Carl Test").
//   BASE=http://<dapper> ADMIN_USER=alice ADMIN_PASSWORD=... node end-dates.mjs
import { BASE, ok, start, scanThemes, signIn } from "./helpers.mjs";

const env = (k) => { if (!process.env[k]) { console.error("set " + k); process.exit(2); } return process.env[k]; };
const day = (n) => new Date(Date.now() + n * 86400000).toISOString().slice(0, 10);
const nice = (d) => new Date(d + "T00:00:00Z").toLocaleDateString(undefined, { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" });
const last = "Temp" + Date.now().toString(36); // a new name each run, so the test can be repeated
const { page: p, finish, consoleErrors } = await start();
await p.goto(BASE + "/");
await signIn(p, env("ADMIN_USER"), env("ADMIN_PASSWORD"));
consoleErrors.length = 0;

try {
  // a person: set, change, clear
  await p.getByRole("link", { name: "People" }).first().click();
  await p.getByRole("link", { name: "Carl Test" }).click();
  const panel = p.locator(".panel", { has: p.getByRole("heading", { name: "Account end date" }) });
  await panel.waitFor();
  ok("a person with no end date says so", /no end date/.test(await panel.innerText()));
  await panel.getByRole("button", { name: /Set end date/ }).click();
  const box = panel.getByLabel("End date for Carl Test");
  ok("the date box won't take a day that has passed", (await box.getAttribute("min")) === day(0));
  await box.fill(day(20));
  await panel.getByRole("button", { name: "Save" }).click();
  await panel.getByText(nice(day(20))).first().waitFor();
  ok("the end date is saved and shown in words", /The day after, it is suspended/.test(await panel.innerText()));
  await p.reload();
  await panel.waitFor();
  ok("it is still there after a reload", (await panel.innerText()).includes(nice(day(20))));
  await scanThemes(p, "person end date");
  await panel.getByRole("button", { name: /Change end date/ }).click();
  await panel.getByLabel("End date for Carl Test").fill(day(30));
  await panel.getByRole("button", { name: "Save" }).click();
  await panel.getByText(nice(day(30))).first().waitFor();
  ok("the date can be changed", true);
  await panel.getByRole("button", { name: /Change end date/ }).click();
  await panel.getByRole("button", { name: "Remove end date" }).click();
  await panel.getByText(/no end date/).waitFor();
  ok("the date can be removed", true);

  // a membership, from the group page
  await p.getByRole("link", { name: "Groups" }).first().click();
  await p.getByRole("link", { name: "staff" }).first().click();
  await p.getByRole("heading", { name: "Add someone" }).waitFor();
  await p.getByLabel(/Membership ends on/).fill(day(12));
  await p.getByLabel("Find a person to add").fill("ann");
  await p.getByRole("button", { name: /Ann Test/ }).first().click();
  const row = p.locator("tr", { hasText: "Ann Test" });
  await row.getByText(nice(day(12))).waitFor();
  ok("a member added with a date shows when it ends", true);
  await row.getByRole("button", { name: /Change end date/ }).click();
  await row.getByLabel("End date for Ann Test").fill(day(40));
  await row.getByRole("button", { name: "Save" }).click();
  await row.getByText(nice(day(40))).waitFor();
  ok("a membership date can be changed from the group", true);
  await scanThemes(p, "group end dates");
  await row.getByRole("button", { name: /Change end date/ }).click();
  await row.getByRole("button", { name: "Remove end date" }).click();
  await row.getByRole("button", { name: /Set end date/ }).waitFor();
  ok("a membership date can be removed", true);
  await row.getByRole("button", { name: "Remove", exact: true }).click();
  await row.waitFor({ state: "detached" });

  // a new person with a date
  await p.getByRole("link", { name: "People" }).first().click();
  await p.getByRole("link", { name: "+ New person" }).click();
  await p.getByLabel("First name").fill("Hal");
  await p.getByLabel("Last name").fill(last);
  await p.getByLabel(/Account ends on/).fill(day(9));
  await p.getByRole("button", { name: "Create account" }).click();
  await p.getByRole("heading", { name: new RegExp("Hal " + last + " was added") }).waitFor();
  ok("a person can be created with an end date", true);
  await p.getByRole("link", { name: "View account" }).click();
  const hp = p.locator(".panel", { has: p.getByRole("heading", { name: "Account end date" }) });
  await hp.getByText(nice(day(9))).first().waitFor();
  ok("the new person carries the date", true);

  // in bulk
  await p.getByRole("link", { name: "People" }).first().click();
  await p.getByLabel(`Select Hal ${last}`).check();
  await p.getByLabel("Select Carl Test").check();
  await p.getByRole("button", { name: "Set end date…" }).click();
  const dlg = p.getByRole("dialog");
  await dlg.getByLabel(/Account ends on/).fill(day(15));
  await dlg.getByRole("button", { name: /Set an end date for 2 people/ }).click();
  await dlg.getByText(/Done for 2 of 2/).waitFor();
  ok("a date can be set for several people at once", true);
  await dlg.getByRole("button", { name: "Close" }).click();

  // the status panel
  await p.getByRole("link", { name: "Email" }).click();
  const ends = p.locator(".panel", { has: p.getByRole("heading", { name: "Account end dates" }) });
  await ends.waitFor();
  await ends.getByRole("heading", { name: "Coming up" }).waitFor(); // the panel shows its heading while it is still loading
  ok("upcoming ends are listed", (await ends.innerText()).includes(`Hal ${last}`) && (await ends.innerText()).includes("Carl Test"));
  await ends.getByRole("button", { name: "Check now" }).click();
  await ends.getByText(/Checked\. 0 accounts suspended/).waitFor();
  ok("Check now reports what it did", true);
  const remindBox = ends.getByLabel(/Email people/);
  const was = await remindBox.isChecked();
  await remindBox.click();
  await p.waitForTimeout(700);
  await p.reload();
  await p.getByRole("link", { name: "Email" }).click().catch(() => {});
  await ends.waitFor();
  ok("a reminder choice is kept", (await ends.getByLabel(/Email people/).isChecked()) === !was);
  await ends.getByLabel(/Email people/).click();
  await p.waitForTimeout(700);
  await scanThemes(p, "end dates panel");

  // tidy: clear the dates this test made
  for (const n of [`Hal ${last}`, "Carl Test"]) {
    await p.getByRole("link", { name: "People" }).first().click();
    await p.getByRole("link", { name: n }).click();
    const pp = p.locator(".panel", { has: p.getByRole("heading", { name: "Account end date" }) });
    await pp.waitFor();
    await pp.getByRole("button", { name: /Change end date/ }).click();
    await pp.getByRole("button", { name: "Remove end date" }).click();
    await pp.getByText(/no end date/).waitFor();
  }
  ok("no console errors", consoleErrors.length === 0, consoleErrors);
} catch (e) {
  console.log("FAIL unexpected", String(e).split("\n").slice(0, 4).join(" | "));
  await p.screenshot({ path: (process.env.SHOT || "/tmp") + "/end-dates-fail.png" }).catch(() => {});
  await finish();
}
await finish();
