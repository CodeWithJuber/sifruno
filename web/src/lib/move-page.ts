// What the "Move a website here" pages say, worked out from what the server
// sent: the steps of each kind of move, the comparison's result in plain
// words, the line under a move's title, and what stopping a move did. No
// server and no React, and only type imports, so the node tests load it
// alone and the pages and tests share one set of words (GLOSSARY.md: Move,
// the old server, Cutover, cPanel backup file, Hosting account).
import type { Gate, VerifySummary } from "./migration-record";
import type { JobStep, WebsiteJob } from "./wordpress-api";

// The kind of move: a cPanel server through WHM or over SSH, a cPanel
// backup file, or another Linux server.
export type MovePath = "whm" | "ssh" | "archive" | "server";

// One step a person sees: a short title for the step bar and one line for
// "How this works".
export interface MoveStep { title: string; what: string }

const copy: MoveStep = { title: "Copy and compare", what: "Files, databases and cron jobs go to a new hosting account and are compared with the old website." };
const copyAndKey: MoveStep = { ...copy, what: `${copy.what} The move's key then leaves the old server.` };
const cutover: MoveStep = { title: "Cutover", what: "You point the domain's DNS here. Until then visitors still reach the old server." };

export const moveSteps: Record<MovePath, readonly MoveStep[]> = {
  whm: [
    { title: "Connect", what: "The panel signs in to WHM once, lists the hosting accounts and adds a key for this move. The login is not stored." },
    { title: "Confirm the key", what: "You confirm the old server's SSH key once; every copy step checks it." },
    { title: "Choose", what: "The hosting account keeps its name, files, databases and passwords." },
    copyAndKey,
    cutover,
  ],
  ssh: [
    { title: "Connect", what: "The panel reads the old server's SSH key. Nothing is sent to it yet." },
    { title: "Add the key", what: "You run one line as root on the old server, then confirm its SSH key." },
    { title: "Choose", what: "The hosting account keeps its name, files, databases and passwords." },
    copyAndKey,
    cutover,
  ],
  archive: [
    { title: "Upload", what: "The file goes to this server, where only the system can read it. It is deleted when the move ends, or after 24 hours." },
    { title: "Check", what: "You see the website, its databases and what will not move. Nothing is made yet." },
    copy,
    cutover,
  ],
  server: [
    { title: "Connect", what: "The panel reads the old server's SSH key. Nothing is sent to it yet." },
    { title: "Confirm the key", what: "You compare the old server's fingerprint and confirm it once." },
    { title: "Add the key", what: "You run one line as root there, or the panel adds the key with root's password or a key it uses once and does not keep." },
    { title: "Choose", what: "The panel reads what Apache, nginx or OpenLiteSpeed serves and shows what moves and what will not." },
    copyAndKey,
    cutover,
  ],
};

const plural = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

// The comparison's result for a person: one sentence (the server's verdict
// is a tool's line in capitals, kept for Technical details), the counts,
// and a tone for its badge.
export interface ComparisonResult { tone: "success" | "warning" | "muted"; title: string; counts: string }

export function comparisonResult(v: VerifySummary | null, gate: Gate): ComparisonResult {
  if (!v) return { tone: "muted", title: "The copy has not been compared yet.", counts: "" };
  if (v.running) return { tone: "muted", title: "Comparing the copy with the old website…", counts: "" };
  if (!v.ran) return { tone: "warning", title: "The comparison could not run.", counts: "" };
  const closed = v.probes_pass + v.probes_fail;
  const counts = [`${plural(v.pages_compared, "page")} compared`, closed ? `${plural(closed, "closed URL")} checked` : ""].filter(Boolean).join(", ");
  const differ = [v.pages_fail ? plural(v.pages_fail, "page") : "", v.probes_fail ? plural(v.probes_fail, "closed URL") : ""].filter(Boolean);
  if (differ.length) return { tone: "warning", title: `${differ.join(" and ")} ${v.pages_fail + v.probes_fail === 1 ? "differs" : "differ"} from the old website.`, counts };
  if (v.pages_compared === 0) return { tone: "warning", title: "No page could be compared.", counts };
  if (!v.cutover_allowed) return { tone: "warning", title: v.pages_warn ? `${plural(v.pages_warn, "page")} to check by hand.` : "Some checks need a look before Cutover.", counts };
  // The pages match, but the gate is shut by the move's own notes or a
  // table whose rows differ: say so, never "matches" beside "locked".
  if (gate === "closed") return { tone: "warning", title: "The pages match, but Cutover waits for the notes below.", counts };
  if (gate === "accepted" || v.pages_warn) return { tone: "success", title: "No check failed. The differences were accepted.", counts };
  return { tone: "success", title: "The copy matches the old website.", counts };
}

// The Cutover gate as a badge: locked needs care, allowed is done, ready is
// the one thing to notice.
export const gateBadge: Record<Gate, { label: string; tone: "default" | "success" | "warning" }> = {
  closed: { label: "Cutover locked", tone: "warning" },
  open: { label: "Cutover allowed", tone: "success" },
  accepted: { label: "Cutover allowed", tone: "success" },
  ready: { label: "Ready for Cutover", tone: "default" },
};

// The steps the page lists, with the comparison step in the same plain
// words as the result (the tool's verdict moves to Technical details).
export function plainSteps(steps: JobStep[], v: VerifySummary | null, gate: Gate): JobStep[] {
  return steps.map((step) => {
    if (!v || !v.ran || step.message !== v.verdict) return step;
    const result = comparisonResult(v, gate);
    return { ...step, message: [result.title, result.counts && `${result.counts[0].toUpperCase()}${result.counts.slice(1)}.`].filter(Boolean).join(" "), technical: [v.verdict, step.technical].filter(Boolean).join("\n") };
  });
}

// A move that failed but still says "running": the server saves the failed
// step, the later steps skipped and the error first, then removes what the
// move made here (runner.go fail and undo, up to 3 minutes), and only then
// saves "failed". While it runs no step fails, so either one tells.
export function undoing(job: Pick<WebsiteJob, "state" | "steps"> & { error?: unknown }): boolean {
  return job.state === "running" && (Boolean(job.error) || job.steps.some((s) => s.state === "failed"));
}

// The line under a move's title: where a running move is, what a stopped
// one needs, or what a copied one waits for.
export function moveStatus(job: Pick<WebsiteJob, "state" | "steps" | "error">, gate: Gate | undefined): string {
  if (undoing(job)) return "The move failed. The server is removing what it made here; the old website still runs as before.";
  if (job.state === "running") {
    const at = job.steps.findIndex((s) => s.state === "running" || s.state === "pending");
    const step = job.steps[at];
    return step ? `Step ${at + 1} of ${job.steps.length}: ${step.title}. You can leave this page; the move goes on.` : "Finishing…";
  }
  if (job.state === "failed") return "The old website still runs as before.";
  if (gate === "ready") return "Next: change the domain's DNS records.";
  if (gate === "open" || gate === "accepted") return "Next: mark it ready for Cutover.";
  return "Next: check the differences with the old website.";
}

// The Move's route, the one picture on its page: the old server, the copy,
// the comparison with its numbers, and Cutover, with the point the move is
// at lit. "locked" is the comparison or Cutover waiting on a person.
export type RouteState = "done" | "current" | "next" | "failed" | "locked";
export interface RoutePoint { key: "source" | "copy" | "compare" | "cutover"; label: string; detail: string; state: RouteState }

export function moveRoute(job: Pick<WebsiteJob, "state" | "steps"> & { error?: unknown }, m: { source_host: string; gate: Gate; verify: VerifySummary | null }): RoutePoint[] {
  const verifyStep = job.steps.find((s) => s.name === "verify");
  const v = m.verify;
  const comparing = Boolean(v?.running || verifyStep?.state === "running");
  const failed = job.state === "failed" || undoing(job);
  const failedAt = failed ? job.steps.find((s) => s.state === "failed") : undefined;
  const copyFailed = failed && failedAt?.name !== "verify";
  const at = job.steps.findIndex((s) => s.state === "running" || s.state === "pending");
  const copy: RoutePoint = job.state === "running" && !comparing && !failed
    ? { key: "copy", label: "Copy", detail: at >= 0 ? `Step ${at + 1} of ${job.steps.length}` : "Finishing", state: "current" }
    : copyFailed ? { key: "copy", label: "Copy", detail: "Stopped", state: "failed" }
    : { key: "copy", label: "Copy", detail: "Done", state: "done" };
  const closed = v ? v.probes_pass + v.probes_fail : 0;
  const numbers = v?.ran ? [`${v.pages_pass}/${v.pages_compared} pages`, closed ? `${v.probes_pass}/${closed} closed URLs` : ""].filter(Boolean).join(" · ") : "";
  const compare: RoutePoint = comparing ? { key: "compare", label: "Compare", detail: "Comparing…", state: "current" }
    : copyFailed || job.state === "running" ? { key: "compare", label: "Compare", detail: "", state: "next" }
    : job.state === "failed" ? { key: "compare", label: "Compare", detail: "Did not run", state: "failed" }
    : !v?.ran ? { key: "compare", label: "Compare", detail: v ? "Did not run" : "Not yet", state: "locked" }
    : { key: "compare", label: "Compare", detail: numbers, state: v.cutover_allowed ? "done" : "locked" };
  const cutover: RoutePoint = job.state !== "succeeded" ? { key: "cutover", label: "Cutover", detail: "", state: "next" }
    : m.gate === "ready" ? { key: "cutover", label: "Cutover", detail: "Point DNS here", state: "current" }
    : m.gate === "closed" ? { key: "cutover", label: "Cutover", detail: "Locked", state: "locked" }
    : { key: "cutover", label: "Cutover", detail: "Mark it ready", state: "current" };
  return [{ key: "source", label: "Old server", detail: m.source_host, state: "done" }, copy, compare, cutover];
}


// What stopping a move did with its key: removed from the old server and
// here, or here only, with the server's own words on why.
export function stoppedMessage(result: { removed_from_source: boolean; detail: string }): string {
  return result.removed_from_source
    ? `Stopped. ${result.detail || "The old server no longer accepts the move's key."} This server deleted its copy of the key.`
    : `Stopped. This server deleted the move's key. ${result.detail}`.trim();
}

// ---- A problem says its heading once ----------------------------------------

// The server words a failed step twice: its title ("The website on the old
// server cannot be moved as it is.") and, as the body's first sentence,
// the same claim in other words ("The old server's account cannot be moved
// as it is."), then the detail that names what to fix. problemBody drops
// that first sentence when nearly every word of it is already in the
// heading, so the card says it once and the detail leads; anything else
// is left as the server wrote it.
const filler = new Set(["the", "a", "an", "as", "it", "is", "be", "been", "of", "on", "to", "in", "this", "that", "its", "at", "was", "were", "are", "and", "or", "for", "with", "by", "from", "here", "there"]);
const plain = (text: string) => text.toLowerCase().replace(/\s+/g, " ").trim();
function words(sentence: string): string[] {
  return plain(sentence).replace(/['’]s\b/g, "").split(/[^a-z0-9_]+/)
    .filter((w) => w && !filler.has(w))
    .map((w) => (w.length > 3 && w.endsWith("s") && !w.endsWith("ss") ? w.slice(0, -1) : w));
}

// Whether a sentence only says again what the heading says.
export function repeatsHeading(sentence: string, heading: string): boolean {
  if (plain(sentence) === plain(heading)) return true;
  const own = words(sentence);
  if (own.length < 3) return false;
  const said = new Set(words(heading));
  return own.filter((w) => said.has(w)).length / own.length >= 0.75;
}

export function problemBody(heading: string, body: string): string {
  const text = body.trim();
  if (!text || !heading.trim()) return text;
  // A sentence ends at ".", "!" or "?" before a space; "my-cloud.example.com" does not end one.
  const split = /^(.*?[.!?])\s+(\S[\s\S]*)$/.exec(text);
  const [first, rest] = split ? [split[1], split[2]] : [text, ""];
  if (!repeatsHeading(first, heading)) return text;
  // The detail often starts in lower case ("a database name lacks…"): a
  // plain word gets its capital; a name such as wp-config.php or shop_wp does not.
  return /^[a-z]+(?=[\s,:;])/.test(rest) ? rest[0].toUpperCase() + rest.slice(1) : rest;
}

// A failed move's Technical details: the step, the job, and the tool's
// words, naming the step once (the server's own text often starts with
// "step source").
export function failureTechnical(jobId: string, error: { step: string; technical: string } | null): string {
  const step = error?.step ?? "", technical = error?.technical ?? "";
  const named = step !== "" && technical.toLowerCase().startsWith(`step ${step.toLowerCase()}`) && !/[a-z0-9_]/i.test(technical.charAt(5 + step.length));
  return (named ? [technical, `Job: ${jobId}`] : [step && `Step: ${step}`, `Job: ${jobId}`, technical]).filter(Boolean).join("\n");
}

// ---- The Steps panel, folded --------------------------------------------------

// The step a move's page shows while its Steps are folded: the failed one,
// else the one running now, else (a move still under way) the next; -1
// when there is none (a copied move with nothing to point at). line is
// what Steps says beside its heading. A move that stopped counts the steps
// it reached, not the ones skipped after it stopped ("9 of 10 done" for a
// move that stopped at the first step said the opposite of what happened).
export interface StepsInView { focus: number; line: string }
export function stepsInView(job: Pick<WebsiteJob, "state" | "steps"> & { error?: unknown }, ended: boolean): StepsInView {
  const total = job.steps.length;
  const failed = job.steps.findIndex((s) => s.state === "failed");
  const running = ended ? -1 : job.steps.findIndex((s) => s.state === "running");
  const next = job.state === "running" && running < 0 ? job.steps.findIndex((s) => s.state === "pending") : -1;
  const focus = failed >= 0 ? failed : running >= 0 ? running : next;
  if ((job.state === "failed" || undoing(job)) && failed >= 0) return { focus, line: `stopped at step ${failed + 1} of ${total}` };
  if (job.state === "running" && focus >= 0) return { focus, line: `step ${focus + 1} of ${total}` };
  const done = job.steps.filter((s) => s.state === "done" || s.state === "skipped").length;
  return { focus, line: `${done} of ${total} done` };
}

// ---- What the move leaves out, by part ---------------------------------------

// A move's notes grouped by the part of the website they are about, in
// this order. Databases come first and stay open: a database left on the
// old server, or a user or table that differs, needs a person to act
// before Cutover. The others are folded until opened.
export type NotePart = "database" | "domain" | "rule" | "php" | "cron" | "link" | "other";
export const noteParts: readonly { part: NotePart; label: string; open: boolean }[] = [
  { part: "database", label: "Databases", open: true },
  { part: "domain", label: "Domains", open: false },
  { part: "rule", label: "Web server rules", open: false },
  { part: "php", label: "PHP", open: false },
  { part: "cron", label: "Cron jobs", open: false },
  { part: "link", label: "Files and links", open: false },
  { part: "other", label: "Other notes", open: false },
];

// The server names the part of each item the move's plan does not carry
// (sitemodel.Item.Part); a job's notes are only their text, so the part is
// read from the words the server uses for each kind (internal/wizard,
// sitemodel, cpsource). Unknown parts and texts are "other".
const serverParts: Record<string, NotePart> = { database: "database", domain: "domain", rule: "rule", php: "php", cron: "cron", link: "link", files: "link" };
const textParts: readonly [NotePart, RegExp][] = [
  ["other", /^Email, DNS and FTP\b/],
  ["link", /\blinks?\(s\)|\blinks? outside\b|\bsymlinks?\b/i],
  ["cron", /\bcron\b|\bscheduled[- ]jobs?\b|\bJobs tab\b/i],
  ["database", /\bdatabases?\b|\btables?\b|\bgrants?\b|\bwp-config\.php\b|\bMariaDB\b|\bMySQL\b/i],
  ["domain", /\bdomains?\b|\baliases?\b/i],
  ["php", /\bPHP\b|\.user\.ini\b|\bfastcgi_param\b|\bLSPHP\b|\bphp_(?:value|flag|admin_value|admin_flag)\b/i],
  ["rule", /\.htaccess\b|\brewrite\b|\bredirects?\b|\bnginx\b|\bOpenLiteSpeed\b|\bApache\b|\baccess rules?\b|\bheaders?\b|\berror pages?\b|\bAlways use HTTPS\b|\banswer(?:s|ed) 40\d\b/i],
];
export function notePart(text: string, part?: string): NotePart {
  if (part !== undefined) return serverParts[part] ?? "other";
  return textParts.find(([, words]) => words.test(text))?.[0] ?? "other";
}

export interface NoteGroup<T> { part: NotePart; label: string; open: boolean; items: T[] }
export function groupNotes<T>(items: readonly T[], partOf: (item: T) => NotePart): NoteGroup<T>[] {
  return noteParts.map((p) => ({ ...p, items: items.filter((item) => partOf(item) === p.part) })).filter((g) => g.items.length > 0);
}
