// Pure pieces of the people screens (Customers, Security, API tokens), kept
// out of the components so node tests can check them without a browser.

// A short local time for a session: "Dec 1, 17:42" in the person's own
// locale, with seconds only when asked.
export function shortWhen(iso: string, seconds = false, locale?: string): string {
  return new Intl.DateTimeFormat(locale, { month: "short", day: "numeric", hour: "numeric", minute: "2-digit", ...(seconds ? { second: "2-digit" } : {}) }).format(new Date(iso));
}

// What each signed-in session is called: this browser, or when it signed
// in. Two sessions that signed in within the same minute get the seconds
// too, so no two rows (or their Sign out buttons) share a name.
export function sessionNames(items: readonly { id: string; created_at: string; current: boolean }[], locale?: string): Map<string, string> {
  const names = new Map<string, string>();
  const others = items.filter((item) => !item.current);
  const count = new Map<string, number>();
  for (const item of others) { const label = shortWhen(item.created_at, false, locale); count.set(label, (count.get(label) ?? 0) + 1); }
  for (const item of items) {
    if (item.current) { names.set(item.id, "This browser"); continue; }
    const label = shortWhen(item.created_at, false, locale);
    names.set(item.id, `Signed in ${(count.get(label) ?? 0) > 1 ? shortWhen(item.created_at, true, locale) : label}`);
  }
  return names;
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

// When a token stops working, as a person reads it: "Expired", "Expires
// today", "Expires in 1 day", "Expires in 30 days".
export function expiryLine(expiresAt: string, expired: boolean, now = Date.now()): string {
  if (expired) return "Expired";
  const days = Math.floor((Date.parse(expiresAt) - now) / 86400000);
  if (days < 1) return "Expires today";
  return `Expires in ${days === 1 ? "1 day" : `${days} days`}`;
}
