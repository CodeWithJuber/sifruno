import type { FileEntry, MoveCheck } from "./files-api";
import { checkMove, folderLabel, inSiteFolder, joinPath, lsnsFolder, siteFolder } from "./files-api";
import { onlyYourHostCan } from "./your-host";

// A website's Files page acting on several entries at once, and offering
// only what the login may do. Pure pieces, so node tests check which
// entries can be ticked, what is refused before anything is sent, and every
// sentence the page says; SiteFiles.tsx draws them.
//
// The work is one request per entry with the routes that exist (a move is
// the rename route, a delete the delete route), except Compress and Copy,
// which take the whole selection in one request.

// ---- What the login may do ------------------------------------------------------------

// The routes the Files page calls, as the server's customer table names them
// (web/src/lib/customer-routes.json).
const filesRoute = (method: "GET" | "POST", action: string) => `${method} /api/v1/websites/sites/{account_id}/files/${action}`;
export const fileRoutes = {
  upload: filesRoute("POST", "upload"),
  newFolder: filesRoute("POST", "folder"),
  save: filesRoute("POST", "save"),
  rename: filesRoute("POST", "rename"),
  remove: filesRoute("POST", "delete"),
  trash: filesRoute("GET", "trash"),
  putBack: filesRoute("POST", "put-back"),
  purge: filesRoute("POST", "purge"),
  emptyTrash: filesRoute("POST", "empty-trash"),
  permissions: filesRoute("POST", "mode"),
  compress: filesRoute("POST", "compress"),
  copy: filesRoute("POST", "copy"),
  read: filesRoute("GET", "content"),
  download: filesRoute("GET", "download"),
  sftpKeys: "PUT /api/v1/websites/sites/{account_id}/sftp-keys",
} as const;

export type FileRight = keyof typeof fileRoutes;
export type FileRights = Record<FileRight, boolean>;

// What the viewer may do here: viewer.can for each route.
export function fileRights(can: (route: string) => boolean): FileRights {
  const rights = {} as FileRights;
  for (const key of Object.keys(fileRoutes) as FileRight[]) rights[key] = can(fileRoutes[key]);
  return rights;
}

// The changes a login can be refused, in the words of the one line that says so.
const changeWords: readonly [FileRight, string][] = [
  ["upload", "upload files"],
  ["newFolder", "make folders"],
  ["save", "make or change files"],
  ["rename", "rename or move"],
  ["remove", "delete"],
  ["permissions", "change permissions"],
  ["compress", "compress files"],
  ["copy", "copy files"],
];

const joinWords = (words: readonly string[], last = "or") => words.length < 2 ? words.join("") : `${words.slice(0, -1).join(", ")} ${last} ${words[words.length - 1]}`;

// The line that says what the login cannot do here and who can change that,
// or undefined when it may do everything. An admin may always do all.
// hostName names the host when the admin set one (useHostName).
export function rightsNote(rights: FileRights, hostName?: string): string | undefined {
  const missing = changeWords.filter(([key]) => !rights[key]).map(([, words]) => words);
  if (missing.length === 0) return undefined;
  const who = onlyYourHostCan("change what your login may do", hostName);
  if (missing.length === changeWords.length) {
    const look = rights.download ? "open and download these files" : "open these files";
    return `Your login can ${look}, but not change them. ${who}`;
  }
  return `Your login cannot ${joinWords(missing)} here. ${who}`;
}

// ---- Ticking entries --------------------------------------------------------------------

// Only files and folders can be packed or copied. A locked entry (the
// website's folder, OpenLiteSpeed's) and anything on a read-only page get none.
export function selectable(entryActions: { move: boolean; remove: boolean }, rights: Pick<FileRights, "rename" | "remove" | "compress" | "copy">, type: FileEntry["type"]): boolean {
  const pack = (rights.compress || rights.copy) && (type === "file" || type === "folder");
  return (entryActions.move && (rights.rename || pack)) || (entryActions.remove && rights.remove);
}

// The selection kept to the names the list shows now: an entry that is gone
// (moved, deleted, another folder) or hidden by the search is not acted on.
// Returns the same set when nothing changed, so React keeps its state.
export function pruneSelection(selected: ReadonlySet<string>, shown: Iterable<string>): ReadonlySet<string> {
  if (selected.size === 0) return selected;
  const kept = new Set<string>();
  for (const name of shown) if (selected.has(name)) kept.add(name);
  return kept.size === selected.size ? selected : kept;
}

// The "all shown" box: ticked when every selectable entry shown is, a dash
// when some are.
export function allShownState(selectableShown: number, selected: number): boolean | "some" {
  if (selected === 0 || selectableShown === 0) return false;
  return selected >= selectableShown ? true : "some";
}

// Ticking "all shown" when everything is already ticked clears it;
// otherwise it ticks every selectable entry the list shows.
export function toggleAllShown(selectableShown: readonly string[], selected: ReadonlySet<string>): ReadonlySet<string> {
  return selectableShown.length > 0 && selectableShown.every((name) => selected.has(name)) ? new Set() : new Set(selectableShown);
}

const counted = (n: number, format: (n: number) => string) => format(n);

// The label beside the "all shown" box. With a search typed it says it
// ticks the matches only.
export function selectAllLabel(selectableShown: number, finding: boolean, format: (n: number) => string = String): string {
  if (finding) return selectableShown === 1 ? "Select the 1 that matches" : `Select the ${counted(selectableShown, format)} that match`;
  return selectableShown === 1 ? "Select the 1 entry" : `Select all ${counted(selectableShown, format)}`;
}

export const selectedText = (n: number, format: (n: number) => string = String) => `${format(n)} selected`;

// What a screen reader hears after the selection changes.
export function selectionAnnouncement(n: number, format: (n: number) => string = String): string {
  return n === 0 ? "Nothing selected." : `${selectedText(n, format)}.`;
}

// ---- Moving several -----------------------------------------------------------------------

export interface Refusal { name: string; why: string }
export interface ManyCheck {
  // A reason no entry can go there at all.
  blocked?: MoveCheck;
  // Entries that cannot go there, by name. Nothing is sent while any is listed.
  refusals: Refusal[];
}

// What the move of the named entries of folder into to would be refused for
// before anything is sent. taken: the names already in to, when it was read;
// lockedFolder: to's own lock note.
export function checkMoveMany(folder: string, names: readonly string[], to: string, taken?: ReadonlySet<string>, lockedFolder?: string): ManyCheck {
  if (names.length === 0) return { blocked: { why: "Nothing is selected.", next: "Tick the files and folders to move first." }, refusals: [] };
  if (to === folder) return { blocked: { why: `${names.length === 1 ? "It is" : "They are"} already in ${folderLabel(to)}.`, next: "Choose another folder." }, refusals: [] };
  if (to === lsnsFolder || to.startsWith(`${lsnsFolder}/`) || lockedFolder) {
    return { blocked: { why: `${folderLabel(to)} is locked: ${lockedFolder || "the web server keeps its own files there"}`, next: "Choose another folder." }, refusals: [] };
  }
  const refusals: Refusal[] = [];
  for (const name of names) {
    const wrong = checkMove(joinPath(folder, name), to, taken);
    if (wrong) refusals.push({ name, why: wrong.why });
  }
  return { refusals };
}

export function moveManySummary(count: number, to: string, format: (n: number) => string = String): string {
  return `Move ${count === 1 ? "1 entry" : `${format(count)} entries`} to ${folderLabel(to)}.`;
}

// What moving count entries of folder to to changes, as the one-entry
// form says it (moveEffects in files-api.ts).
export function moveManyEffects(folder: string, to: string, count: number): string[] {
  const one = count === 1;
  const effects = [one ? "Links to it by its old address, in pages or code, stop working." : "Links to them by their old addresses, in pages or code, stop working."];
  const fromSite = inSiteFolder(joinPath(folder, "x"));
  const toSite = inSiteFolder(joinPath(to, "x"));
  if (fromSite && !toSite) effects.push(`${one ? "It leaves" : "They leave"} ${siteFolder}, so the website no longer serves ${one ? "it" : "them"}.`);
  if (!fromSite && toSite) effects.push(`${one ? "It goes" : "They go"} into ${siteFolder}, so anyone may be able to open ${one ? "it" : "them"} at the website's address.`);
  return effects;
}

// ---- Deleting several ---------------------------------------------------------------------

type Kind = Pick<FileEntry, "name" | "type">;

function kindCounts(entries: readonly Kind[]) {
  let files = 0, folders = 0, links = 0;
  for (const entry of entries) {
    if (entry.type === "folder") folders += 1; else if (entry.type === "link") links += 1; else files += 1;
  }
  return { files, folders, links };
}

// "2 files, 1 folder and 1 link".
export function countWords(entries: readonly Kind[], format: (n: number) => string = String): string {
  const { files, folders, links } = kindCounts(entries);
  const part = (n: number, one: string, many: string) => n ? `${format(n)} ${n === 1 ? one : many}` : "";
  return joinWords([part(files, "file", "files"), part(folders, "folder", "folders"), part(links, "link", "links")].filter(Boolean), "and");
}

// What a delete does, as its dialog says it: to the trash, or (toTrash
// false, for what is in the trash folder already) for good.
export const keepDays = 30;
export function deleteOutcome(count: number, toTrash: boolean): string {
  const it = count === 1 ? "it" : "them";
  if (!toTrash) return `This cannot be undone here; a backup can bring ${it} back.`;
  return `${count === 1 ? "It moves" : "They move"} to the trash, where you can put ${it} back for ${keepDays} days. The trash counts against the website's disk quota: if you need the space now, choose Delete for good, which cannot be undone here.`;
}

// The delete question: how many files and folders, the first few names, and
// what deleting them does.
export function deleteQuestion(entries: readonly Kind[], listed = 5, format: (n: number) => string = String, toTrash = true): { title: string; body: string; names: string[]; more: number } {
  const { folders, links } = kindCounts(entries);
  const body = [
    folders ? `Everything inside ${folders === 1 ? "the folder" : "the folders"} ${toTrash ? "goes too" : "is deleted too"}.` : "",
    links ? `A link is ${toTrash ? "moved" : "removed"} as a link; what it points to is kept.` : "",
    deleteOutcome(entries.length, toTrash),
  ].filter(Boolean).join(" ");
  const names = entries.slice(0, listed).map((entry) => entry.name);
  return { title: `Delete ${countWords(entries, format)}?`, body, names, more: entries.length - names.length };
}

export const moreText = (more: number, format: (n: number) => string = String) => `and ${format(more)} more`;

// ---- The run and its report ---------------------------------------------------------------

export type RunKind = "move" | "trash" | "delete";

// The words of a run: doing, done, and what an entry "could not be".
export const runWords: Record<RunKind, { doing: string; done: string; past: string; tail: string }> = {
  move: { doing: "Moving", done: "Moved", past: "moved", tail: "" },
  trash: { doing: "Moving to the trash", done: "Moved", past: "moved", tail: " to the trash" },
  delete: { doing: "Deleting", done: "Deleted", past: "deleted", tail: "" },
};

// "Moving 3 of 12": index is the entry being sent, from 0.
export function progressLine(kind: RunKind, index: number, total: number, format: (n: number) => string = String): string {
  return `${runWords[kind].doing} ${format(index + 1)} of ${format(total)}`;
}

// Whether a failure stops the rest of the run: the next entries would meet
// the same wall. A lost connection or timeout (the change may still
// finish), an ended sign-in, or the server's part that does the work not
// answering. A refusal of one entry (a name taken, permissions, gone) does
// not: the others are tried.
export function stopsTheRun(problem: { status: number; technical: string }): boolean {
  if (problem.status === 401 || problem.status === 503) return true;
  return problem.status === 0 && /network error|no answer in time/.test(problem.technical);
}

// Why the entries after a stop were not tried, as the report says it.
export function haltReason(problem: { status: number }): string {
  if (problem.status === 401) return "your sign-in ended";
  if (problem.status === 503) return "the part of the server that does this is not answering";
  return "the panel lost its connection to the server";
}

export interface RunTally {
  kind: RunKind;
  total: number;
  done: number;
  failed: number;
  notTried: number;
  // Stop was pressed.
  stopped: boolean;
  // A failure stopped the rest (haltReason's words).
  halted?: string;
  // The destination of a move.
  to?: string;
}

// The report's first line, also said in the page's status line.
export function runSummary(t: RunTally, format: (n: number) => string = String): string {
  const { done: verb, past, tail } = runWords[t.kind];
  const where = t.kind === "move" && t.to !== undefined ? ` to ${folderLabel(t.to)}` : tail;
  const head = t.done === t.total
    ? t.total === 1 ? `${verb} 1 entry${where}.` : `${verb} all ${format(t.total)}${where}.`
    : `${verb} ${format(t.done)} of ${format(t.total)}${where}.`;
  const failed = t.failed ? ` ${format(t.failed)} could not be ${past}${tail}; ${t.failed === 1 ? "it is" : "each is"} listed below with why.` : "";
  const why = t.halted ? t.halted : "you pressed Stop";
  const untried = t.notTried ? ` ${format(t.notTried)} ${t.notTried === 1 ? "was" : "were"} not tried because ${why}.` : "";
  return `${head}${failed}${untried}`;
}

// The names to tick again after a run: the ones that failed and the ones not tried.
export function selectAgain(results: readonly { name: string; ok: boolean }[], untried: readonly string[]): string[] {
  return [...results.filter((r) => !r.ok).map((r) => r.name), ...untried];
}

// ---- Find in the address --------------------------------------------------------------------

// What "Find in this folder" holds in the address (?find=), as the router
// parsed it. The router reads a value that looks like JSON as JSON, so a
// number typed into the address comes back as a number: it is taken as its
// text. Anything else is no search.
export function findFromAddress(search: Record<string, unknown> | undefined): string {
  const value = search?.find;
  if (typeof value === "string") return value.slice(0, 1024);
  if (typeof value === "number" && Number.isFinite(value)) return String(value);
  return "";
}

// The search the address gets for a folder and what is typed: the folder
// first, then the search; nothing for an empty one.
export function filesSearch(path: string, find: string): { path?: string; find?: string } {
  return { ...(path ? { path } : {}), ...(find.trim() ? { find } : {}) };
}
