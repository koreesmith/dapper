import { useEffect, useState } from "react";
import { api, PasskeyInfo, PasskeyState } from "./api";
import { Modal, Notice } from "./ui";
import { createPasskey, deviceProblem, whyNotHere } from "./webauthn";

const when = (iso?: string) => (iso ? new Date(iso).toLocaleString([], { dateStyle: "medium", timeStyle: "short" }) : "");

/** My account: the passkeys I can sign in with, and a way to add and remove them. */
export function PasskeysCard() {
  const [st, setSt] = useState<PasskeyState | null>(null);
  const [list, setList] = useState<PasskeyInfo[]>([]);
  const [name, setName] = useState("");
  const [pw, setPw] = useState("");
  const [msg, setMsg] = useState<{ kind: "ok" | "error"; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [removing, setRemoving] = useState<PasskeyInfo | null>(null);

  useEffect(() => { api.myPasskeys().then((r) => { setSt(r); setList(r.passkeys); }).catch((x) => setMsg({ kind: "error", text: (x as Error).message })); }, []);
  if (!st) return <div className="panel"><h3>Passkeys</h3>{msg ? <Notice kind="error">{msg.text}</Notice> : <p className="sub">Loading…</p>}</div>;

  // The server says whether it is set up for passkeys; this browser and this address may still not be able to use them.
  const here = st.available ? whyNotHere(st.origin) : "";
  const cannot = !st.available ? st.reason : here;

  const add = async (e: React.FormEvent) => {
    e.preventDefault(); setBusy(true); setMsg(null);
    try {
      const options = await api.beginPasskey(pw, name);
      setPw("");
      const cred = await createPasskey(options);
      const r = await api.finishPasskey(cred);
      setList(r.passkeys); setName("");
      setMsg({ kind: "ok", text: "The passkey was added. You can use it to sign in from now on." });
    } catch (x) { setMsg({ kind: "error", text: deviceProblem(x, true) }); } finally { setBusy(false); }
  };

  return (
    <div className="panel" id="passkeys">
      <h3>Passkeys</h3>
      <p className="sub">A passkey lets you sign in with your fingerprint, face, screen lock or a security key, without typing a password. Your password keeps working too.</p>
      {list.length === 0 && <p className="sub">You haven't added a passkey yet.</p>}
      {list.length > 0 && (
        <ul className="plainlist" aria-label="My passkeys">
          {list.map((k) => (
            <li key={k.id} className="row">
              <span><strong>{k.name}</strong><br /><span className="sub">Added {when(k.created)}. {k.lastUsed ? `Last used ${when(k.lastUsed)}.` : "Not used yet."}</span></span>
              <button type="button" onClick={() => setRemoving(k)} aria-label={`Remove ${k.name}`}>Remove</button>
            </li>
          ))}
        </ul>
      )}
      {cannot ? <Notice kind="warn">{cannot}</Notice> : (
        <form onSubmit={add}>
          <h4>Add a passkey</h4>
          <label>Name it, so you can tell them apart
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Work laptop" maxLength={60} autoComplete="off" />
          </label>
          <label>Your password, to confirm it is you
            <input type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="current-password" />
          </label>
          <div className="formactions"><button className="primary" disabled={busy || !pw || list.length >= st.max}>{busy ? "Waiting for your device…" : "Add a passkey"}</button></div>
          {list.length >= st.max && <p className="sub">You have the most passkeys there can be ({st.max}). Remove one to add another.</p>}
        </form>
      )}
      {msg && <Notice kind={msg.kind}>{msg.text}</Notice>}
      {removing && (
        <Modal title="Remove this passkey?" onClose={() => setRemoving(null)}>
          <p>You won't be able to sign in with “{removing.name}” any more. You can add it again later.</p>
          <div className="formactions">
            <button className="danger" onClick={async () => {
              try { setList((await api.removePasskey(removing.id)).passkeys); setMsg({ kind: "ok", text: "The passkey was removed." }); }
              catch (x) { setMsg({ kind: "error", text: (x as Error).message }); }
              setRemoving(null);
            }}>Remove</button>
            <button onClick={() => setRemoving(null)}>Cancel</button>
          </div>
        </Modal>
      )}
    </div>
  );
}

/** A person's page, for administrators: how many passkeys they have, and a way to remove them all (a lost device). */
export function PersonPasskeys({ dn, name }: { dn: string; name: string }) {
  const [count, setCount] = useState<number | null>(null);
  const [ask, setAsk] = useState(false);
  const [msg, setMsg] = useState<{ kind: "ok" | "error"; text: string } | null>(null);
  useEffect(() => { api.userPasskeys(dn).then((r) => setCount(r.count)).catch(() => setCount(null)); }, [dn]);
  if (count === null) return null;
  return (
    <div className="panel" id="person-passkeys">
      <h3>Passkeys</h3>
      <p className="sub">{count === 0 ? "No passkeys." : `${count} passkey${count === 1 ? "" : "s"}.`} {count > 0 && "Remove them if the device was lost or stolen. Their password is not changed."}</p>
      {msg && <Notice kind={msg.kind}>{msg.text}</Notice>}
      {count > 0 && <button type="button" onClick={() => setAsk(true)}>Remove all passkeys…</button>}
      {ask && (
        <Modal title="Remove all passkeys?" onClose={() => setAsk(false)}>
          <p>{name} will no longer be able to sign in with a passkey, on any device. They can still sign in with their password and can add a passkey again.</p>
          <div className="formactions">
            <button className="danger" onClick={async () => {
              try { const r = await api.removeUserPasskeys(dn); setCount(0); setMsg({ kind: "ok", text: `Removed ${r.removed} passkey${r.removed === 1 ? "" : "s"}.` }); }
              catch (x) { setMsg({ kind: "error", text: (x as Error).message }); }
              setAsk(false);
            }}>Remove all</button>
            <button onClick={() => setAsk(false)}>Cancel</button>
          </div>
        </Modal>
      )}
    </div>
  );
}
