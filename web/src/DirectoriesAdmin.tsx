import { useCallback, useEffect, useState } from "react";
import { api, DirectoriesState, NewDirectoryResult, RemovePreview, SetupAdmin } from "./api";
import { blankSettings } from "./SettingsParts";
import { Notice, SecretBox } from "./ui";
import { ImportDirectory } from "./ImportDirectory";

/** Add a directory to, or remove one from, a directory server that Dapper runs. */
export function DirectoriesAdmin() {
  const [st, setSt] = useState<DirectoriesState | null>(null);
  const [err, setErr] = useState("");
  const [adding, setAdding] = useState(false);
  const [importing, setImporting] = useState(false);
  const [created, setCreated] = useState<NewDirectoryResult | null>(null);
  const [removing, setRemoving] = useState<RemovePreview | null>(null);
  const [done, setDone] = useState("");

  const load = useCallback(() => api.adminDirectories().then(setSt).catch((x) => setErr((x as Error).message)), []);
  useEffect(() => { load(); }, [load]);

  if (!st) return err ? <Notice kind="error">{err}</Notice> : null;
  const startRemove = async (id: string) => {
    setErr(""); setDone("");
    try { setRemoving(await api.directoryRemovePreview(id)); } catch (x) { setErr((x as Error).message); }
  };

  return (
    <div className="page">
      <h1>Directories</h1>
      <p className="sub">Each directory is a separate domain on this server, with its own people, groups and directory manager. People choose theirs when they sign in.</p>
      {err && <Notice kind="error">{err}</Notice>}
      {done && <Notice kind="ok">{done}</Notice>}
      {created && <Created r={created} onClose={() => setCreated(null)} />}
      <table className="list">
        <thead><tr><th>Name</th><th>Domain</th><th /></tr></thead>
        <tbody>
          {st.directories.map((d) => (
            <tr key={d.id}>
              <td>{d.name}{d.current && <> <span className="badge on">You are here</span></>}</td>
              <td><code>{d.suffix}</code></td>
              <td>{!d.current && st.directories.length > 1 && <button onClick={() => startRemove(d.id)}>Remove…</button>}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {!st.enabled && <Notice kind="warn">Adding and removing directories works only on a directory server that Dapper runs. This one is managed from outside Dapper.</Notice>}
      {st.enabled && !st.unlocked && <Notice kind="warn">These changes alter the server's configuration. Unlock the server settings on the Server page first.</Notice>}
      {st.enabled && !adding && !importing && (
        <div className="formactions">
          <button className="primary" onClick={() => { setAdding(true); setDone(""); }}>Add a directory…</button>
          <button onClick={() => { setImporting(true); setDone(""); }}>Import from another server…</button>
        </div>
      )}
      <ServerAdmins directories={st.directories} />
      {st.directories.length > 1 && <SignInList hidden={st.hideList} onChanged={load} />}
      {importing && <ImportDirectory onCancel={() => setImporting(false)} onFinished={() => { setImporting(false); load(); }} />}
      {adding && <AddForm onCancel={() => setAdding(false)} onCreated={(r) => { setAdding(false); setCreated(r); load(); }} />}
      {removing && <RemoveForm p={removing} onCancel={() => setRemoving(null)} onDone={(t) => { setRemoving(null); setDone(t); load(); }} />}
    </div>
  );
}

function Created({ r, onClose }: { r: NewDirectoryResult; onClose: () => void }) {
  return (
    <div className="panel">
      <h2>“{r.name}” is ready</h2>
      <Notice kind="warn">Save this password now. It is shown only this once.</Notice>
      <p className="sub">Directory manager for <code>{r.suffix}</code>. Sign in as <code>{r.managerDN}</code>.</p>
      <SecretBox value={r.managerPassword} />
      <p>The new directory now appears on the sign-in page. Its first administrator can sign in there.</p>
      <div className="formactions"><button onClick={onClose}>Close</button></div>
    </div>
  );
}

function AddForm({ onCancel, onCreated }: { onCancel: () => void; onCreated: (r: NewDirectoryResult) => void }) {
  const [org, setOrg] = useState("");
  const [domain, setDomain] = useState("");
  const [admin, setAdmin] = useState<SetupAdmin>({ mode: "new", username: "", givenName: "", sn: "", password: "" });
  const [features, setFeatures] = useState({ memberOf: true, refint: true });
  const [plan, setPlan] = useState<string[] | null>(null);
  const [ok, setOk] = useState(false);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const body = () => ({ organization: org, domain, settings: blankSettings(), admin, features });
  const guard = async (fn: () => Promise<void>) => { setBusy(true); setErr(""); try { await fn(); } catch (x) { setErr((x as Error).message); } finally { setBusy(false); } };
  const set = (k: keyof SetupAdmin) => (e: React.ChangeEvent<HTMLInputElement>) => setAdmin({ ...admin, [k]: e.target.value });

  return (
    <div className="panel">
      <h2>Add a directory</h2>
      {!plan ? (
        <>
          <label>Organization name<input value={org} onChange={(e) => setOrg(e.target.value)} /></label>
          <label>Domain<input value={domain} placeholder="example.org" onChange={(e) => setDomain(e.target.value)} /></label>
          <h3>First administrator</h3>
          <label>Username<input value={admin.username} onChange={set("username")} autoComplete="off" /></label>
          <label>First name<input value={admin.givenName} onChange={set("givenName")} /></label>
          <label>Last name<input value={admin.sn} onChange={set("sn")} /></label>
          <label>Password<input type="password" value={admin.password} onChange={set("password")} autoComplete="new-password" /></label>
          <label className="check"><input type="checkbox" checked={features.memberOf} onChange={(e) => setFeatures({ ...features, memberOf: e.target.checked })} /> Show each person's groups (memberOf)</label>
          <label className="check"><input type="checkbox" checked={features.refint} onChange={(e) => setFeatures({ ...features, refint: e.target.checked })} /> Keep groups tidy when someone is deleted (referential integrity)</label>
          {err && <Notice kind="error">{err}</Notice>}
          <div className="formactions">
            <button onClick={onCancel}>Cancel</button>
            <button className="primary" disabled={busy} onClick={() => guard(async () => { setPlan((await api.directoryPreview(body())).plan); setOk(false); })}>Review</button>
          </div>
        </>
      ) : (
        <>
          <p>Dapper will do the following. Nothing else on the server changes.</p>
          <ul>{plan.map((p) => <li key={p}>{p}</li>)}</ul>
          <label className="check"><input type="checkbox" checked={ok} onChange={(e) => setOk(e.target.checked)} /> I approve these changes</label>
          {err && <Notice kind="error">{err}</Notice>}
          <div className="formactions">
            <button onClick={() => setPlan(null)}>Back</button>
            <button className="primary" disabled={!ok || busy} onClick={() => guard(async () => onCreated(await api.directoryCreate(body())))}>{busy ? "Creating…" : "Create the directory"}</button>
          </div>
        </>
      )}
    </div>
  );
}

function RemoveForm({ p, onCancel, onDone }: { p: RemovePreview; onCancel: () => void; onDone: (t: string) => void }) {
  const [typed, setTyped] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const go = async () => {
    setBusy(true); setErr("");
    try {
      const r = await api.directoryRemove(p.id, typed);
      onDone(`“${p.name}” was deleted.${r.note ? " " + r.note : ""}`);
    } catch (x) { setErr((x as Error).message); } finally { setBusy(false); }
  };
  return (
    <div className="panel">
      <h2>Remove “{p.name}”</h2>
      {p.countError
        ? <Notice kind="warn">{p.countError}</Notice>
        : <p>This permanently deletes <strong>{p.people}</strong> people, <strong>{p.groups}</strong> groups and every other entry under <code>{p.suffix}</code> ({p.entries} in all).</p>}
      {p.lastBackup
        ? <p className="sub">The last backup was made {new Date(p.lastBackup).toLocaleString()}. Make a fresh one on the Server page first if anything here matters.</p>
        : <Notice kind="warn">No backup has been made yet. Make one on the Server page first.</Notice>}
      <p className="sub">The empty database stays on the server, so adding the same domain again starts from scratch in the same place.</p>
      <label>Type <strong>{p.name}</strong> to confirm<input value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" /></label>
      {err && <Notice kind="error">{err}</Notice>}
      <div className="formactions">
        <button onClick={onCancel}>Cancel</button>
        <button className="danger" disabled={busy || !typed.trim()} onClick={go}>{busy ? "Removing…" : "Delete the directory"}</button>
      </div>
    </div>
  );
}

/** Who the server administrators are: the members of one group in one directory. */
function ServerAdmins({ directories }: { directories: { id: string; name: string; current: boolean }[] }) {
  const [dir, setDir] = useState("");
  const [group, setGroup] = useState("");
  const [isDefault, setDefault] = useState(true);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => { api.serverAdmins().then((r) => { setDir(r.directory); setGroup(r.groupDN); setDefault(r.isDefault); }).catch(() => {}); }, []);
  const current = directories.find((d) => d.current)?.id;
  const save = async () => {
    setBusy(true); setMsg(null);
    try { await api.setServerAdmins(dir, group); setDefault(false); setMsg({ ok: true, text: "Saved. Other people who were server administrators need to sign in again to keep that access." }); }
    catch (x) { setMsg({ ok: false, text: (x as Error).message }); } finally { setBusy(false); }
  };
  return (
    <details className="panel">
      <summary><strong>Server administrators</strong></summary>
      <p className="sub">Directory administrators manage the people and groups of their own directory. Server administrators also add and remove directories and reach the Server, Email and Migrate pages. They are the members of one group, who are also administrators of the directory it is in.{isDefault ? " Until you choose another, that is the first directory's administrators group." : ""}</p>
      <label>Directory
        <select value={dir} onChange={(e) => setDir(e.target.value)}>
          {directories.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
        </select>
      </label>
      <label>Group<input value={group} onChange={(e) => setGroup(e.target.value)} placeholder="cn=server-admins,ou=groups,dc=example,dc=org" /></label>
      {dir && current && dir !== current && <Notice kind="warn">You are signed in to a different directory. Sign in to that directory to make this change, or you would lose your own access.</Notice>}
      {msg && <Notice kind={msg.ok ? "ok" : "error"}>{msg.text}</Notice>}
      <div className="formactions"><button disabled={busy || !dir || !group.trim()} onClick={save}>Save</button></div>
    </details>
  );
}

/** Whether the sign-in page lists the directories, or asks people to type the name of theirs. */
function SignInList({ hidden, onChanged }: { hidden: boolean; onChanged: () => void }) {
  const [hide, setHide] = useState(hidden);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => setHide(hidden), [hidden]);
  const change = async (show: boolean) => {
    setHide(!show); setBusy(true); setErr("");
    try { await api.setSignInList(!show); onChanged(); } catch (x) { setHide(show); setErr((x as Error).message); } finally { setBusy(false); }
  };
  return (
    <details className="panel">
      <summary><strong>Sign-in page</strong></summary>
      <p className="sub">With two or more directories the sign-in page normally lists them, so people can choose theirs. Anyone who can reach the page can read that list. If the directories belong to different organisations, you may prefer to keep their names private: people then type the name of their directory instead.</p>
      {err && <Notice kind="error">{err}</Notice>}
      <label className="check">
        <input type="checkbox" checked={!hide} disabled={busy} onChange={(e) => change(e.target.checked)} />
        Show the list of directories on the sign-in page
      </label>
      {hide && <p className="sub">The list is hidden. Tell people the name of their directory (as shown in the table above, or its base name such as dc=example,dc=org); they type it when they sign in or ask for a password reset link.</p>}
    </details>
  );
}
