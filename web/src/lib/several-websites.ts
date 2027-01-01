import { haltReason, otherNote, outcomeKind, stopsTheRun, websitesCount } from "./customer-websites";
import { planRunRest } from "./plans-api";
import type { PlanRun } from "./plans-api";
import { stateFact } from "./website-view";

// Several websites at once in the admin's Websites list: which are ticked,
// what the bar under the list offers for them, who is left out of a change
// of plan or PHP version, and the list as a file for a spreadsheet. Suspending and resuming
// the ticked ones is lib/customer-websites.ts, with its own dialog and run.
// Pure pieces, so node tests check them without a browser;
// websites/SeveralWebsites.tsx draws them.

interface ListedSite { account_id: string; domain: string; state: string; plan?: { id?: string; name: string; standing?: "same" | "earlier" | "own" }; plan_unknown?: boolean; php_version?: string; site_folder_changed?: boolean; usage?: { disk_limit_bytes: number } }

// ---- Ticking ------------------------------------------------------------------

// Nothing in the list can be done to a website whose delete is half done.
export const canTick = (site: Pick<ListedSite, "state">): boolean => site.state !== "partly_deleted";

// The ticked websites, in the list's order. A tick stays while a search or
// filter hides its website, so an admin can gather websites from several
// searches; one that is gone from the server is no longer among them.
export function tickedSites<T extends ListedSite>(sites: readonly T[], ticked: ReadonlySet<string>): T[] {
  return sites.filter((site) => ticked.has(site.account_id) && canTick(site));
}

// The box over the list: every website shown is ticked, some are, or none.
export function tickedOf(shown: readonly ListedSite[], ticked: ReadonlySet<string>): "all" | "some" | "none" {
  const able = shown.filter(canTick);
  const on = able.filter((site) => ticked.has(site.account_id)).length;
  return on === 0 ? "none" : on === able.length ? "all" : "some";
}

// Ticks every website shown, or takes those ticks away; the ticks of hidden
// websites stay as they are.
export function tickShown(shown: readonly ListedSite[], ticked: ReadonlySet<string>, on: boolean): Set<string> {
  const next = new Set(ticked);
  for (const site of shown.filter(canTick)) if (on) next.add(site.account_id); else next.delete(site.account_id);
  return next;
}

// "3 websites ticked", and how many of them the list does not show now.
export function tickedText(chosen: readonly ListedSite[], shown: readonly ListedSite[]): string {
  const here = new Set(shown.map((site) => site.account_id));
  const hidden = chosen.filter((site) => !here.has(site.account_id)).length;
  return `${websitesCount(chosen.length)} ticked${hidden ? `, ${hidden} not in this list` : ""}`;
}

// How many of them each job changes.
export function jobsOf(chosen: readonly ListedSite[]): { suspend: number; resume: number } {
  return { suspend: chosen.filter((site) => site.state === "active").length, resume: chosen.filter((site) => site.state === "suspended").length };
}

// ---- Another plan ---------------------------------------------------------------

// The value of "Custom (no plan)" among the plans; a plan's own is its id.
export const noPlan = "custom";

// The website's plan as its row says it.
export function planNow(site: ListedSite): string {
  if (!site.plan) return site.plan_unknown ? "Not known" : "Custom";
  return site.plan.standing === "earlier" || site.plan.standing === "own" ? `${site.plan.name}, with other limits` : site.plan.name;
}

// Why a website is left out of a change to this plan, or "" when it changes.
// diskMiB: the plan's disk limit. The server does not change the disk limit
// of a suspended website (internal/api/plans.go), so one whose limit is
// another is not sent to be refused.
export function planLeftOut(site: ListedSite, plan: string, diskMiB?: number): string {
  if (site.state !== "active" && site.state !== "suspended") return otherNote(site.state);
  if (!plan) return "";
  if (plan === noPlan) return site.plan || site.plan_unknown ? "" : "Left out: it is on no plan.";
  if (site.state === "suspended" && diskMiB !== undefined && site.usage && site.usage.disk_limit_bytes !== diskMiB * 1024 * 1024) return "Left out: it is suspended, and its disk limit can only change while it is live.";
  return site.plan?.id === plan && (site.plan.standing ?? "same") === "same" ? "Left out: it is on this plan already." : "";
}

// total: how many were to change; leftOut: how many of the ticked ones were
// not among them. None changed is never said to be "none is on the plan": one
// that was left out may be on it. one, many: what is true of a changed one.
function runText(run: PlanRun, total: number, one: string, many: string, leftOut: number): string {
  const { done } = run;
  const head = done === total ? total === 1 ? `The website ${one}.` : `${total === 2 ? "Both" : `All ${total}`} websites ${many}.`
    : done === 0 ? run.unsure ? "No website is known to be changed." : "No website was changed."
      : `${done} of ${total} websites ${done === 1 ? one : many}.`;
  const left = leftOut ? `${leftOut === 1 ? "1 ticked website was" : `${leftOut} ticked websites were`} left out.` : "";
  return [head, planRunRest(run), left].filter(Boolean).join(" ");
}

export function planRunText(run: PlanRun, total: number, plan: string | undefined, leftOut = 0): string {
  const on = plan === undefined ? "on no plan now" : `on ${plan} now`;
  return runText(run, total, `is ${on}`, `are ${on}`, leftOut);
}

// ---- Another PHP version ----------------------------------------------------------

export const phpRoute = "POST /api/v1/websites/sites/{account_id}/php";
export const phpVersionsRoute = "GET /api/v1/websites/php-versions";

export const phpNow = (site: ListedSite): string => site.php_version ? `PHP ${site.php_version}` : "Not reported";

// Why a website is left out of a change to this version, or "" when it
// changes: what the website's own page says of it (phpChange in
// websites-api.ts). An app that does not run on the version is not known
// here; the server refuses it and says which versions it needs.
export function phpLeftOut(site: ListedSite, version: string): string {
  if (site.state === "suspended") return "Left out: its PHP version can only change while it is live.";
  if (site.state !== "active") return otherNote(site.state);
  if (site.site_folder_changed) return "Left out: its folder was changed from inside the hosting account. Open the website to put that right first.";
  return version && site.php_version === version ? `Left out: it runs PHP ${version} already.` : "";
}

// What a failed change says about the websites after it, as planFailure in
// plans-api.ts does for a plan. The error is a WebsitesApiError.
export function phpFailure(error: unknown): { unsure: boolean; halt: string } {
  const e = error as { status?: unknown; message?: string; why?: string; technical?: string } | undefined;
  if (typeof e?.status !== "number") return { unsure: false, halt: "" };
  const problem = { status: e.status, what: e.message ?? "", why: e.why ?? "", technical: e.technical ?? "" };
  return { unsure: outcomeKind(problem) === "unknown", halt: stopsTheRun(problem) ? haltReason(problem) : "" };
}

export const phpRunText = (run: PlanRun, total: number, version: string, leftOut = 0): string => runText(run, total, `runs PHP ${version} now`, `run PHP ${version} now`, leftOut);

// ---- The list as a file ------------------------------------------------------------

interface FileSite extends ListedSite {
  username?: string; kind: string; app?: { name: string }; php_version: string; created_at: string; aliases: readonly { name: string }[];
  usage?: { disk_used_bytes: number; disk_limit_bytes: number; traffic_bytes: number; traffic_month: string };
  note?: { text: string }; note_unknown?: true;
}

// A cell a spreadsheet reads as text: quoted where it has to be, and never
// as a formula, which a name that starts with one of these signs would be.
function cell(value: string | number): string {
  if (typeof value === "number") return String(value);
  const text = /^[=+\-@\t\r]/.test(value) ? `'${value}` : value;
  return /[",\r\n]/.test(text) ? `"${text.replaceAll('"', '""')}"` : text;
}
const mb = (bytes: number): number => Math.round(bytes / (1024 * 1024));

// The websites given, a line each, as CSV: what the list shows, and what it
// has no room for. customers: "none" for a viewer whose list has no customers,
// so the file has neither that column nor the admin's notes; "unknown" when
// they could not be read, and the column then says so.
export function websitesFile(sites: readonly FileSite[], customers: ReadonlyMap<string, readonly string[]> | "none" | "unknown"): string {
  const whose = (values: string[]) => customers === "none" ? [] : values;
  const lines: (string | number)[][] = [
    ["Domain", "Hosting account", "Other domains", "Status", ...whose(["Customers"]), "Plan", "Type", "PHP version", "Disk used (MB)", "Disk limit (MB)", "Traffic (MB)", "Traffic month", "Created", ...whose(["Note"])],
    ...sites.map((site) => [
      site.domain, site.username ?? "", site.aliases.map((alias) => alias.name).join(" "), stateFact(site.state).text,
      ...whose([typeof customers === "string" ? "Not known" : (customers.get(site.account_id) ?? []).join(" ")]),
      planNow(site), site.kind === "php" ? "PHP" : site.app?.name ?? "WordPress", site.php_version,
      site.usage ? mb(site.usage.disk_used_bytes) : "", site.usage?.disk_limit_bytes ? mb(site.usage.disk_limit_bytes) : "",
      site.usage ? mb(site.usage.traffic_bytes) : "", site.usage?.traffic_month ?? "", site.created_at,
      ...whose([site.note?.text ?? (site.note_unknown ? "Not known" : "")]),
    ]),
  ];
  // The mark at the start tells Excel that the file is UTF-8.
  return `\uFEFF${lines.map((line) => line.map(cell).join(",")).join("\r\n")}\r\n`;
}

export const websitesFileName = (now: Date): string => `websites-${now.toISOString().slice(0, 10)}.csv`;
