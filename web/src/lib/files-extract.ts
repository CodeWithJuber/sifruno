import type { ExtractResult, FileEntry } from "./files-api";
import { archiveKind, checkName, folderLabel, joinPath } from "./files-api";

// Extracting an archive on a website's Files page: which rows offer it, the
// folder it goes into, and the line that says what happened. Pure pieces,
// so node tests check every sentence; SiteFiles.tsx draws them and
// files-api.ts sends the request.

// The route, as the server's customer table names it (customer-routes.json).
export const extractRoute = "POST /api/v1/websites/sites/{account_id}/files/extract";

// A row offers Extract when it is a file whose name ends like an archive the
// server reads. A link to an archive does not: the server opens no links.
export const canExtract = (entry: Pick<FileEntry, "name" | "type">) => entry.type === "file" && archiveKind(entry.name) !== undefined;

// Where the archive goes: a new folder next to it (the default), or the
// folder it is in.
export type ExtractChoice = "new" | "here";

// The archive's name without its ending: shop.tar.gz is shop. A name left
// empty, or one the file manager could not make, is "archive".
export function archiveStem(name: string): string {
  const ending = archiveKind(name) ? (/\.(tar\.gz|tgz|tar|zip)$/i.exec(name)?.[0] ?? "") : "";
  const stem = name.slice(0, name.length - ending.length);
  return stem && !checkName(stem) ? stem : "archive";
}

// The new folder's name: the archive's stem, or stem-2, stem-3 … when the
// folder already holds that name.
export function newFolderName(archive: string, taken: ReadonlySet<string>): string {
  const stem = archiveStem(archive);
  if (!taken.has(stem)) return stem;
  for (let n = 2; ; n += 1) {
    const name = `${stem}-${n}`;
    if (!taken.has(name)) return name;
  }
}

// What is wrong with a typed new folder name, or undefined.
export function newFolderTaken(name: string, taken: ReadonlySet<string>): string | undefined {
  if (taken.has(name)) return `A file or folder named ${name} is already here. Choose another name, or extract into this folder instead.`;
  return undefined;
}

// The folder to send: folder is the one the archive is in.
export const extractTo = (folder: string, choice: ExtractChoice, name: string) => choice === "new" ? joinPath(folder, name) : folder;

export const extractButton = (choice: ExtractChoice) => choice === "new" ? "Extract into the new folder" : "Extract here";

// The dialog's option to replace files of the same name, by the label the
// line after a partial extract names it with.
export const extractReplaceLabel = "Replace files that are already there";

// What the dialog says before anything is sent.
export const extractRules = "Links and devices in the archive are never extracted, and an archive with a name that would land outside the folder is refused whole. If the extract is refused or fails, nothing is kept: the files are unpacked out of sight first and put in place at the end.";

const plural = (n: number, one: string, many: string, format: (n: number) => string) => `${format(n)} ${n === 1 ? one : many}`;
const were = (n: number) => n === 1 ? "was" : "were";

// The line the page shows after an extract: what was written and where, then
// what was not. format writes a count in the reader's language.
export function extractSummary(r: ExtractResult, format: (n: number) => string = String): string {
  const where = folderLabel(r.path);
  const parts: string[] = [];
  if (r.files > 0 || r.folders > 0) {
    const written = [r.files > 0 ? plural(r.files, "file", "files", format) : "", r.folders > 0 ? plural(r.folders, "folder", "folders", format) : ""].filter(Boolean).join(" and ");
    parts.push(`Extracted ${written} into ${where}.`);
  } else if (r.new_folder) {
    parts.push(`Made the folder ${where}, but the archive held nothing to extract into it.`);
  } else {
    parts.push(`Nothing was extracted into ${where}.`);
  }
  if (r.replaced > 0) {
    parts.push(r.files === 1 ? "It replaced a file that was already there."
      : r.replaced === 1 ? "1 of them replaced a file that was already there."
        : `${format(r.replaced)} of them replaced files that were already there.`);
  }
  if (r.links > 0) parts.push(`${plural(r.links, "link", "links", format)} ${were(r.links)} not extracted.`);
  if (r.special > 0) parts.push(`${plural(r.special, "device or pipe", "devices or pipes", format)} ${were(r.special)} not extracted.`);
  if (r.unusable > 0) parts.push(`${plural(r.unusable, "name", "names", format)} the file manager cannot show ${were(r.unusable)} not extracted; use SFTP for ${r.unusable === 1 ? "it" : "them"}.`);
  if (r.not_placed > 0) parts.push(`${plural(r.not_placed, "file or folder", "files or folders", format)} ${were(r.not_placed)} not put in place because the folder changed while the archive was extracted. Reload the folder to see it as it is now.`);
  // What this extract did put in place is there now: extracting again
  // without replacing would stop at it.
  if (r.denied > 0) parts.push(`${plural(r.denied, "file or folder", "files or folders", format)} ${were(r.denied)} not put in place because the website's own permissions no longer allow adding files to the folder ${r.denied === 1 ? "it goes" : "they go"} in. Change that folder's permissions in the file manager, then extract into the same folder again with “${extractReplaceLabel}” ticked.`);
  return parts.join(" ");
}
