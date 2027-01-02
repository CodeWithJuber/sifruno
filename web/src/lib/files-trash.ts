import { baseName, folderLabel, parentPath, sizeLabel } from "./files-api";
import type { TrashItem } from "./files-api";

// The sentences of a website's trash, pure so node tests check them;
// SiteTrash.tsx draws them.

export type TrashJob = "putBack" | "purge";

export const itemName = (item: Pick<TrashItem, "path">) => baseName(item.path);
export const fromFolder = (item: Pick<TrashItem, "path">) => folderLabel(parentPath(item.path));

export function itemSize(item: Pick<TrashItem, "type" | "size" | "size_partial">): string {
  if (item.type === "link") return "a link";
  if (item.type === "other") return "a special file";
  return item.size_partial ? `at least ${sizeLabel(item.size)}` : sizeLabel(item.size);
}

// When old items go is said as it happens: nothing runs on its own.
export function trashRules(keepDays = 30): string {
  return `What is here counts against the website's disk quota. Items older than ${keepDays} days are deleted for good the next time the file manager is used on this website, not at a set time.`;
}

export interface Question { title: string; body: string; confirm: string }

export function purgeQuestion(items: readonly Pick<TrashItem, "path">[], format: (n: number) => string = String): Question {
  const one = items.length === 1;
  return {
    title: one ? `Delete ${itemName(items[0])} for good?` : `Delete ${format(items.length)} items for good?`,
    body: `This cannot be undone here; a backup can bring ${one ? "it" : "them"} back.`,
    confirm: "Delete for good",
  };
}

export function emptyQuestion(listed: number, unlisted: number, format: (n: number) => string = String): Question {
  const all = listed + unlisted;
  return {
    title: "Empty the trash?",
    body: `${all === 1 ? "The 1 item in it is" : `All ${format(all)} items in it are`} deleted for good. This cannot be undone here; a backup can bring files back.`,
    confirm: "Empty trash",
  };
}

// What a put back or a delete for good did; name is the one item asked for.
export function trashDone(job: TrashJob, done: number, total: number, name: string | undefined, format: (n: number) => string = String): string {
  const verb = job === "putBack" ? "Put back" : "Deleted";
  const tail = job === "putBack" ? "" : " for good";
  if (done <= 0) return "";
  if (name !== undefined) return `${verb} ${name}${tail}.`;
  return done === total ? `${verb} all ${format(total)}${tail}.` : `${verb} ${format(done)} of ${format(total)}${tail}.`;
}

// What a delete for good or an empty could not remove.
export function leftSentence(left: number, format: (n: number) => string = String): string {
  if (left <= 0) return "";
  return `${left === 1 ? "1 item is" : `${format(left)} items are`} still in the trash: there was not time to remove everything, or the website's permissions keep ${left === 1 ? "it" : "them"}. Choose Empty trash again; if that does not help, use SFTP on the .sifruno-trash folder.`;
}
