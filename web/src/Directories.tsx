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
  const [id, setIdState] = useState(remembered());
  useEffect(() => {
    api.directories().then((r) => {
      setList(r.directories);
      // A remembered directory that no longer exists falls back to the first one.
      setIdState((cur) => (r.directories.some((d) => d.id === cur) ? cur : r.directories[0]?.id ?? ""));
    }).catch(() => {});
  }, []);
  const setId = (v: string) => { setIdState(v); try { localStorage.setItem(KEY, v); } catch { /* the choice lasts this visit only */ } };
  return { list, id, setId };
}

/** The choice itself: a labelled list, shown only when there is something to choose. */
export function DirectoryField({ list, id, setId }: { list: DirectoryChoice[]; id: string; setId: (v: string) => void }) {
  if (list.length < 2) return null;
  return (
    <label>Directory
      <select value={id} onChange={(e) => setId(e.target.value)}>
        {list.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
      </select>
    </label>
  );
}
