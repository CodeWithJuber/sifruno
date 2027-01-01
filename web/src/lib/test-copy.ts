import type { Website, WebsiteCopyOf } from "./websites-api";

// A test copy: a second WordPress website with the same pages, pictures,
// plugins, themes, users and settings, on a domain of its own. What the pages
// say of one and of the website it comes from. Pure, so a node test reads the
// words without a browser. What the copy gets and what is held on it is
// decided by the server (internal/hostaccounts/wordpress_copy.go,
// internal/wizard/copy.go).

type Copies = Pick<Website, "copy_of" | "copies">;

// ---- What the websites are to each other ------------------------------------------

// The line of a copy, before the website's domain and after it. Without a
// domain the reader may not see that website.
export function copyOfWords(of: WebsiteCopyOf): { before: string; domain: string; after: string } {
  return of.domain ? { before: "Test copy of ", domain: of.domain, after: of.deleted ? " (deleted)" : "" } : { before: "Test copy", domain: "", after: "" };
}

// The line of a website that has copies, before their domains.
export const hasCopiesWords = (count: number) => count === 1 ? "Has a test copy: " : `Has ${count} test copies: `;

// A list row has room for this many of them.
export const rowCopies = 2;

// Both in one text, for a row of the list.
export function copyLines(site: Copies): string[] {
  const of = site.copy_of && copyOfWords(site.copy_of);
  const copies = site.copies ?? [];
  const names = copies.slice(0, rowCopies).map((copy) => copy.domain).join(", ");
  const more = copies.length - rowCopies;
  return [
    ...(of ? [`${of.before}${of.domain}${of.after}`] : []),
    ...(copies.length ? [`${hasCopiesWords(copies.length)}${names}${more > 0 ? ` and ${more} more` : ""}`] : []),
  ];
}

// ---- Making one -------------------------------------------------------------------

// The address the form starts with: a subdomain of the website's own domain
// that none of its copies has. Empty when there is no room for one in a name.
export function suggestedCopyDomain(site: Pick<Website, "domain" | "copies">): string {
  const base = site.domain.replace(/^www\./, "");
  const taken = new Set([site.domain, ...(site.copies ?? []).map((copy) => copy.domain)]);
  for (let n = 1; n <= 20; n++) {
    const name = `test${n === 1 ? "" : n}.${base}`;
    if (!taken.has(name)) return name.length <= 253 ? name : "";
  }
  return "";
}

// What is different on a copy, and what a person has to know first. The form
// and the copy's own page say the same.
export const copyHas = "A second WordPress website with the same pages, pictures, plugins, themes, users and settings, to try a change on before your visitors see it.";
export const heldOnCopy = "Search engines are asked to stay away. Mail the website sends is held on the copy, and WordPress's own timed jobs, such as scheduled posts, do not run.";
export const stillGoesOut = "An order or a payment made on the copy can be real, and a plugin with a service of its own, such as a newsletter, can still send. Turn such plugins off on the copy first.";
export const notCopied = "Cron jobs, email, Deploy from Git and other databases are not copied.";
export const notPutLive = "Putting a test copy live in place of the website is not in this version. When you like a change, make it on the website too.";
