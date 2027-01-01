import { hostLabel, serverWordsForCustomer } from "./your-host";
import { request, WordPressApiError } from "./wordpress-api";
import type { MadeFor, WebsiteJob } from "./wordpress-api";

// Websites a reseller makes, where an admin lets it: how many it may have,
// and the sentences New website and its progress page say to it instead of an
// admin's. Pure pieces and one read, so node tests check them without a
// browser. What a reseller may do is decided by the server
// (internal/operator/reseller_websites.go, internal/api/reseller_websites.go).

// ---- How many -------------------------------------------------------------------

// most: how many websites it may have in all, given or made. making: those
// being made for it, which count with the ones it has.
export interface Allowance { most: number; has: number; making: number }

export const allowanceUrl = "/api/v1/websites/allowance";
export const allowanceFailed = "How many websites you may make could not be read.";

const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
export function parseAllowance(v: unknown): Allowance | undefined {
  if (typeof v !== "object" || v === null) return undefined;
  const { most, has, making } = v as Record<string, unknown>;
  return count(most) && count(has) && count(making) ? { most, has, making } : undefined;
}

export async function getAllowance(options: { signal?: AbortSignal } = {}): Promise<Allowance> {
  const allowance = parseAllowance(await request("list", allowanceUrl, { timeoutMs: 10000, signal: options.signal, what: allowanceFailed }));
  if (!allowance) throw new WordPressApiError(0, allowanceFailed, "The server's answer was not in the form the panel expects.", "Reload the page.", `GET ${allowanceUrl}: response did not match the contract`);
  return allowance;
}

export const hasRoom = (a: Allowance) => a.has + a.making < a.most;

const websites = (n: number) => n === 1 ? "1 website" : `${n} websites`;

// Above the form, and in place of the button when there is no room left.
export function allowanceLine(a: Allowance, hostName?: string): string {
  if (hasRoom(a)) return a.making === 0 ? `You have ${a.has} of ${websites(a.most)}.` : `You have ${a.has} of ${websites(a.most)}, and ${a.making} more being made.`;
  const making = a.making === 0 ? "" : ` and ${a.making} more being made`;
  return `You have ${websites(a.has)}${making}, and your limit is ${a.most}. Ask ${hostLabel(hostName)} for more.`;
}

// ---- What went wrong ------------------------------------------------------------

export interface Explained { what: string; why: string; next: string; technical: string; status: number }

// A failure of New website in a reseller's words. The client's next step is an
// admin's and may name the server's services and logs. A refusal that carries
// the server's own sentence already ends with what to do.
export function makerProblem(error: unknown, what: string, operation: "create" | "read", hostName?: string): Explained {
  const host = `If it keeps failing, contact ${hostLabel(hostName)}.`;
  if (!(error instanceof WordPressApiError)) return { what, why: "Something unexpected went wrong in the panel.", next: `Reload the page and try again. ${host}`, technical: error instanceof Error ? error.name : "unknown error", status: 0 };
  const { status } = error;
  const said = typeof error.problem.detail === "string" && error.problem.detail.trim() !== "";
  const next = status === 401 || status === 404 || status === 413 || status === 429 ? error.next
    : operation === "read" && (status === 0 || status >= 500) ? `This page tries again by itself, and the website is still being made. ${host}`
    : status === 0 ? `Open Websites first: a website that is being made is named there. If this one is not, check that this device is online and try again. ${host}`
    : said ? ""
    : `Reload the page and try again. ${host}`;
  return { what: error.message, why: serverWordsForCustomer(error.detail, hostName), next, technical: error.technical, status };
}

// ---- Its jobs --------------------------------------------------------------------

export interface JobLine { id: string; domain: string; running: boolean; text: string; link: string }

const dayMs = 24 * 60 * 60 * 1000;

// What the Websites page says of the reseller's jobs: each website being made,
// and the newest job when it failed in the last day. A website that is ready
// is in the list below. jobs are newest first, as the server lists them.
export function jobLines(jobs: readonly WebsiteJob[], now = Date.now()): JobLine[] {
  return jobs.flatMap((job, index): JobLine[] => {
    if (job.kind === "migration") return [];
    if (job.state === "running") return [{ id: job.id, domain: job.domain, running: true, text: "is being made", link: "See the progress" }];
    if (job.state !== "failed" || index > 0 || now - Date.parse(job.updated_at) > dayMs) return [];
    return [{ id: job.id, domain: job.domain, running: false, text: job.for?.given === "nobody" ? "was made, but it is not on your list" : "was not made", link: "See why" }];
  });
}

// Whose the finished website is, for the reseller that made it. The job says
// what was done when it was ready and not what happened since, so the words
// stay true afterwards. give: no customer got it, so that is the next step.
export function whoseNow(made: MadeFor): { title: string; text: string; give: boolean } {
  // A test copy is asked for no customer: it is on the lists its website is on.
  if (made.given === "customer" && !made.customer) return { title: "Your customers can open it too", text: "The copy is on your list, and on the list of each of your customers who has the website.", give: false };
  if (made.given === "customer") return { title: `${made.customer} can open it too`, text: `The website is on your list and on ${made.customer}'s.`, give: false };
  if (made.customer) return { title: `It was not given to ${made.customer}`, text: `${made.customer} was not your customer any more when the website was ready, or could not get another one. It is on your list.`, give: true };
  return { title: "It is on your list", text: "Give it to a customer, and they can open it from their own login.", give: true };
}

// The same for an admin who reads the job: "agency", "agency, for its customer
// bakery".
export const madeFor = (made: MadeFor) => made.customer ? `${made.login}, for its customer ${made.customer}` : made.login;

// ---- Giving it to a customer -----------------------------------------------------

// /customers?give=<website id>: opens Change websites with the website picked,
// from the page of a website that is ready.
export const giveSearch = (websiteId: string) => ({ give: websiteId });
export function giveFromAddress(search: Readonly<Record<string, unknown>>): string | undefined {
  return typeof search.give === "string" && /^[a-f0-9]{32}$/.test(search.give) ? search.give : undefined;
}
export function withoutGive(search: Readonly<Record<string, unknown>>): Record<string, unknown> {
  const rest: Record<string, unknown> = { ...search };
  delete rest.give;
  return rest;
}
