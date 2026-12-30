// What the "Move a website here" pages say, worked out from what the server
// sent: the steps of each kind of move, the comparison's result in plain
// words, the line under a move's title, and what stopping a move did. No
// server and no React, and only type imports, so the node tests load it
// alone and the pages and tests share one set of words (GLOSSARY.md: Move,
// the old server, Cutover, cPanel backup file, Hosting account).
import type { MoveExtras } from "./migration-api";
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

// comparing: the move's own comparison step runs (the server saves Verify
// only when it ends).
export function comparisonResult(v: VerifySummary | null, gate: Gate, comparing = false): ComparisonResult {
  if (comparing || v?.running) return { tone: "muted", title: "Comparing the copy with the old website…", counts: "" };
  if (!v) return { tone: "muted", title: "The copy has not been compared yet.", counts: "" };
  if (!v.ran) return { tone: "warning", title: "The comparison could not run.", counts: "" };
  const closed = v.probes_pass + v.probes_fail;
  const counts = [`${plural(v.pages_compared, "page")} compared`, closed ? `${plural(closed, "closed URL")} checked` : ""].filter(Boolean).join(", ");
  // One that did not answer in time was not compared: never call it different.
  const named = (pages: number, urls: number) => [pages ? plural(pages, "page") : "", urls ? plural(urls, "closed URL") : ""].filter(Boolean).join(" and ");
  const late = named(v.pages_timed_out, v.probes_timed_out);
  const pages = v.pages_fail - v.pages_timed_out, urls = v.probes_fail - v.probes_timed_out;
  const slow = late ? `${late} did not answer in time and ${v.pages_timed_out + v.probes_timed_out === 1 ? "was" : "were"} not compared.` : "";
  if (pages + urls > 0) return { tone: "warning", title: [`${named(pages, urls)} ${pages + urls === 1 ? "differs" : "differ"} from the old website.`, slow].filter(Boolean).join(" "), counts };
  if (slow) return { tone: "warning", title: slow, counts };
  if (v.pages_compared === 0) return { tone: "warning", title: "No page could be compared.", counts };
  if (!v.cutover_allowed) return { tone: "warning", title: v.pages_warn ? `${plural(v.pages_warn, "page")} to check by hand.` : "Some checks need a look before cutover.", counts };
  // The pages match, but the gate is shut by the move's own notes or a
  // table whose rows differ: say so, never "matches" beside "locked".
  if (gate === "closed") return { tone: "warning", title: "The pages match, but cutover waits for the notes below.", counts };
  if (gate === "accepted" || v.pages_warn) return { tone: "success", title: "No check failed. The differences were accepted.", counts };
  return { tone: "success", title: "The copy matches the old website.", counts };
}

// What a copied move put on this server, from the move's own record. Cron
// jobs only when its cron step ran: it is skipped when there were none to
// copy, or none that could be, and the notes say which.
export function copiedLine(databases: readonly string[], steps: readonly Pick<JobStep, "name" | "state">[]): string {
  const cron = steps.some((s) => s.name === "cron" && s.state === "done");
  const parts = ["Files", ...(cron ? ["cron jobs"] : []), ...(databases.length ? [`${plural(databases.length, "database")} (${databases.join(", ")})`] : [])];
  const copied = parts.length < 2 ? parts.join("") : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;
  return `${copied}. ${cron ? "" : "No cron jobs were copied. "}Email and DNS are not copied.`;
}

// The Cutover gate as a badge: locked needs care, allowed is done, ready is
// the one thing to notice.
export const gateBadge: Record<Gate, { label: string; tone: "default" | "success" | "warning" }> = {
  closed: { label: "Cutover locked", tone: "warning" },
  open: { label: "Cutover allowed", tone: "success" },
  accepted: { label: "Cutover allowed", tone: "success" },
  ready: { label: "Ready for cutover", tone: "default" },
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
// one needs, what a copied one still finishes, or what it waits for.
// archive: the move is from a cPanel backup file, whose last step deletes
// the uploaded file instead of a key.
export function moveStatus(job: Pick<WebsiteJob, "state" | "steps" | "error">, gate: Gate | undefined, archive = false): string {
  if (undoing(job)) return "The move failed. The server is removing what it made here; the old website still runs as before.";
  const last = finishingStep(job);
  if (last) {
    if (last === "compare") return `Copied. Comparing the copy with the old website; then the move ${archive ? "deletes the uploaded backup file" : "removes its key from the old server"}.`;
    return `Copied. Its last step ${archive ? "deletes the uploaded backup file" : "removes the move's key from the old server"}.`;
  }
  if (job.state === "running") {
    const at = job.steps.findIndex((s) => s.state === "running" || s.state === "pending");
    const step = job.steps[at];
    return step ? `Step ${at + 1} of ${job.steps.length}: ${step.title}. You can leave this page; the move goes on.` : "Finishing…";
  }
  if (job.state === "failed") return "The old website still runs as before.";
  if (gate === "ready") return "Next: change the domain's DNS records.";
  if (gate === "open" || gate === "accepted") return "Next: mark it ready for cutover.";
  return "Next: check the differences with the old website.";
}

// The Move's route, the one picture on its page: the old server, the copy,
// the comparison with its numbers, and Cutover, with the point the move is
// at lit. "locked" is the comparison or Cutover waiting on a person.
// "none": the point no longer applies (Cutover of a website deleted since).
export type RouteState = "done" | "current" | "next" | "failed" | "locked" | "none";
export interface RoutePoint { key: "source" | "copy" | "compare" | "cutover"; label: string; detail: string; state: RouteState }

export function moveRoute(job: Pick<WebsiteJob, "state" | "steps"> & { error?: unknown }, m: { source_host: string; gate: Gate; verify: VerifySummary | null }, gone?: WebsiteGone): RoutePoint[] {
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
  // Once the website is gone, a comparison that waited for a person waits
  // for nothing: its numbers stay, the point no longer applies. While the
  // move still finishes its last steps it waits for nothing from the person
  // yet either: no action is offered until they end.
  const waiting: RouteState = gone ? "none" : finishingStep(job) ? "next" : "locked";
  const compare: RoutePoint = comparing ? { key: "compare", label: "Compare", detail: "Comparing…", state: "current" }
    : copyFailed || job.state === "running" ? { key: "compare", label: "Compare", detail: "", state: "next" }
    : job.state === "failed" ? { key: "compare", label: "Compare", detail: "Did not run", state: "failed" }
    : !v?.ran ? { key: "compare", label: "Compare", detail: v ? "Did not run" : "Not yet", state: waiting }
    : { key: "compare", label: "Compare", detail: numbers, state: v.cutover_allowed ? "done" : waiting };
  const cutover: RoutePoint = gone ? { key: "cutover", label: "Cutover", detail: gone === "removed" ? "Website deleted" : "Partly deleted", state: "none" }
    : job.state !== "succeeded" || finishingStep(job) ? { key: "cutover", label: "Cutover", detail: "", state: "next" }
    : m.gate === "ready" ? { key: "cutover", label: "Cutover", detail: "Point DNS here", state: "current" }
    : m.gate === "closed" ? { key: "cutover", label: "Cutover", detail: "Locked", state: "locked" }
    : { key: "cutover", label: "Cutover", detail: "Mark it ready", state: "current" };
  return [{ key: "source", label: "Old server", detail: m.source_host, state: "done" }, copy, compare, cutover];
}

// ---- A copied move still running its own last steps -----------------------------

// The server saves a move as "succeeded" once the website is copied, then
// runs its last two steps: the comparison (up to 30 minutes) and removing
// the move's key from the old server, or deleting the uploaded backup file
// (migrate.go executeMigration: verifyStep, then removeKey). A panel
// restart ends a step left pending or running (migrate.go
// closedAfterRestart), so on a copied move such a step is the move's own
// run, still live. Until it ends, the page offers no Compare again, Accept
// or Mark ready: the move's next save would undo them.
export type LastStep = "compare" | "key";
export function finishingStep(job: Pick<WebsiteJob, "state" | "steps">): LastStep | undefined {
  if (job.state !== "succeeded") return undefined;
  const open = (s: { state: string }) => s.state === "running" || s.state === "pending";
  if (!job.steps.some(open)) return undefined;
  return job.steps.some((s) => s.name === "verify" && open(s)) ? "compare" : "key";
}

// What the page says where the buttons would be.
export const finishingNote = "The move is still finishing its last steps. Compare again, Accept the differences and Mark ready for cutover come once every step has ended; this page shows them by itself.";

// Whether every step has ended, so a step still marked running was cut
// short (a panel restart): not while a move copies, while a copied one
// finishes its last steps, while a failed one removes its key (saved as
// failed first, then removeKey), or while a comparison asked for runs. A
// restart closes every open step of a move that is not running
// (migrate.go closedAfterRestart), so an open step is the run's own.
export function stepsEnded(job: Pick<WebsiteJob, "state" | "steps"> & { migration?: { verify?: { running: boolean } | null } | null }): boolean {
  return job.state !== "running" && !job.migration?.verify?.running && !job.steps.some((s) => s.state === "running" || s.state === "pending");
}

// The page reads a move again while a step runs. For a moment between the
// comparison and the key step (and before the comparison begins) nothing
// runs and a step is still pending: the page then reads again by itself.
export function rereadSoon(job: Pick<WebsiteJob, "state" | "steps">): boolean {
  return Boolean(finishingStep(job)) && !job.steps.some((s) => s.state === "running");
}

// ---- A copied move whose website is not here any more --------------------------

// The move's job keeps when its website was deleted (removed_at) and the
// revision a delete was asked at (delete_revision), which the panel's job
// reader leaves out (migration-api.ts withMoveExtras). A copied move's
// website that is gone:
// - "removed": deleted from its page since. The job keeps removed_at, and
//   the server refuses the move's last steps (compare again, accept, mark
//   ready) with 409 (migrate.go migrationJob);
// - "partly": partly deleted. A delete removed its hosting account but not
//   yet all its databases and database users (remove.go removes the
//   account first; websites.go partlyDeletedWebsite lists it
//   as partly_deleted). The job has no removed_at, so the server would
//   still take the last steps, which would compare, and point DNS at, a
//   website that no longer serves visitors. Only the website's own read
//   (GET /api/v1/websites/sites/{account_id}) says so, and only a job a
//   delete was asked for can be one (websites.go listWebsites, findWebsite:
//   DeleteRevision > 0).
export type WebsiteGone = "removed" | "partly";
type ReadJob = Pick<WebsiteJob, "state"> & Partial<MoveExtras>;
export function websiteGone(job: ReadJob, site?: { state: string }): WebsiteGone | undefined {
  if (job.state !== "succeeded") return undefined;
  if (job.removed_at) return "removed";
  if (job.delete_revision && site?.state === "partly_deleted") return "partly";
  return undefined;
}

// Whether the page reads the move's website to tell a partly deleted one.
export function readsWebsite(job: ReadJob & Pick<WebsiteJob, "result">): boolean {
  return job.state === "succeeded" && !job.removed_at && Boolean(job.delete_revision) && Boolean(job.result?.account_id);
}

// What the page says of it: the recent moves list's label and line
// (move-history.ts moveLine), then what happened, why the last steps are
// gone, and what to do next, with the ids under Technical details.
export interface GoneNotice { label: string; tone: "neutral" | "danger"; status: string; what: string; why: string; next: string; technical: string }
export function goneNotice(gone: WebsiteGone, job: Pick<WebsiteJob, "id" | "result"> & Partial<MoveExtras>): GoneNotice {
  const steps = "Compare again, Accept the differences and Mark ready for cutover";
  if (gone === "removed") return {
    label: "Website deleted", tone: "neutral",
    status: "The website was deleted from this server after the move, so its last steps no longer apply.",
    what: "The website was deleted from this server.",
    why: `${steps} act on the website here, so the server refuses them for this move. The website on the old server is not changed by the delete.`,
    next: "If you still want the website here, start a new move.",
    technical: [`Job: ${job.id}`, `Website deleted at ${job.removed_at ?? ""}`, `POST /api/v1/websites/migrations/${job.id}/verify, accept and ready answer 409 for this move`].join("\n"),
  };
  return {
    label: "Partly deleted", tone: "danger",
    status: "The website was partly deleted from this server after the move, so its last steps no longer apply.",
    what: "The website was partly deleted from this server.",
    why: `Its hosting account is gone, so it no longer serves visitors, and some of its databases or database users may still be on this server. ${steps} would act on a website that is not here.`,
    next: "Delete it again on the website's page to remove the rest. Then, if you still want the website here, start a new move.",
    technical: [`Job: ${job.id}`, `Hosting account ${job.result?.account_id ?? ""}: partly_deleted, delete asked at revision ${job.delete_revision ?? 0}`].join("\n"),
  };
}

// What stopping a move did with its key: removed from the old server and
// here, or here only, with the server's own words on why.
export function stoppedMessage(result: { removed_from_source: boolean; detail: string }): string {
  return result.removed_from_source
    ? `Stopped. ${result.detail || "The old server no longer accepts the move's key."} This server deleted its copy of the key.`
    : `Stopped. This server deleted the move's key. ${result.detail}`.trim();
}

// ---- Signing in to WHM again ------------------------------------------------

// What the server answered, of an error that carries it (WordPressApiError).
const answered = (error: unknown) => {
  const e = (typeof error === "object" && error !== null ? error : {}) as { status?: unknown; detail?: unknown; problem?: { code?: unknown } };
  return { status: e.status, detail: typeof e.detail === "string" ? e.detail : "", code: e.problem?.code };
};

// The connection to the old server is as good as before, but the panel has
// no WHM login for it, or one that WHM takes no more: signing in again is
// enough. The list of hosting accounts says it with a code, a refused start
// in its text alone (startRefusal in move-queue.ts reads the same words).
export function needsWHMLogin(error: unknown): boolean {
  const { status, detail, code } = answered(error);
  return code === "signed_out" || status === 409 && detail.startsWith("This panel no longer holds the WHM login for that connection");
}

// A refused start has its next step at the end of its text; the general one
// that comes with it names a button the sign-in step does not have.
export function signInProblem<T extends { why: string; next: string }>(problem: T): T {
  const next = "Sign in to WHM again, then start the move.";
  return problem.why.endsWith(` ${next}`) ? { ...problem, why: problem.why.slice(0, -next.length - 1), next } : problem;
}

// The server knows the connection no more (it lasts 24 hours).
export const connectionOver = (error: unknown): boolean => answered(error).status === 404;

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
