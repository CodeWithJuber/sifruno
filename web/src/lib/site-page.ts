import { dayLabel, httpsState, phpEndNote } from "./websites-api";
import type { WebsiteAccessNote, WebsiteDetail, WebsitePlan, WebsiteUsage } from "./websites-api";
import { diskUse, serverClock } from "./site-tools-api";
import type { WebsiteCron } from "./site-tools-api";
import { actorLabel, formatWhen, recentBackupHours } from "./site-backups-api";
import type { JobResult, SiteBackups } from "./site-backups-api";

// A sentence kept as data; it is translated where it is drawn (lib/i18n.ts).
const msg = <Text extends string>(text: Text): Text => text;

// One website's page: which tabs it shows in Simple and Advanced view, the
// Overview's health checklist and its recent activity. Everything here is
// built from what the API reports; nothing is guessed.

// ---- Tabs ---------------------------------------------------------------------

export type ViewMode = "simple" | "advanced";
export type SiteTabId = "overview" | "files" | "databases" | "domains" | "protection" | "email" | "backups" | "cron" | "logs" | "terminal" | "settings";

export interface SiteTab {
  id: SiteTabId;
  label: string;
  // The last part of the tab's address; "" is the site's own address.
  segment: string;
  // Simple view keeps cron jobs and logs inside Settings.
  advancedOnly?: true;
  // Only an admin in its own view has the tab.
  adminOnly?: true;
  // The API routes the tab reads to show itself, as the server's customer
  // table names them. A customer sees every tab that is not adminOnly, so each
  // of these must be open to customers there (customer-routes.test.mjs checks
  // it against the table).
  needs: readonly string[];
  // The plan's tools the tab is made of (planTools in plans-api.ts): a plan
  // that leaves all of them out takes the tab from the website's customers.
  // A tab without them is on every plan.
  tools?: readonly string[];
}

// Every tab shows the site's name and state, read by the website's layout.
const siteRead = "GET /api/v1/websites/sites/{account_id}";

export const siteTabs: readonly SiteTab[] = [
  { id: "overview", label: msg("Overview"), segment: "", needs: [siteRead, `${siteRead}/usage`, `${siteRead}/backups`] },
  { id: "files", label: msg("Files"), segment: "files", needs: [siteRead, `${siteRead}/files`], tools: ["files", "git"] },
  // The panel's certificate state, for the note beside Open phpMyAdmin.
  { id: "databases", label: msg("Databases"), segment: "databases", needs: [siteRead, `${siteRead}/databases`, "GET /api/v1/session/passkey-login"], tools: ["databases"] },
  { id: "domains", label: msg("Domains and SSL"), segment: "domains", needs: [siteRead] },
  // Folders that ask for a password, and blocked addresses.
  { id: "protection", label: msg("Protection"), segment: "protection", needs: [siteRead, `${siteRead}/protection`], tools: ["domains"] },
  // The website's mailboxes, or, where the server hosts no email, where its
  // email lives.
  { id: "email", label: msg("Email"), segment: "email", needs: [siteRead, `${siteRead}/email`], tools: ["email"] },
  { id: "backups", label: msg("Backups"), segment: "backups", needs: [`${siteRead}/backups`], tools: ["backups"] },
  { id: "cron", label: msg("Cron jobs"), segment: "cron", advancedOnly: true, needs: [siteRead, `${siteRead}/cron`], tools: ["cron"] },
  { id: "logs", label: msg("Logs"), segment: "logs", advancedOnly: true, needs: [siteRead, `${siteRead}/logs/{kind}`], tools: ["logs"] },
  { id: "terminal", label: msg("Terminal"), segment: "terminal", advancedOnly: true, adminOnly: true, needs: [siteRead, "GET /api/v1/websites/terminals", `POST ${siteRead.slice(4)}/terminals`] },
  // In Simple view Settings also shows the cron jobs and logs.
  { id: "settings", label: msg("Settings"), segment: "settings", needs: [siteRead, `${siteRead}/cron`, `${siteRead}/logs/{kind}`] },
];

export function siteTab(id: SiteTabId): SiteTab {
  const tab = siteTabs.find((t) => t.id === id);
  if (!tab) throw new Error(`Unknown website tab ${id}`);
  return tab;
}

// What the website's plan leaves out for this viewer. Only a customer's view
// is held to it: an admin in its own view has every tool on every website.
export const toolsOffFor = (site: { plan?: Pick<WebsitePlan, "tools_off"> } | undefined, restricted: boolean): readonly string[] =>
  restricted ? site?.plan?.tools_off ?? [] : [];

// Whether the plan takes the whole tab away.
export function tabLeftOut(id: SiteTabId, toolsOff: readonly string[]): boolean {
  const { tools } = siteTab(id);
  return tools !== undefined && tools.every((tool) => toolsOff.includes(tool));
}

// The router path of a tab, with the account id left as a parameter.
export const tabRoute = (id: SiteTabId): string => {
  const { segment } = siteTab(id);
  return segment ? `/websites/sites/$accountId/${segment}` : "/websites/sites/$accountId";
};

// Which tab an address is on, or undefined when it is not a website's page.
export function tabFromPath(pathname: string): SiteTabId | undefined {
  const m = /^\/websites\/sites\/[^/]+(?:\/([^/]+))?\/*$/.exec(pathname);
  if (!m) return undefined;
  return siteTabs.find((t) => t.segment === (m[1] ?? ""))?.id;
}

// The tabs a site shows. A partly deleted site has no hosting account, so
// only its Overview and Settings (where it is deleted again) are there. An
// Advanced tab opened by its address in Simple view stays in the bar while it
// is the current page, so a shared link opens what was shared. siteActions is
// false for a viewer who may not change PHP, suspend or delete (a customer's
// login): its Settings page then holds only Simple view's cron jobs and logs,
// and is left out where it would be empty, unless it is the current page.
// admin: whether the viewer has the adminOnly tabs. toolsOff: what the plan
// leaves out for the viewer (toolsOffFor).
export function tabsFor(mode: ViewMode, state: string, current?: SiteTabId, siteActions = true, admin = false, toolsOff: readonly string[] = []): SiteTab[] {
  const settings = siteActions || (mode === "simple" && state !== "partly_deleted") || current === "settings";
  if (state === "partly_deleted") return siteTabs.filter((t) => t.id === "overview" || (t.id === "settings" && settings));
  return siteTabs.filter((t) => (!t.advancedOnly || mode === "advanced" || t.id === current) && (!t.adminOnly || admin) && (t.id !== "settings" || settings) && !tabLeftOut(t.id, toolsOff));
}

// Settings holds cron jobs and logs in Simple view; in Advanced view they
// are tabs of their own. The repair action and technical facts are Advanced.
export function viewShows(mode: ViewMode): { cronInSettings: boolean; logsInSettings: boolean; repair: boolean; technical: boolean } {
  const advanced = mode === "advanced";
  return { cronInSettings: !advanced, logsInSettings: !advanced, repair: advanced, technical: advanced };
}

// ---- The person's view, remembered in this browser ----------------------------

export const viewModeKey = "sifruno-site-view";

// storage is a function because reading localStorage itself can throw (a
// private window or blocked site data); then the view is Simple.
export function readViewMode(storage: () => Pick<Storage, "getItem">): ViewMode {
  try {
    return storage().getItem(viewModeKey) === "advanced" ? "advanced" : "simple";
  } catch {
    return "simple";
  }
}

// False when the browser refused to store it: the view still changes for
// this visit, and the next visit starts in Simple view.
export function saveViewMode(mode: ViewMode, storage: () => Pick<Storage, "setItem">): boolean {
  try {
    storage().setItem(viewModeKey, mode);
    return true;
  } catch {
    return false;
  }
}

// ---- Health checklist ---------------------------------------------------------

export type HealthState = "ok" | "attention" | "problem" | "checking" | "unknown";
export type HealthId = "serving" | "https" | "php" | "backups" | "disk" | "cron";

export interface HealthLine {
  id: HealthId;
  label: string;
  state: HealthState;
  detail: string;
  // The tab where the reader can act on it, for a line that is not ok. A
  // customer gets one only where its own login can do something there.
  fix?: SiteTabId;
  // For a customer, where only an admin can act: what that is, as the words
  // after "Only your host can" ("resume it"). The screen builds the sentence
  // with lib/your-host, so the host has one name everywhere.
  host?: string;
  // An internal name the detail leaves out, for "Technical details".
  technical?: string;
  // The serving line of a suspended website: the reason the admin gave, in
  // the admin's words, when one was given. The screen shows it quoted as
  // the host's words (suspend-reason.ts), as text.
  reason?: string;
  // The detail is a customer's "Suspended by your host": the screen names
  // the host with customerSuspendedLine (suspend-reason.ts). This module
  // imports nothing new, so the tests that load it keep their loaders.
  byHost?: true;
}

// What the reader can do about a line: open a tab, or wait for the host.
type Act = Pick<HealthLine, "fix" | "host" | "technical">;

// A read the checklist waits for: no data and not failed is still checking.
export interface Reading<T> { data?: T; failed: boolean }

const day = 24 * 60 * 60 * 1000;
// Backups run every night, so one older than two days means a night was
// missed (site-backups-api.ts, which the Backups page shares).
export { recentBackupHours };

// A last backup that ended more than recentBackupHours ago: nights were
// missed. Whole days since it ended, for the words ("3 days old");
// undefined while it is recent or its time cannot be read. The one rule for
// the checklist below, the header's light (backupFact in website-view.ts),
// the Backups page (backup-status.ts) and Home (shell/home-model.ts).
export function backupDaysOld(lastAt: number, now: Date): number | undefined {
  const age = now.getTime() - lastAt;
  return Number.isFinite(age) && age > recentBackupHours * 60 * 60 * 1000 ? Math.floor(age / day) : undefined;
}
const daysWord = (n: number) => n === 1 ? "1 day" : `${n} days`;
// "The last backup is 3 days old, 28 Nov 2026, 02:31.": when is already in
// the reader's words (formatWhen).
export const lastBackupAge = (days: number, when: string) => `The last backup is ${daysWord(days)} old, ${when}.`;
// What the Backups page and Home call such a website.
export const notBackedUpFor = `not backed up for over ${recentBackupHours / 24} days`;

// A website with no backup waits for its first nightly backup when the
// server says so: waits is its waits_first_nightly (WaitsFirstNightly in
// internal/sitebackups/manager.go: the nightly backup takes it, no backup
// of it has ended, backup storage is set up and the nightly backups are on
// time, so the next one backs it up). Otherwise no backup is sure to come
// and it needs a look. A server older than the flag does not send it
// (undefined), and then a website made less than recentBackupHours ago
// waits, as before. The one rule for the checklist below, the header's
// light (backupFact in website-view.ts), the Backups page
// (backup-status.ts) and both Homes (shell/home-model.ts).
export function awaitsFirstNightly(waits: boolean | undefined, createdAt: string | undefined, now: Date): boolean {
  if (waits !== undefined) return waits;
  const age = now.getTime() - (createdAt ? Date.parse(createdAt) : NaN);
  return Number.isFinite(age) && age < recentBackupHours * 60 * 60 * 1000;
}
// When the first backup of such a website comes, at the server's nightly time.
export const firstNightly = (nightlyAt: string) => `First backup at the next nightly backup, ${nightlyAt || "02:30"} server time.`;
// The panel renews a certificate once less than 30 days are left; with 14
// days or fewer left, renewal has been failing for over two weeks.
export const certificateWarningDays = 14;

// A certificate still in force that ends within certificateWarningDays has
// missed its renewal. The one rule for the Overview's checklist (httpsLine)
// and its header light (certificateFact in website-view.ts), the same as
// Domains and SSL's "has not renewed" (renewalMissed in dns-help.ts),
// Home's "certificate not renewed" and the server's alert: more than 0 and
// at most 14 days left.
export function renewalOverdue(until: Date, now: Date): boolean {
  const left = until.getTime() - now.getTime();
  return left > 0 && left <= certificateWarningDays * day;
}

// A changed folder (site_folder_changed), for the website's customer:
// what happened, what it can put back itself, and what only its host can
// do. Files renames or moves another folder to public_html, so a
// public_html that was only renamed or moved goes back, the same folder,
// and the server then finds it as it recorded it (VerifySiteFiles in
// internal/hostaccounts). Its Rename takes a name only (checkName in
// files-api.ts) and its Move keeps the name, so a folder moved into
// another one is moved to the home folder first, then renamed. Files
// never renames, deletes or re-permissions public_html itself or the home
// (lockedFile and checkFilePath in internal/api/website_files.go;
// TestWebsiteFilesPutARenamedSiteFolderBack), so a replaced or removed
// public_html, or changed permissions, are its host's: the admin's folder
// action on Settings (adminOnly in internal/api/customer_routes.go) uses
// public_html as it is now and puts back the permissions. Home's folder
// item, and the certificate's notice on Domains and SSL (folderBack in
// dns-help.ts, held equal by the tests), say the same.
export const folderChanged = {
  cause: "The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the website may not load.",
  renameBack: msg("If it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html."),
  hostCan: "make the website use public_html as it is now",
} as const;

// restricted is the shell's viewer.restricted: a customer, or an admin
// viewing as one. A customer's login cannot open a website's Settings
// actions (PHP, the folder, suspend, delete), so its lines never send it
// there: they name what only the host can do instead.
function servingLine(site: WebsiteDetail, restricted: boolean, canFiles: boolean): HealthLine {
  const line = (state: HealthState, detail: string, act: Act = {}): HealthLine => ({ id: "serving", label: "Serving visitors", state, detail, ...act });
  switch (site.state) {
    case "active":
      // From the account's state: the panel does not fetch the website itself.
      if (!site.site_folder_changed) return line("ok", "The web server is set to serve this website.");
      if (restricted && !canFiles) return line("problem", folderChanged.cause, { host: folderChanged.hostCan });
      return restricted
        ? line("problem", `${folderChanged.cause} ${folderChanged.renameBack}`, { fix: "files", host: folderChanged.hostCan })
        : line("problem", "The website's folder was changed from inside the hosting account, so the website may not load.", { fix: "settings" });
    case "suspended": {
      const reason = site.suspension?.reason ? { reason: site.suspension.reason } : {};
      return restricted
        ? { ...line("attention", "Suspended by your host: visitors get an error page instead of the website.", { host: "resume it" }), byHost: true, ...reason }
        : { ...line("attention", "Suspended: visitors get an error page instead of the website.", { fix: "settings" }), ...reason };
    }
    case "recovery_required": return line("problem", "The hosting account needs a check before the website can change.", restricted ? { host: "run that check" } : { fix: "settings" });
    case "partly_deleted": return line("problem", "Partly deleted: the website no longer serves visitors, and its database is still on this server.", restricted ? { host: "delete the rest" } : { fix: "settings" });
    default: return line("unknown", "The panel does not know this website's state.");
  }
}

// Whether certificates are not set up on this server, by the website's
// read: the server says it (certificates_set_up, the same for every
// website). A server before that field marks an alias its certificate does
// not cover "off" only when it has no certificate manager (websiteAliases
// in internal/api/websites_domains.go), and there a website without such
// an alias cannot tell. The Overview reads the same answer as the Domains
// tab (GET /api/v1/websites/sites/{account_id}), so this is the Domains
// tab's rule (certificatesNotSetUp in site-domains-api.ts and
// certificatesOffFor in dns-help.ts, which this module cannot import;
// site-page.test.mjs holds the three equal).
export const certificatesOff = (site: Pick<WebsiteDetail, "aliases" | "certificates_set_up">): boolean =>
  site.certificates_set_up === undefined ? site.aliases.some((alias) => alias.https === "off") : !site.certificates_set_up;

// Why a certificate missed its renewal, in the words of Domains and SSL's
// notice (renewalNotice in dns-help.ts), which this module cannot import:
// the tests that load it give it no such module. site-page.test.mjs holds
// every sentence equal to the notice's, so the two cannot drift. Only the
// step loses the notice's "Next step: ", as the checklist's other lines
// say theirs; a customer's step that names its host is the screen's
// "Only <host> can …" (host). A customer's words name "your website's
// server" (customerServer in dns-help.ts), as its Home does.
const renewal = {
  tries: "The panel tries to renew from 30 days before the end, so every try since then has failed.",
  copied: "It is the certificate copied from the old server, and the panel has not replaced it yet.",
  dnsCause: (domain: string, copied: boolean) => `The panel does not show why. The most common cause is that ${domain} ${copied ? "still points at the old server." : "no longer points at this server."}`,
  retry: "If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate.",
  offCause: (restricted: boolean) => `Certificates are not set up on ${restricted ? "your website's server" : "this server"}, so the panel cannot renew it.`,
  offStep: "Set up certificates on this server before then. The panel then renews it by itself.",
  offHost: "set up certificates on your website's server",
  // No certificate, or an expired one, while certificates are not set up:
  // none comes, so the line says why (certificatesOffNone and
  // certificatesOffCause in dns-help.ts) and who sets them up. The admin's
  // Domains and SSL page shows the installer's command (alwaysHttps).
  offNone: (restricted: boolean) => `Certificates are not set up on ${restricted ? "your website's server" : "this server"}, so the panel cannot get one.`,
  offNoneStep: "Set up certificates on this server; websites then get certificates by themselves.",
  offExpiredStep: "Set up certificates on this server; the panel then gets a new one by itself.",
  // The renewal loop skips an account that is not active (Run in
  // internal/acme/acme.go): no try was made, and none is until it runs.
  suspended: {
    cause: "The website is suspended, and the panel renews certificates only for websites that are running.",
    step: "Resume the website on its Settings page before then.", host: "resume it",
    after: "Once it runs again, the panel tries to renew it by itself.",
  },
  needsCheck: {
    cause: "The hosting account needs a check, and until then the panel does not renew the website's certificate.",
    step: "Check the hosting account before then; the website's Settings page says what it needs.", host: "run that check",
    after: "Once it is checked, the panel tries to renew it by itself.",
  },
  folderCause: (restricted: boolean) => restricted
    ? "The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the panel cannot install a new certificate."
    : "The website's folder was changed from inside the hosting account, so the panel cannot install a new certificate.",
  folderStep: "Fix the folder on the website's Settings page.",
  folderRetry: "Then the panel tries again by itself, within a week.",
};

// restricted: a customer, who is never sent to Settings: where only its
// host can act, the line says what (host). For a changed folder its step
// is the folder's own (folderChanged above): Files puts back a public_html
// that was only renamed or moved, and only its host can use the folder as
// it is now. Files never changes public_html itself (lockedFile in
// internal/api/website_files.go).
function httpsLine(site: WebsiteDetail, now: Date, restricted: boolean, canFiles: boolean): HealthLine {
  const line = (state: HealthState, detail: string, act: Act = { fix: "domains" }): HealthLine => ({ id: "https", label: "HTTPS certificate", state, detail, ...(state === "ok" ? {} : act) });
  const https = httpsState(site.https, now);
  if (https.kind === "off") {
    // A temporary certificate is none: the line stays a problem.
    const reach = site.https.temporary
      ? "visitors reach the website over http, and over https only with a temporary certificate that browsers warn about."
      : "visitors reach the website over http.";
    if (!certificatesOff(site)) return line("problem", `No certificate yet: ${reach}`);
    const none = `No certificate: ${reach} ${renewal.offNone(restricted)}`;
    return restricted ? line("problem", none, { host: renewal.offHost }) : line("problem", `${none} ${renewal.offNoneStep}`);
  }
  if (https.kind === "expired") {
    const ended = `The certificate expired on ${dayLabel(https.since)}. Visitors see a security warning.`;
    if (!certificatesOff(site) && site.state === "active" && site.site_folder_changed) {
      if (restricted && !canFiles) return line("problem", `${ended} ${renewal.folderCause(true)}`, { host: folderChanged.hostCan });
      return restricted
        ? line("problem", `${ended} ${renewal.folderCause(true)} ${folderChanged.renameBack}`, { fix: "files", host: folderChanged.hostCan })
        : line("problem", `${ended} ${renewal.folderCause(false)} ${renewal.folderStep}`, { fix: "settings" });
    }
    if (!certificatesOff(site)) return line("problem", ended);
    return restricted
      ? line("problem", `${ended} ${renewal.offCause(true)}`, { host: renewal.offHost })
      : line("problem", `${ended} ${renewal.offCause(false)} ${renewal.offExpiredStep}`);
  }
  if (!https.until) return line("ok", "On.");
  // Rounded up, as Domains and SSL counts them: the last day is 1.
  const left = Math.ceil((https.until.getTime() - now.getTime()) / day);
  if (renewalOverdue(https.until, now)) {
    const valid = `Valid until ${dayLabel(https.until)}, ${left === 1 ? "1 day" : `${left} days`} from now.`;
    // The causes in the notice's order: certificates not set up, a website
    // that does not run, its folder, then the most common cause.
    if (certificatesOff(site)) {
      return restricted
        ? line("attention", `${valid} ${renewal.offCause(true)}`, { host: renewal.offHost })
        : line("attention", `${valid} ${renewal.offCause(false)} ${renewal.offStep}`);
    }
    const idle = site.state === "suspended" ? renewal.suspended : site.state === "recovery_required" ? renewal.needsCheck : undefined;
    if (idle) {
      return restricted
        ? line("attention", `${valid} ${idle.cause} ${idle.after}`, { host: idle.host })
        : line("attention", `${valid} ${idle.cause} ${idle.step} ${idle.after}`, { fix: "settings" });
    }
    if (site.site_folder_changed) {
      if (restricted && !canFiles) return line("attention", `${valid} ${renewal.tries} ${renewal.folderCause(true)}`, { host: folderChanged.hostCan });
      return restricted
        ? line("attention", `${valid} ${renewal.tries} ${renewal.folderCause(true)} ${folderChanged.renameBack} ${renewal.folderRetry}`, { fix: "files", host: folderChanged.hostCan })
        : line("attention", `${valid} ${renewal.tries} ${renewal.folderCause(false)} ${renewal.folderStep} ${renewal.folderRetry}`, { fix: "settings" });
    }
    const copied = site.https.source === "copied";
    return line("attention", `${valid} ${copied ? renewal.copied : renewal.tries} ${renewal.dnsCause(site.domain, copied)} ${renewal.retry}`);
  }
  return line("ok", `Valid until ${dayLabel(https.until)}.`);
}

function phpLine(site: WebsiteDetail, now: Date, restricted: boolean): HealthLine {
  const line = (state: HealthState, detail: string, act: Act = {}): HealthLine => ({ id: "php", label: "PHP version", state, detail, ...act });
  if (!site.php_version) return line("unknown", "Not reported for this website.");
  if (site.php_versions.length === 0) return line("unknown", `PHP ${site.php_version}. The panel found no PHP versions installed on this server, so it cannot check it.`);
  if (site.php_versions.includes(site.php_version)) {
    const ended = phpEndNote(site.php_version, now);
    if (!ended) return line("ok", `PHP ${site.php_version}, installed on this server.`);
    return restricted
      ? line("attention", ended, { host: "change the website's PHP version" })
      : line("attention", `${ended} Change the website to a newer version, then look whether it still works.`, { fix: "settings" });
  }
  const missing = `PHP ${site.php_version} is not one of the versions installed on this server (${site.php_versions.join(", ")}).`;
  return restricted
    ? line("problem", missing, { host: "change the website's PHP version" })
    : line("problem", `${missing} Change the website to an installed version.`, { fix: "settings" });
}

// The disk warns from usageWarningPercent (80%), the same line the gauge
// turns at. Both readers can free space in Files; only an admin can
// increase an existing limit in Settings.
function diskLine(usage: Reading<WebsiteUsage>, restricted: boolean, canFiles: boolean): HealthLine {
  const files = !restricted || canFiles;
  const line = (state: HealthState, detail: string): HealthLine => ({
    id: "disk", label: "Disk space", state, detail: files || state === "ok" ? detail : detail.replace(" Delete files you do not need in Files.", ""),
    ...(state === "attention" || state === "problem" ? { ...(files ? { fix: "files" as const } : {}), ...(restricted ? { host: "raise the disk limit" } : {}) } : {}),
  });
  if (!usage.data) return usage.failed ? line("unknown", "The disk use could not be read.") : line("checking", "Checking…");
  const disk = diskUse(usage.data);
  if (disk.percent === undefined) return line("ok", `${disk.used} used. No disk limit is set.`);
  if (disk.full) return line("problem", `${disk.used} of ${disk.limit}: full. New files cannot be written. Delete files you do not need in Files.`);
  if (disk.near) return line("attention", `${disk.used} of ${disk.limit} (${disk.percent}%). ${disk.percent >= 90 ? "Almost full" : "Getting full"}: when it is full, new files cannot be written. Delete files you do not need in Files.`);
  return line("ok", `${disk.used} of ${disk.limit} (${disk.percent}%).`);
}

// When the website was last backed up: the newer of the last successful backup
// job and the newest backup in the list.
export function lastBackupAt(backups: Pick<SiteBackups, "snapshots" | "last_backup">): number | undefined {
  const times = backups.snapshots.map((s) => Date.parse(s.time));
  if (backups.last_backup?.status === "succeeded") times.push(Date.parse(backups.last_backup.finished_at));
  const valid = times.filter((t) => Number.isFinite(t));
  return valid.length ? Math.max(...valid) : undefined;
}

// An admin acts on the Backups page (Back up now, the link to Backup
// storage). A customer's login can only read the backups there, so where
// only a backup or a repair helps, the line names the host instead.
// createdAt is when the website was made, for a website with no backup
// from a server older than waits_first_nightly. A website whose hosting
// account needs a check (state recovery_required) is skipped by the
// nightly backup and refused by Back up now (TakesNightly in
// internal/sitebackups/manager.go, backupReadySite in
// internal/api/backups.go): its line promises no nightly backup, and the
// step is that check, on its Settings page or by its host.
// canOpen: whether a customer's plan has the Backups page.
function backupLine(backups: Reading<SiteBackups>, now: Date, restricted: boolean, createdAt?: string, state?: string, canOpen = true): HealthLine {
  const line = (state: HealthState, detail: string, act?: Act): HealthLine => ({ id: "backups", label: "Recent backup", state, detail, ...(act ?? (state === "attention" || state === "problem" ? (restricted ? { host: "run a backup now" } : { fix: "backups" as const }) : {})) });
  const data = backups.data;
  if (!data) return backups.failed ? line("unknown", "The backups could not be read.") : line("checking", "Checking…");
  if (!data.configured) return line("problem", "Backup storage is not set up, so this website is not backed up.", restricted ? { host: "set up backup storage" } : { fix: "backups" });
  if (!data.ready) return line("problem", "Backups cannot run on this server right now: the backup program is missing or is not the expected version.", { ...(restricted ? { host: "repair backups on this server" } : { fix: "backups" as const }), technical: "restic is missing or is not the expected version" });
  const last = lastBackupAt(data);
  const failed = data.last_backup?.status === "failed" ? Date.parse(data.last_backup.finished_at) : NaN;
  if (Number.isFinite(failed) && (last === undefined || failed > last)) {
    // The Backups page shows what the failed backup said, to both readers.
    return line("problem", `The last backup failed, ${formatWhen(data.last_backup!.finished_at, data.timezone)}.`, restricted ? { ...(canOpen ? { fix: "backups" as const } : {}), host: "run a backup now" } : { fix: "backups" });
  }
  const skipped = state === "recovery_required";
  const nightly = skipped ? `The nightly backup skips this website until its hosting account is checked.${restricted ? "" : " Its Settings page says what to do."}` : `Backups run every night at ${data.nightly_at || "02:30"}.`;
  const act: Act | undefined = skipped ? (restricted ? { host: "run that check" } : { fix: "settings" }) : undefined;
  // The backup storage could not list the backups, so whether there are
  // any is not known: the reason, in words for both readers.
  if (last === undefined && data.snapshots_error) return line("unknown", data.snapshots_error);
  // No backup: waiting for its first nightly backup needs no look, and the
  // line says when it comes; otherwise no backup is sure to come.
  if (last === undefined) return !skipped && awaitsFirstNightly(data.waits_first_nightly, createdAt, now) ? line("ok", firstNightly(data.nightly_at)) : line("attention", `No backup yet. ${nightly}`, act);
  const when = formatWhen(new Date(last).toISOString(), data.timezone);
  const days = backupDaysOld(last, now);
  if (days !== undefined) return line("attention", `${lastBackupAge(days, when)} ${nightly}`, act);
  return line("ok", `Last backup ${when}.`);
}

// A cron job whose last run failed or was stopped. There is no line while
// every job's last run worked or is not known: most websites have no job to
// speak of, and a read that failed says so on the Cron jobs page. What the
// website says of its own jobs is all there is (README, Scheduled jobs).
function cronLines(cron: WebsiteCron | undefined): HealthLine[] {
  const failed = (cron?.jobs ?? []).filter((job) => job.last_run && job.last_run.result !== "worked");
  const first = failed[0];
  if (!first?.last_run) return [];
  const name = first.command.length > 60 ? `${[...first.command].slice(0, 57).join("")}…` : first.command;
  const ended = first.last_run.result === "stopped" ? "was stopped before it finished" : `failed with exit code ${first.last_run.exit_code}`;
  const detail = failed.length === 1
    ? `The last run of “${name}” ${ended}, ${serverClock(first.last_run.started)}.`
    : `The last runs of ${failed.length} cron jobs failed. The first is “${name}”, ${serverClock(first.last_run.started)}.`;
  return [{ id: "cron", label: "Cron jobs", state: "attention", detail, fix: "cron" }];
}

// The Overview's checklist, in a fixed order. A partly deleted website has
// no hosting account left to check, so it has the one line that says so.
// restricted: the reader is a customer (the shell's viewer.restricted), so
// no line sends it to a screen or an action only an admin has. cron: the
// website's cron jobs, once read, for a reader who has that page.
export function healthChecklist(site: WebsiteDetail, usage: Reading<WebsiteUsage>, backups: Reading<SiteBackups>, now: Date = new Date(), restricted = false, canFiles = true, canBackups = true, cron?: WebsiteCron): HealthLine[] {
  if (site.state === "partly_deleted") return [servingLine(site, restricted, canFiles)];
  return [servingLine(site, restricted, canFiles), httpsLine(site, now, restricted, canFiles), phpLine(site, now, restricted), backupLine(backups, now, restricted, site.created_at, site.state, canBackups), diskLine(usage, restricted, canFiles), ...cronLines(cron)];
}

// ---- Recent activity ------------------------------------------------------------

export interface ActivityItem { id: "created" | "backup" | "restore" | "drill" | "access" | "access-not-applied"; at: string; title: string; detail: string; ok: boolean }

const restored: Record<string, string> = { files: "Restored the files from a backup", database: "Restored the database from a backup", both: "Restored the files and database from a backup", item: "Restored one file or folder from a backup" };

// A restore in one line. One file or folder is named by its place in the
// website, as two folders often have a file of the same name, and a copy
// says so and gives its own name.
function restoreTitle(restore: Pick<JobResult, "status" | "what" | "path" | "copy_as">): string {
  const one = restore.what === "item" ? restore.path : undefined;
  if (restore.status !== "succeeded") return one ? `Restoring ${one} failed` : "Restore failed";
  if (one) return `Restored ${one} from a backup${restore.copy_as ? ` as a copy, ${restore.copy_as}` : ""}`;
  return restored[restore.what ?? "both"] ?? restored.both;
}
const actorName = actorLabel;

// Why the access rules of some .htaccess files are not applied: the first
// three files, each with the line and reason, then what to do.
export function accessNotAppliedDetail(notes: WebsiteAccessNote[]): string {
  const files: string[] = [];
  const lines: string[] = [];
  for (const n of notes) {
    if (files.includes(n.file)) continue;
    files.push(n.file);
    lines.push(n.file ? `${n.file}${n.line ? `, line ${n.line}` : ""}: ${n.reason}.` : `Part of the website was not checked: ${n.reason}.`);
  }
  const more = lines.length > 3 ? ` And ${lines.length - 3} more.` : "";
  return `${lines.slice(0, 3).join(" ")}${more} The web server ignores these rules, as it did before. Change or remove what is named; the panel checks the website again after each .htaccess change.`;
}

// What the API records for one site: its last backup, restore and restore
// drill, the access rules its .htaccess files give it, and when it was
// made, newest first. It is not a full change log. The server's last drill
// may be of another site; then it is left out.
export function recentActivity(site: Pick<WebsiteDetail, "account_id" | "created_at" | "access_rules">, backups?: SiteBackups): ActivityItem[] {
  const items: ActivityItem[] = [{ id: "created", at: site.created_at, title: "Website created", detail: "", ok: true }];
  const access = site.access_rules;
  if (access && access.applied.length > 0) {
    const n = new Set(access.applied.map((r) => r.file)).size;
    items.push({ id: "access", at: access.changed_at, ok: true, title: `Applied the access rules of ${n} .htaccess ${n === 1 ? "file" : "files"}`, detail: "" });
  }
  if (access && access.not_applied.length > 0) {
    items.push({ id: "access-not-applied", at: access.changed_at, ok: false, title: "Some .htaccess access rules are not applied", detail: accessNotAppliedDetail(access.not_applied) });
  }
  const backup = backups?.last_backup;
  if (backup) items.push({ id: "backup", at: backup.finished_at, ok: backup.status === "succeeded", title: backup.status === "succeeded" ? "Backup made" : "Backup failed", detail: `Started by ${actorName(backup.actor)}.${backup.status === "failed" && backup.message ? ` ${backup.message}` : ""}` });
  const restore = backups?.last_restore;
  if (restore) items.push({ id: "restore", at: restore.finished_at, ok: restore.status === "succeeded", title: restoreTitle(restore), detail: `Started by ${actorName(restore.actor)}.${restore.status === "failed" && restore.message ? ` ${restore.message}` : ""}` });
  const drill = backups?.last_drill;
  if (drill && drill.account_id === site.account_id) items.push({ id: "drill", at: drill.checked_at, ok: drill.passed, title: drill.passed ? "Restore test passed" : "Restore test failed", detail: drill.message });
  return items.filter((item) => Number.isFinite(Date.parse(item.at))).sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
}
