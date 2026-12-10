import { useEffect, useState } from "react";
import { api, ImportCheck, ImportJob, ImportSource, SettingsIO } from "./api";
import { Notice, SecretBox } from "./ui";

const blank: ImportSource = { url: "", startTLS: false, skipVerify: false, dn: "", password: "", suffix: "" };

/** Import an existing domain from another server as a new directory: check, review, copy, verify. */
export function ImportDirectory({ onCancel, onFinished }: { onCancel: () => void; onFinished: () => void }) {
  const [src, setSrc] = useState<ImportSource>(blank);
  const [rep, setRep] = useState<ImportCheck | null>(null);
  const [st, setSt] = useState<SettingsIO | null>(null);
  const [name, setName] = useState("");
  const [admin, setAdmin] = useState("");
  const [skip, setSkip] = useState(false);
  const [keep, setKeep] = useState(false);
  const [features, setFeatures] = useState({ memberOf: true, refint: true });
  const [ok, setOk] = useState(false);
  const [job, setJob] = useState<ImportJob | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);

  // Pick up a job that is already running or has just finished (also after a reload).
  useEffect(() => { api.importStatus().then((j) => { if (j.running || j.result || j.error) setJob(j); }).catch(() => {}); }, []);
  useEffect(() => {
    if (!job?.running) return;
    const t = setInterval(() => api.importStatus().then(setJob).catch(() => {}), 1500);
    return () => clearInterval(t);
  }, [job?.running]);

  const guard = async (fn: () => Promise<void>) => { setBusy(true); setErr(""); try { await fn(); } catch (x) { setErr((x as Error).message); } finally { setBusy(false); } };
  const set = (k: keyof ImportSource) => (e: React.ChangeEvent<HTMLInputElement>) => setSrc({ ...src, [k]: e.target.type === "checkbox" ? e.target.checked : e.target.value });
  const patch = (section: "users" | "groups" | "admin" | "unix", v: Record<string, unknown>) => setSt((cur) => cur && ({ ...cur, [section]: { ...cur[section], ...v } }));

  const check = () => guard(async () => {
    const r = await api.importCheck(src);
    setRep(r); setSt(r.settings); setName(r.name); setOk(false);
    setAdmin(r.adminCandidates[0] ?? "");
    if (r.contexts.length > 1 && !src.suffix) setSrc({ ...src, suffix: "" });
  });
  const start = () => guard(async () => {
    if (!rep || !st) return;
    await api.importStart({ source: { ...src, suffix: rep.suffix }, name, settings: st, adminUsername: admin, skipUnsupported: skip, keepManager: keep, features });
    setJob(await api.importStatus());
  });
  const finish = async () => { try { await api.importDone(); } catch { /* the page is closing anyway */ } onFinished(); };

  if (job && (job.running || job.result || job.error)) return <Progress job={job} onFinished={finish} onBack={() => { setJob(null); api.importDone().catch(() => {}); }} again={start} canAgain={!!rep} />;

  return (
    <div className="panel">
      <h2>Import a domain from another server</h2>
      <p className="sub">Dapper reads the old server and copies everything into a new directory here. The old server is never changed, and its manager's name and password are used for this only and are not saved.</p>
      {!rep ? (
        <>
          <label>Old server's address<input value={src.url} placeholder="ldaps://ldap.example.org" onChange={set("url")} /></label>
          <label className="check"><input type="checkbox" checked={src.startTLS} onChange={set("startTLS")} /> Upgrade the connection with StartTLS (for ldap:// addresses)</label>
          <label className="check"><input type="checkbox" checked={src.skipVerify} onChange={set("skipVerify")} /> Don't check its certificate (only on a network you trust)</label>
          <label>Its directory manager's name<input value={src.dn} placeholder="cn=admin,dc=example,dc=org" onChange={set("dn")} autoComplete="off" /></label>
          <label>Password<input type="password" value={src.password} onChange={set("password")} autoComplete="off" /></label>
          <label>Base name of the directory (only if the server holds several)<input value={src.suffix} placeholder="dc=example,dc=org" onChange={set("suffix")} /></label>
          {err && <Notice kind="error">{err}</Notice>}
          <div className="formactions">
            <button onClick={onCancel}>Cancel</button>
            <button className="primary" disabled={busy} onClick={check}>{busy ? "Reading…" : "Check"}</button>
          </div>
        </>
      ) : (
        <Review rep={rep} st={st!} patch={patch} name={name} setName={setName} admin={admin} setAdmin={setAdmin} skip={skip} setSkip={setSkip}
          keep={keep} setKeep={setKeep} features={features} setFeatures={setFeatures} ok={ok} setOk={setOk} err={err} busy={busy}
          onBack={() => setRep(null)} onStart={start} />
      )}
    </div>
  );
}

function Review(p: {
  rep: ImportCheck; st: SettingsIO; patch: (s: "users" | "groups" | "admin" | "unix", v: Record<string, unknown>) => void;
  name: string; setName: (v: string) => void; admin: string; setAdmin: (v: string) => void; skip: boolean; setSkip: (v: boolean) => void;
  keep: boolean; setKeep: (v: boolean) => void; features: { memberOf: boolean; refint: boolean }; setFeatures: (v: { memberOf: boolean; refint: boolean }) => void;
  ok: boolean; setOk: (v: boolean) => void; err: string; busy: boolean; onBack: () => void; onStart: () => void;
}) {
  const { rep, st } = p;
  const blocked = rep.blockers.length > 0 || (rep.affectedEntries > 0 && !p.skip) || !p.admin.trim() || !p.name.trim();
  return (
    <>
      <h3>What was found in <code>{rep.suffix}</code></h3>
      <p>{rep.entries} entries: {rep.kinds.people ?? 0} people, {rep.kinds.groups ?? 0} groups, {rep.kinds.units ?? 0} units, {rep.kinds.other ?? 0} others.</p>
      {rep.blockers.map((b) => <Notice key={b} kind="error">{b}</Notice>)}
      {rep.warnings.map((w) => <Notice key={w} kind="warn">{w}</Notice>)}
      {rep.hashes.length > 0 && (
        <p className="sub">Password storage: {rep.hashes.map((h) => `${h.scheme} (${h.count})${h.supported ? "" : " not supported"}`).join(", ")}{rep.plainText ? `, plain text (${rep.plainText})` : ""}.</p>
      )}
      {rep.unsupported.length > 0 && (
        <>
          <p>The new server doesn't know about:</p>
          <ul>{rep.unsupported.map((u) => <li key={u.kind + u.name}>{u.kind} <code>{u.name}</code> ({u.count} entries, for example <code>{u.sample[0]}</code>)</li>)}</ul>
          <label className="check"><input type="checkbox" checked={p.skip} onChange={(e) => p.setSkip(e.target.checked)} /> Leave out the {rep.affectedEntries} entries that use them</label>
        </>
      )}
      <h3>Not carried over</h3>
      <ul>{rep.notCarried.map((n) => <li key={n}>{n}</li>)}</ul>

      <h3>How Dapper will see this directory</h3>
      <p className="sub">Dapper worked these out from the data. Change anything that is wrong.</p>
      <label>Name shown on the sign-in page<input value={p.name} onChange={(e) => p.setName(e.target.value)} /></label>
      <label>People are in<input value={st.users.baseDN} onChange={(e) => p.patch("users", { baseDN: e.target.value })} /></label>
      <label>Suspended people go to<input value={st.users.suspendedBaseDN} onChange={(e) => p.patch("users", { suspendedBaseDN: e.target.value })} /></label>
      <label>Groups are in<input value={st.groups.baseDN} onChange={(e) => p.patch("groups", { baseDN: e.target.value })} /></label>
      <label>Administrators group<input value={st.admin.groupDN} onChange={(e) => p.patch("admin", { groupDN: e.target.value })} /></label>
      <p className="sub">{rep.adminGroupExists ? "This group exists already." : "This group doesn't exist yet and will be created."}</p>
      <label>First administrator (a person in the imported data)
        <input value={p.admin} list="import-admins" onChange={(e) => p.setAdmin(e.target.value)} autoComplete="off" />
        <datalist id="import-admins">{rep.adminCandidates.map((a) => <option key={a} value={a} />)}</datalist>
      </label>
      <label className="check"><input type="checkbox" checked={st.unix.enabled} onChange={(e) => p.patch("unix", { enabled: e.target.checked })} /> This directory holds Linux accounts</label>
      <label className="check"><input type="checkbox" checked={p.features.memberOf} onChange={(e) => p.setFeatures({ ...p.features, memberOf: e.target.checked })} /> Show each person's groups (memberOf)</label>
      <label className="check"><input type="checkbox" checked={p.features.refint} onChange={(e) => p.setFeatures({ ...p.features, refint: e.target.checked })} /> Keep groups tidy when someone is deleted (referential integrity)</label>
      <label className="check"><input type="checkbox" checked={p.keep} onChange={(e) => p.setKeep(e.target.checked)} /> Keep the old directory manager's name and password for the new directory (when it is inside this domain)</label>

      <h3>What will happen</h3>
      <ul>
        <li>A new directory <code>{rep.suffix}</code> is created on this server, in a data folder of its own.</li>
        <li>Every entry is copied. Nothing on either side is deleted, and you can run the copy again to catch up.</li>
        <li>The copy is checked entry by entry. Only if it matches is the directory added to Dapper.</li>
      </ul>
      <label className="check"><input type="checkbox" checked={p.ok} onChange={(e) => p.setOk(e.target.checked)} /> I approve these changes</label>
      {p.err && <Notice kind="error">{p.err}</Notice>}
      <div className="formactions">
        <button onClick={p.onBack}>Back</button>
        <button className="primary" disabled={blocked || !p.ok || p.busy} onClick={p.onStart}>Copy the directory</button>
      </div>
    </>
  );
}

function Progress({ job, onFinished, onBack, again, canAgain }: { job: ImportJob; onFinished: () => void; onBack: () => void; again: () => void; canAgain: boolean }) {
  const r = job.result;
  const pct = job.total ? Math.round((100 * job.done) / job.total) : 0;
  return (
    <div className="panel">
      <h2>Import</h2>
      {job.running && (
        <>
          <p>{job.phase}…</p>
          <progress max={100} value={pct} aria-label="Import progress" />
        </>
      )}
      {job.error && <Notice kind="error">{job.error}</Notice>}
      {r && (
        <>
          <Notice kind={r.verified && r.registered ? "ok" : "warn"}>
            {r.verified ? `Copied and checked: all ${r.identical} entries on the new directory match the old one.` : "The copy doesn't match the old directory yet. Details are below; you can run it again."}
          </Notice>
          <p>{r.sourceEntries} entries read. {r.added} added, {r.updated} brought up to date, {r.unchanged} already the same, {r.skipped} left out, {r.failed} failed.</p>
          {r.failures && r.failures.length > 0 && <ul>{r.failures.map((f) => <li key={f}><code>{f}</code></li>)}</ul>}
          {r.mismatched > 0 && <p>{r.mismatched} entries differ, for example <code>{r.mismatchSample?.[0]}</code>.</p>}
          {r.extras > 0 && <p>{r.extras} entries exist on the new directory that aren't on the old one, for example <code>{r.extrasSample?.[0]}</code>.</p>}
          {r.registered && <p>“{r.name}” is now on Dapper's sign-in page.</p>}
          {r.managerPassword && (
            <>
              <Notice kind="warn">Save this password now. It is shown only this once.</Notice>
              <p className="sub">Directory manager for <code>{r.suffix}</code>. Sign in as <code>{r.managerDN}</code>.</p>
              <SecretBox value={r.managerPassword} />
            </>
          )}
          {r.managerKept && <p className="sub">The directory manager is the old one, with the same password.</p>}
          {r.checklist && r.checklist.length > 0 && (
            <div className="panel">
              <h3>Now move your machines over</h3>
              <ol>{r.checklist.map((c) => <li key={c}>{c}</li>)}</ol>
              <div className="formactions"><button onClick={() => navigator.clipboard?.writeText(r.checklist!.map((c, i) => `${i + 1}. ${c}`).join("\n"))}>Copy the checklist</button></div>
            </div>
          )}
        </>
      )}
      <div className="formactions">
        {!job.running && !r?.registered && <button onClick={onBack}>Back</button>}
        {!job.running && canAgain && <button onClick={again}>Copy again</button>}
        {!job.running && <button className="primary" onClick={onFinished}>Done</button>}
      </div>
    </div>
  );
}
