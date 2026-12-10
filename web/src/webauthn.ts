// The browser side of passkeys: turning what the server sends into what the browser wants, and back.

const toBytes = (s: string): ArrayBuffer => {
  const b = atob(s.replace(/-/g, "+").replace(/_/g, "/"));
  const out = new Uint8Array(b.length);
  for (let i = 0; i < b.length; i++) out[i] = b.charCodeAt(i);
  return out.buffer;
};
const toText = (b: ArrayBuffer | null): string => {
  if (!b) return "";
  let s = "";
  new Uint8Array(b).forEach((c) => { s += String.fromCharCode(c); });
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
};

type Json = Record<string, any>; // eslint-disable-line @typescript-eslint/no-explicit-any

/** Why passkeys can't be used in this browser at this address, in plain words, or "" if they can. */
export function whyNotHere(serverOrigin: string): string {
  if (!window.isSecureContext) return "Passkeys only work on a secure page (one whose address starts with https). This page isn't one.";
  if (typeof PublicKeyCredential === "undefined" || !navigator.credentials) return "This browser doesn't support passkeys.";
  if (serverOrigin && serverOrigin !== window.location.origin) return `Passkeys are tied to ${serverOrigin}. Open Dapper at that address to use them.`;
  return "";
}

/** Asks the device to make a passkey, from the options the server made. */
export async function createPasskey(options: Json): Promise<Json> {
  const pk = options.publicKey;
  const cred = await navigator.credentials.create({
    publicKey: {
      ...pk,
      challenge: toBytes(pk.challenge),
      user: { ...pk.user, id: toBytes(pk.user.id) },
      excludeCredentials: (pk.excludeCredentials ?? []).map((c: Json) => ({ ...c, id: toBytes(c.id) })),
    },
  }) as PublicKeyCredential | null;
  if (!cred) throw new DOMException("nothing was made", "NotAllowedError");
  const r = cred.response as AuthenticatorAttestationResponse;
  return {
    id: cred.id, rawId: toText(cred.rawId), type: cred.type, authenticatorAttachment: (cred as Json).authenticatorAttachment,
    clientExtensionResults: cred.getClientExtensionResults(),
    response: { clientDataJSON: toText(r.clientDataJSON), attestationObject: toText(r.attestationObject), transports: r.getTransports?.() ?? [] },
  };
}

/** Asks the device to sign in. With mediation "conditional" the browser offers passkeys in the username box. */
export async function getPasskey(options: Json, mediation?: "conditional", signal?: AbortSignal): Promise<Json> {
  const pk = options.publicKey;
  const cred = await navigator.credentials.get({
    publicKey: {
      ...pk,
      challenge: toBytes(pk.challenge),
      allowCredentials: (pk.allowCredentials ?? []).map((c: Json) => ({ ...c, id: toBytes(c.id) })),
    },
    mediation, signal,
  } as CredentialRequestOptions) as PublicKeyCredential | null;
  if (!cred) throw new DOMException("nothing was chosen", "NotAllowedError");
  const r = cred.response as AuthenticatorAssertionResponse;
  return {
    id: cred.id, rawId: toText(cred.rawId), type: cred.type, authenticatorAttachment: (cred as Json).authenticatorAttachment,
    clientExtensionResults: cred.getClientExtensionResults(),
    response: {
      clientDataJSON: toText(r.clientDataJSON), authenticatorData: toText(r.authenticatorData),
      signature: toText(r.signature), userHandle: toText(r.userHandle),
    },
  };
}

/** What went wrong with the device, in plain words. */
export function deviceProblem(x: unknown, adding: boolean): string {
  const name = (x as { name?: string })?.name;
  if (name === "NotAllowedError") return adding
    ? "The passkey wasn't added. You may have cancelled, or the device didn't confirm it was you."
    : "No passkey was used. You may have cancelled, or the device didn't confirm it was you.";
  if (name === "InvalidStateError") return "This device already has a passkey for your account.";
  if (name === "SecurityError") return "This page's address can't be used for passkeys. Open Dapper at its normal address.";
  if (name === "NotSupportedError") return "This device can't make the kind of passkey Dapper needs (one that checks it is you, with a fingerprint, face or screen lock).";
  return (x as Error)?.message || "Something went wrong with the passkey.";
}
