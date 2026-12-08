// Another Linux server for "Move a website here": the shape of the
// websites the server read from the old server's web server, and the checks
// on what the person types (the account name here, root's password or a
// private key) before it is sent.
import { parseMovePhp } from "./migration-php";
import type { MovePhp } from "./migration-php";

// One thing that does not move, or stops a website from moving: plain
// words, and the file and line it came from for Technical details.
export interface SiteItem { part: string; text: string; where: string }
export interface ServerSite {
  domain: string;
  aliases: string[];
  www: boolean;
  server: "apache" | "nginx" | "openlitespeed";
  where: string;
  doc_root: string;
  owner: string;
  account: string;
  php_source: string;
  php: string;
  // Whether php is the old site's own version and installed here; left out
  // by a server from before PHP versions.
  php_plan?: MovePhp;
  wordpress: boolean;
  database: string;
  certificate: boolean;
  movable: boolean;
  refused: SiteItem[];
  not_carried: SiteItem[];
}

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, max = 4096): v is string => typeof v === "string" && v.length <= max;
const list = (v: unknown, max: number): v is unknown[] => Array.isArray(v) && v.length <= max;

function items(v: unknown): SiteItem[] | undefined {
  if (!list(v, 200)) return undefined;
  const out: SiteItem[] = [];
  for (const i of v) {
    if (!object(i) || !text(i.part, 32) || !text(i.text, 1100) || !(i.where === undefined || text(i.where, 1100))) return undefined;
    out.push({ part: i.part, text: i.text, where: (i.where as string | undefined) ?? "" });
  }
  return out;
}

export function parseSites(v: unknown): ServerSite[] | undefined {
  if (!object(v) || !list(v.sites, 500)) return undefined;
  const out: ServerSite[] = [];
  for (const s of v.sites) {
    if (!object(s) || !text(s.domain, 253) || !list(s.aliases, 64) || !s.aliases.every((a) => text(a, 253)) || typeof s.www !== "boolean") return undefined;
    if ((s.server !== "apache" && s.server !== "nginx" && s.server !== "openlitespeed") || !text(s.where, 1100) || !text(s.doc_root, 4096) || !text(s.owner, 32) || !text(s.account, 32)) return undefined;
    if (!text(s.php_source, 32) || !text(s.php, 8) || typeof s.wordpress !== "boolean" || !text(s.database, 64) || typeof s.certificate !== "boolean" || typeof s.movable !== "boolean") return undefined;
    const refused = items(s.refused), notCarried = items(s.not_carried);
    if (!refused || !notCarried) return undefined;
    const php = parseMovePhp(s);
    out.push({ domain: s.domain, aliases: s.aliases as string[], www: s.www, server: s.server, where: s.where, doc_root: s.doc_root, owner: s.owner, account: s.account,
      php_source: s.php_source, php: s.php, ...(php ? { php_plan: php } : {}), wordpress: s.wordpress, database: s.database, certificate: s.certificate, movable: s.movable, refused, not_carried: notCarried });
  }
  return out;
}

// The account name the website gets here, as the server takes it.
export function checkAccountName(value: string): string | undefined {
  if (!value) return "Enter the account name the website gets here.";
  if (value !== value.toLowerCase()) return "Use lowercase letters only.";
  if (!/^[a-z][a-z0-9_]{2,31}$/.test(value)) return "Use 3 to 32 lowercase letters, digits or _, starting with a letter.";
  return undefined;
}

// Root's password or a private key, as the server takes them: the server
// checks both again and keeps neither.
export function checkRootPassword(value: string): string | undefined {
  if (!value) return "Enter root's password on the old server.";
  if (/\p{Cc}/u.test(value)) return "Remove line breaks and tabs from the password.";
  if (new TextEncoder().encode(value).length > 1024) return "Use at most 1024 characters.";
  return undefined;
}
export function checkPrivateKey(value: string): string | undefined {
  const key = value.trim();
  if (!key) return "Paste the private key root accepts on the old server.";
  if (!/^-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----/.test(key) || !/-----END [A-Z0-9 ]*PRIVATE KEY-----$/.test(key)) return "Paste the whole private key, from its -----BEGIN line to its -----END line. A public key (ssh-ed25519 AAAA…) does not sign in.";
  if (new TextEncoder().encode(key).length > 16384) return "This key is larger than 16 KiB, more than a private key is.";
  return undefined;
}

// The database of a website that is not WordPress, as the person types it:
// its name on the old server, the database user the website signs in
// with, and that user's password. The server signs in with them to check
// that the database is the website's own, then copies it under the
// account's name; the website's own configuration is not changed. The
// password is a credential: the screen holds it until the move starts, it
// is sent then, and it is never stored or shown again.
export interface TypedDatabase { name: string; user: string; password: string }
export type TypedDatabaseProblems = Partial<Record<keyof TypedDatabase, string>>;

// A database is typed in only for a website that moves and has no
// wp-config.php: a WordPress site's database is read from that file.
export function takesTypedDatabase(site: ServerSite): boolean {
  return site.movable && !site.wordpress;
}

// The server's own schemas, which no website owns, and the names the
// server copies (letters, digits and _); it checks each again.
const systemSchemas = ["mysql", "information_schema", "performance_schema", "sys"];
const databaseIdentifier = /^[A-Za-z0-9_]{1,64}$/;

// Nothing typed is no database: the website moves without one. Once one
// field is typed, all three are needed.
export function checkTypedDatabase(d: TypedDatabase): TypedDatabaseProblems {
  if (!d.name && !d.user && !d.password) return {};
  const problems: TypedDatabaseProblems = {};
  if (!d.name) problems.name = "Enter the database's name, as the website's configuration gives it.";
  else if (!databaseIdentifier.test(d.name)) problems.name = "Use 1 to 64 letters, digits or _, the database names Sifruno copies.";
  else if (systemSchemas.includes(d.name.toLowerCase())) problems.name = `${d.name} is the database server's own database, not a website's. Enter the website's database.`;
  if (!d.user) problems.user = "Enter the database user the website signs in with.";
  else if (!databaseIdentifier.test(d.user)) problems.user = "Use 1 to 64 letters, digits or _, the database users Sifruno takes.";
  else if (d.user.toLowerCase() === "root") problems.user = "root is the database server's administrator, not the website's own user. Enter the user the website signs in with.";
  if (!d.password) problems.password = "Enter the password the website's configuration gives that user.";
  else if (/\p{Cc}/u.test(d.password)) problems.password = "Remove line breaks and tabs from the password.";
  else if (new TextEncoder().encode(d.password).length > 1024) problems.password = "Use at most 1024 characters.";
  return problems;
}

// The start request's three database fields as typed, or undefined when
// nothing was typed.
export interface TypedDatabaseFields { database_name: string; database_user: string; database_password: string }
export function typedDatabaseFields(d: TypedDatabase): TypedDatabaseFields | undefined {
  if (!d.name && !d.user && !d.password) return undefined;
  return { database_name: d.name, database_user: d.user, database_password: d.password };
}

// A site's main facts for the summary: what the server is and where the
// site's files are, in words.
export function serverName(site: ServerSite): string {
  return site.server === "nginx" ? "nginx" : site.server === "openlitespeed" ? "OpenLiteSpeed" : "Apache";
}
