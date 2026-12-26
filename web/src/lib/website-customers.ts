// Whose website is it: the customer logins that can open each website, for
// the admin's lists and the website's page. A website can be on more than
// one login, and on none. Pure pieces, so node tests check them without a
// browser.

// under: the login's reseller, for a customer of one (customers-api.ts).
interface LoginLike { username: string; websites: readonly string[]; under?: string }

// The usernames of the logins that can open the website, in name order.
export function loginsOfWebsite(logins: readonly LoginLike[], websiteId: string): string[] {
  return logins.filter((login) => login.websites.includes(websiteId)).map((login) => login.username).sort((a, b) => a.localeCompare(b));
}

// The same for every website at once: website ID to usernames, in name order.
export function loginsByWebsite(logins: readonly LoginLike[]): Map<string, string[]> {
  const byWebsite = new Map<string, string[]>();
  for (const login of [...logins].sort((a, b) => a.username.localeCompare(b.username))) {
    for (const id of login.websites) {
      const names = byWebsite.get(id);
      if (names) { if (!names.includes(login.username)) names.push(login.username); } else byWebsite.set(id, [login.username]);
    }
  }
  return byWebsite;
}

// What a list shows in its Customer column: the name, "alice and bob",
// "alice and 2 more", or "No customer".
export function customerLabel(usernames: readonly string[]): string {
  if (usernames.length === 0) return "No customer";
  if (usernames.length === 1) return usernames[0];
  if (usernames.length === 2) return `${usernames[0]} and ${usernames[1]}`;
  return `${usernames[0]} and ${usernames.length - 1} more`;
}

// Changing whose website it is, from the website's page. Each login's own
// list of websites is what is saved, one call a login.

// Why a login's box cannot be changed: a login keeps at least one website,
// and at most max of them.
export function fixedChoice(login: LoginLike, websiteId: string, max: number): "" | "only" | "full" {
  if (login.websites.includes(websiteId)) return login.websites.length === 1 ? "only" : "";
  return login.websites.length >= max ? "full" : "";
}

export interface CustomerChange { username: string; websites: string[]; gets: boolean }

// The saves for what the admin changed in the boxes (had: ticked when the
// dialog opened; picked: ticked now), made on the logins as they are now, so
// that a website given or taken elsewhere meanwhile stays so. Logins that
// get the website come first: if a later save fails, it is not left with no
// customer. A reseller has every website its customers have, so it gets one
// before they do and loses it after them.
export function customerChanges(logins: readonly LoginLike[], websiteId: string, had: ReadonlySet<string>, picked: ReadonlySet<string>): CustomerChange[] {
  const changes: CustomerChange[] = [];
  for (const login of [...logins].sort((a, b) => a.username.localeCompare(b.username))) {
    const gets = picked.has(login.username);
    if (gets === had.has(login.username) || gets === login.websites.includes(websiteId)) continue;
    changes.push({ username: login.username, gets, websites: gets ? [...login.websites, websiteId] : login.websites.filter((id) => id !== websiteId) });
  }
  const under = new Set(logins.filter((login) => login.under).map((login) => login.username));
  const turn = (change: CustomerChange) => (change.gets ? 0 : 2) + Number(under.has(change.username) === change.gets);
  return changes.sort((a, b) => turn(a) - turn(b));
}
