// The Activity page's words: who made a change, what it was, how it
// ended, and what it was about, in a person's words. The server records
// the principal's actor, the route's operation, the ids in the address and
// the status (internal/activitylog); it records no body, so a change is
// named by its route only ("Suspended or resumed a website": the record
// does not know which). Pure functions; no React, no imports.

export interface ActivityEntry {
  id: number;
  at: string;
  actor: string;
  token: boolean;
  operation: string;
  method: string;
  route: string;
  ids: Record<string, string>;
  status: number;
}

// Each change the panel serves, by the operation it is recorded under.
// TestActivityWordsCoverEveryChange (internal/api/activity_test.go) fails
// when a change has no sentence here or a sentence names no change.
// words:start
export const sentences: Readonly<Record<string, string>> = {
  // Websites
  "create-wordpress-website": "Created a WordPress website",
  "create-php-website": "Created a PHP website",
  "set-website-state": "Suspended or resumed a website",
  "set-website-state:suspended": "Suspended a website",
  "set-website-state:active": "Resumed a website",
  "delete-website": "Deleted a website",
  "set-website-php": "Changed a website's PHP version",
  "use-website-folder": "Repaired a website's folder",
  "add-website-domain": "Added a domain to a website",
  "remove-website-domain": "Removed a domain from a website",
  "add-website-redirect": "Added a redirect to a website",
  "remove-website-redirect": "Removed a redirect from a website",
  "set-website-always-https": "Changed Always use HTTPS on a website",
  "install-php-version": "Installed a PHP version on the server",
  // A website's files
  "save-website-file": "Saved a file in a website",
  "upload-website-file": "Uploaded a file to a website",
  "create-website-folder": "Created a folder in a website",
  "rename-website-file": "Renamed or moved a file in a website",
  "delete-website-file": "Deleted a file or folder in a website",
  "set-website-file-mode": "Changed a file's permissions in a website",
  "set-website-sftp-keys": "Changed the SFTP keys of a website",
  "set-website-cron": "Changed the cron jobs of a website",
  // Databases
  "create-site-database": "Created a database",
  "delete-site-database": "Deleted a database",
  "create-site-database-user": "Created a database user",
  "delete-site-database-user": "Deleted a database user",
  "set-site-database-user-password": "Changed a database user's password",
  "open-site-phpmyadmin": "Opened phpMyAdmin",
  // Backups
  "back-up-website": "Backed up a website",
  "restore-website-backup": "Restored a website from a backup",
  "drill-website-backup": "Tested restoring a website's backup",
  "export-website": "Made a cPanel backup file of a website",
  "set-backup-storage": "Changed the backup storage",
  "show-backup-password": "Showed the backup storage password",
  "confirm-backup-password-saved": "Confirmed the backup password is kept safe",
  // Moving a website here
  "open-migration-source": "Connected to another server to move a website",
  "connect-migration-whm": "Connected to a cPanel server to move a website",
  "confirm-migration-host-key": "Confirmed another server's identity",
  "install-migration-key": "Installed a key on another server",
  "cancel-migration-source": "Cancelled a connection to another server",
  "clear-stale-migration-key": "Marked a key on another server as removed",
  "upload-migration-archive": "Uploaded a cPanel backup file to move a website",
  "start-migration": "Started moving a website here",
  "verify-migration": "Checked a moved website",
  "accept-migration": "Accepted a moved website",
  "ready-migration": "Marked a moved website ready",
  // Hosting accounts
  "create-account": "Created a hosting account",
  "set-account-state": "Suspended or resumed a hosting account",
  "set-account-state:suspended": "Suspended a hosting account",
  "set-account-state:active": "Resumed a hosting account",
  "set-account-plan": "Changed a hosting account's plan and limits",
  "delete-account": "Deleted a hosting account",
  "abandon-account-create": "Cleaned up a hosting account that was not finished",
  "finish-account-delete": "Finished deleting a hosting account",
  // Customers and sign-in
  "operator-create-customer": "Created a customer login",
  "operator-customer-websites": "Changed which websites a customer login manages",
  "operator-customer-state": "Turned a customer login on or off",
  "operator-customer-setup-link": "Made a new setup link for a customer login",
  "operator-delete-customer": "Deleted a customer login",
  "operator-customer-setup-begin": "Started setting up a customer login",
  "operator-customer-setup-finish": "Finished setting up a customer login",
  "operator-view-as": "Started viewing the panel as a customer",
  "operator-view-as-end": "Stopped viewing the panel as a customer",
  "operator-login": "Signed in",
  "operator-logout": "Signed out",
  "operator-passkey-login-begin": "Started signing in with a passkey",
  "operator-passkey-login-finish": "Signed in with a passkey",
  "operator-revoke-session": "Signed out another session",
  "operator-revoke-other-sessions": "Signed out every other session",
  "operator-setup-totp": "Started setting up the admin login",
  "operator-setup-admin": "Set up the admin login",
  "operator-change-password": "Changed a sign-in password",
  "operator-authenticator-begin": "Started changing an authenticator app",
  "operator-authenticator-finish": "Changed an authenticator app",
  "operator-passkey-begin": "Started adding a passkey",
  "operator-passkey-finish": "Added a passkey",
  "operator-passkey-remove": "Removed a passkey",
  "operator-create-api-token": "Created an API token",
  "operator-revoke-api-token": "Revoked an API token",
  // This panel
  "save-host-contact": "Changed your business name and contact",
  "save-alerts": "Changed the alert settings",
  "send-test-alert": "Sent a test alert",
  "start-update": "Started updating Sifruno",
  // Static sites (old)
  "create-site": "Created a static site",
  "import-site-archive": "Imported a static site from a ZIP file",
  "remove-native-site": "Deleted a static site",
  "change-site-name": "Renamed a static site",
  "change-site-domain": "Changed a static site's domain",
  "set-site-state": "Suspended or resumed a static site",
  "write-site-file": "Saved a file in a static site",
  "delete-site-file": "Deleted a file in a static site",
  "rename-site-file": "Renamed a file in a static site",
  "upload-site-file": "Uploaded files to a static site",
  "replace-site-file": "Replaced a static site's files",
  "backup-site": "Backed up a static site",
  "remove-native-site-backup": "Deleted a static site's backup",
  "restore-site": "Restored a static site from a backup",
  "preview-native-site-restore": "Previewed restoring a static site",
  "restore-native-file": "Restored a file in a static site",
  "preview-native-file-restore": "Previewed restoring a file in a static site",
  "restore-uploaded-site-archive": "Restored a static site from an uploaded ZIP file",
  "restore-uploaded-site-archive-preview": "Previewed restoring a static site from a ZIP file",
  "set-native-backup-schedule": "Changed a static site's backup schedule",
};
// words:end

// What was done, as a sentence. An operation the table does not know is
// shown by its method and path, so a new route is never invisible.
export function what(e: Pick<ActivityEntry, "operation" | "method" | "route">): string {
  return Object.prototype.hasOwnProperty.call(sentences, e.operation) ? sentences[e.operation] : `${e.method} ${e.route}`;
}

// Whether the sentence came from the table.
export function known(e: Pick<ActivityEntry, "operation">): boolean {
  return Object.prototype.hasOwnProperty.call(sentences, e.operation);
}

// Who made the change, in a person's words.
export function who(e: Pick<ActivityEntry, "actor" | "token">): string {
  // An API token acts as the admin; the record does not yet say which
  // token (the sign-in code does not tell the API).
  if (e.token) return "An API token";
  if (e.actor === "local-operator") return "Admin";
  const viewing = /^admin:(\S+) as customer:(\S+)$/.exec(e.actor);
  if (viewing) return viewing[1] === "local-operator" ? `Admin, viewing as ${viewing[2]}` : `Admin ${viewing[1]}, viewing as ${viewing[2]}`;
  if (e.actor.startsWith("customer:")) return `Customer ${e.actor.slice("customer:".length)}`;
  if (e.actor.startsWith("admin:")) return `Admin ${e.actor.slice("admin:".length)}`;
  return e.actor;
}

// How it ended, only when it was not done: "Refused" when the panel would
// not let this person do it, "Failed" otherwise. undefined: done.
export function outcome(e: Pick<ActivityEntry, "status">): "Refused" | "Failed" | undefined {
  if (e.status >= 200 && e.status < 400) return undefined;
  return e.status === 401 || e.status === 403 ? "Refused" : "Failed";
}

// What the change was about, from the ids in its address. A website is
// shown by its domain when the websites list has it ("website"), as "a
// deleted website" when the list does not ("gone"), and as "a website"
// when the list could not be read (domains undefined: "unlisted"). Other ids are named in words; the
// rest (a session's or a job's number) go under Technical details only.
export type Target =
  | { kind: "website"; accountId: string; domain: string }
  | { kind: "gone"; accountId: string }
  | { kind: "unlisted"; accountId: string }
  | { kind: "named"; label: string; value: string };

const named: Readonly<Record<string, string>> = { username: "Customer login", name: "Database", user: "Database user" };

export function targets(e: Pick<ActivityEntry, "ids" | "route">, domains: ReadonlyMap<string, string> | undefined): Target[] {
  const out: Target[] = [];
  const account = e.ids.account_id ?? (e.route.startsWith("/api/v1/accounts/") ? e.ids.id : undefined);
  if (account) {
    const domain = domains?.get(account);
    out.push(domain ? { kind: "website", accountId: account, domain } : domains ? { kind: "gone", accountId: account } : { kind: "unlisted", accountId: account });
  }
  for (const key of ["username", "name", "user"]) {
    const value = e.ids[key];
    if (value) out.push({ kind: "named", label: named[key], value });
  }
  return out;
}

// What goes under Technical details: the status, the route and every id.
export function technical(e: ActivityEntry): string {
  const ids = Object.entries(e.ids).map(([k, v]) => `${k} ${v}`).join("\n");
  return `HTTP ${e.status}\n${e.method} ${e.route}\nOperation ${e.operation}\nEntry ${e.id}${ids ? `\n${ids}` : ""}`;
}

// The search field: every word typed must appear in who, what, the domain
// or a named id, ignoring case. Plain substring checks in one pass each:
// nothing typed is turned into a pattern.
export function targetText(t: Target): string {
  switch (t.kind) {
    case "website": return t.domain;
    case "gone": return "a deleted website";
    case "unlisted": return "a website";
    case "named": return `${t.label} ${t.value}`;
  }
}

export function matches(e: ActivityEntry, typed: string, domains: ReadonlyMap<string, string> | undefined): boolean {
  const words = typed.toLowerCase().split(/\s+/).filter(Boolean).slice(0, 20);
  if (words.length === 0) return true;
  const parts = [who(e), what(e), ...targets(e, domains).map(targetText)];
  const haystack = parts.join(" \n ").toLowerCase();
  return words.every((w) => haystack.includes(w));
}

// ---- Words for times -------------------------------------------------------------

// The panel's one style for a date with its time (as alerts-api.ts writes it).
export function when(iso: string, locale?: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "an unknown time";
  return d.toLocaleString(locale, { dateStyle: "medium", timeStyle: "short" });
}

// How long ago, in minutes, hours or days; "just now" under a minute.
export function ago(iso: string, now: Date): string {
  const minutes = Math.floor((now.getTime() - new Date(iso).getTime()) / 60000);
  if (!Number.isFinite(minutes)) return "at an unknown time";
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes} ${minutes === 1 ? "minute" : "minutes"} ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 48) return `${hours} ${hours === 1 ? "hour" : "hours"} ago`;
  return `${Math.floor(hours / 24)} days ago`;
}

export const emptyText = "No changes recorded yet. Changes made from now on appear here.";
export const noFailuresText = "Nothing recorded failed or was refused.";
export const noMatchText = "No change loaded matches the search.";

// The count line above the list ("60 changes loaded", "3 of 60 match").
export function countLine(shown: number, loaded: number, filtered: boolean): string {
  if (!filtered) return `${loaded} ${loaded === 1 ? "change" : "changes"} loaded`;
  return `${shown} of ${loaded} ${shown === 1 ? "matches" : "match"}`;
}
