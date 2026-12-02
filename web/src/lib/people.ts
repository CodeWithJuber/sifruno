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
