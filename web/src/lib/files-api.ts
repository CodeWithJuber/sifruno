import { formatBytes } from "./format";
import { validSession } from "./sites-api";

// Client for a website's Files page: the hosting account's real home
// folder. The server runs every operation as the site's own user and is the
// authority on every rule; the checks here mirror it so the page can say
// what is wrong before anything is sent. Paths are relative to the home:
// "" is the home itself.

export type EntryType = "file" | "folder" | "link" | "other";
export interface FileEntry {
  name: string;
  // link: a symbolic link, shown as itself; the server never follows it.
  // other: a device, socket or pipe.
  type: EntryType;
  size: number;
  // Four octal digits, such as "0644".
  mode: string;
  // RFC 3339 in UTC.
  modified: string;
  // Files only: changes whenever the file changes. A save sends it back.
  version?: string;
  // Why the file manager does not rename, move, delete or change it: a
  // folder the platform made (public_html, OpenLiteSpeed's .lsns).
  locked?: string;
}
// locked: why nothing in this folder can be added, changed or removed here.
export interface Folder { path: string; entries: FileEntry[]; skipped: number; truncated: boolean; locked?: string }
export interface FileText { path: string; file: FileEntry; content: string }

// The server's bounds.
export const maxTextBytes = 1 << 20;
export const maxUploadBytes = 64 << 20;
export const maxPathBytes = 1024;
export const maxNameBytes = 255;
export const maxDepth = 64;
export const maxEntries = 5000;
// The folder the website serves. The page does not delete, rename or
// re-permission it; the server refuses that too.
export const siteFolder = "public_html";
// The website's trash folder, in the home (sitefiles.TrashFolder). The home's
// listing leaves it out; the Trash view shows what is in it.
export const trashFolder = ".sifruno-trash";
export const inTrash = (path: string) => path === trashFolder || path.startsWith(`${trashFolder}/`);

export const readTimeoutMs = 20000;
// The server gives a change 3 minutes, and an upload 16.
export const changeTimeoutMs = 3.5 * 60 * 1000;
export const uploadTimeoutMs = 16.5 * 60 * 1000;
// An extract may write a whole website: the server allows it 16 minutes
// (fileRouteWait "transfer" in internal/api/website_files.go).
export const extractTimeoutMs = 16.5 * 60 * 1000;
// So may a compress; the server stops one after 13 minutes itself.
export const compressTimeoutMs = 16.5 * 60 * 1000;
// And a copy, which the server also stops after 13 minutes.
export const copyTimeoutMs = 16.5 * 60 * 1000;
// The most names one compress or copy takes ticked (sitefiles.MaxCompressNames
// and MaxCompressNameBytes): more is a folder's job.
export const maxCompressNames = 1000;
export const maxCompressNameBytes = 32 << 10;

// ---- Names and paths ----------------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const control = /\p{Cc}/u;
const utf8Bytes = (value: string) => new TextEncoder().encode(value).length;
export const validAccountId = (v: unknown): v is string => text(v) && /^[a-f0-9]{32}$/.test(v);

// A string that UTF-8 can carry: no lone surrogate. JSON would send one as
// an escape the server turns into a replacement character.
export function wellFormed(value: string): boolean {
  for (let index = 0; index < value.length; index++) {
    const code = value.charCodeAt(index);
    if (code >= 0xd800 && code <= 0xdbff) {
      const next = value.charCodeAt(index + 1);
      if (!(next >= 0xdc00 && next <= 0xdfff)) return false;
      index++;
    } else if (code >= 0xdc00 && code <= 0xdfff) return false;
  }
  return true;
}

// What is wrong with a new name for a file or folder, or undefined.
export function checkName(name: string): string | undefined {
  if (!name) return "Enter a name.";
  if (name === "." || name === "..") return "A name cannot be . or .. on its own.";
  if (name.includes("/")) return "A name cannot hold a slash (/). Open the folder first, then make the new one there.";
  if (control.test(name) || !wellFormed(name)) return "Remove line breaks, tabs and other control characters.";
  if (utf8Bytes(name) > maxNameBytes) return `The name is too long: use at most ${maxNameBytes} bytes. Letters with accents or from other scripts take 2 to 4 bytes each.`;
  return undefined;
}

// A path as the server accepts it: names joined by "/", none of them empty,
// "." or "..", within the bounds.
export function validPath(path: string): boolean {
  if (path === "") return true;
  if (utf8Bytes(path) > maxPathBytes) return false;
  const names = path.split("/");
  return names.length <= maxDepth && names.every((name) => checkName(name) === undefined);
}

export const joinPath = (folder: string, name: string) => folder ? `${folder}/${name}` : name;
export const parentPath = (path: string) => path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : "";
export const baseName = (path: string) => path.slice(path.lastIndexOf("/") + 1);

// The breadcrumb: the home, then each folder down to path.
export function pathTrail(path: string): { name: string; path: string }[] {
  const trail = [{ name: "Home folder", path: "" }];
  if (!path) return trail;
  let current = "";
  for (const name of path.split("/")) {
    current = joinPath(current, name);
    trail.push({ name, path: current });
  }
  return trail;
}

// ---- What the page shows --------------------------------------------------------

// Kept for the screens that still call it; new code calls lib/format.
export const sizeLabel = formatBytes;

// Building an Intl.DateTimeFormat costs far more than using one, and a folder
// can list thousands of names: keep one formatter per locale.
const modifiedFormats = new Map<string | undefined, Intl.DateTimeFormat>();
export function modifiedLabel(modified: string, locale?: string): string {
  const when = new Date(modified);
  if (Number.isNaN(when.getTime())) return "Unknown";
  const key = locale ?? globalThis.panelLocale;
  let format = modifiedFormats.get(key);
  if (!format) {
    format = new Intl.DateTimeFormat(key, { dateStyle: "medium", timeStyle: "short" });
    modifiedFormats.set(key, format);
  }
  return (globalThis.panelDate ?? String)(format.format(when));
}

export interface Permissions { owner: Triple; group: Triple; others: Triple }
export interface Triple { read: boolean; write: boolean; execute: boolean }
const tripleOf = (digit: number): Triple => ({ read: (digit & 4) !== 0, write: (digit & 2) !== 0, execute: (digit & 1) !== 0 });
const digitOf = (t: Triple) => (t.read ? 4 : 0) + (t.write ? 2 : 0) + (t.execute ? 1 : 0);

// The permission bits of a listed mode; setuid, setgid and sticky are
// shown by modeLabel but the page never sets them.
export function permissionsOf(mode: string): Permissions {
  const bits = Number.parseInt(mode, 8) & 0o777;
  return { owner: tripleOf(bits >> 6), group: tripleOf((bits >> 3) & 7), others: tripleOf(bits & 7) };
}
export const modeOf = (p: Permissions) => `0${digitOf(p.owner)}${digitOf(p.group)}${digitOf(p.others)}`;
export const specialBits = (mode: string) => (Number.parseInt(mode, 8) & 0o7000) !== 0;

// "rw-r--r--", as ls shows it.
export function modeLabel(mode: string): string {
  const p = permissionsOf(mode);
  return [p.owner, p.group, p.others].map((t) => `${t.read ? "r" : "-"}${t.write ? "w" : "-"}${t.execute ? "x" : "-"}`).join("");
}

export function typeLabel(entry: FileEntry): string {
  switch (entry.type) {
    case "folder": return "Folder";
    case "link": return "Link";
    case "other": return "Special file";
    default: return "File";
  }
}

// Folders first, then by name as the reader's language sorts it.
export function sortEntries<T extends Pick<FileEntry, "name" | "type">>(entries: readonly T[], locale?: string): T[] {
  const collator = new Intl.Collator(locale, { numeric: true, sensitivity: "base" });
  return [...entries].sort((a, b) => (a.type === "folder" ? 0 : 1) - (b.type === "folder" ? 0 : 1) || collator.compare(a.name, b.name));
}

// Permissions in words, beside the mode: who may read, write and run a file
// or open a folder. The owner is the website's own user; others are
// everyone else, the web server included. A link's own mode means nothing:
// what it points to decides.
export function modeWords(mode: string, type: EntryType): string {
  if (type === "link") return "Set by what the link points to";
  const p = permissionsOf(mode);
  const verbs = (t: Triple) => {
    const v = [t.read ? "read" : "", t.write ? "write" : "", t.execute ? (type === "folder" ? "open" : "run") : ""].filter(Boolean);
    return v.length < 2 ? v.join("") : `${v.slice(0, -1).join(", ")} and ${v[v.length - 1]}`;
  };
  const can = (who: string, t: Triple, none: string) => (verbs(t) ? `${who} can ${verbs(t)}` : `${who} ${none} no access`);
  if (!verbs(p.owner) && !verbs(p.group) && !verbs(p.others)) return "No one has access";
  const same = (a: Triple, b: Triple) => a.read === b.read && a.write === b.write && a.execute === b.execute;
  const rest = same(p.group, p.others) ? [can("others", p.others, "have")] : [can("group", p.group, "has"), can("others", p.others, "have")];
  return [can("Owner", p.owner, "has"), ...rest].join("; ");
}

// What can be done with an entry. A link or special file can only be
// renamed or deleted; a file small enough opens in the editor. A locked
// entry (the site folder, OpenLiteSpeed's folder) is only opened and read.
export function actionsFor(entry: FileEntry, path: string, writable: boolean) {
  const own = path === siteFolder || Boolean(entry.locked);
  return {
    open: entry.type === "folder",
    edit: entry.type === "file" && entry.size <= maxTextBytes,
    download: entry.type === "file",
    rename: writable && !own,
    // A move is the same route as a rename, with the same rules.
    move: writable && !own,
    permissions: writable && !own && (entry.type === "file" || entry.type === "folder"),
    remove: writable && !own,
  };
}

// ---- Moving to another folder -----------------------------------------------------

// The server's rename takes a new path anywhere in the home (internal/api/
// website_files.go, rename-website-file; the file helper's rename in
// internal/sitefiles), so a move is a rename that keeps the name and changes
// the folder. The server never replaces a name, refuses a place inside the
// moved folder itself, and refuses OpenLiteSpeed's folder as a destination.

// OpenLiteSpeed's working folder: nothing moves into it (the server refuses).
export const lsnsFolder = ".lsns";

// A folder path as a person may type it: "/public_html/images/" becomes
// "public_html/images"; "/" and "" are the home folder. undefined when the
// server would refuse the path.
export function typedFolder(value: string): string | undefined {
  const path = value.trim().replace(/^\/+/, "").replace(/\/+$/, "");
  return validPath(path) ? path : undefined;
}

// How a folder is named on screen: "/public_html/images", or "the home folder".
export const folderLabel = (path: string) => path ? `/${path}` : "the home folder";

export const inSiteFolder = (path: string) => path === siteFolder || path.startsWith(`${siteFolder}/`);

// The archives the file manager extracts, by the name's ending, as the
// server reads them (sitefiles.ArchiveKind): zip, tar, and tar with gzip.
export type ArchiveKind = "zip" | "tar" | "tar.gz";
export function archiveKind(name: string): ArchiveKind | undefined {
  const lower = name.toLowerCase();
  if (lower.endsWith(".tar.gz") || lower.endsWith(".tgz")) return "tar.gz";
  if (lower.endsWith(".tar")) return "tar";
  if (lower.endsWith(".zip")) return "zip";
  return undefined;
}
export const notAnArchive = "Only .zip, .tar, .tar.gz and .tgz archives can be extracted here. Choose an archive with one of those endings, or use SFTP or SSH for other formats.";

// What the move of from into folder would be refused for before anything is
// sent, or undefined. taken: the names already in folder, when it was read.
// lockedFolder: the folder's own lock note from its listing.
export interface MoveCheck { why: string; next: string }
export function checkMove(from: string, folder: string, taken?: ReadonlySet<string>, lockedFolder?: string): MoveCheck | undefined {
  const name = baseName(from);
  const to = joinPath(folder, name);
  if (folder === parentPath(from)) return { why: `${name} is already in ${folderLabel(folder)}.`, next: "Choose another folder." };
  if (folder === from || folder.startsWith(`${from}/`)) return { why: `${folderLabel(folder)} is inside ${name} itself, and a folder cannot be moved into itself.`, next: "Choose a folder outside it." };
  if (folder === lsnsFolder || folder.startsWith(`${lsnsFolder}/`) || lockedFolder) return { why: `${folderLabel(folder)} is locked: ${lockedFolder || "the web server keeps its own files there"}`, next: "Choose another folder." };
  if (!validPath(to)) return { why: `The new path would be too long or too deep for the server (at most ${maxPathBytes} bytes and ${maxDepth} folders).`, next: "Choose a folder nearer the home folder." };
  if (taken?.has(name)) return { why: `${folderLabel(folder)} already has a file or folder named ${name}, and a move never replaces one.`, next: "Choose another folder, or rename one of the two first." };
  return undefined;
}

// The sentence the Move dialog says before sending, and what it changes.
export function moveSummary(name: string, folder: string): string {
  return `Move ${name} to ${folderLabel(folder)}.`;
}
export function moveEffects(entry: Pick<FileEntry, "type">, from: string, folder: string): string[] {
  const effects = [entry.type === "link" ? "The link itself moves; what it points to does not." : "Links to it by its old address, in pages or code, stop working."];
  const to = joinPath(folder, baseName(from));
  if (inSiteFolder(from) && !inSiteFolder(to)) effects.push(`It leaves ${siteFolder}, so the website no longer serves it.`);
  if (!inSiteFolder(from) && inSiteFolder(to)) effects.push(`It goes into ${siteFolder}, so anyone may be able to open it at the website's address.`);
  return effects;
}

// ---- Reading the server's answers -------------------------------------------------

const modeForm = /^[0-7]{4}$/;
const versionForm = /^[0-9a-f]{16}$/;
const types: readonly string[] = ["file", "folder", "link", "other"];

export function parseEntry(v: unknown): FileEntry | undefined {
  if (!object(v) || !text(v.name) || checkName(v.name) !== undefined || !text(v.type) || !types.includes(v.type)) return undefined;
  if (!Number.isSafeInteger(v.size) || (v.size as number) < 0 || !text(v.mode) || !modeForm.test(v.mode) || !text(v.modified) || Number.isNaN(Date.parse(v.modified))) return undefined;
  const type = v.type as EntryType;
  if (type === "file" ? !(text(v.version) && versionForm.test(v.version)) : v.version !== undefined || v.size !== 0) return undefined;
  if (!lockNote(v.locked)) return undefined;
  return { name: v.name, type, size: v.size as number, mode: v.mode, modified: v.modified, ...(type === "file" ? { version: v.version as string } : {}), ...(v.locked ? { locked: v.locked as string } : {}) };
}

// A lock's reason as the server words it: absent, or one short line.
const lockNote = (v: unknown) => v === undefined || (text(v) && v.length > 0 && v.length <= 300 && !control.test(v));

export function parseFolder(v: unknown, path: string): Folder | undefined {
  if (!object(v) || v.path !== path || !Array.isArray(v.entries) || v.entries.length > maxEntries || !Number.isSafeInteger(v.skipped) || (v.skipped as number) < 0 || typeof v.truncated !== "boolean") return undefined;
  if (!lockNote(v.locked)) return undefined;
  const entries: FileEntry[] = [];
  const seen = new Set<string>();
  for (const item of v.entries as unknown[]) {
    const entry = parseEntry(item);
    if (!entry || seen.has(entry.name)) return undefined;
    seen.add(entry.name);
    entries.push(entry);
  }
  return { path, entries, skipped: v.skipped as number, truncated: v.truncated, ...(v.locked ? { locked: v.locked as string } : {}) };
}

export function parseFileText(v: unknown, path: string): FileText | undefined {
  if (!object(v) || v.path !== path || !text(v.content)) return undefined;
  const file = parseEntry(v.file);
  if (!file || file.type !== "file" || file.name !== baseName(path) || utf8Bytes(v.content) !== file.size) return undefined;
  return { path, file, content: v.content };
}

// What an extract did (WebsiteFileExtracted in internal/api/website_files.go).
// path is the folder it extracted into. folders leaves out a folder that was
// there already, and the new folder itself. links, special and unusable are
// entries of the archive that were not extracted; not_placed are files and
// folders the extract wrote but did not put in place because the folder
// changed meanwhile, and denied those the website's own permissions kept out
// of their folder (both were removed; an empty hidden .sifruno-<random>.tmp
// folder can stay in a folder to extract into made read-only meanwhile).
export interface ExtractResult {
  path: string; new_folder: boolean; files: number; folders: number; replaced: number; bytes: number;
  links: number; special: number; unusable: number; not_placed: number; denied: number;
}
const counts = ["files", "folders", "replaced", "bytes", "links", "special", "unusable", "not_placed", "denied"] as const;
const count = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 0;

export function parseExtractResult(v: unknown, to: string, overwrite: boolean): ExtractResult | undefined {
  if (!object(v) || v.path !== to || typeof v.new_folder !== "boolean") return undefined;
  if (!counts.every((key) => count(v[key]))) return undefined;
  const result = { path: to, new_folder: v.new_folder } as ExtractResult;
  for (const key of counts) result[key] = v[key] as number;
  if (result.replaced > result.files || (!overwrite && result.replaced > 0)) return undefined;
  return result;
}

// What a compress made (WebsiteFileCompressed in internal/api/
// website_files.go). path is the new .zip; files, folders and bytes are what
// went into it, size the .zip's own. links, special and unusable are
// entries left out; locked is 1 when .lsns was ticked in the home and left
// out.
export interface CompressResult {
  path: string; files: number; folders: number; bytes: number; size: number;
  links: number; special: number; locked: number; unusable: number;
}
const compressCounts = ["files", "folders", "bytes", "size", "links", "special", "locked", "unusable"] as const;
// The smallest .zip there is: an empty one (sitefiles.EmptyZipBytes).
const emptyZipBytes = 22;

export function parseCompressResult(v: unknown, to: string, lsnsTicked: boolean): CompressResult | undefined {
  if (!object(v) || v.path !== to) return undefined;
  if (!compressCounts.every((key) => count(v[key]))) return undefined;
  const result = { path: to } as CompressResult;
  for (const key of compressCounts) result[key] = v[key] as number;
  if (result.size < emptyZipBytes || result.locked > (lsnsTicked ? 1 : 0)) return undefined;
  return result;
}

// What a copy made (WebsiteFileCopied in internal/api/website_files.go).
// to is the folder copied into; files, folders and bytes are what was
// written there. links, special and unusable are entries left out.
export interface CopyResult {
  to: string; files: number; folders: number; bytes: number;
  links: number; special: number; unusable: number;
}
const copyCounts = ["files", "folders", "bytes", "links", "special", "unusable"] as const;

export function parseCopyResult(v: unknown, to: string, ticked: number): CopyResult | undefined {
  if (!object(v) || v.to !== to) return undefined;
  if (!copyCounts.every((key) => count(v[key]))) return undefined;
  const result = { to } as CopyResult;
  for (const key of copyCounts) result[key] = v[key] as number;
  // Every ticked name is either copied or counted as left out.
  const entries = result.files + result.folders + result.links + result.special + result.unusable;
  if (entries < ticked || (result.files === 0 && result.bytes > 0)) return undefined;
  return result;
}

// ---- Errors ---------------------------------------------------------------------------

export type Operation = "list" | "read" | "save" | "upload" | "folder" | "rename" | "move" | "delete" | "mode" | "extract" | "compress" | "copy" | "trash" | "trashList" | "putBack" | "purge" | "emptyTrash";
const changes: readonly Operation[] = ["save", "upload", "folder", "rename", "move", "delete", "mode", "extract", "compress", "copy", "trash", "putBack", "purge", "emptyTrash"];

export const whatFailed: Record<Operation, string> = {
  list: "The folder could not be opened.",
  read: "The file could not be opened.",
  save: "The file was not saved.",
  upload: "The file was not uploaded.",
  folder: "The folder was not made.",
  rename: "The name was not changed.",
  move: "Nothing was moved.",
  delete: "Nothing was deleted.",
  mode: "The permissions were not changed.",
  extract: "Nothing was extracted.",
  compress: "Nothing was compressed.",
  copy: "Nothing was copied.",
  trash: "Nothing was moved to the trash.",
  trashList: "The trash could not be opened.",
  putBack: "It was not put back.",
  purge: "Nothing was deleted.",
  emptyTrash: "The trash was not emptied.",
};
const notConfirmed = "The panel could not confirm the change.";
const seeItNow = "Reload the folder to see it as it is now, then try again.";

// message is what happened; why says why and, from the server, what to do;
// next is the step when the server gave none; technical goes under
// "Technical details". next is the admin's step and may name the server
// and its services. customerNext is set where it does: the part of the step
// a customer's own login can do. The screen then adds who to ask
// (problemFrom in websites/state.ts); undefined means next suits both.
export class FilesApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly customerNext: string | undefined;
  readonly technical: string;
  constructor(status: number, what: string, why: string, next: string, technical: string, customerNext?: string) {
    super(what);
    this.name = "FilesApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext;
  }
}

function serverText(v: unknown, limit = 600): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// The server's detail already says why and what to do; these stand in when
// it sent none (an older server, a proxy's error page). internal: a name the
// words leave out, for "Technical details".
function explain(operation: Operation, status: number, detail: string): { why: string; next: string; customerNext?: string; internal?: string } {
  if (detail) return { why: detail, next: "" };
  const change = changes.includes(operation);
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: "That website, file or folder was not found.", next: seeItNow };
    case 409: return { why: "The website or the file changed, or the website was busy.", next: seeItNow };
    case 413: return { why: "The file is larger than the file manager allows.", next: "Use SFTP for large files." };
    case 503: return {
      why: "A part of the server that this needs is not available right now.", internal: "no detail from the server; HTTP 503 here usually means the account service is not running",
      next: change ? seeItNow : "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: change ? seeItNow : "Try again in a minute.",
    };
    default: return { why: `The server answered with an error (HTTP ${status}).`, next: change ? seeItNow : "Try again. If it keeps failing, check the Sifruno service log.", customerNext: change ? seeItNow : "Try again." };
  }
}

function problem(operation: Operation, status: number, value: unknown, where: string): FilesApiError {
  const body = object(value) ? value : {};
  const title = serverText(body.title, 100);
  const first = Array.isArray(body.errors) && object(body.errors[0]) ? serverText(body.errors[0].message, 300) : "";
  // A refusal by the panel's own admission has {error, message}.
  const detail = serverText(body.detail, 900) || serverText(body.message, 300);
  const { why, next, customerNext, internal } = explain(operation, status, detail);
  return new FilesApiError(status, whatFailed[operation], why, next, `${where} returned HTTP ${status}${title ? ` (${title})` : ""}${first ? `; ${first}` : ""}${internal ? `; ${internal}` : ""}`, customerNext);
}

const unexpected = (operation: Operation, where: string) => changes.includes(operation)
  ? new FilesApiError(0, notConfirmed, "The server's answer was not in the form the panel expects, so the panel cannot tell whether the change was made.", seeItNow, `${where}: response did not match the files contract`, seeItNow)
  : new FilesApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the files contract`, "Reload the page.");

const refused = (operation: Operation, why: string, technical: string) => new FilesApiError(0, whatFailed[operation], why, "", `${technical}; nothing was sent`);

// ---- Requests -------------------------------------------------------------------------

const base = (accountId: string) => `/api/v1/websites/sites/${accountId}/files`;
const query = (path: string) => `?path=${encodeURIComponent(path)}`;

async function request(operation: Operation, url: string, options: { method?: "GET" | "POST"; body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal }): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const sent = method === "POST";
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
      const what = sent ? notConfirmed : whatFailed[operation];
      if (timedOut) throw new FilesApiError(0, what, `The server did not answer within ${Math.round(options.timeoutMs / 1000)} seconds.`, sent ? seeItNow : "Try again. If it keeps happening, check the server's load.", `${where}: no answer in time`, sent ? seeItNow : "Try again.");
      const cancelled = Boolean(options.signal?.aborted);
      throw new FilesApiError(0, what, cancelled ? "The request was cancelled." : sent ? "The panel lost its connection to the server before it answered. The change may still finish." : "The panel could not reach its server.", sent ? seeItNow : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}`,
        sent ? seeItNow : "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) throw problem(operation, response.status, value, where);
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

// The CSRF token of the current session, as for every other change.
async function csrfToken(operation: Operation, signal?: AbortSignal): Promise<string> {
  const value = await request(operation, "/api/v1/session", { timeoutMs: readTimeoutMs, signal });
  if (!validSession(value)) throw new FilesApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page.", "GET /api/v1/session: response did not match the session contract; nothing was changed");
  if (!value.authenticated) throw new FilesApiError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "GET /api/v1/session: not signed in");
  return value.csrf_token;
}

function checkRequest(operation: Operation, accountId: string, paths: string[], target = true) {
  if (!validAccountId(accountId)) throw refused(operation, "This page does not point to a website. Go back to Websites and choose it there.", "account id is not 32 lowercase hex characters");
  for (const path of paths) {
    if (!validPath(path) || (target && path === "")) throw refused(operation, "That path cannot be used: a name is empty, . or .., holds a control character, or is too long. Choose another name.", "path outside the files contract");
  }
}

export async function listFolder(accountId: string, path: string, options: { signal?: AbortSignal } = {}): Promise<Folder> {
  checkRequest("list", accountId, [path], false);
  const url = base(accountId) + (path ? query(path) : "");
  const folder = parseFolder(await request("list", url, { timeoutMs: readTimeoutMs, signal: options.signal }), path);
  if (!folder) throw unexpected("list", `GET ${url}`);
  return folder;
}

// How long listFolderAgain waits before each further look.
export const lookAgainWaits: readonly number[] = [2000, 4000, 8000];

// listFolder for a place that has no "Try again" of its own: a website that is
// busy, or a server that did not answer, is asked again a few times. Any other
// refusal, and the last failure, are the caller's.
export async function listFolderAgain(accountId: string, path: string, options: { signal?: AbortSignal; waits?: readonly number[] } = {}): Promise<Folder> {
  const waits = options.waits ?? lookAgainWaits;
  for (let tries = 0; ; tries++) {
    try {
      return await listFolder(accountId, path, { signal: options.signal });
    } catch (failure) {
      const passes = failure instanceof FilesApiError && (failure.status === 0 || failure.status === 409 || failure.status >= 500);
      if (!passes || tries >= waits.length || options.signal?.aborted) throw failure;
    }
    await new Promise<void>((resolve) => {
      const done = () => { clearTimeout(timer); options.signal?.removeEventListener("abort", done); resolve(); };
      const timer = setTimeout(done, waits[tries]);
      options.signal?.addEventListener("abort", done, { once: true });
    });
    options.signal?.throwIfAborted();
  }
}

export async function readText(accountId: string, path: string, options: { signal?: AbortSignal } = {}): Promise<FileText> {
  checkRequest("read", accountId, [path]);
  const url = `${base(accountId)}/content${query(path)}`;
  const file = parseFileText(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal }), path);
  if (!file) throw unexpected("read", `GET ${url}`);
  return file;
}

// What is wrong with editor text, or undefined.
export function checkText(content: string): string | undefined {
  if (!wellFormed(content)) return "The text holds a broken character (half of an emoji or symbol). Remove it, then save.";
  if (content.includes("\u0000")) return "The text holds a NUL character, which a text file cannot. Remove it, then save.";
  if (utf8Bytes(content) > maxTextBytes) return "The text is larger than 1 MB, the most the editor saves. Shorten it, or upload the file instead.";
  return undefined;
}

async function change(operation: Operation, accountId: string, action: string, body: Record<string, string | boolean>, signal?: AbortSignal): Promise<FileEntry> {
  const csrf = await csrfToken(operation, signal);
  const url = `${base(accountId)}/${action}`;
  const entry = parseEntry(await request(operation, url, { method: "POST", body, csrf, timeoutMs: changeTimeoutMs, signal }));
  if (!entry) throw unexpected(operation, `POST ${url}`);
  return entry;
}

// Saves the whole file. expectedVersion is the version the editor opened,
// or "" for a new file; a file changed since is refused, not overwritten.
export async function saveText(accountId: string, path: string, content: string, expectedVersion: string, options: { signal?: AbortSignal } = {}): Promise<FileEntry> {
  checkRequest("save", accountId, [path]);
  const problemText = checkText(content);
  if (problemText) throw refused("save", problemText, "text outside the files contract");
  return change("save", accountId, "save", { path, content, expected_version: expectedVersion }, options.signal);
}

export async function makeFolder(accountId: string, path: string, options: { signal?: AbortSignal } = {}): Promise<FileEntry> {
  checkRequest("folder", accountId, [path]);
  return change("folder", accountId, "folder", { path }, options.signal);
}

export async function renameEntry(accountId: string, from: string, to: string, options: { signal?: AbortSignal } = {}): Promise<FileEntry> {
  checkRequest("rename", accountId, [from, to]);
  return change("rename", accountId, "rename", { path: from, to }, options.signal);
}

// Moves from into folder under the same name, with the rename route. The
// checks the panel can make (checkMove) are made first; nothing is sent
// when one fails.
export async function moveEntry(accountId: string, from: string, folder: string, options: { signal?: AbortSignal; taken?: ReadonlySet<string>; lockedFolder?: string } = {}): Promise<FileEntry> {
  const to = joinPath(folder, baseName(from));
  checkRequest("move", accountId, [from]);
  const wrong = checkMove(from, folder, options.taken, options.lockedFolder);
  if (wrong) throw new FilesApiError(0, whatFailed.move, wrong.why, wrong.next, "move refused by the panel's own check; nothing was sent");
  const entry = await change("move", accountId, "rename", { path: from, to }, options.signal);
  if (entry.name !== baseName(from)) throw unexpected("move", `POST ${base(accountId)}/rename`);
  return entry;
}

// Deletes for good, or with trash moves it to the website's trash, where it
// can be put back and counts against the disk quota.
export async function deleteEntry(accountId: string, path: string, options: { signal?: AbortSignal; trash?: boolean } = {}): Promise<FileEntry> {
  const operation: Operation = options.trash ? "trash" : "delete";
  checkRequest(operation, accountId, [path]);
  return change(operation, accountId, "delete", options.trash ? { path, trash: true } : { path }, options.signal);
}

// ---- The trash (internal/api/website_trash.go) -----------------------------------

export interface TrashItem {
  // Names the item in put back and delete for good.
  id: string;
  // Where it was, relative to the home.
  path: string;
  type: EntryType;
  // A folder's size is partial when it was too large to add up.
  size: number; size_partial: boolean;
  deleted: string;
  // From then on the next use of the file manager removes it.
  removed_after: string;
}
// skipped: things in the trash folder the panel cannot read as items.
export interface Trash { items: TrashItem[]; skipped: number; truncated: boolean; keep_days: number }

const trashId = /^[0-9]{10}-[0-9a-f]{16}$/;
const maxTrashItems = 1000;

export function parseTrashItem(v: unknown): TrashItem | undefined {
  if (!object(v) || !text(v.id) || !trashId.test(v.id) || !text(v.path) || v.path === "" || !validPath(v.path)) return undefined;
  if (!text(v.type) || !types.includes(v.type) || !count(v.size) || typeof v.size_partial !== "boolean") return undefined;
  if (!text(v.deleted) || Number.isNaN(Date.parse(v.deleted)) || !text(v.removed_after) || Number.isNaN(Date.parse(v.removed_after))) return undefined;
  return { id: v.id, path: v.path, type: v.type as EntryType, size: v.size, size_partial: v.size_partial, deleted: v.deleted, removed_after: v.removed_after };
}

export function parseTrash(v: unknown): Trash | undefined {
  if (!object(v) || !Array.isArray(v.items) || v.items.length > maxTrashItems || !count(v.skipped) || typeof v.truncated !== "boolean" || !count(v.keep_days)) return undefined;
  const items: TrashItem[] = [];
  const seen = new Set<string>();
  for (const value of v.items as unknown[]) {
    const item = parseTrashItem(value);
    if (!item || seen.has(item.id)) return undefined;
    seen.add(item.id);
    items.push(item);
  }
  return { items, skipped: v.skipped, truncated: v.truncated, keep_days: v.keep_days };
}

export async function listTrash(accountId: string, options: { signal?: AbortSignal } = {}): Promise<Trash> {
  checkRequest("trashList", accountId, []);
  const url = `${base(accountId)}/trash`;
  const trash = parseTrash(await request("trashList", url, { timeoutMs: changeTimeoutMs, signal: options.signal }));
  if (!trash) throw unexpected("trashList", `GET ${url}`);
  return trash;
}

async function trashChange(operation: Operation, accountId: string, action: string, body: Record<string, string>, signal?: AbortSignal): Promise<{ url: string; value: unknown }> {
  checkRequest(operation, accountId, []);
  if (body.id !== undefined && !trashId.test(body.id)) throw refused(operation, "That is not an item of the trash. Reload the trash and choose it again.", "id outside the trash contract");
  const csrf = await csrfToken(operation, signal);
  const url = `${base(accountId)}/${action}`;
  return { url, value: await request(operation, url, { method: "POST", body, csrf, timeoutMs: changeTimeoutMs, signal }) };
}

// Puts one item back where it was; nothing is ever replaced.
export async function putBack(accountId: string, id: string, options: { signal?: AbortSignal } = {}): Promise<TrashItem> {
  const { url, value } = await trashChange("putBack", accountId, "put-back", { id }, options.signal);
  const item = parseTrashItem(value);
  if (!item || item.id !== id) throw unexpected("putBack", `POST ${url}`);
  return item;
}

// left: what is still in the trash after a delete for good or an empty.
function leftOf(operation: Operation, url: string, value: unknown): number {
  if (!object(value) || !count(value.left)) throw unexpected(operation, `POST ${url}`);
  return value.left;
}
export async function purgeItem(accountId: string, id: string, options: { signal?: AbortSignal } = {}): Promise<number> {
  const { url, value } = await trashChange("purge", accountId, "purge", { id }, options.signal);
  return leftOf("purge", url, value);
}
export async function emptyTrash(accountId: string, options: { signal?: AbortSignal } = {}): Promise<number> {
  const { url, value } = await trashChange("emptyTrash", accountId, "empty-trash", {}, options.signal);
  return leftOf("emptyTrash", url, value);
}

export async function setPermissions(accountId: string, path: string, mode: string, options: { signal?: AbortSignal } = {}): Promise<FileEntry> {
  checkRequest("mode", accountId, [path]);
  if (!/^0[0-7]{3}$/.test(mode)) throw refused("mode", "Choose read, write and run permissions; special bits cannot be set here.", "mode outside the files contract");
  return change("mode", accountId, "mode", { path, mode }, options.signal);
}

// Extracts the archive at path into the folder to ("" is the home). A
// folder that is not there yet is made, in a folder that is. Without
// overwrite, a file of the same name refuses the whole extract before
// anything is written; with it, such files are replaced. The server writes
// into a hidden folder first, so a refusal or failure leaves nothing.
export async function extractArchive(accountId: string, path: string, to: string, overwrite: boolean, options: { signal?: AbortSignal } = {}): Promise<ExtractResult> {
  checkRequest("extract", accountId, [path]);
  checkRequest("extract", accountId, [to], false);
  if (!archiveKind(baseName(path))) throw refused("extract", notAnArchive, "not a .zip, .tar, .tar.gz or .tgz name");
  if (to === path || to.startsWith(`${path}/`)) throw refused("extract", "An archive cannot be extracted into itself. Choose a new folder next to it, or the folder it is in.", "destination is the archive or inside it");
  if (to === lsnsFolder || to.startsWith(`${lsnsFolder}/`)) throw refused("extract", `${folderLabel(to)} is locked: the web server keeps its own files there. Choose another folder.`, "destination under .lsns");
  const csrf = await csrfToken("extract", options.signal);
  const url = `${base(accountId)}/extract`;
  const value = await request("extract", url, { method: "POST", body: { path, to, overwrite }, csrf, timeoutMs: extractTimeoutMs, signal: options.signal });
  const result = parseExtractResult(value, to, overwrite);
  if (!result) throw unexpected("extract", `POST ${url}`);
  return result;
}

// Packs a folder, or names ticked in one, into a new .zip beside them.
// Without names, path is the folder to compress and to goes in the folder
// it is in; with names, path is the folder that holds them ("" is the home)
// and to goes in it. The server never replaces a name, leaves links,
// devices, pipes and sockets out, and writes the .zip out of sight first,
// so a refusal or failure leaves nothing behind.
export async function compressFiles(accountId: string, path: string, names: readonly string[] | undefined, to: string, options: { signal?: AbortSignal } = {}): Promise<CompressResult> {
  const fail = (why: string, technical: string) => refused("compress", why, technical);
  checkRequest("compress", accountId, [path], names === undefined);
  checkRequest("compress", accountId, [to]);
  const zip = baseName(to);
  if (archiveKind(zip) !== "zip") throw fail("The new file's name must end in .zip: a compress makes a .zip archive. Choose a name such as blog.zip.", "not a .zip name");
  if (parentPath(to) !== (names ? path : parentPath(path))) throw fail("The .zip is made in the folder that holds what it compresses (beside a folder, or among the ticked names). Choose a name for it in that folder.", ".zip not beside what it compresses");
  if (!names && to === path) throw fail("The .zip cannot have the name of the folder it compresses: that name is taken, and a compress never replaces one. Choose another name.", ".zip is the folder itself");
  if (names) {
    if (names.length === 0) throw fail("No file or folder is ticked. Tick at least one, or compress the folder itself from its menu.", "no names ticked");
    if (names.length > maxCompressNames || names.reduce((sum, name) => sum + utf8Bytes(name), 0) > maxCompressNameBytes) throw fail(`More names are ticked than one compress takes (${maxCompressNames} names, or 32 KB of names in all). Compress the folder that holds them instead, from its menu.`, "over the names bound");
    const seen = new Set([zip]);
    for (const name of names) {
      if (checkName(name) !== undefined || seen.has(name)) throw fail("Each ticked name must be one file or folder in this folder, ticked once, and none may have the .zip's own name. Reload the folder, tick again, and give the .zip a name no ticked file has.", "ticked names outside the compress contract");
      seen.add(name);
    }
  }
  if (path === lsnsFolder || path.startsWith(`${lsnsFolder}/`)) throw fail(`${folderLabel(path)} is locked: the web server keeps its own files there, and the file manager does not read them. Your website's files are in ${siteFolder}.`, "path under .lsns");
  const csrf = await csrfToken("compress", options.signal);
  const url = `${base(accountId)}/compress`;
  const body = names ? { path, names, to } : { path, to };
  const value = await request("compress", url, { method: "POST", body, csrf, timeoutMs: compressTimeoutMs, signal: options.signal });
  const result = parseCompressResult(value, to, path === "" && Boolean(names?.includes(lsnsFolder)));
  if (!result) throw unexpected("compress", `POST ${url}`);
  return result;
}

// Copies names ticked in the folder at path ("" is the home) into the
// folder at to, which must be there already. The server never replaces a
// name: one the folder already has refuses the whole copy. It leaves links,
// devices, pipes and sockets out, and writes out of sight first, so a
// refusal or failure leaves nothing behind.
export async function copyFiles(accountId: string, path: string, names: readonly string[], to: string, options: { signal?: AbortSignal } = {}): Promise<CopyResult> {
  const fail = (why: string, technical: string) => refused("copy", why, technical);
  checkRequest("copy", accountId, [path], false);
  checkRequest("copy", accountId, [to], false);
  if (names.length === 0) throw fail("No file or folder is ticked. Tick at least one, or choose Copy from a file's or folder's menu.", "no names ticked");
  if (names.length > maxCompressNames || names.reduce((sum, name) => sum + utf8Bytes(name), 0) > maxCompressNameBytes) throw fail(`More names are ticked than one copy takes (${maxCompressNames} names, or 32 KB of names in all). Copy the folder that holds them instead, from its menu.`, "over the names bound");
  const seen = new Set<string>();
  for (const name of names) {
    if (checkName(name) !== undefined || seen.has(name)) throw fail("Each ticked name must be one file or folder in this folder, ticked once. Reload the folder and tick again.", "ticked names outside the copy contract");
    seen.add(name);
  }
  const locked = (p: string) => p === lsnsFolder || p.startsWith(`${lsnsFolder}/`);
  if (locked(path) || locked(to) || ((path === "" || to === "") && names.includes(lsnsFolder))) throw fail(`${lsnsFolder} is locked: the web server keeps its own files there, so the file manager copies nothing out of it and puts nothing there. Your website's files are in ${siteFolder}.`, "copy reads or writes .lsns");
  if (to === path) throw fail("The folder to copy into is the folder the files are in. Choose another folder; a copy never replaces anything.", "destination is the source folder");
  if (names.some((name) => { const ticked = joinPath(path, name); return to === ticked || to.startsWith(`${ticked}/`); })) throw fail("A folder cannot be copied into itself or into a folder inside it. Choose a folder outside it.", "destination inside a ticked folder");
  const csrf = await csrfToken("copy", options.signal);
  const url = `${base(accountId)}/copy`;
  const value = await request("copy", url, { method: "POST", body: { path, names, to }, csrf, timeoutMs: copyTimeoutMs, signal: options.signal });
  const result = parseCopyResult(value, to, names.length);
  if (!result) throw unexpected("copy", `POST ${url}`);
  return result;
}

// A download is an ordinary link: the browser streams the file to disk
// with the session cookie, so nothing large passes through the page.
export function downloadURL(accountId: string, path: string): string {
  return `${base(accountId)}/download${query(path)}`;
}

// Uploads one file into folder, reporting progress. XMLHttpRequest is used
// because fetch() reports no upload progress. The file's own bytes are the
// body, so the browser sends its exact size as Content-Length.
export async function uploadFile(accountId: string, folder: string, file: File, overwrite: boolean, onProgress: (sent: number, total: number) => void, options: { signal?: AbortSignal } = {}): Promise<FileEntry> {
  const nameProblem = checkName(file.name);
  if (nameProblem) throw refused("upload", `The file's name cannot be used here: ${nameProblem}`, "file name outside the files contract");
  const path = joinPath(folder, file.name);
  checkRequest("upload", accountId, [path]);
  if (file.size > maxUploadBytes) throw refused("upload", `${file.name} is ${sizeLabel(file.size)}, larger than the 64 MB one upload can be. Use SFTP for large files.`, "file over the upload bound");
  const csrf = await csrfToken("upload", options.signal);
  const url = `${base(accountId)}/upload${query(path)}&overwrite=${overwrite ? "true" : "false"}`;
  const where = `POST ${url}`;
  return new Promise<FileEntry>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", url);
    xhr.timeout = uploadTimeoutMs;
    xhr.withCredentials = true;
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.setRequestHeader("Accept", "application/json");
    xhr.setRequestHeader("X-CSRF-Token", csrf);
    xhr.upload.addEventListener("progress", (event) => onProgress(event.loaded, event.lengthComputable ? event.total : file.size));
    const abort = () => xhr.abort();
    options.signal?.addEventListener("abort", abort, { once: true });
    const done = () => options.signal?.removeEventListener("abort", abort);
    xhr.addEventListener("load", () => {
      done();
      let value: unknown;
      try { value = JSON.parse(xhr.responseText); } catch { value = undefined; }
      if (xhr.status < 200 || xhr.status > 299) { reject(problem("upload", xhr.status, value, where)); return; }
      const entry = parseEntry(value);
      if (!entry || entry.name !== file.name) { reject(unexpected("upload", where)); return; }
      resolve(entry);
    });
    const lost = (why: string, technical: string) => { done(); reject(new FilesApiError(0, notConfirmed, why, seeItNow, `${where}: ${technical}`)); };
    xhr.addEventListener("error", () => lost("The panel lost its connection to the server during the upload. Part of the file may not have arrived; the server keeps nothing half-written.", "network error"));
    xhr.addEventListener("timeout", () => lost("The upload did not finish in time.", "no answer in time"));
    xhr.addEventListener("abort", () => lost("The upload was cancelled. The server keeps nothing half-written.", "cancelled"));
    xhr.send(file);
  });
}
