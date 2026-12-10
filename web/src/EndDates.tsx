import { useEffect, useState } from "react";
import { api, LifecycleInfo } from "./api";
import { href } from "./router";
import { Notice } from "./ui";

/** Today as 2027-01-31 in UTC, the day end dates are counted in. */
export const todayUTC = () => new Date().toISOString().slice(0, 10);

/** "31 January 2027" for a stored date. */
export const niceDate = (d: string) =>
  new Date(d + "T00:00:00Z").toLocaleDateString(undefined, { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" });

/** The date box used wherever an end date is chosen. Empty means no end date. */
export function EndDateInput({ value, onChange, label = "Ends on", hint }: { value: string; onChange: (v: string) => void; label?: string; hint?: string }) {
  return (
    <label>{label} <span className="sub">(optional)</span>
      <input type="date" value={value} min={todayUTC()} onChange={(e) => onChange(e.target.value)} />
      {hint && <span className="sub">{hint}</span>}
    </label>
  );
}

/** Shows an end date with a way to change or clear it, for an account or one membership. */
export function EndDateEditor({ current, what, onSave }: { current?: string; what: string; onSave: (date: string) => Promise<void> }) {
  const [open, setOpen] = useState(false);
  const [val, setVal] = useState(current ?? "");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  useEffect(() => setVal(current ?? ""), [current]);
  const save = async (d: string) => {
    setBusy(true); setErr("");
    try { await onSave(d); setOpen(false); } catch (x) { setErr((x as Error).message); } finally { setBusy(false); }
  };
  if (!open) {
    return (
      <span>
        {current ? <>until <strong>{niceDate(current)}</strong> </> : null}
        <button type="button" className="plain" onClick={() => setOpen(true)}>{current ? "Change end date" : "Set end date"}<span className="sr-only"> for {what}</span></button>
      </span>
    );
  }
  return (
    <span className="inline">
      <input type="date" aria-label={`End date for ${what}`} value={val} min={todayUTC()} onChange={(e) => setVal(e.target.value)} />
      <button type="button" disabled={busy || !val} onClick={() => save(val)}>Save</button>
      {current && <button type="button" disabled={busy} onClick={() => save("")}>Remove end date</button>}
      <button type="button" className="plain" onClick={() => { setOpen(false); setErr(""); }}>Cancel</button>
      {err && <Notice kind="error">{err}</Notice>}
    </span>
  );
}

/** The settings and status for end dates, on the Email page next to the other reminders. */
export function EndDatesPanel() {
  const [info, setInfo] = useState<LifecycleInfo | null>(null);
  const [msg, setMsg] = useState<{ kind: "ok" | "error"; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const load = () => api.lifecycle().then(setInfo).catch((x) => setMsg({ kind: "error", text: (x as Error).message }));
  useEffect(() => { load(); }, []);
  if (!info) return <div className="panel"><h3>Account end dates</h3>{msg ? <Notice kind={msg.kind}>{msg.text}</Notice> : <p className="sub">Loading…</p>}</div>;

  const save = async (b: { remindPerson: boolean; remindAdmins: boolean }) => {
    setBusy(true); setMsg(null);
    try { await api.saveLifecycle(b); await load(); } catch (x) { setMsg({ kind: "error", text: (x as Error).message }); } finally { setBusy(false); }
  };
  const run = async () => {
    setBusy(true); setMsg(null);
    try {
      const r = await api.runLifecycle();
      const parts = [`${r.suspended} account${r.suspended === 1 ? "" : "s"} suspended`, `${r.removed} membership${r.removed === 1 ? "" : "s"} removed`, `${r.reminded} reminder${r.reminded === 1 ? "" : "s"} sent`];
      setMsg({ kind: r.skipped.length ? "error" : "ok", text: "Checked. " + parts.join(", ") + "." + (r.skipped.length ? " Not done: " + r.skipped.join("; ") + "." : "") });
      await load();
    } catch (x) { setMsg({ kind: "error", text: (x as Error).message }); } finally { setBusy(false); }
  };
  return (
    <div className="panel">
      <h3>Account end dates</h3>
      <p className="sub">
        An account or a group membership can have an end date. On the day after it, Dapper suspends the account the way this directory is set to suspend people (nothing is deleted),
        or removes the membership, and records it on the Activity page. Dapper checks every few hours, counting days in UTC.
      </p>
      <label><input type="checkbox" checked={info.remindPerson} disabled={busy} onChange={(e) => save({ remindPerson: e.target.checked, remindAdmins: info.remindAdmins })} /> Email people {info.reminderDays} days before their account ends</label>
      <label><input type="checkbox" checked={info.remindAdmins} disabled={busy} onChange={(e) => save({ remindPerson: info.remindPerson, remindAdmins: e.target.checked })} /> Email the administrators a list of what ends in the next {info.reminderDays} days</label>
      {(info.remindPerson || info.remindAdmins) && !info.mailOn && <Notice kind="warn">Email isn't set up yet, so no reminders can be sent.</Notice>}
      {!info.memberEnds && <p className="sub">Member end dates need a small addition to the directory server's schema. Account end dates work without it. An administrator can add it on the Server page.</p>}
      {info.last.at && (
        <p className="sub">Last check: {new Date(info.last.at).toLocaleString()}: {info.last.suspended ?? 0} suspended, {info.last.removed ?? 0} removed, {info.last.reminded ?? 0} reminders sent.
          {info.last.error ? ` It reported: ${info.last.error}.` : ""}{info.last.skipped && info.last.skipped.length > 0 ? ` Not done: ${info.last.skipped.join("; ")}.` : ""}</p>
      )}
      {msg && <Notice kind={msg.kind}>{msg.text}</Notice>}
      <div className="formactions"><button disabled={busy} onClick={run}>Check now</button></div>
      <h4>Coming up</h4>
      {info.upcoming.length === 0 ? <p className="sub">No accounts or memberships have an end date.</p> : (
        <table className="users">
          <thead><tr><th>Ends</th><th>What</th><th>Who</th></tr></thead>
          <tbody>
            {info.upcoming.map((u) => (
              <tr key={u.kind + u.dn + (u.groupDn ?? "") + u.name}>
                <td>{niceDate(u.date)}{u.daysLeft < 0 ? " (passed)" : ""}</td>
                <td>{u.kind === "account" ? "Account" : `Membership of ${u.group}`}</td>
                <td>{u.kind === "account" ? <a className="rowlink" href={href("#/person", u.dn)}>{u.name}</a> : u.name}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
