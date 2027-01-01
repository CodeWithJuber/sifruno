import type { SiteTabId } from "./site-page";
import { stateFact, websiteSections } from "./website-view";

// "Switch website" in a website's header: from one website's tab to the same
// tab of another, without going back to the list (cPanel's domain selector,
// Plesk's subscription switcher). Pure pieces, so node tests check which
// websites are offered, in what order, with which words, and which tab
// opens. WebsiteSwitcher.tsx draws them.

// The fields of a website the switcher reads, from the Websites list's read.
export interface SwitchWebsite {
  account_id: string;
  domain: string;
  state: string;
  aliases?: readonly { name: string }[];
  plan?: { tools_off?: readonly string[] };
}

// One row: the domain, and its state in the Websites list's words when it
// is not live. alias: the other domain the typed words matched, when the
// Main domain did not, so the person sees why the row is there.
export interface SwitchRow {
  account_id: string;
  domain: string;
  state?: string;
  alias?: string;
}

// At most this many rows are drawn; typing narrows the rest. A server holds
// up to 2000 websites, and the header must stay quick.
export const switchRowLimit = 50;

// A list read is used again for this long, so moving between websites and
// tabs does not read the whole list each time.
export const switchListMaxAgeMs = 60_000;

export interface SwitchChoices {
  rows: SwitchRow[];
  // How many websites match what is typed (all of them before typing).
  matched: number;
  // How many websites other than this one the viewer can open.
  others: number;
}

// The websites to offer: every website but the current one whose Main
// domain or other domain contains the typed words (case ignored). Those
// whose Main domain starts with the words come first; then by domain.
export function switchChoices(sites: readonly SwitchWebsite[], currentId: string, query: string, limit = switchRowLimit): SwitchChoices {
  const word = query.trim().toLowerCase();
  const others = sites.filter((site) => site.account_id !== currentId);
  const ranked: { row: SwitchRow; rank: number }[] = [];
  for (const site of others) {
    const domain = site.domain.toLowerCase();
    const state = site.state === "active" ? undefined : stateFact(site.state).text;
    if (!word) { ranked.push({ row: { account_id: site.account_id, domain: site.domain, ...(state ? { state } : {}) }, rank: 0 }); continue; }
    if (domain.includes(word)) {
      ranked.push({ row: { account_id: site.account_id, domain: site.domain, ...(state ? { state } : {}) }, rank: domain.startsWith(word) ? 0 : 1 });
      continue;
    }
    const alias = (site.aliases ?? []).find((a) => a.name.toLowerCase().includes(word));
    if (alias) ranked.push({ row: { account_id: site.account_id, domain: site.domain, ...(state ? { state } : {}), alias: alias.name }, rank: 2 });
  }
  ranked.sort((a, b) => a.rank - b.rank || a.row.domain.localeCompare(b.row.domain));
  return { rows: ranked.slice(0, limit).map((r) => r.row), matched: ranked.length, others: others.length };
}

// The tab to open on the chosen website: the same one when that website has
// it, else its Overview. It asks the same question the website's page asks
// before it shows a tab (websiteSections with the current tab), so the page
// that opens never shows "This part of the website is gone".
// Whoever is on Terminal has that tab on every website that still runs.
// toolsOff: what the chosen website's plan leaves out for this login.
export function switchTab(tab: SiteTabId, state: string, siteActions: boolean, toolsOff: readonly string[] = []): SiteTabId {
  return websiteSections(state, siteActions, tab, false, tab === "terminal", toolsOff).some((t) => t.id === tab) ? tab : "overview";
}

// The list read as the switcher knows it.
export type SwitchList =
  | { kind: "reading" }
  | { kind: "read"; sites: readonly SwitchWebsite[] }
  | { kind: "failed" };

// Whether the header shows the switcher. Not while the first read is on its
// way (so it does not appear and vanish), not when there is no other
// website (a customer with one website). When the list could not be read
// it is shown, so its popover can say so and offer to try again.
export function showSwitcher(list: SwitchList, currentId: string): boolean {
  if (list.kind === "reading") return false;
  if (list.kind === "failed") return true;
  return list.sites.some((site) => site.account_id !== currentId);
}

// The line under the field: how many are shown, or that nothing matches.
export function switchCountText(choices: SwitchChoices, query: string): string {
  const typed = query.trim();
  if (choices.others === 0) return "There is no other website.";
  if (typed && choices.matched === 0) return `No other website matches “${typed}”.`;
  if (choices.rows.length < choices.matched) return `Showing ${choices.rows.length} of ${choices.matched}. Type part of a domain to narrow the list.`;
  if (typed) return choices.matched === 1 ? "1 website matches." : `${choices.matched} websites match.`;
  return choices.others === 1 ? "1 other website." : `${choices.others} other websites.`;
}

// A read kept from before: for the same viewer, the same refresh of the
// shell (its refresh button reads again), and not older than maxAgeMs.
export interface SwitchCache { viewer: string; revision: number; at: number }
export function switchCacheFresh(cache: SwitchCache | undefined, viewer: string, revision: number, now: number, maxAgeMs = switchListMaxAgeMs): boolean {
  return Boolean(cache) && cache!.viewer === viewer && cache!.revision === revision && now - cache!.at >= 0 && now - cache!.at < maxAgeMs;
}

// Who is looking, as the cache's key: the login, and the customer an admin
// views the panel as. A change of either reads the list again.
export function switchViewerKey(session: { username?: string; view_as?: string } | null, restricted: boolean): string {
  return `${session?.username ?? ""}|${session?.view_as ?? ""}|${restricted ? "restricted" : "full"}`;
}
