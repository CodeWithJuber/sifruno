import { validSession } from "./sites-api";
import { validAccountId } from "./websites-api";

// A website's SFTP access: where to connect, and the SSH public keys that
// open it. The account service writes the key file and checks every key
// (internal/hostaccounts/sshkeys.go); the panel checks a pasted key with the
// same rules and the same words first, so the person sees what is wrong at
// the field, and the server checks again. A refusal never quotes the line:
// a private key pasted by mistake must not be shown again.

export const maxKeys = 10;
export const maxLineBytes = 1200;
const keyTypes = new Set(["ssh-ed25519", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521", "ssh-rsa"]);

// One admitted key: its type, its key text (base64), its comment and the
// canonical line "type base64[ comment]" the server stores.
export interface PublicKey { type: string; blob: string; comment: string; line: string }

// ---- One line, as the account service reads it ---------------------------------

// Go's unicode.IsSpace, which strings.Fields splits a line on.
const spaces = "\\t\\n\\v\\f\\r \\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000";
const spaceRun = new RegExp(`[${spaces}]+`, "u");
const outerSpace = new RegExp(`^[${spaces}]+|[${spaces}]+$`, "gu");
const fields = (line: string): string[] => line.split(spaceRun).filter((field) => field !== "");
const trimSpace = (line: string): string => line.replace(outerSpace, "");
const encoder = new TextEncoder();
const byteLength = (value: string): number => encoder.encode(value).length;
const commentPattern = /^[A-Za-z0-9@._+=:,/-]+( [A-Za-z0-9@._+=:,/-]+)*$/;

// The key text, only when it is standard base64 written the one way the
// server re-encodes it.
function decode(encoded: string): Uint8Array | undefined {
  if (!/^[A-Za-z0-9+/]*={0,2}$/.test(encoded)) return undefined;
  let binary: string;
  try { binary = atob(encoded); } catch { return undefined; }
  if (btoa(binary) !== encoded) return undefined;
  return Uint8Array.from(binary, (c) => c.charCodeAt(0));
}

// One RFC 4251 string and the rest.
function sshString(b: Uint8Array): [Uint8Array, Uint8Array] | undefined {
  if (b.length < 4) return undefined;
  const n = ((b[0] << 24) >>> 0) + (b[1] << 16) + (b[2] << 8) + b[3];
  if (n > b.length - 4) return undefined;
  return [b.subarray(4, 4 + n), b.subarray(4 + n)];
}

const sameText = (b: Uint8Array, s: string): boolean => b.length === s.length && b.every((c, i) => c === s.charCodeAt(i));

// The bit length of a positive, minimally encoded RFC 4251 mpint.
function positiveInt(b: Uint8Array): number | undefined {
  if (b.length === 0 || b[0] & 0x80) return undefined;
  if (b[0] === 0) {
    if (b.length === 1 || (b[1] & 0x80) === 0) return undefined;
    b = b.subarray(1);
  }
  let bits = (b.length - 1) * 8;
  for (let top = b[0]; top !== 0; top >>= 1) bits++;
  return bits;
}

const pointSize: Record<string, number> = { nistp256: 65, nistp384: 97, nistp521: 133 };

function validBlob(type: string, blob: Uint8Array): boolean {
  const name = sshString(blob);
  if (!name || !sameText(name[0], type)) return false;
  const rest = name[1];
  switch (type) {
    case "ssh-ed25519": {
      const key = sshString(rest);
      return Boolean(key) && key![0].length === 32 && key![1].length === 0;
    }
    case "ecdsa-sha2-nistp256": case "ecdsa-sha2-nistp384": case "ecdsa-sha2-nistp521": {
      const curve = type.slice("ecdsa-sha2-".length);
      const named = sshString(rest);
      if (!named || !sameText(named[0], curve)) return false;
      const point = sshString(named[1]);
      // Uncompressed points only, as OpenSSH writes them.
      return Boolean(point) && point![1].length === 0 && point![0].length === pointSize[curve] && point![0][0] === 4;
    }
    case "ssh-rsa": {
      const e = sshString(rest);
      if (!e) return false;
      const n = sshString(e[1]);
      if (!n || n[1].length !== 0) return false;
      const eBits = positiveInt(e[0]);
      const nBits = positiveInt(n[0]);
      return eBits !== undefined && nBits !== undefined && eBits >= 2 && eBits <= 33 && nBits >= 2048 && nBits <= 4096;
    }
  }
  return false;
}

// The modulus size of an RSA key that is well formed apart from its size.
function rsaBits(type: string, blob: Uint8Array): number | undefined {
  if (type !== "ssh-rsa") return undefined;
  const name = sshString(blob);
  const e = name && sshString(name[1]);
  const n = e && sshString(e[1]);
  if (!n || n[1].length !== 0 || positiveInt(e[0]) === undefined) return undefined;
  return positiveInt(n[0]);
}

// The key when the server admits the line, else undefined.
export function admitKeyLine(line: string): PublicKey | undefined {
  if (line.length === 0 || byteLength(line) > maxLineBytes || /[\0\r\n\t"'\\#]/.test(line)) return undefined;
  const parts = fields(line);
  if (parts.length < 2) return undefined;
  const [type, encoded] = parts;
  const blob = decode(encoded);
  if (!blob || !validBlob(type, blob)) return undefined;
  const comment = parts.slice(2).join(" ");
  if (comment !== "" && (byteLength(comment) > 80 || !commentPattern.test(comment))) return undefined;
  return { type, blob: encoded, comment, line: comment ? `${type} ${encoded} ${comment}` : `${type} ${encoded}` };
}

const privateKey = "This is a private key, so it was not saved. Keep it secret, and paste its public key instead: the .pub file next to it.";
const optionsFirst = "Remove what comes before the key type (such as restrict or command=). The server puts its own options in front of every key.";
const typesAccepted = "The server accepts ed25519, ECDSA (nistp256, nistp384 or nistp521) and RSA keys of 2048 to 4096 bits.";
const oneLine = "Paste one key per line.";
const damaged = "The key text is not valid: it is cut short or was changed. Copy the whole line again.";

// Whether the text is a private key (PEM or PuTTY's own format).
export const looksPrivate = (value: string): boolean => value.includes("PRIVATE KEY") || trimSpace(value).startsWith("PuTTY-User-Key-File");

// What is wrong with a line, in the server's words, or undefined when the
// server admits it. The words never quote the line.
export function keyProblem(line: string): string | undefined {
  if (admitKeyLine(line)) return undefined;
  const parts = fields(line);
  if (looksPrivate(line)) return privateKey;
  if (line.includes("BEGIN SSH2 PUBLIC KEY")) return 'This public key is in the SSH2 format that PuTTYgen saves. Paste its one-line OpenSSH form instead, which PuTTYgen shows under "Public key for pasting into OpenSSH authorized_keys file".';
  if (/[\r\n]/.test(line)) return oneLine;
  if (parts.length === 0) return "Paste a public key: one line that starts with ssh-ed25519, ecdsa-sha2- or ssh-rsa.";
  const type = parts[0];
  if (!keyTypes.has(type)) {
    if (parts.slice(1).some((part) => keyTypes.has(part)) || /[=,]/.test(type)) return optionsFirst;
    if (type.endsWith("-cert-v01@openssh.com")) return `SSH certificates are not accepted. Paste the plain public key. ${typesAccepted}`;
    if (type.startsWith("sk-")) return `Security key (FIDO) keys are not accepted. ${typesAccepted}`;
    if (type === "ssh-dss") return `DSA keys are not accepted. ${typesAccepted} To make a new key: ssh-keygen -t ed25519.`;
    return `This is not a public key line the server accepts: the line starts with the key's type. ${typesAccepted}`;
  }
  if (parts.length < 2) return "The key text is missing: after the type comes a long run of letters and digits. Copy the whole line again.";
  const blob = decode(parts[1]);
  if (!blob) return damaged;
  if (!validBlob(type, blob)) {
    const name = sshString(blob);
    if (name && !sameText(name[0], type)) return `The key text is not a valid ${type} key: it holds another type. Copy the whole line again.`;
    const bits = rsaBits(type, blob);
    if (bits !== undefined && (bits < 2048 || bits > 4096)) return `This RSA key has ${bits} bits. The server accepts RSA keys of 2048 to 4096 bits; a new ed25519 key is better: ssh-keygen -t ed25519.`;
    return damaged;
  }
  const comment = parts.slice(2).join(" ");
  if (byteLength(line) > maxLineBytes) return "The line is longer than 1200 characters, which no accepted key needs. Shorten the comment after the key, or copy the line again.";
  if (line.includes("\t")) return "Separate the parts of the line with spaces, not tabs.";
  if (comment !== "" && (byteLength(comment) > 80 || !commentPattern.test(comment))) return "The comment after the key may have up to 80 characters: letters A to Z, digits, spaces and @ . _ + = : , / -. Change it or remove it.";
  return "This line is not a public key the server accepts. Copy the line from the .pub file again.";
}

export const limitReached = `A website can have at most ${maxKeys} SSH keys. Remove one before you add another.`;

// A key pasted into the panel, to add to the lines already kept. The ends
// are trimmed, since a copied .pub file brings its line break. private is
// set for a private key, which the form then clears without showing it.
export function checkPastedKey(pasted: string, kept: readonly string[]): { key?: PublicKey; problem?: string; private?: boolean } {
  if (looksPrivate(pasted)) return { problem: privateKey, private: true };
  const line = trimSpace(pasted);
  const problem = keyProblem(line);
  if (problem) return { problem: problem === oneLine ? "Paste one key at a time. A public key is one line." : problem };
  const key = admitKeyLine(line)!;
  const index = kept.findIndex((other) => admitKeyLine(other)?.blob === key.blob);
  if (index >= 0) return { problem: `This key is already on the list, as ${admitKeyLine(kept[index])!.comment || `key ${index + 1}`}. A key opens SFTP once.` };
  if (kept.length >= maxKeys) return { problem: limitReached };
  return { key };
}

const typeNames: Record<string, string> = { "ssh-ed25519": "Ed25519", "ecdsa-sha2-nistp256": "ECDSA P-256", "ecdsa-sha2-nistp384": "ECDSA P-384", "ecdsa-sha2-nistp521": "ECDSA P-521", "ssh-rsa": "RSA" };
export const typeName = (type: string): string => typeNames[type] ?? type;

// An RSA key's size, from its line.
export function rsaKeyBits(line: string): number | undefined {
  const key = admitKeyLine(line);
  const blob = key && decode(key.blob);
  return blob ? rsaBits(key.type, blob) : undefined;
}

// ---- Changing the list: the server replaces the whole set ---------------------

export const withKey = (lines: readonly string[], line: string): string[] => [...lines, line];
export const withoutKey = (lines: readonly string[], index: number): string[] => lines.filter((_, i) => i !== index);
// Puts a removed key back where it was, unless the same key is there again.
export function restoreKey(lines: readonly string[], line: string, index: number): string[] {
  const blob = admitKeyLine(line)?.blob;
  if (lines.some((other) => admitKeyLine(other)?.blob === blob)) return [...lines];
  return [...lines.slice(0, index), line, ...lines.slice(index)];
}

// ---- The server's answers ---------------------------------------------------------

export interface SftpKey { type: string; fingerprint: string; comment: string; line: string }
export interface WebsiteSftp {
  // Where to connect: the panel's host name, or the website's domain.
  host: string;
  // SSH's standard port. The installer leaves sshd's port as it is, so the
  // panel does not state it as fact.
  port: number;
  username: string;
  folder: string;
  keys: SftpKey[];
  max_keys: number;
  // The hosting account's revision; a change sends it back.
  revision: number;
  state: string;
}

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const whole = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;

export function parseWebsiteSftp(v: unknown): WebsiteSftp | undefined {
  if (!object(v) || !text(v.host) || !/^[^\p{Cc}\p{Z}]{1,253}$/u.test(v.host) || !whole(v.port) || v.port < 1 || v.port > 65535) return undefined;
  if (!text(v.username) || !/^[a-z][a-z0-9_]{2,31}$/.test(v.username) || !text(v.folder) || !/^[A-Za-z0-9._-]{1,255}$/.test(v.folder)) return undefined;
  if (!Array.isArray(v.keys) || v.keys.length > maxKeys || v.max_keys !== maxKeys || !whole(v.revision) || v.revision < 1 || !text(v.state) || !/^[a-z_]{1,40}$/.test(v.state)) return undefined;
  const list: SftpKey[] = [];
  for (const k of v.keys) {
    if (!object(k) || !text(k.line) || !text(k.fingerprint) || !/^SHA256:[A-Za-z0-9+/]{43}$/.test(k.fingerprint)) return undefined;
    const key = admitKeyLine(k.line);
    if (!key || key.line !== k.line || key.type !== k.type || key.comment !== k.comment) return undefined;
    list.push({ type: key.type, fingerprint: k.fingerprint, comment: key.comment, line: key.line });
  }
  return { host: v.host, port: v.port, username: v.username, folder: v.folder, keys: list, max_keys: maxKeys, revision: v.revision, state: v.state };
}

// ---- Errors -----------------------------------------------------------------------

type Operation = "read" | "save";
const whatFailed: Record<Operation, string> = { read: "The SSH keys could not be loaded.", save: "The SSH keys were not saved." };
const readAgain = "The panel read the keys again. Check the list, then try again.";
const changeUnknown = "Reload the page to see the keys as they are now before you try again.";

// message is what happened; why and next are shown under it; technical goes
// under "Technical details".
export class SftpApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  constructor(status: number, what: string, why: string, next: string, technical: string) {
    super(what);
    this.name = "SftpApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
  }
}

function serverText(v: unknown, limit = 500): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

function explain(operation: Operation, status: number, detail: string): { why: string; next: string; internal?: string } {
  const change = operation === "save";
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: detail || "That website was not found.", next: "Go back to Websites and choose it again." };
    case 409: return { why: detail || "The website changed or was busy.", next: readAgain };
    case 400: case 413: case 415: case 422: return { why: detail || "The server did not accept the keys.", next: "Correct the key named above, then try again." };
    case 503: return { why: detail || "A part of the server that this needs is not available right now.", ...(detail ? {} : { internal: "no detail from the server; HTTP 503 here usually means the account service is not running" }), next: change ? changeUnknown : "Try again in a minute. If it keeps failing, check the Sifruno services on this server." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: change ? changeUnknown : "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

const unexpected = (operation: Operation, where: string) => new SftpApiError(0,
  operation === "save" ? "The panel could not confirm the change." : whatFailed[operation],
  "The server's answer was not in the form the panel expects.",
  operation === "save" ? changeUnknown : "Reload the page. If it happens again, the panel and the server may be different versions.",
  `${where}: response did not match the contract`);

const readTimeoutMs = 15000;
const changeTimeoutMs = 60000;

async function request(operation: Operation, url: string, options: { method?: "GET" | "PUT"; body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal }): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const sent = method === "PUT";
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, options.timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const what = sent ? "The panel could not confirm the change." : whatFailed[operation];
      if (timedOut) throw new SftpApiError(0, what, `The server did not answer within ${Math.round(options.timeoutMs / 1000)} seconds.`, sent ? changeUnknown : "Try again.", `${where}: no answer in time`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new SftpApiError(0, what, cancelled ? "The request was cancelled." : "The panel could not reach its server.", sent ? changeUnknown : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? serverText(problem.errors[0].message, 300) : "";
      const { why, next, internal } = explain(operation, response.status, serverText(problem.detail, 900));
      throw new SftpApiError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${first ? `; ${first}` : ""}${internal ? `; ${internal}` : ""}`);
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

function keysURL(operation: Operation, accountId: string): string {
  if (!validAccountId(accountId)) throw new SftpApiError(404, whatFailed[operation], "This page does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");
  return `/api/v1/websites/sites/${accountId}/sftp-keys`;
}

export async function getSftp(accountId: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteSftp> {
  const url = keysURL("read", accountId);
  const sftp = parseWebsiteSftp(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!sftp) throw unexpected("read", `GET ${url}`);
  return sftp;
}

// Saves the whole key set at the revision the section read. Nothing has been
// sent when the session check fails.
export async function saveSftpKeys(accountId: string, revision: number, lines: readonly string[], options: { signal?: AbortSignal } = {}): Promise<WebsiteSftp> {
  const url = keysURL("save", accountId);
  const signedOut = (technical: string) => new SftpApiError(401, whatFailed.save, "Your sign-in has ended.", "Sign in again, then try again.", `${technical}; nothing was sent`);
  const session = await request("save", "/api/v1/session", { timeoutMs: readTimeoutMs, signal: options.signal }).catch((error) => {
    if (error instanceof SftpApiError && error.status === 401) throw signedOut("GET /api/v1/session returned HTTP 401");
    throw error;
  });
  if (!validSession(session) || !session.authenticated) throw signedOut("GET /api/v1/session: not signed in");
  const sftp = parseWebsiteSftp(await request("save", url, { method: "PUT", body: { keys: [...lines], expected_revision: revision }, csrf: session.csrf_token, timeoutMs: changeTimeoutMs, signal: options.signal }));
  if (!sftp) throw unexpected("save", `PUT ${url}`);
  return sftp;
}
