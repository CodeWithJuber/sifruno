import type { LiveJob, LivePhase, LiveResult, LiveWhat } from "./site-backups-api";
import type { Website } from "./websites-api";

// Putting a test copy live: the live website is filled from its copy. What the
// pages say of it, before, meanwhile and after. Pure, so a node test reads the
// words without a browser. What is taken over and what stays is decided by the
// server (internal/hostaccounts/wordpress_live.go, internal/sitebackups/put_live.go).

type Site = Pick<Website, "account_id" | "domain" | "copy_of" | "copies">;
export interface Named { account_id: string; domain: string }

// ---- Which website goes live over which --------------------------------------------

// The live website of the page: the one a copy was made from, when the reader
// may see it and it is still there; otherwise the website itself.
export const liveWebsite = (site: Site): Named => {
  const of = site.copy_of;
  return of?.domain && !of.deleted ? { account_id: of.account_id, domain: of.domain } : { account_id: site.account_id, domain: site.domain };
};

// The copies that can go live from this page: the copy itself on its own, and
// each of its copies on a live website's.
export const copiesToPutLive = (site: Site): Named[] =>
  site.copy_of ? (liveWebsite(site).account_id === site.account_id ? [] : [{ account_id: site.account_id, domain: site.domain }])
    : (site.copies ?? []).map(({ account_id, domain }) => ({ account_id, domain }));

// Why a copy's own page offers nothing: its live website is gone, or is not the
// reader's. Empty when it can go live.
export function cannotGoLive(site: Site): string {
  const of = site.copy_of;
  if (!of) return "";
  if (of.deleted) return "The website it was copied from is deleted, so this copy cannot be put live over it.";
  return of.domain ? "" : "Only someone who also has the live website can put this copy live.";
}

// ---- Before it starts ---------------------------------------------------------------

export const liveWhats: readonly { value: LiveWhat; label: string; text: (live: string) => string }[] = [
  { value: "both", label: "Everything", text: (live) => `Files and database. Pages, posts, settings, users, plugins, themes and uploads on ${live} become those of the copy.` },
  { value: "files", label: "Files only", text: (live) => `WordPress itself, plugins and themes come from the copy. ${live} keeps its database and its uploads.` },
];

// What is lost on the live website, and what the person may expect and will not
// get. when is the time the copy was made, as the page writes it.
export function lostWith(what: LiveWhat, live: string, when: string): { title: string; lines: string[] } {
  return what === "both"
    ? { title: `What came to ${live} since ${when} is lost`, lines: [
      "Orders, comments, posts, pages, new users, uploads and changed settings that are not on the copy are gone from the live website.",
      "Jobs a plugin had waiting on the copy, such as an order email, can run on the live website.",
    ] }
    : { title: `Files changed on ${live} since ${when} are lost`, lines: [
      "Plugins, themes and other files outside the uploads folder become those of the copy. Orders, comments, posts and uploads stay.",
      "Pages and settings you changed on the copy are in its database, so they do not go live.",
    ] };
}

export const whatHappens = (live: string): string[] => [
  `${live} is backed up first. If that fails, nothing is changed.`,
  "While it is filled, visitors read that it is being updated. A large website takes longer.",
  "It keeps its domains, certificates, database password, protected folders, blocked addresses, PHP version, email and DNS.",
  "If a step fails, it is put back: its files from that backup, its database as it was when it was closed. Do not change files on it meanwhile.",
];

export const putButton: Record<LiveWhat, string> = { both: "Put everything live", files: "Put the files live" };

export const noStorageTitle = "Backup storage is not set up";
export const noStorageWhy = "A test copy goes live only after a backup of the live website, because that backup is the way back.";

// ---- While it runs --------------------------------------------------------------------

const order: readonly LivePhase[] = ["checking", "backup", "filling"];

// The steps with the one that runs. Putting the website back takes the place of
// what was still to come.
export function liveSteps(job: Pick<LiveJob, "phase" | "what">, live: string): { id: LivePhase; text: string; state: "done" | "now" | "later" | "failed" }[] {
  const text: Record<LivePhase, string> = {
    checking: "Check both websites",
    backup: `Back up ${live}`,
    filling: `Fill ${live} ${job.what === "both" ? "with the copy's files and database" : "with the copy's files"}`,
    restoring: `Put ${live} back`,
  };
  if (job.phase === "restoring") return [
    { id: "checking", text: text.checking, state: "done" }, { id: "backup", text: text.backup, state: "done" },
    { id: "filling", text: text.filling, state: "failed" }, { id: "restoring", text: text.restoring, state: "now" },
  ];
  const at = order.indexOf(job.phase);
  return order.map((id, index) => ({ id, text: text[id], state: index < at ? "done" : index === at ? "now" : "later" }));
}

// How the live website is for its visitors now. The filling begins once no other
// backup or restore runs on the server, and the website is open until then.
export const visitorsNow = (phase: LivePhase, live: string): string => {
  switch (phase) {
    case "filling": return `This begins once no other backup runs on the server. From then on visitors of ${live} read that it is being updated.`;
    case "restoring": return `Visitors of ${live} may read that it is being updated until it is back.`;
    default: return `${live} is up and not changed yet.`;
  }
};

// ---- How it ended -----------------------------------------------------------------------

// A backup is kept for 7 days at least; the way back is offered as long.
const shownForMs = 7 * 24 * 60 * 60 * 1000;

// Whether the page shows how the last one ended. A website that could not be put
// back says so for as long as that is so.
// It is not what it was: it can be put back here, or nothing here can do that.
export const notWhole = (last: LiveResult | null | undefined): boolean => last?.put_back === true || last?.no_way_back === true;

export const showsResult = (last: LiveResult | null | undefined, now = Date.now()): boolean =>
  Boolean(last) && (last!.website === "closed" || notWhole(last) || now - Date.parse(last!.finished_at) < shownForMs);

// On a copy's own page only what concerns that copy, and that the live website
// could not be put back.
export const concerns = (last: LiveResult, site: Site): boolean => !site.copy_of || last.website === "closed" || notWhole(last) || last.copy_account_id === site.account_id;

export function resultTitle(last: LiveResult, live: string): string {
  const copy = last.copy_domain || "The test copy";
  switch (last.website) {
    case "live":
      if (notWhole(last)) return `${live} is open, and was not put back`;
      if (last.status === "failed") return `${live} is open, and needs a look`;
      return last.what === "both" ? `${copy} was put live` : `The files of ${last.copy_domain || "the test copy"} were put live`;
    case "restored": return `${copy} was not put live, and ${live} was put back`;
    case "unchanged": return `${copy} was not put live, and ${live} is unchanged`;
    case "closed": return `${live} could not be put back`;
  }
}

// What to look at on the live website after it went well.
export function afterNotes(last: LiveResult, live: string): string[] {
  if (last.website !== "live") return [];
  return [
    ...(last.update_database ? ["WordPress asks to update its database the next time you open WordPress admin. Agree to it."] : []),
    ...(last.unread ? [`Some files of ${last.copy_domain || "the test copy"} could not be read, so ${live} does not have them. Check its pages and plugins.`] : []),
    ...(last.rules ? [`The copy's own .htaccess rules are on ${live} now. Check its redirects.`] : []),
  ];
}

export const wayBack = (live: string): string => `To go back, restore the backup made just before. What came to ${live} after that backup is then lost, and files that only the copy had stay.`;

// ---- Putting it back again ---------------------------------------------------------------

export const putBackButton = "Put the website back";

// What the dialog says: only what is not back yet is put back. An open website
// has had visitors since it opened.
export function putBackText(last: Pick<LiveResult, "website" | "what" | "put_back_what">, live: string): { lines: string[]; lost: string } {
  const files = "Its files come from the backup made before the test copy.", database = `Its database comes back as it was when ${live} was closed.`;
  const meanwhile = "Meanwhile visitors read that it is being updated. Do not change files on it.";
  const open = last.website !== "closed";
  switch (last.put_back_what ?? last.what) {
    case "none": return { lines: ["Its own wp-config.php comes back, and it opens with it. Nothing else on it is changed."], lost: "" };
    case "files": return { lines: [`${files} Its database is not touched.`, meanwhile], lost: open ? `Files changed on ${live} since it opened again are lost. Orders, comments and posts stay.` : "" };
    case "database": return { lines: [`${database} Its files are its own already, and are not touched.`, meanwhile], lost: open ? `Orders, comments, posts and other entries that came to ${live} since it opened again are lost. Its files stay.` : "" };
    case "both": return { lines: [`${files} ${database}`, meanwhile], lost: open ? `Orders, comments, posts, uploads and other changes that came to ${live} since it opened again are lost.` : "" };
  }
}

export const keepButton = "Keep it as it is";
export const canKeep = (last: LiveResult): boolean => last.website === "live" && notWhole(last);
export const keepText = (live: string): string => `Nothing on ${live} is changed, and it stays open with what it has now. What the server kept to put it back is deleted, so it cannot be put back here afterwards. Its backups stay on its Backups page. Another test copy can be put live then.`;

// The Backups page marks the backup it is opened for.
export const shortBackup = (id: string): string => id.slice(0, 8);
export const backupAnchor = (id: string): string => `before-copy-${shortBackup(id)}`;
export const beforeCopy = "Made before the test copy was put live";

export function resultTechnical(last: LiveResult): string {
  return [last.detail, last.version && `WordPress ${last.version}`, last.snapshot && `backup id: ${last.snapshot}`].filter(Boolean).join("\n");
}
