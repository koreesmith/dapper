import { useEffect, useState } from "react";
import { EndDateInput } from "./EndDates";
import { api, Attrs, GroupSummary, Me, Unit } from "./api";
import { unitLabel } from "./Units";
import { Notice, SecretBox } from "./ui";
import { href } from "./router";

const slug = (s: string) => s.toLowerCase().normalize("NFD").replace(/[̀-ͯ]/g, "").replace(/[^a-z0-9]+/g, "");

export function NewPerson({ me }: { me: Me }) {
  const [first, setFirst] = useState("");
  const [last, setLast] = useState("");
  const [username, setUsername] = useState("");
  const [usernameEdited, setUsernameEdited] = useState(false);
  const [email, setEmail] = useState("");
  const [phone, setPhone] = useState("");
  const [title, setTitle] = useState("");
  const [endDate, setEndDate] = useState("");
  const [mode, setMode] = useState<"generate" | "set">("generate");
  const [password, setPassword] = useState("");
  const [home, setHome] = useState("");
  const [homeEdited, setHomeEdited] = useState(false);
  const [shell, setShell] = useState(me.features.defaultShell);
  const [uid, setUid] = useState("");
  const [sshKey, setSshKey] = useState("");
  const [groups, setGroups] = useState<GroupSummary[]>([]);
  const [chosen, setChosen] = useState<string[]>([]);
  const [units, setUnits] = useState<Unit[]>([]);
  const [ou, setOu] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [welcome, setWelcome] = useState(true);
  const [created, setCreated] = useState<{ dn: string; username: string; pw?: string; welcome?: { sent: boolean; message: string } } | null>(null);

  useEffect(() => { if (me.features.groups) api.assignableGroups().then(setGroups).catch(() => {}); }, [me.features.groups]);
  useEffect(() => { api.units().then((r) => setUnits(r.units)).catch(() => {}); }, []);
  useEffect(() => {
    if (me.features.unix && !homeEdited) setHome(me.features.homePattern.replace("%u", username));
  }, [username, homeEdited, me.features.unix, me.features.homePattern]);
  useEffect(() => {
    if (!usernameEdited) setUsername(first && last ? `${slug(first)}.${slug(last)}` : slug(first || last));
  }, [first, last, usernameEdited]);

  const welcomeOn = !!me.features.email && welcome && email.trim() !== "";

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true); setErr("");
    const attrs: Attrs = { givenName: [first], sn: [last] };
    if (email) attrs.mail = [email];
    if (phone) attrs.telephoneNumber = [phone];
    if (title) attrs.title = [title];
    if (me.features.unix) {
      attrs.homeDirectory = [home];
      attrs.loginShell = [shell];
      if (uid.trim()) attrs.uidNumber = [uid.trim()];
      if (me.features.sshKeys && sshKey.trim()) attrs.sshPublicKey = [sshKey.trim()];
    }
    try {
      const r = await api.createPerson({ username, attrs, password: mode === "set" ? password : undefined, groups: chosen, ou: ou || undefined, sendWelcome: welcomeOn, endDate: endDate || undefined });
      setCreated({ dn: r.dn, username: r.username, pw: r.temporaryPassword, welcome: r.welcome });
    } catch (x) { setErr((x as Error).message); } finally { setBusy(false); }
  };

  if (created) {
    return (
      <div className="page narrow">
        <div className="panel">
          <h2>{first} {last} was added</h2>
          {created.welcome && <Notice kind={created.welcome.sent ? "ok" : "warn"}>{created.welcome.message}</Notice>}
          {created.pw ? (
            <>
              <p>{created.welcome?.sent ? "You can also give them this temporary password, in case the email doesn't reach them" : "Give them this temporary password"} so they can sign in as <strong>{created.username}</strong>. It won't be shown again.</p>
              <SecretBox value={created.pw} />
            </>
          ) : <p>They can sign in as <strong>{created.username}</strong> with the password you set.</p>}
          <div className="formactions">
            <a className="btn primary" href={href("#/person", created.dn)}>View account</a>
            <a className="btn" href="#/people" onClick={() => setCreated(null)}>Back to people</a>
            <button onClick={() => { setCreated(null); setFirst(""); setLast(""); setEmail(""); setPhone(""); setTitle(""); setEndDate(""); setPassword(""); setUsernameEdited(false); setHomeEdited(false); setUid(""); setSshKey(""); setChosen([]); }}>Add another</button>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="page narrow">
      <p><a href="#/people">← Back to people</a></p>
      <h2>New person</h2>
      <form className="panel" onSubmit={submit}>
        <div className="grid2">
          <label>First name *<input value={first} onChange={(e) => setFirst(e.target.value)} required autoFocus /></label>
          <label>Last name *<input value={last} onChange={(e) => setLast(e.target.value)} required /></label>
        </div>
        <label>Username *
          <input value={username} onChange={(e) => { setUsername(e.target.value.toLowerCase()); setUsernameEdited(true); }} required pattern="[a-z0-9][a-z0-9._\-]{1,31}"
            title="2–32 characters: lowercase letters, numbers, dots, dashes or underscores" />
          <span className="sub">What they type to sign in. Suggested from their name.</span>
        </label>
        <div className="grid2">
          <label>Email<input type="email" value={email} onChange={(e) => setEmail(e.target.value)} /></label>
          <label>Phone<input type="tel" value={phone} onChange={(e) => setPhone(e.target.value)} /></label>
        </div>
        <label>Job title<input value={title} onChange={(e) => setTitle(e.target.value)} /></label>
        <EndDateInput value={endDate} onChange={setEndDate} label="Account ends on" hint="The day after, the account is suspended. Nothing is deleted." />

        {units.length > 1 && (
          <label>Unit
            <select value={ou} onChange={(e) => setOu(e.target.value)}>
              {units.map((u) => <option key={u.dn} value={u.root ? "" : u.dn}>{unitLabel(u)}</option>)}
            </select>
          </label>
        )}

        {me.features.unix && (
          <fieldset>
            <legend>Linux login</legend>
            <p className="sub">This account will work for logins on your Linux servers. A private group named <strong>{username || "…"}</strong> is created with it.</p>
            <div className="grid2">
              <label>Home directory<input value={home} onChange={(e) => { setHome(e.target.value); setHomeEdited(true); }} required /></label>
              <label>Login shell<input value={shell} onChange={(e) => setShell(e.target.value)} required /></label>
            </div>
            <label>User ID (UID)
              <input value={uid} onChange={(e) => setUid(e.target.value.replace(/\D/g, ""))} inputMode="numeric" placeholder="Assigned automatically" />
              <span className="sub">Leave blank to use the next free number in your configured range.</span>
            </label>
            {me.features.sshKeys && (
              <label>SSH public key (optional)
                <textarea rows={2} value={sshKey} onChange={(e) => setSshKey(e.target.value)} spellCheck={false} placeholder="ssh-ed25519 AAAA… name@computer" />
              </label>
            )}
          </fieldset>
        )}

        {groups.length > 0 && (
          <fieldset>
            <legend>Groups</legend>
            {groups.map((g) => (
              <label className="inline" key={g.dn}>
                <input type="checkbox" checked={chosen.includes(g.dn)}
                  onChange={(e) => setChosen(e.target.checked ? [...chosen, g.dn] : chosen.filter((x) => x !== g.dn))} /> {g.name}{g.admin && <span className="sub"> — administrators: can manage everyone</span>}
              </label>
            ))}
          </fieldset>
        )}

        <fieldset>
          <legend>Password</legend>
          <label className="inline"><input type="radio" checked={mode === "generate"} onChange={() => setMode("generate")} /> Generate a temporary password for me</label>
          <label className="inline"><input type="radio" checked={mode === "set"} onChange={() => setMode("set")} /> I'll choose one</label>
          {mode === "set" && (
            <label>Password (at least {me.features.passwordMinLength} characters)
              <input type="text" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="off" minLength={me.features.passwordMinLength} required />
            </label>
          )}
        </fieldset>

        {me.features.email && (
          <label className="inline">
            <input type="checkbox" checked={welcome} disabled={email.trim() === ""} onChange={(e) => setWelcome(e.target.checked)} /> Email them a welcome message with a link to choose their own password
            {email.trim() === "" && <span className="sub"> (enter an email address first)</span>}
          </label>
        )}

        {err && <Notice kind="error">{err}</Notice>}
        <div className="formactions">
          <button className="primary" disabled={busy}>{busy ? "Creating…" : "Create account"}</button>
          <a className="btn" href="#/people">Cancel</a>
        </div>
      </form>
    </div>
  );
}
