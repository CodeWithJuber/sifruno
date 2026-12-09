// Whose website is it: the customer logins that can open each website, for
// the admin's lists and the website's page. A website can be on more than
// one login, and on none. Pure pieces, so node tests check them without a
// browser.

interface LoginLike { username: string; websites: readonly string[] }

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
