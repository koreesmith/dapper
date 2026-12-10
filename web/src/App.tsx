import { DirectoriesAdmin } from "./DirectoriesAdmin";
import { useEffect, useRef, useState } from "react";
import { api, ApiError, Me, setSessionEndedHandler } from "./api";
import { deviceProblem, getPasskey, whyNotHere } from "./webauthn";
import { ThemePicker } from "./ThemePicker";
import { UserList } from "./UserList";
import { PersonDetail } from "./PersonDetail";
import { NewPerson } from "./NewPerson";
import { MyAccount } from "./MyAccount";
import { GroupDetail, Groups } from "./Groups";
import { Settings } from "./Settings";
import { Advanced } from "./Advanced";
import { Server } from "./Server";
import { Activity } from "./Activity";
import { ImportPeople } from "./ImportPeople";
import { Units } from "./Units";
import { Migrate } from "./Migrate";
import { ServiceAccounts } from "./ServiceAccounts";
import { Email } from "./Email";
import { Setup } from "./Setup";
import { ForgotPassword, ResetPassword } from "./ForgotPassword";
import { DirectoryField, useDirectories } from "./Directories";
import { go, useRoute } from "./router";

export function App() {
  const [me, setMe] = useState<Me | null>(null);
  const [checked, setChecked] = useState(false);
  const [configured, setConfigured] = useState(true);
  const [ended, setEnded] = useState(false);
  const route = useRoute();

  // Any request that finds the session gone sends the person back to sign in; the address
  // (which page they were on) is left alone, so they come back to it after signing in.
  useEffect(() => { setSessionEndedHandler(() => { setMe(null); setEnded(true); }); }, []);

  useEffect(() => {
    Promise.all([
      api.setupStatus().then((r) => setConfigured(r.configured)).catch(() => {}),
      api.me().then(setMe).catch(() => {}),
    ]).finally(() => setChecked(true));
  }, []);

  if (!checked) return null;
  if (!configured) return <Setup onDone={() => { setConfigured(true); go("/"); }} />;
  if (!me && route === "/forgot") return <ForgotPassword />;
  if (!me && route.startsWith("/reset/")) return <ResetPassword key={route} token={route.slice("/reset/".length)} />;
  if (!me) return <Login ended={ended} onSignedIn={(m) => {
    setMe(m); setEnded(false);
    const here = decodeURIComponent(window.location.hash.replace(/^#/, "")) || "/";
    if (here === "/") go(m.isAdmin ? "/people" : "/me"); // otherwise stay on the page they were on
  }} />;
  return <Shell me={me} onSignOut={() => api.logout().then(() => { setMe(null); go("/"); })} />;
}

function VersionNote() {
  const [v, setV] = useState("");
  useEffect(() => { api.version().then((r) => setV(r.version)).catch(() => {}); }, []);
  return v ? <footer className="version">Dapper {v}</footer> : null;
}

/**
 * Signing in with a passkey. The server says whether passkeys are set up; this browser and address may still not be
 * able to use them, which the page says in plain words. Where the browser can offer passkeys in the username box
 * (autofill), that is started too.
 */
function usePasskeySignIn(directory: string, typed: boolean, onSignedIn: (m: Me) => void) {
  const [status, setStatus] = useState<{ available: boolean; reason: string; origin: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [again, setAgain] = useState(0);
  const ctl = useRef<AbortController | null>(null);
  useEffect(() => { api.passkeyStatus().then(setStatus).catch(() => {}); }, []);
  const problem = status?.available ? whyNotHere(status.origin) : "";
  const usable = !!status?.available && !problem;

  const finish = async (cred: unknown) => { onSignedIn(await api.passkeyLoginFinish(cred)); };

  // Autofill: the browser offers the passkeys it has in the username box, and a choice signs in.
  useEffect(() => {
    if (!usable || typed || !window.PublicKeyCredential?.isConditionalMediationAvailable) return;
    const c = new AbortController();
    ctl.current = c;
    (async () => {
      try {
        if (!(await PublicKeyCredential.isConditionalMediationAvailable())) return;
        const options = await api.passkeyLoginBegin(directory || undefined);
        if (c.signal.aborted) return;
        await finish(await getPasskey(options, "conditional", c.signal));
      } catch (x) {
        if (!c.signal.aborted && (x as Error).name !== "NotAllowedError") setErr((x as Error).message);
      }
    })();
    return () => c.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [usable, typed, directory, again]);

  const signIn = async () => {
    ctl.current?.abort();
    setBusy(true); setErr("");
    try {
      const options = await api.passkeyLoginBegin(directory || undefined);
      await finish(await getPasskey(options));
    } catch (x) {
      setErr(x instanceof ApiError ? x.message : deviceProblem(x, false));
      setAgain((n) => n + 1);
    } finally { setBusy(false); }
  };
  return { show: !!status?.available, usable, problem, busy, err, signIn };
}

function Login({ onSignedIn, ended }: { onSignedIn: (m: Me) => void; ended?: boolean }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [canReset, setCanReset] = useState(false);
  const dirs = useDirectories();
  const pk = usePasskeySignIn(dirs.id, dirs.typed, onSignedIn);
  useEffect(() => { api.forgotStatus().then((r) => setCanReset(r.enabled)).catch(() => {}); }, []);

  return (
    <>
      <div className="corner"><ThemePicker /></div>
      <form className="card" onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true); setErr("");
        try { onSignedIn(await api.login(username, password, dirs.id || undefined)); }
        catch (x) { setErr((x as Error).message); }
        finally { setBusy(false); }
      }}>
        <h1>Dapper</h1>
        {ended && <p className="notice" role="status">Your session has ended. Please sign in again.</p>}
        <DirectoryField {...dirs} />
        <label>Username or email
          <input autoFocus autoComplete="username webauthn" value={username} onChange={(e) => setUsername(e.target.value)} />
        </label>
        <label>Password
          <input type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </label>
        {(err || pk.err) && <p className="error" role="alert">{err || pk.err}</p>}
        <button disabled={busy || !username || !password}>{busy ? "Signing in…" : "Sign in"}</button>
        {pk.show && (
          <div className="passkey-signin">
            <button type="button" disabled={!pk.usable || pk.busy} onClick={pk.signIn}>{pk.busy ? "Waiting for your device…" : "Sign in with a passkey"}</button>
            {pk.problem && <p className="sub">{pk.problem} You can still sign in with your password.</p>}
          </div>
        )}
        {canReset && <a href="#/forgot" onClick={() => go("/forgot")}>Forgot your password?</a>}
      </form>
      <VersionNote />
    </>
  );
}

const section = (path: string) => path.split("/")[1] ?? "";
const arg = (path: string) => path.split("/").slice(2).join("/");

function Shell({ me, onSignOut }: { me: Me; onSignOut: () => void }) {
  const path = useRoute();
  const sec = section(path);

  // Send people to a sensible home, and keep non-admins out of admin screens.
  const serverOnly = ["server", "email", "directories", "migrate"];
  const adminOnly = ["people", "person", "units", "groups", "group", "settings", "server", "activity", "advanced", "migrate", "service-accounts", "email", "directories"];
  useEffect(() => {
    if (path === "/" || path === "") go(me.isAdmin ? "/people" : "/me");
    else if (!me.isAdmin && adminOnly.includes(sec)) go("/me");
    else if (me.isAdmin && !me.serverAdmin && serverOnly.includes(sec)) go("/people");
  }, [path, me.isAdmin, me.serverAdmin, sec]);

  // The Migrate tab is for a directory Dapper doesn't run yet, or a migration that hasn't been finished.
  const [canMigrate, setCanMigrate] = useState(false);
  const [dapperRun, setDapperRun] = useState(false);
  useEffect(() => {
    if (me.serverAdmin) api.connectInfo().then((c) => { setCanMigrate(!c.dapperRun || !!c.migrating); setDapperRun(!!c.dapperRun); }).catch(() => setCanMigrate(false));
  }, [me.serverAdmin]);

  const tab = (to: string, label: string, match: string[]) => (
    <a className={match.includes(sec) ? "tab on" : "tab"} href={"#" + to} aria-current={match.includes(sec) ? "page" : undefined}>{label}</a>
  );

  let view;
  if (!me.isAdmin && adminOnly.includes(sec)) view = null;
  else if (!me.serverAdmin && serverOnly.includes(sec)) view = null;
  else if (sec === "people" && arg(path) === "new") view = <NewPerson me={me} />;
  else if (sec === "people" && arg(path) === "import") view = <ImportPeople />;
  else if (sec === "people") view = <UserList />;
  else if (sec === "units") view = <Units />;
  else if (sec === "person") view = <PersonDetail key={arg(path)} dn={arg(path)} me={me} />;
  else if (sec === "groups") view = <Groups />;
  else if (sec === "group") view = <GroupDetail dn={arg(path)} />;
  else if (sec === "settings") view = <Settings serverAdmin={!!me.serverAdmin} />;
  else if (sec === "server") view = <Server />;
  else if (sec === "activity") view = <Activity />;
  else if (sec === "advanced") view = <Advanced />;
  else if (sec === "migrate") view = <Migrate />;
  else if (sec === "service-accounts") view = <ServiceAccounts />;
  else if (sec === "email") view = <Email />;
  else if (sec === "directories") view = <DirectoriesAdmin />;
  else view = <MyAccount me={me} />;

  return (
    <div className="shell">
      <header>
        <strong>Dapper</strong>
        <nav aria-label="Main">
          {me.isAdmin && tab("/people", "People", ["people", "person", "units"])}
          {me.isAdmin && me.features.groups && tab("/groups", "Groups", ["groups", "group"])}
          {tab("/me", "My account", ["me", ""])}
          {me.isAdmin && tab("/settings", "Settings", ["settings"])}
          {me.serverAdmin && tab("/server", "Server", ["server"])}
          {me.isAdmin && tab("/service-accounts", "Service accounts", ["service-accounts"])}
          {me.serverAdmin && (dapperRun || (me.features.directories ?? 1) > 1) && tab("/directories", "Directories", ["directories"])}
          {me.serverAdmin && tab("/email", "Email", ["email"])}
          {me.isAdmin && tab("/activity", "Activity", ["activity"])}
          {me.serverAdmin && canMigrate && tab("/migrate", "Migrate", ["migrate"])}
          {me.isAdmin && tab("/advanced", "Advanced", ["advanced"])}
        </nav>
        <span className="spacer" />
        <ThemePicker />
        <span>{me.name}{me.isAdmin ? " (admin)" : ""}{(me.features.directories ?? 1) > 1 && me.directory ? ` · ${me.directory.name}` : ""}</span>
        <button onClick={onSignOut}>Sign out</button>
      </header>
      <div className="content">{view}</div>
      <VersionNote />
    </div>
  );
}
