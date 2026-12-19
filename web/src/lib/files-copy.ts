import type { CopyResult, FileEntry } from "./files-api";
import { checkName, folderLabel, inSiteFolder, joinPath, lsnsFolder, maxCompressNameBytes, maxCompressNames, siteFolder } from "./files-api";
import { formatBytes } from "./format";

// Copying files on a website's Files page: which rows offer it, what the
// destination dialog checks and says, and the line that says what
// happened. Pure pieces, so node tests check every sentence; SiteFiles.tsx
// draws them and files-api.ts sends the request (copyFiles).

const locked = (path: string) => path === lsnsFolder || path.startsWith(`${lsnsFolder}/`);

// A file's or folder's menu offers Copy, except in OpenLiteSpeed's working
// folder: the server copies nothing out of it. A link or a device is never
// copied, so it offers none. path is the entry's own.
export const canCopy = (entry: Pick<FileEntry, "type">, path: string) =>
  (entry.type === "file" || entry.type === "folder") && !locked(path);

export interface CopyRefusal { name: string; why: string }
// blocked: no copy can go to that folder at all; refusals: ticked names
// that cannot go there, which may be left out.
export interface CopyCheck { blocked?: { why: string; next: string }; refusals: CopyRefusal[] }

// What the panel can tell before sending a copy of names, ticked in folder,
// into to. taken: the names to already holds, when its list was read;
// lockedFolder: why to's own list says nothing may be added there. The
// server checks it all again and never replaces a name.
export function checkCopy(folder: string, names: readonly string[], to: string, taken?: ReadonlySet<string>, lockedFolder?: string): CopyCheck {
  if (names.length === 0) return { blocked: { why: "Nothing is ticked.", next: "Tick the files and folders to copy first." }, refusals: [] };
  if (names.length > maxCompressNames || names.reduce((sum, name) => sum + new TextEncoder().encode(name).length, 0) > maxCompressNameBytes) {
    return { blocked: { why: `More names are ticked than one copy takes (${maxCompressNames} names, or 32 KiB of names in all).`, next: "Copy the folder that holds them instead, from its menu, or tick fewer." }, refusals: [] };
  }
  if (to === folder) return { blocked: { why: `${names.length === 1 ? "It is" : "They are"} already in ${folderLabel(to)}, and a copy never replaces anything.`, next: "Choose another folder." }, refusals: [] };
  if (locked(folder)) return { blocked: { why: `${folderLabel(folder)} is locked: the web server keeps its own files there.`, next: `Your website's files are in ${siteFolder}.` }, refusals: [] };
  if (locked(to) || lockedFolder) return { blocked: { why: `${folderLabel(to)} is locked: ${lockedFolder || "the web server keeps its own files there."}`, next: "Choose another folder." }, refusals: [] };
  const refusals: CopyRefusal[] = [];
  for (const name of names) {
    const ticked = joinPath(folder, name);
    if (checkName(name) !== undefined) refusals.push({ name, why: `${name}: the file manager cannot use this name. Use SFTP for it.` });
    else if (to === ticked || to.startsWith(`${ticked}/`)) refusals.push({ name, why: `${name}: a folder cannot be copied into itself or into a folder inside it.` });
    else if (name === lsnsFolder && (folder === "" || to === "")) refusals.push({ name, why: `${name}: the web server's working folder is locked, so it is not copied out of the home or into it.` });
    else if (taken?.has(name)) refusals.push({ name, why: `${name}: ${folderLabel(to)} already has a file or folder with this name, and a copy never replaces one.` });
  }
  return { refusals };
}

// The dialog's title: "Copy index.php", or "Copy 2 files and 1 folder".
export const copyTitle = (entries: readonly Pick<FileEntry, "name">[], countWords: string) => entries.length === 1 ? `Copy ${entries[0].name}` : `Copy ${countWords}`;

export function copySummary(count: number, to: string, format: (n: number) => string = String): string {
  return `Copy ${count === 1 ? "1 entry" : `${format(count)} entries`} into ${folderLabel(to)}.`;
}

// What copying count entries of folder into to does, before anything is sent.
export function copyEffects(folder: string, to: string, count: number): string[] {
  const one = count === 1;
  const effects = [
    `The ${one ? "original stays" : "originals stay"} where ${one ? "it is" : "they are"}.`,
    "Links, devices, pipes and sockets are left out, and links are never followed. Permissions are kept, without setuid, setgid or sticky bits.",
    "If the copy cannot finish, nothing is left behind.",
  ];
  if (!inSiteFolder(joinPath(folder, "x")) && inSiteFolder(joinPath(to, "x"))) {
    effects.push(`The ${one ? "copy goes" : "copies go"} into ${siteFolder}, so anyone may be able to open ${one ? "it" : "them"} at the website's address.`);
  }
  return effects;
}

export const copyButton = "Copy here";

export const copyNeedsAttention = (r: CopyResult) => r.links + r.special + r.unusable > 0;

const plural = (n: number, one: string, many: string, format: (n: number) => string) => `${format(n)} ${n === 1 ? one : many}`;
const were = (n: number) => n === 1 ? "was" : "were";

// The line the page shows after a copy: what was copied where, its size,
// then what was left out. format writes a count in the reader's language.
export function copyResultSummary(r: CopyResult, format: (n: number) => string = String): string {
  const made = [r.files > 0 ? plural(r.files, "file", "files", format) : "", r.folders > 0 ? plural(r.folders, "folder", "folders", format) : ""].filter(Boolean).join(" and ");
  const parts = [made
    ? `Copied ${made}${r.files > 0 ? ` (${formatBytes(r.bytes)})` : ""} into ${folderLabel(r.to)}.`
    : `Nothing was copied into ${folderLabel(r.to)}: there was only what a copy leaves out.`];
  if (r.links > 0) parts.push(`${plural(r.links, "link", "links", format)} ${were(r.links)} left out.`);
  if (r.special > 0) parts.push(`${plural(r.special, "device, pipe or socket", "devices, pipes or sockets", format)} ${were(r.special)} left out.`);
  if (r.unusable > 0) parts.push(`${plural(r.unusable, "name", "names", format)} the file manager cannot show ${were(r.unusable)} left out; use SFTP for ${r.unusable === 1 ? "it" : "them"}.`);
  return parts.join(" ");
}
