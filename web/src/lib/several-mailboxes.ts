import { address, checkMailboxName, checkPassword, checkSize, generatePassword, givenMb, mailboxName, maxMailboxes } from "./website-email-api";
import type { WebsiteEmail } from "./website-email-api";

// Several mailboxes from a list: a line each with the name, and if wanted a
// password and a size in MB, as cPanel's and a spreadsheet's CSV files have
// them. What is read here is checked as the New mailbox form checks it; each
// mailbox is then made by the same request as one alone. No React.

export interface ListedMailbox { line: number; name: string; password: string; generated: boolean; mb: number }
export interface ListProblem { line: number; text: string }
export interface MailboxList { mailboxes: ListedMailbox[]; problems: ListProblem[] }

// A CSV line's cells: split at commas, semicolons or tabs, whichever stands
// first outside quotes, with "" for a quote inside quotes.
export function cellsOf(line: string): string[] {
  const cells: string[] = [];
  let cell = "", quoted = false, by = "";
  for (let i = 0; i < line.length; i += 1) {
    const c = line[i]!;
    if (quoted) {
      if (c !== '"') cell += c;
      else if (line[i + 1] === '"') { cell += c; i += 1; }
      else quoted = false;
    } else if (c === '"' && !cell.trim()) { cell = ""; quoted = true; }
    else if (by ? c === by : c === "," || c === ";" || c === "\t") { by = c; cells.push(cell.trim()); cell = ""; }
    else cell += c;
  }
  return [...cells, cell.trim()];
}

const linesOf = (text: string) => text.replace(/^\uFEFF/, "").split(/\r\n|\r|\n/).map((words, i) => ({ line: i + 1, words })).filter(({ words }) => words.trim() !== "");

const nameTitle = /^(e-?mail|name|address|mailbox|user ?name|user|account)s?( address(es)?)?$/i;
const otherTitle = /^(password|pass|quota|size)\b/i;
// Whether the first line names the columns. "accounts" alone may be a mailbox
// of that name: it is a title only when the line names another column too, or
// when every line after it is a whole address.
const isHeading = (first: string[], rest: readonly { cells: string[] }[]) => nameTitle.test(first[0]!)
  && (first.length > 1 ? otherTitle.test(first[1]!) : rest.length > 0 && rest.every(({ cells }) => cells[0]!.includes("@")));

function rowsOf(text: string): { line: number; cells: string[] }[] {
  const [first, ...rest] = linesOf(text).map(({ line, words }) => ({ line, cells: cellsOf(words) }));
  return !first ? [] : isHeading(first.cells, rest) ? rest : [first, ...rest];
}

export const countListed = (text: string): number => rowsOf(text).length;

// mb is the size of a line that names none. A list is read whole, so every
// line that is wrong is said at once; nothing is made before all are right.
export function readMailboxList(text: string, email: Pick<WebsiteEmail, "domain" | "mailboxes" | "forwarders" | "allowance_mb">, mb: number, make: () => string = generatePassword): MailboxList {
  const mailboxes: ListedMailbox[] = [], problems: ListProblem[] = [];
  for (const { line, cells } of rowsOf(text)) {
    const [typed = "", given = "", size = ""] = cells;
    const earlier = mailboxes.find((m) => m.name === mailboxName(typed, email.domain));
    const at = typed.lastIndexOf("@");
    const wrong = earlier ? `${address(earlier.name, email.domain)} stands on line ${earlier.line} already.`
      : at >= 0 && typed.slice(at + 1).toLowerCase() !== email.domain ? `${typed} is not an address of ${email.domain}.`
        : checkMailboxName(typed, email.domain, email.mailboxes, email.forwarders) ?? (given ? checkPassword(given) : undefined);
    const own = size ? checkSize(size, "MB") : { mb };
    if (wrong) problems.push({ line, text: wrong });
    else if ("problem" in own) problems.push({ line, text: `The size, in MB: ${own.problem}` });
    else mailboxes.push({ line, name: mailboxName(typed, email.domain), password: given || make(), generated: !given, mb: own.mb });
  }
  return { mailboxes, problems };
}

// How many changes to a website's email a customer may make in ten minutes
// (dnsChangeCount and dnsChangeWindow in internal/api/website_dns.go).
export const customerChanges = 30;

// What the whole list runs into, before anything is made. most is how many
// mailboxes the website's plan allows its customers, when that holds here;
// customer: the server holds the viewer to customerChanges.
export function listProblem(list: readonly Pick<ListedMailbox, "mb">[], email: Pick<WebsiteEmail, "mailboxes" | "allowance_mb">, sizeOf: (mb: number) => string, most?: number, customer = false): string | undefined {
  if (customer && list.length > customerChanges) return `The list has ${list.length} mailboxes, and ${customerChanges} changes to a website's email can be made in 10 minutes. Make the first ${customerChanges} now and the others after 10 minutes.`;
  const has = email.mailboxes.length, limit = Math.min(maxMailboxes, most ?? maxMailboxes), room = Math.max(0, limit - has);
  if (list.length > room) return `The list has ${list.length} mailboxes, and ${room === 0 ? "no more fit" : `${room} more fit${room === 1 ? "s" : ""}`}: this website has ${has} of the ${limit} it may have. Take some lines out.`;
  const wanted = list.reduce((sum, m) => sum + m.mb, 0), left = Math.max(0, email.allowance_mb - givenMb(email.mailboxes));
  if (wanted > left) return `These mailboxes need ${sizeOf(wanted)}, and ${sizeOf(left)} of the website's ${sizeOf(email.allowance_mb)} is left. Make them smaller, or take some lines out.`;
  return undefined;
}

// The lines that are still to be made, to go on with after a failure.
export function linesLeft(text: string, made: ReadonlySet<number>): string {
  return linesOf(text).filter(({ line }) => !made.has(line)).map(({ words }) => words).join("\n");
}

// The addresses with their passwords as a text file: a spreadsheet would take
// a password that begins with = or - for a formula.
export const passwordsFile = (made: readonly Pick<ListedMailbox, "name" | "password">[], domain: string): string => `${made.map((m) => `${address(m.name, domain)}\t${m.password}`).join("\r\n")}\r\n`;
export const passwordsFileName = (domain: string): string => `mailboxes-${domain}.txt`;

export const mailboxesCount = (n: number): string => n === 1 ? "1 mailbox" : `${n} mailboxes`;
export const madeText = (made: number, of: number): string => made === of ? `Made ${mailboxesCount(made)}.` : made === 0 ? "No mailbox was made." : `Made ${made} of ${mailboxesCount(of)}.`;

// A file of a hundred mailboxes has a few kilobytes.
export const maxListBytes = 256 * 1024;
// Why a file is no list, or undefined; text is undefined when it was too
// large to read or could not be read.
export function notAList(text: string | undefined): string | undefined {
  if (text === undefined) return "That file could not be read, or is larger than 256 KB. Choose a CSV or text file with one mailbox a line.";
  if (text.includes("\0")) return "That is not a CSV or text file. In your spreadsheet program, save the list as “CSV UTF-8”, then open that file.";
  return undefined;
}
