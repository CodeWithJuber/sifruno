// A cPanel, DirectAdmin, CyberPanel or Plesk backup file for "Move a website here": the shape of what the
// server read from an uploaded file, and the checks on a chosen file before
// it is sent.
import { formatBytes } from "./format";
import { parseMovePhp } from "./migration-php";
import type { MovePhp } from "./migration-php";

// What an uploaded backup file holds, as the server read it, and what will
// not move, each with its reason.
export interface ArchiveItem { part: string; text: string; where: string }
// panel is which panel made the file, as the server read it from the file.
// php_source is the site's PHP package as the file's userdata names it,
// such as ea-php74; empty when it names none. www says the site answers for
// www.<domain> too; false from a server from before it was sent.
// The panels whose backup files the server reads, in one place: add a panel
// here and every list of them in the move's screens follows. name is what
// the panel is called, file what to choose, make how to make that file there.
export const archiveSources = {
  cpanel: { name: "cPanel", file: "a cPanel full backup", make: "Open Backup, then Download a Full Account Backup." },
  directadmin: { name: "DirectAdmin", file: "a DirectAdmin user backup", make: "Make a user backup (user.ADMIN.NAME.tar.zst or .tar.gz)." },
  cyberpanel: { name: "CyberPanel", file: "a CyberPanel website backup", make: "Make a website backup (backup-DOMAIN-DATE.tar.gz)." },
  plesk: { name: "Plesk", file: "a Plesk subscription backup", make: "Open the subscription, then Backup & Restore. Make a full backup with files and databases, and download it (backup_DOMAIN_DATE.tar)." },
} as const;
export type ArchivePanel = keyof typeof archiveSources;
export const archivePanels = Object.fromEntries(Object.entries(archiveSources).map(([key, p]) => [key, p.name])) as Record<ArchivePanel, string>;
const either = (items: string[]) => items.length < 2 ? items.join("") : `${items.slice(0, -1).join(", ")} or ${items[items.length - 1]}`;
export const archivePanelNames = either(Object.values(archiveSources).map((p) => p.name));
export interface MigrationArchive { user: string; domain: string; databases: string[]; bytes: number; home_bytes: number; php_source: string; www: boolean; not_carried: ArchiveItem[]; panel: ArchivePanel }
// php_plan is the PHP version the copy runs, from the file's userdata, and
// whether it is installed here; left out by a server from before PHP
// versions.
export interface ArchiveSource { id: string; archive: MigrationArchive; expires_at: string; php_plan?: MovePhp }

export const maxArchiveBytes = 32 * 1024 ** 3;

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, max = 4096): v is string => typeof v === "string" && v.length <= max;
const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;

export function parseArchiveSource(v: unknown): ArchiveSource | undefined {
  const s = object(v) ? v.source : undefined;
  if (!object(s) || !text(s.id) || !/^[a-f0-9]{32}$/.test(s.id) || s.via !== "archive" || !text(s.expires_at, 40)) return undefined;
  const a = s.archive;
  if (!object(a) || !text(a.user, 32) || !/^[a-z][a-z0-9_]{2,31}$/.test(a.user) || !text(a.domain, 253) || !count(a.bytes) || !count(a.home_bytes) || !(a.php_source === undefined || text(a.php_source, 64)) || !(a.www === undefined || typeof a.www === "boolean")) return undefined;
  // The server sends no panel for a cPanel file.
  if (!(a.panel === undefined || (typeof a.panel === "string" && a.panel !== "cpanel" && Object.hasOwn(archiveSources, a.panel)))) return undefined;
  if (!Array.isArray(a.databases) || a.databases.length > 64 || !a.databases.every((d) => text(d, 64))) return undefined;
  if (!Array.isArray(a.not_carried) || a.not_carried.length > 200) return undefined;
  const items: ArchiveItem[] = [];
  for (const i of a.not_carried) {
    if (!object(i) || !text(i.part, 32) || !text(i.text, 1100) || !(i.where === undefined || text(i.where, 1100))) return undefined;
    items.push({ part: i.part, text: i.text, where: (i.where as string | undefined) ?? "" });
  }
  const php = s.php === undefined ? undefined : parseMovePhp(s.php);
  if (s.php !== undefined && !php) return undefined;
  return { id: s.id, expires_at: s.expires_at, ...(php ? { php_plan: php } : {}), archive: { user: a.user, domain: a.domain, databases: a.databases as string[], bytes: a.bytes, home_bytes: a.home_bytes, php_source: (a.php_source as string | undefined) ?? "", www: a.www === true, not_carried: items, panel: (a.panel as ArchivePanel | undefined) ?? "cpanel" } };
}

// What to do with a file that is too large, by what it is uploaded for.
export const archiveElsewhere = { website: "Move the website from its server instead.", mail: "Connect to the old server instead." } as const;

// checkArchiveFile says why a chosen file cannot be a backup file this
// server takes, or undefined. instead says what the file is uploaded for: a
// website's move reads every panel's files, its mail only cPanel's. DirectAdmin
// writes .tar.zst unless it is told otherwise; cPanel does not.
const archiveKinds = {
  website: { names: /\.(tar\.gz|tgz|tar|tar\.zst)$/i, no: `This is not a backup file Sifruno reads. Choose ${either(Object.values(archiveSources).map((p) => p.file))}; its name ends in .tar.gz, .tar.zst or .tar.` },
  mail: { names: /\.(tar\.gz|tgz|tar)$/i, no: "This is not a cPanel backup file. Choose the file cPanel's Backup page downloaded; its name ends in .tar.gz." },
} as const;

export function checkArchiveFile(file: { name: string; size: number } | undefined, instead: string = archiveElsewhere.website): string | undefined {
  const kind = archiveKinds[instead === archiveElsewhere.website ? "website" : "mail"];
  if (!file) return "Choose the backup file first.";
  if (!kind.names.test(file.name)) return kind.no;
  if (file.size <= 0) return "This file is empty.";
  if (file.size > maxArchiveBytes) return `This file is larger than 32 GB, the most one move takes. ${instead}`;
  return undefined;
}

// Kept for the screens that still call it; new code calls lib/format.
export const sizeText = formatBytes;
