// Pure pieces of the people screens (Customers, Security, API tokens), kept
// out of the components so node tests can check them without a browser.

// What each signed-in session is called: this browser, or when it signed
// in, written by the panel's date formatter (passed in). Sessions whose
// times read the same get a number after the time, so no two rows (or
// their Sign out buttons) share a name.
export function sessionNames(items: readonly { id: string; created_at: string; current: boolean }[], format: (iso: string) => string): Map<string, string> {
  const names = new Map<string, string>();
  const total = new Map<string, number>();
  for (const item of items) if (!item.current) { const label = format(item.created_at); total.set(label, (total.get(label) ?? 0) + 1); }
  const seen = new Map<string, number>();
  for (const item of items) {
    if (item.current) { names.set(item.id, "This browser"); continue; }
    const label = format(item.created_at);
    const nth = (seen.get(label) ?? 0) + 1;
    seen.set(label, nth);
    names.set(item.id, `Signed in ${label}${(total.get(label) ?? 0) > 1 ? ` (${nth})` : ""}`);
  }
  return names;
}

// The other admins whose sessions are in the list, in name order: signing
// out everywhere else signs these people out too.
export function otherAdmins(items: readonly { username?: string; current: boolean }[]): string[] {
  const me = items.find((item) => item.current)?.username;
  return [...new Set(items.flatMap((item) => item.username && item.username !== me ? [item.username] : []))].sort();
}

// A login's websites in one line: the first two names, then how many more.
// Ids without a name (a website removed since) are counted as removed.
export function websitesLine(ids: readonly string[], domainOf: (id: string) => string | undefined): { names: string[]; more: number; removed: number } {
  const known = ids.map(domainOf).filter((name): name is string => Boolean(name));
  return { names: known.slice(0, 2), more: Math.max(0, known.length - 2), removed: ids.length - known.length };
}

// Which field of the new-login form a refused request belongs to: a taken
// username (409) is the username's; a website the panel did not send
// (422, "not sent") is the websites'. Anything else is the form's.
export function customerFieldFor(status: number, technical: string): "username" | "websites" | undefined {
  if (status === 409) return "username";
  if (status === 422 && technical.startsWith("not sent")) return "websites";
  return undefined;
}

// The next moment the nightly backup starts: "HH:MM" on the server's clock
// in its zone (an IANA name such as "UTC" or "Asia/Dubai"), as an instant,
// so the page can show it in the reader's own time. Undefined when the time
// or the zone cannot be read.
export function nightlyInstant(nightlyAt: string, zone: string, now = Date.now()): number | undefined {
  const match = /^([01]\d|2[0-3]):([0-5]\d)$/.exec(nightlyAt);
  if (!match) return undefined;
  let parts: Intl.DateTimeFormat;
  try { parts = new Intl.DateTimeFormat("en-US", { timeZone: zone || "UTC", hourCycle: "h23", year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric" }); }
  catch { return undefined; }
  // The wall clock in the zone at an instant, read back as if it were UTC.
  const wall = (at: number) => {
    const p = Object.fromEntries(parts.formatToParts(at).map((part) => [part.type, part.value]));
    return Date.UTC(Number(p.year), Number(p.month) - 1, Number(p.day), Number(p.hour), Number(p.minute));
  };
  const today = wall(now);
  const day = new Date(today);
  for (const add of [0, 1, 2]) {
    const target = Date.UTC(day.getUTCFullYear(), day.getUTCMonth(), day.getUTCDate() + add, Number(match[1]), Number(match[2]));
    // Two passes settle the zone's offset, also across a clock change.
    let at = target - (wall(target) - target);
    at = target - (wall(at) - at);
    if (at > now) return at;
  }
  return undefined;
}

// ---- The Customers list ---------------------------------------------------------

interface ListedSite { account_id: string; domain: string; state: string; usage?: { disk_used_bytes: number } }
interface ListedLogin { username: string; websites: readonly string[] }

// One customer login's websites, as the Customers list shows them: each by
// its domain, in name order; how many the websites list does not have; and
// the disk they use together.
export interface LoginWebsites {
  sites: { id: string; domain: string; state: string }[];
  // Given to the login, but not in the websites list: deleted since, or the
  // list could not be read. The screen knows which and says so.
  missing: number;
  // The sum over the websites that report disk use, and how many do. The
  // list reports it only when the server measured it in time.
  diskBytes: number;
  diskReported: number;
}

export function loginWebsites(ids: readonly string[], siteOf: (id: string) => ListedSite | undefined): LoginWebsites {
  const found = ids.map(siteOf).filter((site): site is ListedSite => Boolean(site));
  const reported = found.filter((site) => site.usage !== undefined && Number.isFinite(site.usage.disk_used_bytes));
  return {
    sites: found.map((site) => ({ id: site.account_id, domain: site.domain, state: site.state })).sort((a, b) => a.domain.localeCompare(b.domain)),
    missing: ids.length - found.length,
    diskBytes: reported.reduce((sum, site) => sum + (site.usage?.disk_used_bytes ?? 0), 0),
    diskReported: reported.length,
  };
}

// The websites of a login that are ticked when its list is changed. One that
// is not in the websites list has no box to untick, so it is left out: a
// website of a server that was lost, say. The list could not be read
// (undefined): all stay, and the server drops those that are gone.
export function changeableWebsites(ids: readonly string[], listed: readonly { account_id: string }[] | undefined): string[] {
  return listed ? ids.filter((id) => listed.some((site) => site.account_id === id)) : [...ids];
}

// The websites that are sent for the login: the ticked ones, and those it has
// that the list does not show, since nobody unticked them. The server drops
// what is gone, from a reseller's customers too. Without the gone ones it
// would answer that a customer still has them, and no page could take them
// away. At most max, the ticked ones first.
export function websitesToSend(picked: readonly string[], has: readonly string[], listed: readonly { account_id: string }[] | undefined, max: number): string[] {
  const shown = new Set([...picked, ...changeableWebsites(has, listed)]);
  return [...picked, ...has.filter((id) => !shown.has(id))].slice(0, Math.max(max, picked.length));
}

// "3 websites", for a count beside the names.
export function websitesCount(count: number): string {
  return count === 1 ? "1 website" : `${count} websites`;
}

// The line under a login's websites: how many there are, and what the admin
// should know about them before reading "sign-in turned off" as "offline".
// read: whether the websites list was read, or is being read. Without it only
// the number of websites given to the login is known.
export function websitesSummary(info: LoginWebsites, read: boolean | "reading"): string {
  if (read !== true) return info.missing === 0 ? "No websites" : `${websitesCount(info.missing)}, ${read ? "reading names…" : "names not read"}`;
  const suspended = info.sites.filter((site) => site.state === "suspended").length;
  const attention = info.sites.filter((site) => site.state !== "active" && site.state !== "suspended").length;
  return [
    info.sites.length === 0 ? "No websites" : websitesCount(info.sites.length),
    ...(suspended ? [`${suspended} suspended`] : []),
    ...(attention ? [attention === 1 ? "1 needs attention" : `${attention} need attention`] : []),
    // Given to the login, but no longer on the server.
    ...(info.missing ? [`${info.missing} deleted`] : []),
  ].join(" · ");
}

// The disk a login's websites use together, in words. format writes bytes
// the way the panel does (lib/format). A website that reported nothing is
// not counted as zero: the note says how many did report.
export function loginDisk(info: LoginWebsites, read: boolean | "reading", format: (bytes: number) => string): { text: string; known: boolean; note: string } {
  if (read !== true) return { text: read ? "Reading…" : "Not read", known: false, note: "" };
  if (info.sites.length === 0) return { text: "None", known: false, note: "" };
  if (info.diskReported === 0) return { text: "Not reported", known: false, note: "" };
  return { text: format(info.diskBytes), known: true, note: info.diskReported < info.sites.length ? `${info.diskReported} of ${info.sites.length} websites reported` : "" };
}

// The search text in the address (?q=). The router reads ?q=12 as a number
// and ?q=true as a boolean; both are text someone typed.
export function searchFromAddress(search: Readonly<Record<string, unknown>>): string {
  const value = search.q;
  return (typeof value === "string" ? value : typeof value === "number" || typeof value === "boolean" ? String(value) : "").slice(0, 100);
}

// The logins a search leaves, in the order given. Every word typed must be
// in the username or in the domain of one of the login's websites, so the
// admin can look a customer up by either.
export function filterLogins<T extends ListedLogin>(logins: readonly T[], query: string, domainOf: (id: string) => string | undefined): T[] {
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (terms.length === 0) return [...logins];
  return logins.filter((login) => {
    const fields = [login.username, ...login.websites.map((id) => domainOf(id) ?? "")].map((value) => value.toLowerCase());
    return terms.every((term) => fields.some((field) => field.includes(term)));
  });
}

// The websites only this login can open. Removing the login leaves them
// with no customer, which the admin should hear before, not find later.
export function onlyLoginOf(username: string, logins: readonly ListedLogin[]): string[] {
  const mine = logins.find((login) => login.username === username)?.websites ?? [];
  const others = new Set(logins.filter((login) => login.username !== username).flatMap((login) => [...login.websites]));
  return mine.filter((id) => !others.has(id));
}

// What removing a login means for its websites, said before it is done:
// whether another customer login can still open them. unowned of the login's
// total websites can be opened by this login only.
export function unownedWords(unowned: number, total: number): string {
  if (total === 0) return "";
  if (unowned === 0) return total === 1 ? "Another customer login can still open it." : "Another customer login can still open each of them.";
  if (total === 1) return "After this, no customer login can open it.";
  if (unowned === total) return "After this, no customer login can open any of them.";
  return `After this, no customer login can open ${unowned} of them.`;
}
