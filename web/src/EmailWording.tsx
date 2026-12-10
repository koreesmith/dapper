import { useEffect, useRef, useState } from "react";
import { api, DirectoryRow, EmailKindView, EmailWording as Wording } from "./api";
import { Notice } from "./ui";

type Edit = { subject: string; body: string };
type Msg = { kind: "ok" | "error"; text: string };

/** The words of the emails Dapper sends, per directory: edit, preview with made-up values, send a test, restore. */
export function EmailWording() {
  const [dirs, setDirs] = useState<DirectoryRow[]>([]);
  const [dir, setDir] = useState("");
  const [w, setW] = useState<Wording | null>(null);
  const [edits, setEdits] = useState<Record<string, Edit>>({});
  const [fromName, setFromName] = useState("");
  const [msg, setMsg] = useState<Msg | null>(null);
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [shown, setShown] = useState<Record<string, { subject: string; body: string; from: string } | Msg>>({});

  useEffect(() => { api.adminDirectories().then((r) => setDirs(r.directories)).catch(() => {}); }, []);
  const load = (id: string) => {
    setW(null); setMsg(null); setShown({}); setDirty(false);
    api.emailWording(id).then((r) => {
      setW(r); setFromName(r.fromName);
      setEdits(Object.fromEntries(r.kinds.map((k) => [k.id, { subject: k.subject, body: k.body }])));
    }).catch((x) => setMsg({ kind: "error", text: (x as Error).message }));
  };
  useEffect(() => { load(dir); }, [dir]);

  if (!w) return <div className="panel">{msg ? <Notice kind={msg.kind}>{msg.text}</Notice> : "Loading the email wording…"}</div>;

  const edit = (id: string, p: Partial<Edit>) => { setEdits({ ...edits, [id]: { ...edits[id], ...p } }); setDirty(true); setMsg(null); const { [id]: _drop, ...rest } = shown; setShown(rest); };
  const save = async () => {
    setBusy(true); setMsg(null);
    try {
      await api.saveEmailWording(dir, fromName, edits);
      setMsg({ kind: "ok", text: `Saved for ${w.directory.name}. New messages use this wording right away.` });
      setDirty(false);
      const r = await api.emailWording(dir); setW(r);
    } catch (x) { setMsg({ kind: "error", text: (x as Error).message }); } finally { setBusy(false); }
  };
  const payload = (k: EmailKindView) => ({ kind: k.id, subject: edits[k.id].subject, body: edits[k.id].body, fromName });
  const preview = async (k: EmailKindView) => {
    try { setShown({ ...shown, [k.id]: await api.previewEmail(dir, payload(k)) }); }
    catch (x) { setShown({ ...shown, [k.id]: { kind: "error", text: (x as Error).message } }); }
  };
  const test = async (k: EmailKindView) => {
    setBusy(true);
    try {
      const r = await api.testEmail(dir, payload(k));
      setShown({ ...shown, [k.id]: { kind: "ok", text: `A test was sent to ${r.sentTo}. It uses made-up values and its link goes nowhere.` } });
    } catch (x) { setShown({ ...shown, [k.id]: { kind: "error", text: (x as Error).message } }); } finally { setBusy(false); }
  };

  return (
    <div className="panel" id="email-wording">
      <h3>Email wording</h3>
      <p className="sub">Change what the emails say, for one directory at a time. Dapper fills in the parts in curly braces, such as {"{link}"}, when it sends. Nothing here can put a password in an email.</p>
      {dirs.length > 1 && (
        <label>Directory
          <select value={dir || dirs.find((d) => d.current)?.id || ""} onChange={(e) => { if (dirty && !confirm("Leave without saving your changes?")) return; setDir(e.target.value); }}>
            {dirs.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
          </select>
        </label>
      )}
      {msg && <Notice kind={msg.kind}>{msg.text}</Notice>}
      <label>Name to send as, for {w.directory.name}
        <input value={fromName} onChange={(e) => { setFromName(e.target.value); setDirty(true); }} placeholder={w.serverFromName} />
        <span className="sub">Shown as the sender, and used for {"{site}"}. Leave empty to use “{w.serverFromName}”, set above.</span>
      </label>
      {w.kinds.map((k) => <Kind key={k.id} k={k} e={edits[k.id]} shown={shown[k.id]} busy={busy} mailOn={w.enabled}
        onEdit={(p) => edit(k.id, p)} onPreview={() => preview(k)} onTest={() => test(k)}
        onRestore={() => { edit(k.id, { subject: k.defaultSubject, body: k.defaultBody }); }} />)}
      <div className="formactions"><button className="primary" disabled={busy || !dirty} onClick={save}>Update email wording</button></div>
    </div>
  );
}

function Kind(p: {
  k: EmailKindView; e: Edit; shown?: { subject: string; body: string; from: string } | Msg; busy: boolean; mailOn: boolean;
  onEdit: (x: Partial<Edit>) => void; onPreview: () => void; onTest: () => void; onRestore: () => void;
}) {
  const { k, e } = p;
  const bodyRef = useRef<HTMLTextAreaElement>(null);
  const isDefault = e.subject === k.defaultSubject && e.body === k.defaultBody;
  const insert = (name: string) => {
    const t = bodyRef.current, at = `{${name}}`;
    if (!t) { p.onEdit({ body: e.body + at }); return; }
    const s = t.selectionStart ?? e.body.length, en = t.selectionEnd ?? s;
    p.onEdit({ body: e.body.slice(0, s) + at + e.body.slice(en) });
    requestAnimationFrame(() => { t.focus(); t.setSelectionRange(s + at.length, s + at.length); });
  };
  const s = p.shown as ({ subject: string; body: string; from: string } & Partial<Msg>) | undefined;
  return (
    <details className="panel">
      <summary><strong>{k.title}</strong>{!isDefault && <> <span className="badge on">Changed</span></>}</summary>
      <p className="sub">{k.when}</p>
      <label>Subject<input value={e.subject} onChange={(x) => p.onEdit({ subject: x.target.value })} /></label>
      <label>Message<textarea ref={bodyRef} rows={12} value={e.body} onChange={(x) => p.onEdit({ body: x.target.value })} style={{ maxWidth: "100%" }} spellCheck /></label>
      <p className="sub">Add a value (click to insert at the cursor):</p>
      <ul className="chips">
        {k.placeholders.map((ph) => (
          <li key={ph.name}><button type="button" title={ph.help} onClick={() => insert(ph.name)}>{`{${ph.name}}`}{(k.required ?? []).includes(ph.name) ? " (required)" : ""}</button></li>
        ))}
      </ul>
      <details className="advanced"><summary>What each value means</summary>
        <ul>{k.placeholders.map((ph) => <li key={ph.name}><code>{`{${ph.name}}`}</code>: {ph.help}</li>)}</ul>
      </details>
      {s && s.kind && <Notice kind={s.kind}>{s.text}</Notice>}
      {s && !s.kind && (
        <div className="panel" aria-label={`Preview of ${k.title}`}>
          <p className="sub">Preview, with made-up values. From: {s.from}</p>
          <p><strong>{s.subject}</strong></p>
          <pre style={{ whiteSpace: "pre-wrap", margin: 0 }}>{s.body}</pre>
        </div>
      )}
      <div className="formactions">
        <button type="button" disabled={p.busy} onClick={p.onPreview}>Preview</button>
        <button type="button" disabled={p.busy || !p.mailOn} onClick={p.onTest} title={p.mailOn ? "" : "Turn email on first"}>Send me a test</button>
        <button type="button" disabled={isDefault} onClick={p.onRestore}>Restore default</button>
      </div>
    </details>
  );
}
