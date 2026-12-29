// Settings, Panel address (GET /api/v1/settings/panel-address): how people
// reach this panel, the certificate it serves there, and how to change the
// names. Only an admin's own session reaches the route; a customer, an
// admin viewing as a customer and an API token are refused. The shape check
// is the server's (internal/api, panel_address.go); the timings are the
// server's too (internal/acme: the renewal check 2 minutes after start,
// then every 12 hours, renews from 30 days before a certificate ends, a
// failed request waits 6 hours, or a week when the certificate could not be
// saved, and one not made at start as too soon is made once an hour has
// passed since the earlier try; internal/panelcert: a self-signed certificate is replaced when the
// panel starts with 30 days or less left). Pure pieces and the one request;
// no React, no imports, so node --test reads it as it is.

export const panelAddressURL = "/api/v1/settings/panel-address";
export const readRoute = "GET /api/v1/settings/panel-address";

export type Serves = "lets_encrypt" | "operator" | "self_signed";
export type WhyNot = "no_public_name" | "no_contact_email" | "no_website_certificates";

export interface ListenerCertificate { kind: "operator" | "self_signed"; not_after: string; renew_from?: string; fingerprint_sha256: string }
export interface CertificateFailure { at: string; reason: string }
export interface LetsEncrypt {
  // other_names: the one the panel has was saved before the installer
  // renamed it and does not name its first name (internal/panelcert,
  // Status.ForFirstName), so the self-signed one answers there.
  state: "in_place" | "pending" | "expired" | "other_names";
  names: string[];
  covered: string[];
  not_after?: string;
  renew_from?: string;
  fingerprint_sha256?: string;
  last_failure: CertificateFailure | null;
}
export interface PanelHTTPS {
  listen: string;
  names: string[];
  addresses: string[];
  serves: Serves;
  certificate: ListenerCertificate;
  why_not_lets_encrypt?: WhyNot;
  lets_encrypt: LetsEncrypt | null;
}
export interface PanelAddress {
  loopback: string;
  release: string;
  https: PanelHTTPS | null;
  // From the HTTP Date header, not the JSON body.
  observedAt?: Date;
}

// ---- Reading the server's answer ------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const keysWithin = (v: ObjectValue, allowed: readonly string[]) => Object.keys(v).every((key) => allowed.includes(key) || (key === "$schema" && typeof v[key] === "string"));
const has = (v: ObjectValue, key: string) => Object.prototype.hasOwnProperty.call(v, key);
// A host name or an IP address, as --panel-host takes them.
const nameShape = /^[A-Za-z0-9:][A-Za-z0-9.:-]{0,252}$/;
const host = String.raw`(\[[0-9A-Fa-f:.]{2,45}\]|[A-Za-z0-9.-]{1,253})`;
const addressShape = new RegExp(`^https://${host}(:[0-9]{1,5})?$`);
const loopbackShape = new RegExp(`^http://${host}:[0-9]{1,5}$`);
const listenShape = /^[A-Za-z0-9.:[\]-]{1,100}$/;
const releaseShape = /^v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}$/;
const fingerprintShape = /^([0-9A-F]{2}:){31}[0-9A-F]{2}$/;
const reasonShape = /^[a-z_]{1,40}$/;
const timeShape = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?(Z|[+-]\d{2}:\d{2})$/;
const timestamp = (v: unknown): v is string => typeof v === "string" && timeShape.test(v) && !Number.isNaN(Date.parse(v));
const names = (v: unknown, min: number, max: number): v is string[] => Array.isArray(v) && v.length >= min && v.length <= max && v.every((n) => typeof n === "string" && nameShape.test(n));
const whyNotCodes: readonly WhyNot[] = ["no_public_name", "no_contact_email", "no_website_certificates"];

function parseFailure(v: unknown): CertificateFailure | null | undefined {
  if (v === null) return null;
  if (!object(v) || !keysWithin(v, ["at", "reason"]) || !timestamp(v.at) || typeof v.reason !== "string" || !reasonShape.test(v.reason)) return undefined;
  return { at: v.at, reason: v.reason };
}

function parseLetsEncrypt(v: unknown): LetsEncrypt | null | undefined {
  if (v === null) return null;
  if (!object(v) || !keysWithin(v, ["state", "names", "covered", "not_after", "renew_from", "fingerprint_sha256", "last_failure"])) return undefined;
  if (v.state !== "in_place" && v.state !== "pending" && v.state !== "expired" && v.state !== "other_names") return undefined;
  if (!names(v.names, 1, 50) || !names(v.covered, 0, 100) || !has(v, "last_failure")) return undefined;
  const failure = parseFailure(v.last_failure);
  if (failure === undefined) return undefined;
  const out: LetsEncrypt = { state: v.state, names: [...v.names], covered: [...v.covered], last_failure: failure };
  if (v.state === "pending") {
    // None yet: nothing about a certificate.
    if (has(v, "not_after") || has(v, "renew_from") || has(v, "fingerprint_sha256")) return undefined;
    return out;
  }
  if (!timestamp(v.not_after) || typeof v.fingerprint_sha256 !== "string" || !fingerprintShape.test(v.fingerprint_sha256)) return undefined;
  if (v.state === "other_names") {
    // Not renewed: the panel asks for one for its names now.
    if (has(v, "renew_from")) return undefined;
    return { ...out, not_after: v.not_after, fingerprint_sha256: v.fingerprint_sha256 };
  }
  if (!timestamp(v.renew_from)) return undefined;
  return { ...out, not_after: v.not_after, renew_from: v.renew_from, fingerprint_sha256: v.fingerprint_sha256 };
}

function parseCertificate(v: unknown): ListenerCertificate | undefined {
  if (!object(v) || !keysWithin(v, ["kind", "not_after", "renew_from", "fingerprint_sha256"])) return undefined;
  if ((v.kind !== "operator" && v.kind !== "self_signed") || !timestamp(v.not_after) || typeof v.fingerprint_sha256 !== "string" || !fingerprintShape.test(v.fingerprint_sha256)) return undefined;
  const out: ListenerCertificate = { kind: v.kind, not_after: v.not_after, fingerprint_sha256: v.fingerprint_sha256 };
  if (has(v, "renew_from")) {
    // The panel replaces only its own self-signed certificate.
    if (v.kind !== "self_signed" || !timestamp(v.renew_from)) return undefined;
    out.renew_from = v.renew_from;
  }
  return out;
}

function parseHTTPS(v: unknown): PanelHTTPS | null | undefined {
  if (v === null) return null;
  if (!object(v) || !keysWithin(v, ["listen", "names", "addresses", "serves", "certificate", "why_not_lets_encrypt", "lets_encrypt"])) return undefined;
  if (typeof v.listen !== "string" || !listenShape.test(v.listen) || !names(v.names, 1, 50)) return undefined;
  if (!Array.isArray(v.addresses) || v.addresses.length !== v.names.length || !v.addresses.every((a) => typeof a === "string" && addressShape.test(a))) return undefined;
  if (v.serves !== "lets_encrypt" && v.serves !== "operator" && v.serves !== "self_signed") return undefined;
  const certificate = parseCertificate(v.certificate);
  const le = has(v, "lets_encrypt") ? parseLetsEncrypt(v.lets_encrypt) : undefined;
  if (!certificate || le === undefined) return undefined;
  let why: WhyNot | undefined;
  if (has(v, "why_not_lets_encrypt")) {
    if (!whyNotCodes.includes(v.why_not_lets_encrypt as WhyNot)) return undefined;
    why = v.why_not_lets_encrypt as WhyNot;
  }
  // What the panel serves follows from its certificates: Let's Encrypt's
  // only while it is in place, the admin's file only when it has one (and
  // then it asks Let's Encrypt for none), the self-signed one otherwise.
  const serves = le?.state === "in_place" ? "lets_encrypt" : certificate.kind;
  if (v.serves !== serves) return undefined;
  if (certificate.kind === "operator" && (le || why)) return undefined;
  if (why && le) return undefined;
  const out: PanelHTTPS = { listen: v.listen, names: [...v.names], addresses: [...(v.addresses as string[])], serves, certificate, lets_encrypt: le };
  if (why) out.why_not_lets_encrypt = why;
  return out;
}

export function parsePanelAddress(v: unknown): PanelAddress | undefined {
  if (!object(v) || !keysWithin(v, ["loopback", "release", "https"]) || !has(v, "https")) return undefined;
  if (typeof v.loopback !== "string" || !loopbackShape.test(v.loopback)) return undefined;
  if (typeof v.release !== "string" || (v.release !== "" && !releaseShape.test(v.release))) return undefined;
  const https = parseHTTPS(v.https);
  if (https === undefined) return undefined;
  return { loopback: v.loopback, release: v.release, https };
}

// ---- Words ----------------------------------------------------------------------

// "a", "a and b", "a, b and c".
function and(list: readonly string[]): string {
  if (list.length <= 1) return list.join("");
  return `${list.slice(0, -1).join(", ")} and ${list[list.length - 1]}`;
}
const ipShape = /^(\d{1,3}(\.\d{1,3}){3}|[0-9A-Fa-f]*:[0-9A-Fa-f:.]*)$/;
const isIP = (name: string) => ipShape.test(name);

// Where to read what the panel did about its certificate.
export const certificateLog = "journalctl -u sifruno | grep -e 'Panel certificate:' -e '(account panel)'";
export const restartPanel = "sudo systemctl restart sifruno";

// Where the panel answers: at its https:// addresses, or on this server
// only, with the SSH tunnel that opens it from another computer.
export type ReachView =
  | { kind: "https"; addresses: string[]; loopback: string }
  | { kind: "loopback"; loopback: string; tunnel: string };

export function reachView(report: PanelAddress): ReachView {
  if (report.https) return { kind: "https", addresses: [...report.https.addresses], loopback: report.loopback };
  const where = report.loopback.slice("http://".length);
  const colon = where.lastIndexOf(":");
  const hostPart = where.slice(0, colon);
  const port = where.slice(colon + 1);
  // Any account that may sign in to the server over SSH can forward a
  // port; the installer's sshd policy may allow a wheel user and not root.
  return { kind: "loopback", loopback: report.loopback, tunnel: `ssh -L ${port}:${hostPart}:${port} YOUR-USER@SERVER` };
}

export interface Words { why: string; next: string }

// Why Let's Encrypt gave the panel no certificate (internal/acme, Reason),
// and what fixes it; the same reasons as the panel's log line. at is when
// the panel started, for too_soon: then it asked for nothing.
export function failureWords(reason: string, name: string, at?: string): Words {
  switch (reason) {
    case "contact": return { why: "Let's Encrypt refused the contact email address the panel was installed with (--acme-email). It refuses addresses at domains that receive no mail, such as example.com.", next: "Run the installer again with --acme-email set to an address at a domain you own." };
    case "rate_limited": return { why: `Let's Encrypt has had too many requests for ${name} or from this server.`, next: "Wait: if this lasts more than a day, read https://letsencrypt.org/docs/rate-limits/." };
    case "rejected_name": return { why: `Let's Encrypt does not issue certificates for ${name}: the name is reserved or on its list of names it refuses.`, next: "Give the panel a name in a domain you have registered: run the installer again with --panel-host set to it." };
    case "caa": return { why: `The DNS of ${name} has a CAA record that does not allow Let's Encrypt.`, next: "At your DNS provider, add a CAA record for letsencrypt.org or remove the CAA records." };
    case "dns": return { why: `Let's Encrypt could not find ${name} in DNS.`, next: `Add an A record for ${name} with this server's IP address at your DNS provider.` };
    case "connection": return { why: `Let's Encrypt could not check ${name} over http on port 80 of this server.`, next: "Point the name's DNS at this server and open TCP port 80 to the internet." };
    case "elsewhere": return { why: `Let's Encrypt reached ${name}, but another server answered there.`, next: `Point every A and AAAA record of ${name} at this server.` };
    case "no_answer": return { why: "Let's Encrypt did not answer the panel.", next: "Check that this server reaches acme-v02.api.letsencrypt.org on port 443." };
    case "refused": return { why: `Let's Encrypt refused to issue a certificate for ${name}, for a reason of its own.`, next: "Read its reason in the panel's log on the server. If the same reason comes back, check https://letsencrypt.status.io/." };
    case "install": return { why: `Let's Encrypt issued a certificate for ${name}, but the panel could not save it in its state folder.`, next: "Check that the folder belongs to the panel's user and the disk has room." };
    case "too_soon": return {
      why: `When the panel started${at ? `, at ${at}` : ""}, it did not ask Let's Encrypt for ${name}: it had asked less than an hour before (or less than a week before, after a certificate it could not save), and it does not ask again that soon. How that earlier try went is in the panel's log, not on this page.`,
      next: `On the server, run ${certificateLog}: its latest lines say whether the panel got a certificate since and, if not, why.`,
    };
    default: return { why: `The panel could not get a certificate for ${name}.`, next: "Read the reason in the panel's log on the server, on the line before the one that starts \"Panel certificate:\"." };
  }
}

// When the panel asks Let's Encrypt again after a try that got no
// certificate (internal/acme: retryEvery, and installRetryEvery after one
// whose certificate could not be saved; the renewal check then comes at
// that time). For too_soon the try is the earlier one, which the page
// does not know, and the check comes an hour after it (refreshEvery).
export function asksAgain(reason: string): string {
  switch (reason) {
    case "install": return "The panel asks again a week after that try.";
    case "too_soon": return "The panel asks again an hour after that earlier try, or a week after it if it could not save the certificate it got then.";
    default: return "The panel asks again 6 hours after that try.";
  }
}
// The same, for tries the page knows nothing of: the renewal check's are
// in the log only.
export const retryRule = "After a try that gets no certificate, the panel asks again 6 hours later, or a week later when it could not save the certificate it got.";

// Why the panel asks Let's Encrypt for no certificate of its own.
export function whyNotWords(code: WhyNot): Words {
  switch (code) {
    case "no_public_name": return { why: "None of the panel's names is a public domain name. Sifruno asks Let's Encrypt only for host names in public DNS, so an IP address or a name such as panel.test keeps the self-signed certificate.", next: "Point a domain name you own at this server, then run the installer again with that name in --panel-host, as shown below." };
    case "no_contact_email": return { why: "The panel was installed without a contact address for Let's Encrypt (--acme-email), which it needs before it asks for a certificate.", next: "Run the installer again with --acme-email set to an address you read, as shown below." };
    case "no_website_certificates": return { why: "Let's Encrypt checks each name on port 80, which the account service answers, and the panel was started without the account service (--accounts-socket), so certificates are off for websites too.", next: "Run the installer again, as shown below: the panel it sets up runs with the account service and --acme-email." };
  }
}

export interface Problem { what: string; why: string; next: string; technical?: string }
export type Tone = "success" | "warning" | "danger";
export type CertificateProblem = Problem & { tone: Exclude<Tone, "success"> };
export interface CertificateView {
  kind: Serves;
  // The most pressing of the certificate's own and its problems'.
  tone: Tone;
  title: string;
  status: string;
  lines: string[];
  // What needs the admin, ended before ending; empty when nothing does.
  problems: CertificateProblem[];
  whyNot?: Words & { title: string };
}

const dayMs = 24 * 60 * 60 * 1000;
const isoDay = (iso: string) => iso.slice(0, 10);
const isoTime = (iso: string) => iso;

const rank: Record<Tone, number> = { success: 0, warning: 1, danger: 2 };

// view with its problems, the ended ones first, and the tone of the most
// pressing.
function withProblems(view: Omit<CertificateView, "problems">, problems: (CertificateProblem | undefined)[]): CertificateView {
  const list = problems.filter((p): p is CertificateProblem => p !== undefined).sort((a, b) => rank[b.tone] - rank[a.tone]);
  const tone = list.reduce<Tone>((t, p) => (rank[p.tone] > rank[t] ? p.tone : t), view.tone);
  return { ...view, tone, problems: list };
}

// The self-signed certificate's dates, and a problem once it is due. at
// are the names it is shown at, when Let's Encrypt's answers the others.
function selfSignedEnds(c: ListenerCertificate, now: Date, day: (iso: string) => string): string {
  // Once it has ended, its problem says what to do.
  if (now.getTime() >= Date.parse(c.not_after)) return `ended on ${day(c.not_after)}.`;
  const renew = c.renew_from ? `; the panel makes a new one when it starts on or after ${day(c.renew_from)}` : "";
  return `ends on ${day(c.not_after)}${renew}.`;
}
function selfSignedDue(c: ListenerCertificate, now: Date, day: (iso: string) => string, at?: string[]): CertificateProblem | undefined {
  const where = at?.length ? ` It is what the panel shows at ${and(at)}.` : "";
  if (now.getTime() >= Date.parse(c.not_after)) {
    return { tone: "danger", what: "The panel's self-signed certificate has ended", why: `It ended on ${day(c.not_after)}, and the panel makes a new one only when it starts.${where}`, next: `On the server, run ${restartPanel}.` };
  }
  if (c.renew_from && now.getTime() >= Date.parse(c.renew_from)) {
    return { tone: "warning", what: "The panel's self-signed certificate ends soon", why: `It ends on ${day(c.not_after)}, and the panel makes a new one only when it starts.${where}`, next: `On the server, run ${restartPanel} before then. Browsers then show a new fingerprint.` };
  }
  return undefined;
}

const startTechnical = (f: CertificateFailure) => `Let's Encrypt request at start: ${f.reason}, ${f.at}`;

// The request the panel made at start and what it got, as a problem of
// its own. keeps says what the panel serves meanwhile.
function failureProblem(le: LetsEncrypt, what: string, datetime: (iso: string) => string, keeps = ""): CertificateProblem | undefined {
  const f = le.last_failure;
  if (!f) return undefined;
  if (f.reason === "too_soon") {
    // It asked nothing then: what happened is in the log.
    const w = failureWords(f.reason, le.names[0], datetime(f.at));
    return { tone: "warning", what, why: `${w.why}${keeps}`, next: `${w.next} ${asksAgain(f.reason)}`, technical: startTechnical(f) };
  }
  const w = failureWords(f.reason, le.names[0]);
  return {
    tone: "warning",
    what,
    why: `${w.why} This was the panel's request at ${datetime(f.at)}, after it started.${keeps}`,
    next: `${w.next} ${asksAgain(f.reason)} On the server, ${certificateLog} shows each try since.`,
    technical: startTechnical(f),
  };
}

// A certificate that was not renewed in time (late or ended) and the
// request at start: one problem when that request was too soon, which
// says only that the log has the tries; otherwise each its own, since
// Let's Encrypt's reason has a fix of its own.
function lapsed(le: LetsEncrypt, lapse: CertificateProblem, failedWhat: string, datetime: (iso: string) => string, keeps = ""): (CertificateProblem | undefined)[] {
  const f = le.last_failure;
  if (f?.reason === "too_soon") {
    return [{ ...lapse, why: `${lapse.why} ${failureWords(f.reason, le.names[0], datetime(f.at)).why}`, technical: startTechnical(f) }];
  }
  return [failureProblem(le, failedWhat, datetime, keeps), lapse];
}

// The certificate the panel serves at its names, in words: which one, what
// browsers make of it, when it ends and when it is renewed, and what needs
// the admin. Undefined without an HTTPS listener.
export function certificateView(report: PanelAddress, browserTime: Date, day: (iso: string) => string = isoDay, datetime: (iso: string) => string = isoTime): CertificateView | undefined {
  const h = report.https;
  if (!h) return undefined;
  // Judge renewal and expiry at the same snapshot as the server's certificate state.
  const now = report.observedAt ?? browserTime;
  const c = h.certificate;
  const le = h.lets_encrypt;
  const compare = "compare its fingerprint, under Technical details, with the one your browser shows before you continue.";
  const asks = `The panel asks within a few minutes of starting, unless it asked shortly before. ${retryRule}`;
  const selfSignedLine = `The self-signed certificate ${selfSignedEnds(c, now, day)}`;

  if (le && le.state === "in_place" && le.not_after && le.renew_from) {
    const lines = [
      `Browsers trust it. It covers ${and(le.covered)}.`,
      `It ends on ${day(le.not_after)}. The panel renews it by itself from ${day(le.renew_from)}, 30 days before it ends.`,
    ];
    const missing = le.names.filter((n) => !le.covered.includes(n));
    if (missing.length === 1) lines.push(`${missing[0]} is not on it yet: the panel adds it once the name points at this server.`);
    if (missing.length > 1) lines.push(`${and(missing)} are not on it yet: the panel adds them once the names point at this server.`);
    const others = h.names.filter((n) => !le.names.includes(n));
    if (others.length > 0) {
      const which = others.every(isIP) ? "host names, so an IP address keeps" : "host names in public DNS, so an IP address or a name such as panel.test keeps";
      lines.push(`At ${and(others)} the panel shows its self-signed certificate, which browsers warn about: Sifruno asks Let's Encrypt only for ${which} the self-signed certificate.`);
    }
    // Where the self-signed one still answers, and so when it matters.
    const selfShown = [...missing, ...others];
    if (selfShown.length > 0) lines.push(selfSignedLine);
    const view = { kind: "lets_encrypt" as const, tone: "success" as const, title: "Let's Encrypt certificate", status: "In place", lines };
    const keeps = ` The panel keeps serving the one it has, until ${day(le.not_after)}.`;
    const failedWhat = "Let's Encrypt gave the panel no new certificate";
    const due = selfShown.length > 0 ? selfSignedDue(c, now, day, selfShown) : undefined;
    if (now.getTime() > Date.parse(le.renew_from) + dayMs) {
      const late: CertificateProblem = {
        tone: "warning",
        what: "The panel's certificate was not renewed on time",
        why: `The panel should have renewed it from ${day(le.renew_from)}, and it still serves the one that ends on ${day(le.not_after)}.`,
        next: `On the server, ${certificateLog} shows each try and why it failed. Fix what the latest one names before ${day(le.not_after)}, when browsers start to warn. ${retryRule}`,
      };
      return withProblems(view, [...lapsed(le, late, failedWhat, datetime, keeps), due]);
    }
    return withProblems(view, [failureProblem(le, failedWhat, datetime, keeps), due]);
  }

  if (le && le.state === "expired" && le.not_after) {
    const view = {
      kind: "self_signed" as const, tone: "danger" as const, title: "Self-signed certificate, since Let's Encrypt's ended", status: "Let's Encrypt's has ended",
      lines: [`Browsers warn about it: ${compare}`, selfSignedLine],
    };
    const ended: CertificateProblem = {
      tone: "danger",
      what: "The panel's Let's Encrypt certificate has ended",
      why: `It ended on ${day(le.not_after)} without being renewed, so browsers get the panel's self-signed certificate and warn.`,
      next: `On the server, ${certificateLog} shows each try and why it failed. Fix what the latest one names. ${retryRule}`,
    };
    return withProblems(view, [...lapsed(le, ended, "Let's Encrypt gave the panel no new certificate", datetime), selfSignedDue(c, now, day)]);
  }

  if (le && le.state === "other_names" && le.not_after) {
    // Saved before the installer renamed the panel: served only at a name
    // it still covers, while it is valid, and not renewed.
    const still = now.getTime() < Date.parse(le.not_after) ? le.names.filter((n) => le.covered.includes(n)) : [];
    const was = le.covered.length > 0 ? `is for ${and(le.covered)}, from before its names changed` : "is from before its names changed";
    const view = {
      kind: "self_signed" as const, tone: "warning" as const, title: "Self-signed certificate, until Let's Encrypt's arrives", status: "Waiting for Let's Encrypt",
      lines: [
        `The panel has asked Let's Encrypt for a certificate for ${and(le.names)}, and has none for ${le.names.length === 1 ? "it" : le.names[0]} yet. Until then browsers warn about the self-signed certificate it shows there: ${compare}`,
        still.length > 0
          ? `The Let's Encrypt certificate it has ${was}. It still shows that one at ${and(still)}, until ${day(le.not_after)}, and does not renew it.`
          : `The Let's Encrypt certificate it has ${was}, so the panel does not show it at its names now or renew it.`,
        asks,
        selfSignedLine,
      ],
    };
    return withProblems(view, [failureProblem(le, "Let's Encrypt gave the panel no certificate", datetime), selfSignedDue(c, now, day)]);
  }

  if (le) {
    // Asked for, none yet: the self-signed one answers meanwhile.
    const view = {
      kind: "self_signed" as const, tone: "warning" as const, title: "Self-signed certificate, until Let's Encrypt's arrives", status: "Waiting for Let's Encrypt",
      lines: [
        `The panel has asked Let's Encrypt for a certificate for ${and(le.names)}, and has none yet. Until then browsers warn about the self-signed certificate it shows: ${compare}`,
        asks,
        selfSignedLine,
      ],
    };
    return withProblems(view, [failureProblem(le, "Let's Encrypt gave the panel no certificate", datetime), selfSignedDue(c, now, day)]);
  }

  if (c.kind === "operator") {
    const view = {
      kind: "operator" as const, tone: "success" as const, title: "Your own certificate", status: "In place",
      lines: [
        "The panel shows the certificate file it was started with (--tls-cert and --tls-key).",
        `It ends on ${day(c.not_after)}. Sifruno does not renew it: put a renewed certificate in the same files before then, and restart the panel.`,
      ],
    };
    const ends = Date.parse(c.not_after);
    const replace = `Put a renewed certificate and its key in the files the panel was started with (--tls-cert and --tls-key), then run ${restartPanel} on the server.`;
    if (now.getTime() >= ends) {
      return withProblems({ ...view, status: "Ended" }, [{ tone: "danger", what: "The panel's certificate has ended", why: `It ended on ${day(c.not_after)}, so browsers refuse it or warn before they open the panel.`, next: replace }]);
    }
    if (ends - now.getTime() <= 30 * dayMs) {
      return withProblems({ ...view, status: "Ends soon" }, [{ tone: "warning", what: "The panel's certificate ends soon", why: `It ends on ${day(c.not_after)}, and Sifruno does not renew a certificate file it was given.`, next: replace }]);
    }
    return withProblems(view, []);
  }

  const view: Omit<CertificateView, "problems"> = {
    kind: "self_signed", tone: "warning", title: "Self-signed certificate", status: "Browsers warn",
    lines: [`Browsers warn about it: ${compare}`, `It ${selfSignedEnds(c, now, day)}`],
  };
  if (h.why_not_lets_encrypt) view.whyNot = { title: "Why not Let's Encrypt", ...whyNotWords(h.why_not_lets_encrypt) };
  return withProblems(view, [selfSignedDue(c, now, day)]);
}

// How to change the names or the certificate: the installer again, with
// its real options. The page changes nothing itself.
export interface ChangeView { intro: string; commands: string[]; notes: string[] }

export const installerPort = "8443";

export function changeView(report: PanelAddress): ChangeView {
  const h = report.https;
  const hosts = h ? h.names.join(",") : "PANEL-NAME";
  const options = `--panel-host ${hosts} --acme-email YOUR-ADDRESS`;
  const set = "The panel's names and its certificate are set when Sifruno is installed, and this page cannot change them.";
  const release = report.release;
  const intro = release
    ? `${set} To change them, run the installer of this release (${release}) again as root on the server, over SSH, with the names you want after --panel-host, separated by commas:`
    : `${set} To change them, run install.sh again as root on the server, over SSH, in the folder of the Sifruno build you installed, with the names you want after --panel-host, separated by commas:`;
  // As docs/installation.md gives it: under sudo the installer's sign-in
  // check needs SSH_CONNECTION, which RHEL's sudo does not keep.
  const sudo = "sudo --preserve-env=SSH_CONNECTION";
  const commands = release
    ? ["curl -fsSL -o get.sh https://get.hostlelo.com", `${sudo} bash get.sh --version ${release} -- ${options}`]
    : [`${sudo} ./install.sh ${options}`];
  const notes: string[] = [];
  if (!h) notes.push(`Put the panel's names in place of PANEL-NAME: a domain name that points at this server, such as panel.example.com, and its IP address too if you want to reach the panel by that. The panel then answers over HTTPS on port ${installerPort} as well.`);
  notes.push("Put an email address you read, at a domain you own, in place of YOUR-ADDRESS: Let's Encrypt refuses addresses at example.com and other names kept for examples. With it the panel asks Let's Encrypt for certificates, for itself and for websites.");
  notes.push("Give every other option you installed with again too: a run without one installs as if it had never been given. sudo cat /etc/sifruno/install-options shows the options the last run recorded.");
  notes.push(`The command keeps the SSH connection's details under sudo (--preserve-env=SSH_CONNECTION) for the installer's check that you can still sign in. ${release ? "Add --dry-run after -- to see what the installer would do first." : "Add --dry-run to see what the installer would do first."}`);
  notes.push("The panel restarts, so it may not answer for a minute or two; websites keep running.");
  if (h) {
    const port = h.listen.slice(h.listen.lastIndexOf(":") + 1);
    if (port !== installerPort) notes.push(`The installer's panel answers over HTTPS on port ${installerPort}; this one was started on ${h.listen}.`);
  }
  // Where the admin put --tls-cert is not known: the installer's service
  // file, which a run rewrites, or a drop-in of theirs, which it keeps.
  if (h?.certificate.kind === "operator") notes.push(`The installer does not take a certificate file, and a run rewrites the panel's service file. If the panel was started with --tls-cert and --tls-key from that file, it starts without them after the run and shows Let's Encrypt's certificate or its self-signed one: to keep your own, add them again the way you did before, then run ${restartPanel}. If they come from a file of your own that sets the panel's command line, such as a systemd drop-in, that file still applies after the run: put the new names in its --panel-host too.`);
  return { intro, commands, notes };
}

// The addresses and certificates by fingerprint, for Technical details.
export function technicalDetails(report: PanelAddress): string {
  const h = report.https;
  if (!h) return `On this server: ${report.loopback}\nNo HTTPS listener (--https-listen is not set)`;
  const lines = [`HTTPS listener: ${h.listen}`, `On this server: ${report.loopback}`];
  const le = h.lets_encrypt;
  if (le?.fingerprint_sha256 && le.not_after) {
    const label = le.state === "other_names" ? `Let's Encrypt certificate for ${le.covered.join(", ") || "other names"}` : "Let's Encrypt certificate";
    lines.push(`${label}: SHA-256 ${le.fingerprint_sha256}, ends ${le.not_after}`);
  }
  if (le?.last_failure) lines.push(`Let's Encrypt request at start: ${le.last_failure.reason}, ${le.last_failure.at}`);
  const label = h.certificate.kind === "operator" ? "Your certificate file" : "Self-signed certificate";
  lines.push(`${label}: SHA-256 ${h.certificate.fingerprint_sha256}, ends ${h.certificate.not_after}`);
  return lines.join("\n");
}

// ---- Errors -------------------------------------------------------------------

export const whatFailed = "The panel's address could not be loaded";

// message is what happened; why and next are shown under it; technical
// goes under "Technical details".
export class PanelAddressError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  constructor(status: number, why: string, next: string, technical: string) {
    super(whatFailed);
    this.name = "PanelAddressError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
  }
}

// The panel's own words for an error answer, why and next agreeing; the
// server's text goes under Technical details.
export function explain(status: number, code: string): Words {
  const restart = `On the server, run ${restartPanel}. If it keeps happening, read the Sifruno service log: journalctl -u sifruno.`;
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again." };
    case 403:
      if (code === "customer_not_allowed" || code === "token_not_allowed") return { why: "Only an admin of this server can see how the panel is reached.", next: "Sign in as an admin." };
      if (code === "origin_not_allowed") return { why: "The server refused the request because this page was opened at an address the panel does not take requests from.", next: "Open the panel at the address you use for it, sign in, and try again." };
      return { why: "The server refused the request for this browser session.", next: "Reload the page, sign in if asked, and try again." };
    case 503:
      if (code === "operator_unavailable") return { why: "The panel's sign-in service is not available, so the server could not check who is asking.", next: restart };
      return { why: "The panel was started without the details of how it is reached, so the server cannot show them.", next: restart };
    default: return { why: `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

function serverText(v: unknown, limit: number): string {
  return typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// ---- The request -------------------------------------------------------------------

export const timeoutMs = 20000;

export async function getPanelAddress(options: { signal?: AbortSignal } = {}): Promise<PanelAddress> {
  const where = `GET ${panelAddressURL}`;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(panelAddressURL, { method: "GET", credentials: "same-origin", cache: "no-store", signal: controller.signal, headers: { Accept: "application/json" } });
    } catch {
      const seconds = Math.round(timeoutMs / 1000);
      const next = "Check that Sifruno is running and this computer is online, then try again.";
      if (timedOut) throw new PanelAddressError(0, `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new PanelAddressError(0, cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const code = typeof problem.error === "string" && /^[a-z_]+$/.test(problem.error) ? problem.error : "";
      const { why, next } = explain(response.status, code);
      const detail = serverText(problem.detail, 900);
      throw new PanelAddressError(response.status, why, next, `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}${detail ? `: ${detail}` : ""}`);
    }
    const report = parsePanelAddress(value);
    if (!report) throw new PanelAddressError(0, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the panel address contract`);
    const observedAt = Date.parse(response.headers.get("Date") ?? "");
    if (Number.isFinite(observedAt)) report.observedAt = new Date(observedAt);
    return report;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}
