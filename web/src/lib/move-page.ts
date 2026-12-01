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
    { title: "Choose", what: "The panel reads what Apache or nginx serves and shows what moves and what will not." },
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

// The line under a move's title: where a running move is, what a stopped
// one needs, or what a copied one waits for.
export function moveStatus(job: Pick<WebsiteJob, "state" | "steps" | "error">, gate: Gate | undefined): string {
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

export function moveRoute(job: Pick<WebsiteJob, "state" | "steps">, m: { source_host: string; gate: Gate; verify: VerifySummary | null }): RoutePoint[] {
  const verifyStep = job.steps.find((s) => s.name === "verify");
  const v = m.verify;
  const comparing = Boolean(v?.running || verifyStep?.state === "running");
  const failedAt = job.state === "failed" ? job.steps.find((s) => s.state === "failed") : undefined;
  const copyFailed = job.state === "failed" && failedAt?.name !== "verify";
  const at = job.steps.findIndex((s) => s.state === "running" || s.state === "pending");
  const copy: RoutePoint = job.state === "running" && !comparing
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

// A time for a status light: hours and minutes on a 24-hour clock, with
// the date in front when it is not today. No seconds.
export function timeLabel(value: string, now = new Date(), locale?: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const time = new Intl.DateTimeFormat(locale, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(date);
  return date.toDateString() === now.toDateString() ? time : `${new Intl.DateTimeFormat(locale, { day: "numeric", month: "short" }).format(date)}, ${time}`;
}

// What stopping a move did with its key: removed from the old server and
// here, or here only, with the server's own words on why.
export function stoppedMessage(result: { removed_from_source: boolean; detail: string }): string {
  return result.removed_from_source
    ? `Stopped. ${result.detail || "The old server no longer accepts the move's key."} This server deleted its copy of the key.`
    : `Stopped. This server deleted the move's key. ${result.detail}`.trim();
}
