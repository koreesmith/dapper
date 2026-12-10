import { useEffect, useState } from "react";
import { api, DirectoryChoice } from "./api";

const KEY = "dapper-directory";

const remembered = () => { try { return localStorage.getItem(KEY) ?? ""; } catch { return ""; } };

/**
 * Which directory to sign in to. With one directory (every install that has not added another) the list is empty
 * and nothing is shown. The last choice is remembered on this device.
 */
export function useDirectories() {
  const [list, setList] = useState<DirectoryChoice[]>([]);
  const [typed, setTyped] = useState(false); // the server keeps its directory names private: the name is typed
  const [id, setIdState] = useState(remembered());
  useEffect(() => {
    api.directories().then((r) => {
      setList(r.directories);
      setTyped(!!r.typed);
      // A remembered directory that no longer exists falls back to the first one. A typed name is never remembered,
      // so a shared computer doesn't keep the name of a directory the server is keeping private.
      setIdState((cur) => (r.typed ? "" : r.directories.some((d) => d.id === cur) ? cur : r.directories[0]?.id ?? ""));
    }).catch(() => {});
  }, []);
  const setId = (v: string) => { setIdState(v); if (typed) return; try { localStorage.setItem(KEY, v); } catch { /* the choice lasts this visit only */ } };
  return { list, typed, id, setId };
}

/** The choice itself: a labelled list, shown only when there is something to choose. */
export function DirectoryField({ list, typed, id, setId }: { list: DirectoryChoice[]; typed: boolean; id: string; setId: (v: string) => void }) {
  if (typed) {
    return (
      <>
        <label>Directory
          <input value={id} onChange={(e) => setId(e.target.value)} autoComplete="off" autoCapitalize="none" spellCheck={false} required aria-describedby="directory-hint" />
        </label>
        <p id="directory-hint" className="sub">Type the name of your directory, as you were given it.</p>
      </>
    );
  }
  if (list.length < 2) return null;
  return (
    <label>Directory
      <select value={id} onChange={(e) => setId(e.target.value)}>
        {list.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
      </select>
    </label>
  );
}
