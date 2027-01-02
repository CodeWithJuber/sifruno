// Security, Firewall and sign-in blocking (/api/v1/security, an admin's own
// session only): whether the firewall runs and what it lets in, sign-in
// blocking, the blocked addresses, the addresses never blocked, and the
// changes. The work is the Panel helper's; the words for it are here. Pure
// pieces and the requests; no React.

export interface FirewallZone { name: string; default: boolean; services: string[]; ports: string[] }
export interface FirewallState { installed: boolean; running: boolean; zone?: string; services: string[]; ports: string[]; zones: FirewallZone[] }
export interface BlockingState {
  installed: boolean; running: boolean; on: boolean; jails: string[]; services: BlockedService[];
  max_retry: number; find_time_minutes: number; ban_time_minutes: number;
}
export type BlockedService = "ssh" | "panel";
export interface BlockedAddress { address: string; service: BlockedService; jail: string; since: string; until: string }
export type InstallState = "" | "running" | "installed" | "failed" | "interrupted";
export interface InstallReport { state: InstallState; started_at?: string; ended_at?: string; detail?: string }
export interface SecurityReport {
  firewall: FirewallState; blocking: BlockingState; blocked: BlockedAddress[]; blocked_total: number; never_block: string[]; server_addresses: string[];
  ssh_ports: number[]; opens: string[]; install: InstallReport; your_address: string; your_address_safe: boolean;
}

export const securityURL = "/api/v1/security";
export const securityRoute = "GET /api/v1/security";
export const changeRoutes = {
  install: "POST /api/v1/security/install",
  blocking: "POST /api/v1/security/signin-blocking",
  unblock: "POST /api/v1/security/unblock",
  neverBlock: "POST /api/v1/security/never-block",
  firewall: "POST /api/v1/security/firewall/start",
} as const;

// ---- Words --------------------------------------------------------------------

const serviceWords: Record<BlockedService, string> = { ssh: "SSH and SFTP", panel: "Panel sign-in" };
export const serviceName = (service: BlockedService) => serviceWords[service];

// What firewalld names, in words a person reads; a port stays a port.
const openWords: Record<string, string> = {
  http: "Websites (HTTP, port 80)", https: "Websites (HTTPS, port 443)", dns: "DNS (port 53)", ssh: "SSH (port 22)",
  "8443/tcp": "The panel (port 8443)", "25/tcp": "Email from other servers (port 25)", "465/tcp": "Sending email (port 465)",
  "587/tcp": "Sending email (port 587)", "993/tcp": "Reading email (IMAP, port 993)", cockpit: "Cockpit (port 9090)",
  "dhcpv6-client": "Getting an IPv6 address (DHCPv6)",
};
export function openName(entry: string, sshPorts: readonly number[]): string {
  const port = /^(\d+)\/tcp$/.exec(entry);
  if (port && sshPorts.includes(Number(port[1])) && Number(port[1]) !== 8443) return `SSH (port ${port[1]})`;
  return openWords[entry] ?? (port ? `Port ${port[1]} (TCP)` : entry);
}
// Each once: a zone often has the ssh service and port 22 as well.
export const openNames = (entries: readonly string[], sshPorts: readonly number[]): string[] => [...new Set(entries.map((entry) => openName(entry, sshPorts)))];

export function firewallWords(f: FirewallState): { title: string; tone: "ok" | "warn" | "off" } {
  if (!f.installed) return { title: "Not installed", tone: "off" };
  if (!f.running) return { title: "Off: every port that a program listens on is open", tone: "warn" };
  return { title: "On", tone: "ok" };
}

export function blockingWords(r: SecurityReport): { title: string; tone: "ok" | "warn" | "off" } {
  const b = r.blocking;
  if (!b.installed) return { title: "Not installed", tone: "off" };
  if (!b.on) return { title: "Off", tone: "off" };
  if (!b.running || b.jails.length === 0) return { title: "On, but fail2ban is not running", tone: "warn" };
  return { title: "On", tone: "ok" };
}

const minutes = (n: number) => n % 60 === 0 ? (n === 60 ? "1 hour" : `${n / 60} hours`) : `${n} minutes`;
export function rulesWords(b: BlockingState): string {
  return `${b.max_retry} failed sign-ins within ${minutes(b.find_time_minutes)} block the address for ${minutes(b.ban_time_minutes)}. An address that comes back is blocked for longer each time, up to a week.`;
}

export function coversWords(b: BlockingState): string {
  const names = b.services.map(serviceName);
  return `${names.join(" and ")}, from IPv4 addresses. Email sign-ins and IPv6 addresses are not covered yet.`;
}

export const installWords: Record<InstallState, string> = {
  "": "",
  running: "Installing fail2ban and firewalld. This takes a few minutes; you can leave this page.",
  installed: "fail2ban and firewalld are installed.",
  failed: "The install did not finish, so nothing was changed.",
  interrupted: "The install was interrupted when the Panel helper stopped, so it may not have finished.",
};

// The lockout warning: what turning the firewall on lets in, and the SSH
// port always.
export function firewallWarning(r: SecurityReport): string {
  if (!r.ssh_ports.length) return "The panel could not read which port SSH uses, so it will not turn the firewall on: that could lock you out of the server.";
  const ports = r.ssh_ports.join(", ");
  return `Only what is listed here stays reachable, in every zone the server's network connections are in. SSH on port ${ports} is always let in first, so you keep your way in; anything else this server runs, such as another program's port, stops answering from outside.`;
}

// ---- Addresses ------------------------------------------------------------------

// The admin's own address, as the page says it. Through an SSH tunnel, or a
// browser on the server itself, the panel sees only loopback: it cannot
// tell which address the admin comes from, so it cannot keep it off the
// blocked list, and asks the admin to add it.
export const isLoopback = (address: string) => /^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(address) || address === "::1";
// When more addresses are blocked than the server lists (500), says so and
// how to let one in that is not shown; "" otherwise.
export function blockedMoreWords(r: SecurityReport): string {
  if (r.blocked_total <= r.blocked.length) return "";
  return `${r.blocked_total} addresses are blocked. These are the ${r.blocked.length} whose block ends soonest. To let in an address that is not shown, add it under Never blocked: that unblocks it too.`;
}

export function yourAddressWords(r: SecurityReport): string {
  const before = r.blocking.on ? "" : " before you turn sign-in blocking on";
  if (!r.your_address) return `The panel could not tell which address you are signed in from. Add the address you connect from to the list below${before}.`;
  if (isLoopback(r.your_address)) return `You reach the panel from this server itself, for example through an SSH tunnel, so the panel cannot tell the address you connect from and cannot add it. Add the address you connect to SSH from to the list below${before}.`;
  return r.your_address_safe ? "which is never blocked." : r.blocking.on ? "Add it to the list below, so that it is never blocked." : "Turning sign-in blocking on adds it to the list below.";
}

// An IPv4 address or network as the panel writes it: "192.0.2.7",
// "198.51.100.0/24" (/8 to /32). IPv6 is refused, as the server does.
export function parseAddress(input: string): string | undefined {
  const value = input.trim();
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?:\/(\d{1,2}))?$/.exec(value);
  if (!m) return undefined;
  const parts = m.slice(1, 5).map(Number);
  if (m.slice(1, 5).some((p) => p.length > 1 && p.startsWith("0")) || parts.some((p) => p > 255)) return undefined;
  const bits = m[5] === undefined ? 32 : Number(m[5]);
  if (bits < 8 || bits > 32 || (m[5] !== undefined && m[5].length > 1 && m[5].startsWith("0"))) return undefined;
  const n = ((parts[0] << 24) >>> 0) + (parts[1] << 16) + (parts[2] << 8) + parts[3];
  const mask = bits === 0 ? 0 : (0xffffffff << (32 - bits)) >>> 0;
  if (((n & mask) >>> 0) !== n) return undefined;
  if (bits === 32 && n === 0) return undefined;
  return bits === 32 ? parts.join(".") : `${parts.join(".")}/${bits}`;
}

export function addressProblem(input: string): string {
  const value = input.trim();
  if (!value) return "Type an address, such as 203.0.113.5.";
  if (value.includes(":")) return "That is an IPv6 address. The panel blocks and keeps IPv4 addresses only for now.";
  if (/^[\d.]+\/\d+$/.test(value)) return "That network has host bits set, or is wider than /8. Use its first address, such as 203.0.113.0/24.";
  return "That is not an IPv4 address or network. Type one such as 203.0.113.5 or 203.0.113.0/24.";
}

// ---- Reading the server's answer ------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const time = (v: unknown): v is string => text(v) && v.length <= 40 && !Number.isNaN(Date.parse(v));
const texts = (v: unknown, limit: number): v is string[] => Array.isArray(v) && v.length <= limit && v.every((e) => text(e) && e.length <= 64);
const count = (v: unknown): v is number => typeof v === "number" && Number.isInteger(v) && v >= 0 && v <= 100000;
const services: readonly string[] = ["ssh", "panel"];
const installStates: readonly string[] = ["", "running", "installed", "failed", "interrupted"];

export function parseSecurity(v: unknown): SecurityReport | undefined {
  if (!object(v) || !object(v.firewall) || !object(v.blocking) || !object(v.install) || !Array.isArray(v.blocked) || v.blocked.length > 500) return undefined;
  const f = v.firewall, b = v.blocking, i = v.install;
  if (typeof f.installed !== "boolean" || typeof f.running !== "boolean" || (f.zone !== undefined && !text(f.zone)) || !texts(f.services, 128) || !texts(f.ports, 128) || !Array.isArray(f.zones) || f.zones.length > 64) return undefined;
  const zones: FirewallZone[] = [];
  for (const z of f.zones) {
    if (!object(z) || !text(z.name) || z.name.length > 64 || typeof z.default !== "boolean" || !texts(z.services, 128) || !texts(z.ports, 128)) return undefined;
    zones.push({ name: z.name, default: z.default, services: [...z.services], ports: [...z.ports] });
  }
  if (typeof b.installed !== "boolean" || typeof b.running !== "boolean" || typeof b.on !== "boolean" || !texts(b.jails, 8) || !texts(b.services, 8) ||
    !b.services.every((s) => services.includes(s)) || !count(b.max_retry) || !count(b.find_time_minutes) || !count(b.ban_time_minutes)) return undefined;
  if (!installStates.includes(i.state as string) || (i.started_at !== undefined && !time(i.started_at)) || (i.ended_at !== undefined && !time(i.ended_at)) || (i.detail !== undefined && !text(i.detail))) return undefined;
  if (!texts(v.never_block, 64) || !texts(v.server_addresses, 256) || !texts(v.opens, 64) || !Array.isArray(v.ssh_ports) || !v.ssh_ports.every((p) => count(p) && p >= 1 && p <= 65535)) return undefined;
  if (!text(v.your_address) || typeof v.your_address_safe !== "boolean") return undefined;
  if (typeof v.blocked_total !== "number" || !Number.isSafeInteger(v.blocked_total) || v.blocked_total < v.blocked.length) return undefined;
  const blocked: BlockedAddress[] = [];
  for (const row of v.blocked) {
    if (!object(row) || !text(row.address) || !services.includes(row.service as string) || !text(row.jail) || !time(row.since) || !time(row.until)) return undefined;
    blocked.push({ address: row.address, service: row.service as BlockedService, jail: row.jail, since: row.since, until: row.until });
  }
  return {
    firewall: { installed: f.installed, running: f.running, services: [...f.services], ports: [...f.ports], zones, ...(f.zone ? { zone: f.zone as string } : {}) },
    blocking: { installed: b.installed, running: b.running, on: b.on, jails: [...b.jails], services: [...b.services] as BlockedService[], max_retry: b.max_retry, find_time_minutes: b.find_time_minutes, ban_time_minutes: b.ban_time_minutes },
    blocked, blocked_total: v.blocked_total, never_block: [...v.never_block], server_addresses: [...v.server_addresses], ssh_ports: [...v.ssh_ports as number[]], opens: [...v.opens],
    install: { state: i.state as InstallState, ...(i.started_at ? { started_at: i.started_at as string } : {}), ...(i.ended_at ? { ended_at: i.ended_at as string } : {}), ...(i.detail ? { detail: i.detail as string } : {}) },
    your_address: v.your_address, your_address_safe: v.your_address_safe,
  };
}

// What Technical details holds: the jails and the zone, as fail2ban and
// firewalld name them.
export function technicalDetails(r: SecurityReport): string {
  const lines = [
    `firewalld: ${r.firewall.installed ? (r.firewall.running ? `running, zones in use ${r.firewall.zones.map((z) => z.default ? `${z.name} (default)` : z.name).join(", ") || r.firewall.zone || "?"}` : "installed, not running") : "not installed"}`,
    `fail2ban: ${r.blocking.installed ? (r.blocking.running ? "running" : "installed, not running") : "not installed"}; jails ${r.blocking.jails.join(", ") || "none"}`,
    `ssh ports: ${r.ssh_ports.join(", ") || "unknown"}`,
    "files: /etc/fail2ban/jail.d/sifruno-signins.local, /etc/fail2ban/filter.d/sifruno-panel.conf",
  ];
  return lines.join("\n");
}

// ---- Errors ---------------------------------------------------------------------

export type Operation = "read" | "install" | "blocking" | "unblock" | "neverBlock" | "firewall";
export const whatFailed: Record<Operation, string> = {
  read: "The firewall settings could not be loaded.",
  install: "fail2ban and firewalld were not installed.",
  blocking: "Sign-in blocking was not changed.",
  unblock: "The address was not unblocked.",
  neverBlock: "The never-block list was not saved.",
  firewall: "The firewall was not turned on.",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details".
export class SecurityApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly code: string;
  constructor(status: number, what: string, why: string, next: string, technical: string, code = "") {
    super(what);
    this.name = "SecurityApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.code = code;
  }
}

function serverText(v: unknown, limit: number): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

function explain(status: number, detail: string): { why: string; next: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "Only an admin of this server can do this.", next: "Reload the page, sign in as an admin if asked, and try again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    default: return detail ? { why: detail, next: "" } : { why: `The server answered with an error (HTTP ${status}).`, next: "Reload the page to see how things are, then try again." };
  }
}

// ---- Requests ---------------------------------------------------------------------

export const readTimeoutMs = 40000;
// The Panel helper gives a change two minutes.
export const changeTimeoutMs = 4 * 60 * 1000;

async function request(operation: Operation, url: string, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<SecurityReport> {
  const sent = operation !== "read";
  const method = sent ? "POST" : "GET";
  const where = `${method} ${url}`;
  const limit = sent ? changeTimeoutMs : readTimeoutMs;
  if (sent && !options.csrf) throw new SecurityApiError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, limit);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const next = sent ? "Reload the page to see whether the change was made." : "Check that Sifruno is running and this computer is online, then try again.";
      const seconds = Math.round(limit / 1000);
      if (timedOut) throw new SecurityApiError(0, whatFailed[operation], `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new SecurityApiError(0, whatFailed[operation], cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
      const technical = serverText(first.message, 4000);
      const { why, next } = explain(response.status, serverText(problem.detail, 900));
      throw new SecurityApiError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${technical ? `; ${technical}` : ""}`, text(problem.error) ? problem.error : "");
    }
    const report = parseSecurity(value);
    if (!report) {
      throw new SecurityApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the security contract`);
    }
    return report;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

export const getSecurity = (options: { signal?: AbortSignal } = {}) => request("read", securityURL, options);
export const installSecurity = (csrf: string) => request("install", `${securityURL}/install`, { body: {}, csrf });
export const setSigninBlocking = (on: boolean, csrf: string) => request("blocking", `${securityURL}/signin-blocking`, { body: { on }, csrf });
export const unblockAddress = (address: string, service: BlockedService, csrf: string) => request("unblock", `${securityURL}/unblock`, { body: { address, service }, csrf });
export const setNeverBlock = (addresses: string[], csrf: string) => request("neverBlock", `${securityURL}/never-block`, { body: { addresses }, csrf });
export const startFirewall = (csrf: string) => request("firewall", `${securityURL}/firewall/start`, { body: {}, csrf });
