export interface Entry { dn: string; attrs: Record<string, string[]> }
export interface Change { op: "add" | "replace" | "delete"; attr: string; values: string[] }

export interface Field {
  attr: string; label: string; type: "text" | "email" | "tel" | "textarea" | "path" | "sshkey"; multi: boolean;
  required?: boolean; userVisible: boolean; userEditable: boolean; feature?: string; readOnly?: boolean;
}
export interface FieldValue extends Field { values: string[] }
export type Attrs = Record<string, string[]>;

export interface Features {
  groups: boolean; suspendByMove: boolean; passwordMinLength: number;
  unix: boolean; sshKeys: boolean; homePattern: string; defaultShell: string; email?: boolean;
  /** How many directories this Dapper holds; the directory's name is shown in the header when more than one. */
  directories?: number;
}
export interface DirectoryChoice { id: string; name: string }
export interface Me { dn: string; name: string; isAdmin: boolean; serverAdmin?: boolean; features: Features; directory?: { id: string; name: string; suffix: string } }

export interface User {
  dn: string; username: string; name: string; email: string; phones: string[] | null;
  title?: string; department?: string; suspended: boolean; hasPhoto?: boolean;
}
export interface UserPage { users: User[]; total: number; page: number; pageSize: number; truncated: boolean }
export interface UserQuery { q: string; sort: string; dir: "asc" | "desc"; status: string; page: number; pageSize: number }

export interface EndItem { kind: "account" | "membership"; name: string; dn: string; group?: string; groupDn?: string; date: string; daysLeft: number }
export interface LifecycleInfo {
  remindPerson: boolean; remindAdmins: boolean; mailOn: boolean; reminderDays: number; memberEnds: boolean; upcoming: EndItem[];
  last: { at?: string; suspended?: number; removed?: number; reminded?: number; skipped?: string[]; error?: string };
}

export type GroupKind = "shared" | "linux" | "personal";
export interface PersonDetail {
  dn: string; username: string; name: string; suspended: boolean; isSelf: boolean; ou?: string; hasPhoto?: boolean; endDate?: string;
  fields: FieldValue[]; groups: { dn: string; name: string; kind: GroupKind; primary?: boolean; endDate?: string }[];
}
export interface Unit { dn: string; name: string; parent?: string; depth: number; people: number; children: number; root?: boolean }
export interface CertInfo { subject: string; issuer: string; notBefore: string; notAfter: string; daysLeft: number; expired: boolean; names: string[]; selfSigned: boolean }
export interface ServerConfig {
  database: string; suffix: string; rootDN: string; serviceAccount: string;
  schemas: string[]; sshKeysSchema: boolean; endDatesSchema: boolean;
  indexes: { raw: string; attrs: string[]; types: string[] }[];
  acl: string[];
  tls: { cert: string; key: string; ca: string; ciphers?: string; served?: CertInfo; servedError?: string };
  replication: { serverID: string[]; syncrepl: string[]; mirrorMode: boolean; provider: boolean; contextCSN: string[] };
}
export interface ServerChange { kind: string; attr?: string; types?: string[]; rules?: string[]; cert?: string; key?: string; ca?: string; confirmed?: boolean }
export interface ServerPreview { summary: string[]; warnings: string[]; ldif: string }
export interface Profile { dn: string; username: string; name: string; fields: FieldValue[]; groups: string[]; hasPhoto?: boolean; canChangePhoto?: boolean }
export interface GroupSummary { dn: string; name: string; kind: GroupKind; gid?: string; members: number; admin?: boolean }
export interface GroupPage { groups: GroupSummary[]; total: number; page: number; pageSize: number; counts: Partial<Record<GroupKind, number>> }
export interface GroupQuery { kind?: string; q?: string; page?: number; pageSize?: number }
export interface GroupMember { dn: string; username: string; name: string; endDate?: string }
export interface GroupDetail { dn: string; name: string; kind: GroupKind; gid?: string; members: GroupMember[]; primaryMembers: GroupMember[]; protected?: string }
export interface SettingsIO {
  ldap: { url: string; startTLS: boolean; skipVerify: boolean; bindDN: string; bindPassword?: string; bindPasswordSet?: boolean };
  users: { baseDN: string; loginAttributes: string[]; suspendedBaseDN: string; objectClasses: string[]; rdnAttribute: string };
  groups: { baseDN: string; objectClass: string; memberAttribute: string };
  admin: { groupDN: string };
  password: { minLength: number };
  session: { idleMinutes: number; maxHours: number };
  unix: { enabled: boolean; uidMin: number; uidMax: number; homePattern: string; defaultShell: string; shadow: boolean; sshKeys: boolean };
}
export interface MailSettings {
  enabled: boolean; host: string; port: number; security: "starttls" | "tls" | "none"; username: string; password?: string; passwordSet: boolean;
  from: string; fromName: string; skipVerify: boolean; publicURL: string; remindExpiry: boolean;
}
export interface ReminderStatus { rulesOn: boolean; days: number[]; lastRun?: string; lastSent?: number; lastError?: string }
export interface Check { key: string; ok: boolean; warn?: boolean; message: string; missing?: string }
export interface SettingsPayload { settings: SettingsIO; locked: Record<string, boolean>; checks: Check[]; fields: Field[] }
export interface SetupAdmin { mode: "existing" | "person" | "new"; username: string; givenName: string; sn: string; password: string }
export interface OverlayParam {
  key: string; label: string; type: "bool" | "text" | "number" | "multi"; hint?: string; default: string;
  options?: { value: string; label: string }[]; advanced?: boolean;
}
export interface OverlayView {
  id: string; name: string; summary: string; why: string; warning?: string; params: OverlayParam[];
  enabled: boolean | null; values: Record<string, string>; notes?: string[];
}
export interface OverlayState { unlocked: boolean; unlockError?: string; database?: string; suffix: string; overlays: OverlayView[]; directory?: { id: string; name: string; suffix: string } }
export interface OverlayRequest { overlay: string; action: "enable" | "update" | "disable"; values: Record<string, string>; dbDN?: string; confirmed?: boolean; refresh?: boolean }
export interface OverlayPreview {
  summary: string[]; warnings: string[]; unlocked: boolean; ldif: string; dataLDIF: string; commands: { config?: string; data?: string };
}
export interface FoundGroup { dn: string; name: string; members: number; class: string }
export interface FoundPerson { dn: string; username: string; name: string }
export interface GIDPerson { dn: string; username: string; name: string }
export interface GIDPreview {
  group: string; old: string; new: string; moving: GIDPerson[]; adopted: GIDPerson[]; conflict?: string; warnings: string[]; chgrpHint?: string;
}
export interface PersonGIDPreview { person: string; old: string; new: string; group: string; warnings: string[] }
export interface GIDFix { label: string; kind: "groupGID" | "personGID" | "createGroup"; groupDN?: string; personDN?: string; gid: string; groupName?: string }
export interface GIDIssue { kind: string; title: string; detail: string; fixes: GIDFix[] }
export interface ActivityEvent { time: string; actor: string; action: string; target?: string; detail?: Record<string, string>; directory?: string }
export interface ActivityPage { events: ActivityEvent[]; total: number; page: number; pageSize: number; directories?: { id: string; name: string }[] }
export interface PasswordPolicy {
  minLength: number; enforced: boolean; history?: number; maxAgeDays?: number; lockout?: boolean; maxFailures?: number;
  lockoutMinutes: number; expiresOn?: string; daysLeft?: number;
}
export interface ImportRow { row: number; username: string; name: string; status: "ready" | "created" | "error"; message?: string; temporaryPassword?: string }
export interface ImportResult { rows: ImportRow[]; ready: number; created: number; failed: number; total: number; dryRun: boolean }
export interface BulkResult { results: { dn: string; ok: boolean; message?: string }[]; done: number; failed: number }
export interface Discovery {
  ok: boolean; checks: Check[]; contexts?: string[];
  suggestions?: { usersBaseDN: string; groupsBaseDN: string; suspendedBaseDN: string; adminGroupDN: string };
  exists?: Record<string, boolean>;
  schema?: Record<string, boolean> | null;
  containers?: string[];
  unix?: { detected: boolean; accounts: number; highestUID: number; homePattern?: string; defaultShell?: string; shells?: string[] };
}

export interface BundledStatus { found: boolean; reachable?: boolean; host?: string; message?: string }
export interface BundledRequest {
  organization: string; domain: string; settings: SettingsIO; admin: SetupAdmin;
  features: { memberOf: boolean; refint: boolean }; confirmed?: boolean;
}
export interface BundledResult {
  ok: boolean; suffix: string; host: string; configDN: string; configPassword: string;
  managerDN: string; managerPassword: string; certificate: string;
}

export interface DirectoryRow { id: string; name: string; suffix: string; current: boolean }
export interface DirectoriesState { enabled: boolean; unlocked: boolean; hideList: boolean; directories: DirectoryRow[] }
export interface NewDirectoryResult { ok: boolean; id: string; name: string; suffix: string; host: string; managerDN: string; managerPassword: string }
export interface RemovePreview { id: string; name: string; suffix: string; people?: number; groups?: number; entries?: number; countError?: string; lastBackup?: string }

export interface ImportSource { url: string; startTLS: boolean; skipVerify: boolean; dn: string; password: string; suffix: string }
export interface ImportCheck {
  suffix: string; entries: number; kinds: Record<string, number>; unsupported: { kind: string; name: string; count: number; sample: string[] }[];
  affectedEntries: number; hashes: { scheme: string; count: number; supported: boolean }[]; plainText: number;
  notCarried: string[]; blockers: string[]; warnings: string[]; contexts: string[]; name: string; id: string;
  settings: SettingsIO; adminCandidates: string[]; adminGroupExists: boolean;
}
export interface ImportRequest {
  source: ImportSource; name: string; settings: SettingsIO; adminUsername: string; skipUnsupported: boolean; keepManager: boolean;
  features: { memberOf: boolean; refint: boolean }; confirmed?: boolean;
}
export interface DirectoryImportResult {
  sourceEntries: number; added: number; updated: number; unchanged: number; skipped: number; failed: number; failures?: string[];
  identical: number; mismatched: number; mismatchSample?: string[]; extras: number; extrasSample?: string[]; verified: boolean;
  managerDN: string; managerKept: boolean; id: string; name: string; suffix: string; registered: boolean; managerPassword?: string; checklist?: string[];
}
export interface ImportJob { running: boolean; phase: string; done: number; total: number; error?: string; result?: DirectoryImportResult }

export interface CertView { subject: string; issuer: string; notBefore: string; notAfter: string; daysLeft: number; expired: boolean; names: string[]; selfSigned: boolean }
export interface CAState { set: boolean; error?: string; cert?: CertView; pem?: string }
export interface ConnectInfo { dapperRun: boolean; migrating?: boolean; host?: string; suffix?: string; ldapPort?: string; ldapsPort?: string; certificate?: string; cert?: CertView }

export interface BackupItem {
  name: string; kind: "scheduled" | "manual" | "pre-restore" | "directory"; time: string; size: number;
  scope: "server" | "directory"; directories: { suffix: string; name?: string; entries: number }[];
}
export interface BackupsState {
  enabled: boolean; message?: string; backups?: BackupItem[]; directories?: DirectoryRow[]; problem?: string; requested?: boolean;
  status?: { lastAttempt: number; lastSuccess: string; lastError: string; intervalHours: number; keep: number; dataBytes: number; diskFreeBytes: number; image: string };
}

export interface MigCreds { sourceDN: string; sourcePassword: string; skipUnsupported?: boolean; keepManager?: boolean; confirmed?: boolean }
export interface MigCheck {
  suffix: string; entries: number; kinds: Record<string, number>;
  unsupported: { kind: string; name: string; count: number; sample: string[] }[]; affectedEntries: number;
  hashes: { scheme: string; count: number; supported: boolean }[]; plainText: number;
  carryOverlays: string[]; notCarried: string[]; overlaysKnown: boolean; blockers: string[]; warnings: string[];
  targetFound: boolean; host?: string;
}
export interface MigResult {
  sourceEntries: number; added: number; updated: number; unchanged: number; skipped: number; failed: number; failures?: string[];
  identical: number; mismatched: number; mismatchSample?: string[]; extras: number; extrasSample?: string[]; verified: boolean; carriedOverlays?: string[];
  managerDN?: string; managerKept?: boolean;
}
export interface MigJob { running: boolean; phase: string; done: number; total: number; error?: string; result?: MigResult }
export interface MigStatus {
  dapperRun: boolean; canRollback?: boolean; previousURL?: string; sourceURL?: string; job: MigJob; readyToSwitch: boolean; suffix: string;
  newServer?: { found: boolean; host?: string; reachable?: boolean; message?: string; reason?: "no-volume" | "server-down" | "already-used" | "unusable" };
}
export interface MigSwitched {
  ok: boolean; suffix: string; host: string; managerDN: string; managerPassword?: string; managerKept?: boolean; configDN: string; configPassword: string;
  certificate: string; checklist: string[];
}

export interface ServiceTest { signedIn: boolean; canRead: number; seesHashes: boolean; error?: string }
export interface ServiceAccount { dn: string; name: string; description: string }
export interface ServiceAccountsState {
  container: string; containerExists: boolean; accounts: ServiceAccount[]; searchBase: string; usersBase: string;
  serverURL: string; dapperRun: boolean; host?: string;
}
export interface ServiceResult { dn: string; name?: string; container?: string; password?: string; test: ServiceTest }

let setupCode = "";
export const setSetupCode = (c: string) => { setupCode = c; };

/** Called when the server says the session has ended; the app shows the sign-in screen. */
let onSessionEnded: () => void = () => {};
export const setSessionEndedHandler = (f: () => void) => { onSessionEnded = f; };

function checkSession(path: string, status: number, body: { code?: string }) {
  // /api/me is how the page finds out whether anyone is signed in at all, so it isn't a "session ended".
  if (status === 401 && body.code === "session_ended" && path !== "/api/me") onSessionEnded();
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = { "Content-Type": "application/json", "X-Requested-With": "dapper" };
  if (setupCode && path.startsWith("/api/setup/")) headers["X-Setup-Code"] = setupCode;
  const r = await fetch(path, { ...init, headers });
  if (r.status === 204) return undefined as T;
  let body: { error?: string; code?: string } = {};
  try { body = await r.json(); } catch { /* non-JSON error page */ }
  if (!r.ok) checkSession(path, r.status, body);
  if (!r.ok) throw new ApiError(body.error ?? "Something went wrong. Please try again.", r.status, body);
  return body as T;
}

export class ApiError extends Error {
  constructor(message: string, public status: number, public data?: unknown) { super(message); }
}

const q = (dn: string) => `dn=${encodeURIComponent(dn)}`;
const json = (method: string, body: unknown) => ({ method, body: JSON.stringify(body) });

const groupsPage = (p: GroupQuery = {}) =>
  req<GroupPage>(`/api/admin/groups?kind=${p.kind ?? ""}&q=${encodeURIComponent(p.q ?? "")}&page=${p.page ?? 1}&pageSize=${p.pageSize ?? 25}`);

async function putPhoto(path: string, blob: Blob): Promise<void> {
  const r = await fetch(path, { method: "PUT", headers: { "Content-Type": "image/jpeg", "X-Requested-With": "dapper" }, body: blob });
  if (!r.ok) {
    let body: { error?: string; code?: string } = {};
    try { body = await r.json(); } catch { /* not JSON */ }
    checkSession(path, r.status, body);
    throw new ApiError(body.error ?? "The picture couldn't be saved.", r.status, body);
  }
}

/** The directory the Server page works on; "" means the one signed in to. Set by the page's directory chooser. */
let serverDirectory = "";
export const setServerDirectory = (id: string) => { serverDirectory = id; };
const forDir = (path: string) => (serverDirectory ? `${path}${path.includes("?") ? "&" : "?"}directory=${encodeURIComponent(serverDirectory)}` : path);

export interface EmailKindView {
  id: string; title: string; when: string; placeholders: { name: string; help: string }[]; required: string[];
  subject: string; body: string; custom: boolean; defaultSubject: string; defaultBody: string;
}
export interface EmailWording {
  directory: { id: string; name: string; suffix: string }; kinds: EmailKindView[];
  fromName: string; serverFromName: string; enabled: boolean;
}
const withDir = (path: string, directory: string) => (directory ? `${path}?directory=${encodeURIComponent(directory)}` : path);

export interface PasskeyInfo { id: string; name: string; created: string; lastUsed?: string }
export interface PasskeyState { available: boolean; reason: string; max: number; origin: string; passkeys: PasskeyInfo[] }

export const api = {
  passkeyStatus: () => req<{ available: boolean; reason: string; origin: string }>("/api/passkeys/status"),
  passkeyLoginBegin: (directory?: string) => req<Record<string, unknown>>("/api/passkeys/login/begin", json("POST", { directory })),
  passkeyLoginFinish: (cred: unknown) => req<Me>("/api/passkeys/login/finish", json("POST", cred)),
  myPasskeys: () => req<PasskeyState>("/api/me/passkeys"),
  beginPasskey: (password: string, name: string) => req<Record<string, unknown>>("/api/me/passkeys/begin", json("POST", { password, name })),
  finishPasskey: (cred: unknown) => req<{ passkeys: PasskeyInfo[] }>("/api/me/passkeys/finish", json("POST", cred)),
  removePasskey: (id: string) => req<{ passkeys: PasskeyInfo[] }>(`/api/me/passkeys?id=${encodeURIComponent(id)}`, { method: "DELETE" }),
  userPasskeys: (dn: string) => req<{ count: number }>(`/api/admin/user/passkeys?${q(dn)}`),
  removeUserPasskeys: (dn: string) => req<{ removed: number }>(`/api/admin/user/passkeys?${q(dn)}`, { method: "DELETE" }),
  emailWording: (directory: string) => req<EmailWording>(withDir("/api/admin/mail/templates", directory)),
  saveEmailWording: (directory: string, fromName: string, templates: Record<string, { subject: string; body: string }>) =>
    req<{ ok: boolean }>(withDir("/api/admin/mail/templates", directory), json("PUT", { fromName, templates })),
  previewEmail: (directory: string, p: { kind: string; subject: string; body: string; fromName: string }) =>
    req<{ subject: string; body: string; from: string }>(withDir("/api/admin/mail/templates/preview", directory), json("POST", p)),
  testEmail: (directory: string, p: { kind: string; subject: string; body: string; fromName: string }) =>
    req<{ sentTo: string }>(withDir("/api/admin/mail/templates/test", directory), json("POST", p)),
  forgotStatus: () => req<{ enabled: boolean }>("/api/password/forgot"),
  forgotPassword: (username: string, directory?: string) => req<{ message: string }>("/api/password/forgot", json("POST", { username, directory })),
  directories: () => req<{ directories: DirectoryChoice[]; typed?: boolean }>("/api/directories"),
  checkReset: (token: string) => req<{ valid: boolean; minLength: number }>("/api/password/reset/check", json("POST", { token })),
  resetByLink: (token: string, password: string) => req<{ status: string }>("/api/password/reset", json("POST", { token, password })),
  login: (username: string, password: string, directory?: string) => req<Me>("/api/login", json("POST", { username, password, directory })),
  logout: () => req<void>("/api/logout", { method: "POST" }),
  me: () => req<Me>("/api/me"),

  // self-service
  profile: () => req<Profile>("/api/me/profile"),
  updateProfile: (attrs: Attrs) => req<{ changed: number }>("/api/me/profile", json("PATCH", { attrs })),
  passwordPolicy: () => req<PasswordPolicy>("/api/me/password-policy"),
  changePassword: (current: string, next: string) => req("/api/me/password", json("POST", { current, new: next })),

  // people
  users: (p: UserQuery) =>
    req<UserPage>(`/api/admin/users?q=${encodeURIComponent(p.q)}&sort=${p.sort}&dir=${p.dir}&status=${p.status}&page=${p.page}&pageSize=${p.pageSize}`),
  person: (dn: string) => req<PersonDetail>(`/api/admin/user?${q(dn)}`),
  importUsers: (csv: string, dryRun: boolean, groups: string[]) =>
    req<ImportResult>("/api/admin/users/import", json("POST", { csv, dryRun, groups })),
  bulkUsers: (action: string, dns: string[], group = "", confirmed = false, endDate = "") =>
    req<BulkResult>("/api/admin/users/bulk", json("POST", { action, dns, group, confirmed, endDate })),
  setUserEnd: (dn: string, endDate: string) => req<{ endDate: string }>(`/api/admin/user/end?${q(dn)}`, json("PUT", { endDate })),
  setMemberEnd: (group: string, member: string, endDate: string) =>
    req<{ endDate: string }>(`/api/admin/group/member/end?dn=${encodeURIComponent(group)}&member=${encodeURIComponent(member)}`, json("PUT", { endDate })),
  lifecycle: () => req<LifecycleInfo>("/api/admin/lifecycle"),
  saveLifecycle: (b: { remindPerson: boolean; remindAdmins: boolean }) => req("/api/admin/lifecycle", json("PUT", b)),
  runLifecycle: () => req<{ suspended: number; removed: number; reminded: number; skipped: string[] }>("/api/admin/lifecycle/run", { method: "POST" }),
  createPerson: (b: { username: string; attrs: Attrs; password?: string; groups: string[]; ou?: string; sendWelcome?: boolean; endDate?: string }) =>
    req<{ dn: string; username: string; temporaryPassword?: string; welcome?: { sent: boolean; message: string } }>("/api/admin/users", json("POST", b)),
  updatePerson: (dn: string, attrs: Attrs) => req<{ changed: number }>(`/api/admin/user?${q(dn)}`, json("PATCH", { attrs })),
  suspend: (dn: string) => req<{ dn: string }>(`/api/admin/user/suspend?${q(dn)}`, { method: "POST" }),
  restore: (dn: string) => req<{ dn: string }>(`/api/admin/user/restore?${q(dn)}`, { method: "POST" }),
  deletePerson: (dn: string) => req(`/api/admin/user?${q(dn)}`, { method: "DELETE" }),
  resetPassword: (dn: string, password?: string) =>
    req<{ temporaryPassword?: string }>(`/api/admin/user/password?${q(dn)}`, json("POST", { password: password ?? "" })),

  // profile photos
  photoUrl: (dn: string | null, v: number) => `/api/photo?${dn ? q(dn) + "&" : ""}v=${v}`,
  thumbUrl: (dn: string) => `/api/photo?${q(dn)}&size=thumb`,
  setOwnPhoto: (b: Blob) => putPhoto("/api/me/photo", b),
  removeOwnPhoto: () => req("/api/me/photo", { method: "DELETE" }),
  setPhoto: (dn: string, b: Blob) => putPhoto(`/api/admin/user/photo?${q(dn)}`, b),
  removePhoto: (dn: string) => req(`/api/admin/user/photo?${q(dn)}`, { method: "DELETE" }),

  // more server settings
  serverConfig: () => req<ServerConfig>(forDir("/api/admin/server/config")),
  previewServer: (c: ServerChange) => req<ServerPreview>(forDir("/api/admin/server/preview"), json("POST", c)),
  applyServer: (c: ServerChange) => req<{ ok: boolean; backup: string }>(forDir("/api/admin/server/apply"), json("POST", { ...c, confirmed: true })),

  // units (sections of the people container)
  units: () => req<{ units: Unit[]; baseDN: string }>("/api/admin/ous"),
  createUnit: (parent: string, name: string) => req<{ dn: string }>("/api/admin/ous", json("POST", { parent, name })),
  renameUnit: (dn: string, name: string) => req<{ dn: string }>("/api/admin/ous/rename", json("POST", { dn, name })),
  deleteUnit: (dn: string) => req(`/api/admin/ou?${q(dn)}`, { method: "DELETE" }),
  movePerson: (dn: string, ou: string) => req<{ dn: string }>("/api/admin/user/move", json("POST", { dn, ou })),

  // groups
  groups: groupsPage,
  /** Groups people can be put in: shared and Linux groups, not the one-per-person groups. */
  assignableGroups: async (): Promise<GroupSummary[]> => {
    const [a, b] = await Promise.all([groupsPage({ kind: "shared", pageSize: 500 }), groupsPage({ kind: "linux", pageSize: 500 })]);
    return [...a.groups, ...b.groups];
  },
  group: (dn: string) => req<GroupDetail>(`/api/admin/group?${q(dn)}`),
  createGroup: (name: string, kind: "standard" | "linux" = "standard") => req<{ dn: string }>("/api/admin/groups", json("POST", { name, kind })),
  deleteGroup: (dn: string) => req(`/api/admin/group?${q(dn)}`, { method: "DELETE" }),
  checkGroups: () => req<{ issues: GIDIssue[] }>("/api/admin/groups/check"),
  groupGID: (dn: string, gid: string, movePeople: boolean, confirmed = false) =>
    req<GIDPreview & { ok?: boolean; moved?: number; preview?: GIDPreview }>("/api/admin/group/gid", json("POST", { dn, gid, movePeople, confirmed })),
  personGID: (dn: string, gid: string, confirmed = false) => req<PersonGIDPreview & { ok?: boolean }>("/api/admin/user/gid", json("POST", { dn, gid, confirmed })),
  createLinuxGroup: (name: string, gid: string, adopt = false) => req<{ dn: string }>("/api/admin/groups", json("POST", { name, kind: "linux", gid, adopt })),
  addMember: (group: string, member: string, endDate = "") => req(`/api/admin/group/members?${q(group)}`, json("POST", { member, endDate })),
  removeMember: (group: string, member: string) =>
    req(`/api/admin/group/members?${q(group)}&member=${encodeURIComponent(member)}`, { method: "DELETE" }),

  // settings
  settings: () => req<SettingsPayload>("/api/admin/settings"),
  checkSettings: (s: SettingsIO) => req<{ ok: boolean; checks: Check[] }>("/api/admin/settings/check", json("POST", s)),
  saveSettings: (s: SettingsIO) => req<SettingsPayload>("/api/admin/settings", json("PUT", s)),
  saveFieldPolicy: (fields: Field[]) => req<{ fields: Field[] }>("/api/admin/settings/fields", json("PUT", { fields })),

  // directory server features (overlays)
  overlays: () => req<OverlayState>(forDir("/api/admin/overlays")),
  unlockOverlays: (dn: string, password: string) => req<{ unlocked: boolean }>("/api/admin/overlays/unlock", json("POST", { dn, password })),
  lockOverlays: () => req<{ unlocked: boolean }>("/api/admin/overlays/lock", { method: "POST" }),
  previewOverlay: (r: OverlayRequest) => req<OverlayPreview>(forDir("/api/admin/overlays/preview"), json("POST", r)),
  applyOverlay: (r: OverlayRequest) => req<{ ok: boolean; backup: string; refreshedGroups: number }>(forDir("/api/admin/overlays/apply"), json("POST", r)),
  refreshMemberOf: () => req<{ refreshedGroups: number }>(forDir("/api/admin/overlays/memberof/refresh"), json("POST", { confirmed: true })),

  activity: (p: { q: string; category: string; page: number; directory?: string }) =>
    req<ActivityPage>(`/api/admin/audit?q=${encodeURIComponent(p.q)}&category=${p.category}&page=${p.page}&pageSize=50&directory=${encodeURIComponent(p.directory ?? "")}`),

  mail: () => req<{ mail: MailSettings; reminders: ReminderStatus }>("/api/admin/mail"),
  runReminders: () => req<{ sent: number }>("/api/admin/mail/reminders", { method: "POST" }),
  saveMail: (m: MailSettings) => req<{ mail: MailSettings }>("/api/admin/mail", json("PUT", m)),
  testMail: (m: MailSettings, to: string) => req<{ status: string }>("/api/admin/mail/test", json("POST", { ...m, to })),
  ca: () => req<CAState>("/api/admin/ca"),
  setCA: (pem: string) => req<CAState>("/api/admin/ca", json("PUT", { pem })),
  serviceAccounts: () => req<ServiceAccountsState>("/api/admin/service-accounts"),
  createServiceAccount: (b: { name: string; description: string; password?: string }) =>
    req<ServiceResult>("/api/admin/service-accounts", json("POST", { ...b, confirmed: true })),
  resetServicePassword: (dn: string, password?: string) =>
    req<ServiceResult>("/api/admin/service-accounts/password", json("POST", { dn, password: password ?? "", confirmed: true })),
  testServiceAccount: (dn: string, password: string) =>
    req<{ dn: string; test: ServiceTest }>("/api/admin/service-accounts/test", json("POST", { dn, password })),
  deleteServiceAccount: (dn: string) => req(`/api/admin/service-account?${q(dn)}`, { method: "DELETE" }),
  migration: () => req<MigStatus>("/api/admin/migration"),
  migCheck: (c: MigCreds) => req<MigCheck>("/api/admin/migration/check", json("POST", c)),
  migCopy: (c: MigCreds) => req<{ started: boolean }>("/api/admin/migration/copy", json("POST", { ...c, confirmed: true })),
  migSwitch: () => req<MigSwitched>("/api/admin/migration/switch", json("POST", { confirmed: true })),
  migRollback: () => req<{ ok: boolean; url: string }>("/api/admin/migration/rollback", json("POST", { confirmed: true })),
  migFinish: () => req<{ ok: boolean }>("/api/admin/migration/finish", json("POST", { confirmed: true })),
  backups: () => req<BackupsState>("/api/admin/backups"),
  importCheck: (source: ImportSource) => req<ImportCheck>("/api/admin/directories/import/check", json("POST", { source })),
  importStart: (b: ImportRequest) => req<{ started: boolean }>("/api/admin/directories/import", json("POST", { ...b, confirmed: true })),
  importStatus: () => req<ImportJob>("/api/admin/directories/import"),
  importDone: () => req<{ ok: boolean }>("/api/admin/directories/import", { method: "DELETE" }),
  serverAdmins: () => req<{ directory: string; groupDN: string; isDefault: boolean; directories: DirectoryRow[] }>("/api/admin/server-admins"),
  setServerAdmins: (directory: string, groupDN: string) => req<{ ok: boolean }>("/api/admin/server-admins", json("PUT", { directory, groupDN })),
  setSignInList: (hideList: boolean) => req<{ hideList: boolean }>("/api/admin/directories/sign-in", json("PUT", { hideList })),
  adminDirectories: () => req<DirectoriesState>("/api/admin/directories"),
  directoryPreview: (b: BundledRequest) => req<{ id: string; suffix: string; plan: string[] }>("/api/admin/directories/preview", json("POST", b)),
  directoryCreate: (b: BundledRequest) => req<NewDirectoryResult>("/api/admin/directories", json("POST", { ...b, confirmed: true })),
  directoryRemovePreview: (id: string) => req<RemovePreview>(`/api/admin/directories/remove?id=${encodeURIComponent(id)}`),
  directoryRemove: (id: string, confirm: string) => req<{ ok: boolean; note?: string }>("/api/admin/directories", json("DELETE", { id, confirm })),
  backupNow: (directory?: string) => req<{ requested: boolean }>("/api/admin/backups", json("POST", { directory })),
  exportUrl: (name: string, suffix: string) => `/api/admin/backups/ldif?name=${encodeURIComponent(name)}&suffix=${encodeURIComponent(suffix)}`,
  backupUrl: (name: string) => `/api/admin/backups/download?name=${encodeURIComponent(name)}`,
  connectInfo: () => req<ConnectInfo>("/api/admin/connect"),

  // first-run setup
  version: () => req<{ version: string }>("/api/version"),
  setupStatus: () => req<{ configured: boolean }>("/api/setup/status"),
  setupDiscover: (s: SettingsIO) => req<Discovery>("/api/setup/discover", json("POST", s)),
  setupCheck: (s: SettingsIO) => req<{ ok: boolean; checks: Check[] }>("/api/setup/check", json("POST", s)),
  setupGroups: (s: SettingsIO) => req<{ groups: FoundGroup[]; suggest: { objectClass?: string; memberAttribute?: string } }>("/api/setup/groups", json("POST", s)),
  setupPeople: (s: SettingsIO, q: string) => req<{ people: FoundPerson[] }>("/api/setup/people", json("POST", { settings: s, q })),
  createContainer: (dn: string) => req("/api/admin/settings/containers", json("POST", { dn })),
  bundledStatus: () => req<BundledStatus>("/api/setup/bundled/status"),
  bundledPreview: (b: BundledRequest) => req<{ suffix: string; plan: string[] }>("/api/setup/bundled/preview", json("POST", b)),
  bundledApply: (b: BundledRequest) => req<BundledResult>("/api/setup/bundled/apply", json("POST", { ...b, confirmed: true })),
  setupComplete: (b: { settings: SettingsIO; createContainers: boolean; confirmed: boolean; admin: SetupAdmin }) =>
    req<{ ok: boolean }>("/api/setup/complete", json("POST", b)),

  // advanced (raw directory)
  children: (dn?: string) => req<Entry[]>(`/api/admin/children?${dn ? q(dn) : ""}`),
  get: (dn: string) => req<Entry>(`/api/admin/entry?${q(dn)}`),
  search: (base: string, filter: string) =>
    req<Entry[]>(`/api/admin/search?base=${encodeURIComponent(base)}&filter=${encodeURIComponent(filter)}`),
  modify: (dn: string, c: Change[]) => req(`/api/admin/entry?${q(dn)}`, json("PATCH", c)),
  remove: (dn: string) => req(`/api/admin/entry?${q(dn)}`, { method: "DELETE" }),
};
