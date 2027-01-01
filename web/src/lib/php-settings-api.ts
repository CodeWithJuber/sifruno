import { validSession } from "./sites-api";

// Client for a website's PHP settings (the Settings page's "PHP settings"):
// the six limits a website's page may set, and what the website
// runs with now, whether the panel set it, a server move brought it, or
// PHP's own default applies. OpenLiteSpeed hands these to PHP with every
// request; it reads no php_value line in .htaccess and no .user.ini. A
// customer reads the same list, and changes the settings an admin allows, up
// to the admin's limit for each (php-limits-api.ts). The checks here
// are the server's table, so the form says what is wrong before anything
// is sent; the server checks everything again.

export type PhpSettingName = "memory_limit" | "upload_max_filesize" | "post_max_size" | "max_execution_time" | "max_input_time" | "max_input_vars";
// size: digits then K, M or G. seconds and count: plain digits.
export type PhpSettingKind = "size" | "seconds" | "count";
// panel: set on this page. move: brought by a server move.
export type PhpSettingSource = "panel" | "move";

// What the website runs with for one name. locked: written as
// php_admin_value, so the website's own code cannot change it.
export interface PhpSetting { name: string; value: string; source: PhpSettingSource; locked: boolean }
export interface PhpSettings {
  account_id: string;
  // The hosting account's revision: a change sends it back.
  revision: number;
  // The website's memory, the most memory_limit may be ("512M").
  memory_limit_max: string;
  // The names this session may set, in the server's order: all six for an
  // admin, those the admin allows for a customer.
  editable: PhpSettingName[];
  // For a customer, the highest value of each editable name; none for an admin.
  limits: PhpSettingInput[];
  // For a customer, which set of limits this is: its change sends it back.
  limits_revision?: number;
  // One entry per name, every moved and every panel setting.
  settings: PhpSetting[];
  // The limits AI help raised by itself and nobody changed since.
  raised_by_ai: RaisedByAI[];
}
export interface PhpSettingInput { name: PhpSettingName; value: string }
// because is what PHP wrote in the website's log; also says what else was
// saved with it, "" when nothing was. put_back is the whole set that undoes
// it, for a session that may (can_put_back): an admin's own. no_way_back says
// why such a session cannot any more, "" when it can.
export interface RaisedByAI { name: PhpSettingName; from: string; to: string; at: string; because: string; also: string; can_put_back: boolean; no_way_back: string; put_back: PhpSettingInput[] }

export const phpSettingsRoutes = {
  read: "GET /api/v1/websites/sites/{account_id}/php-settings",
  save: "POST /api/v1/websites/sites/{account_id}/php-settings",
} as const;

export const readTimeoutMs = 10000;
// A change waits for the web server's config to be written and tested,
// which can take minutes on a busy host. The server answers within 11 minutes.
export const actionTimeoutMs = 11.5 * 60 * 1000;

// ---- The table --------------------------------------------------------------------

const KiB = 1, MiB = 1024, GiB = 1024 * 1024;

export interface PhpSettingRule {
  name: PhpSettingName;
  label: string;
  // What it limits, in a sentence.
  about: string;
  kind: PhpSettingKind;
  // KiB for a size, else the number itself. memory_limit's most is the website's memory.
  min: number;
  max?: number;
  example: string;
}

export const phpSettingRules: readonly PhpSettingRule[] = [
  { name: "memory_limit", label: "Memory per request", about: "How much memory one page load may use.", kind: "size", min: 32 * MiB, example: "256M" },
  { name: "upload_max_filesize", label: "Largest upload", about: "The largest single file a form can upload, such as a WordPress media file.", kind: "size", min: MiB, max: 2 * GiB, example: "64M" },
  { name: "post_max_size", label: "Largest form post", about: "The most one form can send at once, its uploads included.", kind: "size", min: MiB, max: 2 * GiB, example: "64M" },
  { name: "max_execution_time", label: "Longest run time", about: "How long a page may run before PHP stops it.", kind: "seconds", min: 1, max: 3600, example: "120" },
  { name: "max_input_time", label: "Longest input time", about: "How long PHP waits for a form's data to arrive.", kind: "seconds", min: 1, max: 3600, example: "120" },
  { name: "max_input_vars", label: "Most form fields", about: "How many fields one form may send, such as the items of a WordPress menu.", kind: "count", min: 100, max: 100000, example: "3000" },
];

const ruleNames: readonly string[] = phpSettingRules.map((r) => r.name);
export const isPhpSettingName = (v: unknown): v is PhpSettingName => typeof v === "string" && ruleNames.includes(v);
export const ruleOf = (name: PhpSettingName): PhpSettingRule => phpSettingRules.find((r) => r.name === name) as PhpSettingRule;

// A size as typed: 1 to 5 digits, then K, M or G in either case.
const sizeForm = /^([0-9]{1,5})([KMGkmg])$/;
// A size as the server writes one (memory_limit_max, a capped memory_limit).
const storedSize = /^([0-9]{1,7})([KMGkmg])$/;
const unit: Record<string, number> = { k: KiB, m: MiB, g: GiB };

// A size in KiB, or undefined when it is not one.
export function sizeKiB(value: string, form: RegExp = sizeForm): number | undefined {
  const m = form.exec(value);
  return m ? Number(m[1]) * unit[m[2].toLowerCase()] : undefined;
}

// A size as PHP writes it, in the largest whole unit: 1048576 KiB is "1G".
export function sizeText(kib: number): string {
  if (kib % GiB === 0) return `${kib / GiB}G`;
  if (kib % MiB === 0) return `${kib / MiB}M`;
  return `${kib}K`;
}

// PHP's sizes in a sentence as a person writes them: "1M to 1024M" is "1 MB
// to 1 GB". Only for reading; a form shows and takes PHP's own.
export function plainSizes(text: string): string {
  return text.replace(/\b([0-9]{1,7})([KMG])\b/g, (size) => sizeText(sizeKiB(size, storedSize) as number).replace(/([KMG])$/, " $1B"));
}

const wholeNumber = /^[1-9][0-9]{0,5}$/;

// The highest value a customer may set for a name, or undefined for an admin.
export const limitOf = (view: Pick<PhpSettings, "limits">, name: PhpSettingName): string | undefined => view.limits.find((l) => l.name === name)?.value;

// The allowed values in words: "32M to 512M (this website's memory)". limit
// is a customer's highest, when it has one.
export function rangeText(rule: PhpSettingRule, memoryLimitMax: string, limit?: string): string {
  if (limit && !(rule.name === "memory_limit" && sizeKiB(limit, storedSize) === sizeKiB(memoryLimitMax, storedSize))) {
    return rule.kind === "size" ? `${sizeText(rule.min)} to ${limit}` : `${rule.min} to ${limit}${rule.kind === "seconds" ? " seconds" : ""}`;
  }
  if (rule.kind === "size") {
    const most = rule.name === "memory_limit" ? `${memoryLimitMax.toUpperCase()} (this website's memory)` : sizeText(rule.max ?? 0);
    return `${sizeText(rule.min)} to ${most}`;
  }
  return rule.kind === "seconds" ? `${rule.min} to ${rule.max} seconds` : `${rule.min} to ${rule.max}`;
}

// What the person typed, as it is sent: no spaces around it, a size's
// unit in upper case.
export function normalizeValue(rule: PhpSettingRule, value: string): string {
  const v = value.trim();
  return rule.kind === "size" ? v.toUpperCase() : v;
}

// Why a value cannot be set, or undefined when it can. An empty value
// means "not set here" and is always allowed. memoryLimitMax undefined or
// "": memory_limit's most is left to the server.
export function checkValue(rule: PhpSettingRule, value: string, memoryLimitMax?: string): string | undefined {
  const v = value.trim();
  if (!v) return undefined;
  if (rule.kind === "size") {
    const maxKiB = rule.name === "memory_limit" ? (memoryLimitMax ? sizeKiB(memoryLimitMax, storedSize) : undefined) : rule.max;
    const range = memoryLimitMax || rule.name !== "memory_limit" ? rangeText(rule, memoryLimitMax ?? "") : `${sizeText(rule.min)} or more`;
    const kib = sizeKiB(v);
    if (kib === undefined) return `Write a size as a number of up to 5 digits, then K, M or G, such as ${rule.example}. ${rule.label} can be ${range}.`;
    if (maxKiB !== undefined && maxKiB < rule.min) return `${rule.label} cannot be set here: this website's memory (${memoryLimitMax}) is less than PHP's ${sizeText(rule.min)}.`;
    if (kib < rule.min || (maxKiB !== undefined && kib > maxKiB)) return `${rule.label} must be ${rule.name === "memory_limit" && !memoryLimitMax ? range : `from ${range}`}.`;
    return undefined;
  }
  if (!wholeNumber.test(v)) {
    return rule.kind === "seconds"
      ? `Write whole seconds in digits only, such as ${rule.example}: no unit, no 0 and no -1. ${rule.label} can be ${rangeText(rule, "")}.`
      : `Write a whole number in digits only, such as ${rule.example}. ${rule.label} can be ${rangeText(rule, "")}.`;
  }
  const n = Number(v);
  if (n < rule.min || n > (rule.max ?? Infinity)) return `${rule.label} must be from ${rangeText(rule, "")}.`;
  return undefined;
}

// Whether a value checkValue passed is higher than a customer's limit.
export function overLimit(rule: PhpSettingRule, value: string, limit: string): boolean {
  if (rule.kind === "size") return (sizeKiB(value) ?? 0) > (sizeKiB(limit, storedSize) ?? 0);
  return Number(value) > Number(limit);
}

export type PhpDraft = Partial<Record<PhpSettingName, string>>;

// The form's values as the set to send, in the table's order, and why each
// wrong one is wrong. A field left empty is not set here. The largest form
// post must hold the largest upload when both are set here. A customer's
// value may be no higher than its limit, unless it is the one in force: an
// admin may have set that, or lowered the limit since.
export function readPhpDraft(draft: PhpDraft, view: Pick<PhpSettings, "memory_limit_max" | "editable"> & Partial<Pick<PhpSettings, "limits" | "settings">>): { settings: PhpSettingInput[]; errors: PhpDraft } {
  const settings: PhpSettingInput[] = [];
  const errors: PhpDraft = {};
  const setHere = (name: PhpSettingName) => view.settings?.find((s) => s.name === name && s.source === "panel")?.value;
  for (const rule of phpSettingRules) {
    if (!view.editable.includes(rule.name)) continue;
    const value = (draft[rule.name] ?? "").trim();
    if (!value) continue;
    const error = checkValue(rule, value, view.memory_limit_max);
    const limit = limitOf({ limits: view.limits ?? [] }, rule.name);
    if (error) errors[rule.name] = error;
    else if (limit && overLimit(rule, value, limit) && normalizeValue(rule, value) !== setHere(rule.name)?.toUpperCase()) errors[rule.name] = `${rule.label} must be from ${rangeText(rule, view.memory_limit_max, limit)}. Your host can allow more.`;
    else settings.push({ name: rule.name, value: normalizeValue(rule, value) });
  }
  const upload = settings.find((s) => s.name === "upload_max_filesize");
  const post = settings.find((s) => s.name === "post_max_size");
  if (upload && post && (sizeKiB(post.value) ?? 0) < (sizeKiB(upload.value) ?? 0)) {
    errors.post_max_size = `Largest form post must be at least the largest upload (${upload.value}): an upload travels inside a form post.`;
    settings.splice(settings.indexOf(post), 1);
  }
  // The largest form post is the host's: the upload has to fit in it.
  const hostPost = view.editable.includes("post_max_size") ? undefined : setHere("post_max_size");
  if (upload && hostPost && (sizeKiB(hostPost) ?? 0) < (sizeKiB(upload.value) ?? 0)) {
    errors.upload_max_filesize = `Largest upload must be at most the largest form post (${hostPost}): an upload travels inside a form post. Your host can raise that.`;
    settings.splice(settings.indexOf(upload), 1);
  }
  return { settings, errors };
}

// ---- What the page shows ----------------------------------------------------------

// The panel's own set, in the table's order: what a save sends unchanged.
export function panelSet(view: Pick<PhpSettings, "settings">): PhpSettingInput[] {
  return phpSettingRules.flatMap((rule) => view.settings.filter((s) => s.source === "panel" && s.name === rule.name).map((s) => ({ name: rule.name, value: s.value })));
}

// The part of it this session may change: what the form is compared with. The
// server keeps the rest as it is.
export function editableSet(view: Pick<PhpSettings, "settings" | "editable">): PhpSettingInput[] {
  return panelSet(view).filter((s) => view.editable.includes(s.name));
}

// The form as it opens: each value the panel set, the rest empty.
export function draftOf(view: Pick<PhpSettings, "settings">): PhpDraft {
  const draft: PhpDraft = {};
  for (const rule of phpSettingRules) draft[rule.name] = view.settings.find((s) => s.name === rule.name && s.source === "panel")?.value ?? "";
  return draft;
}

export function sameSet(a: readonly PhpSettingInput[], b: readonly PhpSettingInput[]): boolean {
  if (a.length !== b.length) return false;
  return a.every((x) => b.some((y) => y.name === x.name && y.value.toUpperCase() === x.value.toUpperCase()));
}

export interface PhpSettingRow { rule: PhpSettingRule; setting?: PhpSetting; editable: boolean }

// The six, in the table's order, each with what the website runs with.
export function rowsOf(view: Pick<PhpSettings, "settings" | "editable">): PhpSettingRow[] {
  return phpSettingRules.map((rule) => ({ rule, setting: view.settings.find((s) => s.name === rule.name), editable: view.editable.includes(rule.name) }));
}

// Moved settings outside the six: listed read-only.
export function otherSettings(view: Pick<PhpSettings, "settings">): PhpSetting[] {
  return view.settings.filter((s) => !isPhpSettingName(s.name));
}

export function sourceText(setting?: Pick<PhpSetting, "source">): string {
  if (!setting) return "PHP's default";
  return setting.source === "panel" ? "Set here" : "From the move";
}

// A value as a person reads it. A moved value may be one the panel would
// not take (0 or -1: no limit).
export function valueText(kind: PhpSettingKind | undefined, value: string): string {
  if (kind === "seconds") {
    if (value === "0" || value === "-1") return `${value} (no limit of its own)`;
    return /^[0-9]+$/.test(value) ? `${value} ${value === "1" ? "second" : "seconds"}` : value;
  }
  if (kind === "size") return value === "-1" ? "-1 (no limit)" : value.toUpperCase();
  return value;
}

export function lockNote(setting: Pick<PhpSetting, "locked" | "source">): string | undefined {
  if (!setting.locked) return undefined;
  return setting.source === "panel"
    ? "Locked, as the move left it: the website's own PHP code cannot change it with ini_set."
    : "Locked by the move: the website's own PHP code cannot change it with ini_set.";
}

export const phpReadsFromHere = "PHP reads these settings from here. php_value lines in .htaccess and .user.ini files are ignored on this server.";

// Whether the form can open now, and if not why. Only an active website's
// settings change. A customer cannot resume it, so it is not told to.
export type PhpSettingsChange = { kind: "ready" } | { kind: "blocked"; why: string };

export function phpSettingsChange(state: string, restricted = false): PhpSettingsChange {
  switch (state) {
    case "active": return { kind: "ready" };
    case "suspended": return { kind: "blocked", why: restricted ? "This website is suspended, so its PHP settings cannot change now." : "This website is suspended. Resume it, below, to change its PHP settings." };
    case "recovery_required": return { kind: "blocked", why: "The hosting account needs a check before its PHP settings can change." };
    default: return { kind: "blocked", why: "This website is not active, so its PHP settings cannot change now." };
  }
}

// The two halves of the note around its date.
export const raisedLead = (r: Pick<RaisedByAI, "name" | "from" | "to">): string => `AI help raised ${r.name} from ${r.from} to ${r.to}`;
export const raisedWhy = (r: Pick<RaisedByAI, "because">): string => `because the log said “${r.because}”.`;
// What the website runs with once it is put back: less than before the raise
// when it has less memory now.
export const putBackTo = (r: Pick<RaisedByAI, "name" | "from" | "put_back">): string => r.put_back.find((s) => s.name === r.name)?.value ?? r.from;
export const putBackSentence = (domain: string, r: Pick<RaisedByAI, "name" | "from" | "put_back">): string => `Put back: ${r.name} of ${domain} is ${putBackTo(r)} again. AI help no longer raises limits on this website by itself.`;

const lower = (s: string) => `${s[0].toLowerCase()}${s.slice(1)}`;

// What a save did, said once the server has saved it.
export function savedSentence(domain: string, next: Pick<PhpSettings, "settings">): string {
  const set = panelSet(next);
  if (set.length === 0) return `Saved. No PHP setting of ${domain} is set here now: each comes from the move or is PHP's default.`;
  return `Saved the PHP settings of ${domain}: ${set.map((s) => `${lower(ruleOf(s.name).label)} ${valueText(ruleOf(s.name).kind, s.value)}`).join(", ")}.`;
}

// ---- Reading the server's answers ---------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
export const validAccountId = (v: unknown): v is string => text(v) && /^[a-f0-9]{32}$/.test(v);

// The names and values the web server's config may hold (olsweb's check):
// a word of letters, digits, '.' and '_' after an optional '-', or a time
// zone name.
const iniName = /^[a-z][a-z0-9_]{0,40}(?:\.[a-z0-9_]{1,40})?$/;
const iniValue = /^-?[A-Za-z0-9_.]{1,64}$/;
const timeZone = /^(?:UTC|[A-Z][A-Za-z_]{1,30}(?:\/[A-Z][A-Za-z0-9_+-]{0,30}){1,2})$/;
const maxSettings = 64;

function parseSetting(v: unknown): PhpSetting | undefined {
  if (!object(v) || !text(v.name) || !iniName.test(v.name) || !text(v.value) || !(iniValue.test(v.value) || timeZone.test(v.value))) return undefined;
  if ((v.source !== "panel" && v.source !== "move") || typeof v.locked !== "boolean") return undefined;
  // The panel sets only the six, each in its own form.
  if (v.source === "panel") {
    if (!isPhpSettingName(v.name)) return undefined;
    const kind = ruleOf(v.name).kind;
    if (kind === "size" ? sizeKiB(v.value, storedSize) === undefined : !wholeNumber.test(v.value)) return undefined;
  }
  return { name: v.name, value: v.value, source: v.source, locked: v.locked };
}

// A value of one of the six in its own form.
const sixValue = (name: PhpSettingName, value: unknown): value is string => text(value) && (ruleOf(name).kind === "size" ? sizeKiB(value, storedSize) !== undefined : wholeNumber.test(value));

// A sentence of the server's that may be left out.
const sentence = (v: unknown): v is string | undefined => v === undefined || (text(v) && v.length <= 400);

function parseRaised(v: unknown): RaisedByAI | undefined {
  if (!object(v) || !isPhpSettingName(v.name) || !sixValue(v.name, v.from) || !sixValue(v.name, v.to)) return undefined;
  if (!text(v.at) || Number.isNaN(Date.parse(v.at)) || !text(v.because) || v.because.length > 200 || !sentence(v.also) || !sentence(v.no_way_back) || typeof v.can_put_back !== "boolean" || !Array.isArray(v.put_back)) return undefined;
  const put_back: PhpSettingInput[] = [];
  for (const item of v.put_back) {
    if (!object(item) || !isPhpSettingName(item.name) || !sixValue(item.name, item.value) || put_back.some((s) => s.name === item.name)) return undefined;
    put_back.push({ name: item.name, value: item.value });
  }
  return { name: v.name, from: v.from, to: v.to, at: v.at, because: v.because, also: v.also ?? "", can_put_back: v.can_put_back, no_way_back: v.no_way_back ?? "", put_back };
}

export function parsePhpSettings(v: unknown): PhpSettings | undefined {
  if (!object(v) || !validAccountId(v.account_id)) return undefined;
  if (!Number.isSafeInteger(v.revision) || (v.revision as number) < 1) return undefined;
  if (!text(v.memory_limit_max) || sizeKiB(v.memory_limit_max, storedSize) === undefined) return undefined;
  if (!Array.isArray(v.editable) || v.editable.length > phpSettingRules.length) return undefined;
  const editable: PhpSettingName[] = [];
  for (const name of v.editable) {
    if (!isPhpSettingName(name) || editable.includes(name)) return undefined;
    editable.push(name);
  }
  if (!Array.isArray(v.limits) || (v.limits.length !== 0 && v.limits.length !== editable.length)) return undefined;
  const limits: PhpSettingInput[] = [];
  for (const item of v.limits) {
    if (!object(item) || !isPhpSettingName(item.name) || !editable.includes(item.name) || limits.some((l) => l.name === item.name) || !text(item.value)) return undefined;
    if (ruleOf(item.name).kind === "size" ? sizeKiB(item.value, storedSize) === undefined : !wholeNumber.test(item.value)) return undefined;
    limits.push({ name: item.name, value: item.value });
  }
  if (v.limits_revision !== undefined && (!Number.isSafeInteger(v.limits_revision) || (v.limits_revision as number) < 0)) return undefined;
  if (!Array.isArray(v.settings) || v.settings.length > maxSettings) return undefined;
  const settings: PhpSetting[] = [];
  for (const item of v.settings) {
    const setting = parseSetting(item);
    if (!setting || settings.some((s) => s.name === setting.name)) return undefined;
    settings.push(setting);
  }
  if (!Array.isArray(v.raised_by_ai) || v.raised_by_ai.length > phpSettingRules.length) return undefined;
  const raised: RaisedByAI[] = [];
  for (const item of v.raised_by_ai) {
    const r = parseRaised(item);
    if (!r || raised.some((other) => other.name === r.name)) return undefined;
    raised.push(r);
  }
  return { account_id: v.account_id, revision: v.revision as number, memory_limit_max: v.memory_limit_max, editable, limits, settings, raised_by_ai: raised, ...(v.limits_revision === undefined ? {} : { limits_revision: v.limits_revision as number }) };
}

// ---- Errors -------------------------------------------------------------------------

export type Operation = "read" | "save";

export const whatFailed: Record<Operation, string> = {
  read: "This website's PHP settings could not be loaded.",
  save: "The PHP settings were not changed.",
};
const notConfirmed = "The panel could not confirm the change.";
const seeItNow = "Reload the page to see the website as it is now before you try again.";
const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";
export const reread = "The page has read the website again and shows it as it is now.";
export const markedBelow = "Change the values marked below, then save again.";

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". next is the admin's step and may name the
// server and its services. customerNext is set where it does: the part of
// the step a customer's own login can do (problemFrom in websites/state.ts
// adds who to ask); undefined means next suits both. fields holds a
// message for each setting the server (or the panel's own check) refused,
// to show by its row. sent is false when nothing left the browser.
export class PhpSettingsApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly customerNext: string | undefined;
  readonly technical: string;
  readonly fields: PhpDraft;
  readonly sent: boolean;
  constructor(status: number, what: string, why: string, next: string, technical: string, options: { customerNext?: string; fields?: PhpDraft; sent?: boolean } = {}) {
    super(what);
    this.name = "PhpSettingsApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.customerNext = options.customerNext; this.fields = options.fields ?? {}; this.sent = options.sent ?? true;
  }
}

function serverText(v: unknown, limit = 600): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

function explain(operation: Operation, status: number, detail: string, fields: boolean): { why: string; next: string; customerNext?: string; internal?: string } {
  const change = operation === "save";
  switch (status) {
    case 400: case 415: return { why: detail || "The server could not read the request.", next: versions, customerNext: "Reload the page." };
    case 401: return { why: "Your sign-in has ended.", next: change ? "Sign in again, then try again." : "Sign in again to see this website." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: detail || "That website was not found.", next: "Go back to Websites and choose it again. If it is not listed, it was removed." };
    // The section reads the website again by itself after a 409. The
    // server's sentence says why (changed, busy, suspended or deleted).
    case 409: return change
      ? { why: detail || "The website changed after the page read it, or another change to it was still running, so nothing changed.", next: `${reread} Check the values, then change them again if you still want to.` }
      : { why: detail || "The website changed or was busy.", next: seeItNow };
    case 422: return { why: detail || "The server did not accept the values, so nothing changed.", next: fields ? markedBelow : "Change what you entered, then try again." };
    case 429: return { why: detail || "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return {
      why: detail || "A part of the server that this needs is not available right now.", ...(detail ? {} : { internal: "no detail from the server; HTTP 503 here usually means the account service is not running" }),
      next: change ? `${seeItNow} If it keeps failing, check the Sifruno services on this server.` : "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: change ? seeItNow : "Try again in a minute.",
    };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: change ? seeItNow : "Try again. If it keeps failing, check the Sifruno service log.", customerNext: change ? seeItNow : "Try again." };
  }
}

// A 422's errors by the row they are about: location body.settings[i].value
// (or .name) names the i-th setting sent, body.<name> one that was left out.
// The rest go under Technical details.
function fieldErrors(problem: ObjectValue, sent: readonly PhpSettingInput[]): { fields: PhpDraft; notes: string[] } {
  const fields: PhpDraft = {};
  const notes: string[] = [];
  const errors = Array.isArray(problem.errors) ? problem.errors.slice(0, 20) : [];
  for (const item of errors) {
    if (!object(item)) continue;
    const message = serverText(item.message, 300);
    const location = serverText(item.location, 100);
    const m = /^body\.settings\[(\d{1,2})\]\.(?:value|name)$/.exec(location);
    const left = location.replace(/^body\./, "");
    const name = m ? sent[Number(m[1])]?.name : location !== left && isPhpSettingName(left) ? left : undefined;
    if (name && message && !fields[name]) fields[name] = message;
    if (message) notes.push(`${location || "error"}${text(item.value) ? ` (${serverText(item.value, 80)})` : ""}: ${message}`);
  }
  return { fields, notes };
}

// ---- Requests -------------------------------------------------------------------------

interface RequestOptions { method?: "GET" | "POST"; body?: { settings: PhpSettingInput[]; expected_revision: number; limits_revision?: number }; csrf?: string; timeoutMs: number; signal?: AbortSignal; note?: string }

async function request(operation: Operation, url: string, options: RequestOptions): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const note = options.note ? `; ${options.note}` : "";
  const sent = method === "POST";
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, options.timeoutMs);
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
      const what = sent ? notConfirmed : whatFailed[operation];
      const seconds = Math.round(options.timeoutMs / 1000);
      if (timedOut) throw new PhpSettingsApiError(0, what, `The server did not answer within ${seconds} seconds.`, sent ? seeItNow : "Try again. If it keeps happening, check the server's load.", `${where}: no answer within ${seconds} s${note}`, { customerNext: sent ? seeItNow : "Try again." });
      const cancelled = Boolean(options.signal?.aborted);
      const why = cancelled ? "The request was cancelled." : sent ? "The panel lost its connection to the server before it answered. The change may still finish." : "The panel could not reach its server.";
      throw new PhpSettingsApiError(0, what, why, sent ? seeItNow : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}${note}`, { customerNext: sent ? seeItNow : "Check that this computer is online, then try again." });
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      const detail = serverText(problem.detail, 900);
      const { fields, notes } = response.status === 422 && options.body ? fieldErrors(problem, options.body.settings) : { fields: {}, notes: [] };
      const first = notes.length ? "" : Array.isArray(problem.errors) && object(problem.errors[0]) ? serverText(problem.errors[0].message, 300) : "";
      const { why, next, customerNext, internal } = explain(operation, response.status, detail, Object.keys(fields).length > 0);
      const said = detail && why !== detail ? `; the server said: ${detail}` : "";
      throw new PhpSettingsApiError(response.status, whatFailed[operation], why, next,
        `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${first ? `; ${first}` : ""}${notes.length ? `; ${notes.join("; ")}` : ""}${said}${internal ? `; ${internal}` : ""}${note}`, { customerNext, fields });
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

const unexpected = (operation: Operation, where: string) => operation === "read"
  ? new PhpSettingsApiError(0, whatFailed.read, "The server's answer was not in the form the panel expects.", versions, `${where}: response did not match the PHP settings contract`, { customerNext: "Reload the page." })
  : new PhpSettingsApiError(0, notConfirmed, "The server's answer was not in the form the panel expects, so the panel cannot tell whether the change was made.", seeItNow, `${where}: response did not match the PHP settings contract`, { customerNext: seeItNow });

const urlOf = (accountId: string) => `/api/v1/websites/sites/${accountId}/php-settings`;

export async function getPhpSettings(accountId: string, options: { signal?: AbortSignal } = {}): Promise<PhpSettings> {
  if (!validAccountId(accountId)) throw new PhpSettingsApiError(404, whatFailed.read, "This address does not point to a website.", "Go back to Websites and choose the website there.", "account id in the address is not 32 lowercase hex characters; nothing was sent", { sent: false });
  const url = urlOf(accountId);
  const view = parsePhpSettings(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!view || view.account_id !== accountId) throw unexpected("read", `GET ${url}`);
  return view;
}

// The CSRF token comes from the current session. Nothing was sent if this fails.
async function csrfToken(signal?: AbortSignal): Promise<string> {
  const ended = (technical: string) => new PhpSettingsApiError(401, whatFailed.save, "Your sign-in has ended.", "Sign in again, then try again.", technical, { sent: false });
  let value: unknown;
  try {
    value = await request("save", "/api/v1/session", { timeoutMs: readTimeoutMs, signal });
  } catch (error) {
    if (error instanceof PhpSettingsApiError && error.status === 401) throw ended("GET /api/v1/session returned HTTP 401");
    throw error;
  }
  if (!validSession(value)) throw new PhpSettingsApiError(0, whatFailed.save, "The server's answer was not in the form the panel expects.", versions, "GET /api/v1/session: response did not match the session contract; nothing was changed", { customerNext: "Reload the page.", sent: false });
  if (!value.authenticated) throw ended("GET /api/v1/session: not signed in");
  return value.csrf_token;
}

// Checks the whole set against the table before anything is sent: six
// names at most, each once, each value allowed. A refused set throws with
// a message by each row, and nothing leaves the browser.
export function checkSet(settings: readonly PhpSettingInput[], memoryLimitMax?: string): { settings: PhpSettingInput[]; fields: PhpDraft; problem?: string } {
  if (!Array.isArray(settings) || settings.length > phpSettingRules.length) return { settings: [], fields: {}, problem: `at most ${phpSettingRules.length} settings` };
  const draft: PhpDraft = {};
  for (const s of settings) {
    if (!object(s) || !isPhpSettingName(s.name) || !text(s.value)) return { settings: [], fields: {}, problem: `${object(s) && text(s.name) ? s.name : "a setting"} is not one of the six this page sets` };
    if (draft[s.name] !== undefined) return { settings: [], fields: {}, problem: `${s.name} is given twice` };
    if (!s.value.trim()) return { settings: [], fields: { [s.name]: "Enter a value, or leave the setting out to use PHP's default." }, problem: undefined };
    draft[s.name] = s.value;
  }
  // Without memoryLimitMax ("") memory_limit is checked for its least only.
  const read = readPhpDraft(draft, { memory_limit_max: memoryLimitMax ?? "", editable: phpSettingRules.map((r) => r.name) });
  return { settings: read.settings, fields: read.errors };
}

// Replaces the panel's whole set with settings; an empty list clears it.
// options.memoryLimitMax (the read's memory_limit_max) lets the panel check
// memory_limit's most too. options.limitsRevision is the read's, when it had
// one: the server then knows which settings the form offered.
export async function savePhpSettings(accountId: string, settings: readonly PhpSettingInput[], expectedRevision: number, options: { memoryLimitMax?: string; limitsRevision?: number; signal?: AbortSignal } = {}): Promise<PhpSettings> {
  if (!validAccountId(accountId)) throw new PhpSettingsApiError(404, whatFailed.save, "This page does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent", { sent: false });
  if (!Number.isSafeInteger(expectedRevision) || expectedRevision < 1) throw new PhpSettingsApiError(0, whatFailed.save, "The page has no revision of this website to send.", "Reload the page, then try again.", "expected revision is not a positive whole number; nothing was sent", { sent: false });
  const checked = checkSet(settings, options.memoryLimitMax);
  const refused = Object.keys(checked.fields) as PhpSettingName[];
  if (checked.problem || refused.length) {
    throw new PhpSettingsApiError(422, whatFailed.save, "Some values are not allowed on this server, so nothing was sent.", checked.problem ? "Reload the page, then try again." : markedBelow,
      `nothing was sent: the panel's own check refused ${checked.problem ?? refused.join(", ")}`, { fields: checked.fields, sent: false });
  }
  const csrf = await csrfToken(options.signal);
  const url = urlOf(accountId);
  const body = { settings: checked.settings, expected_revision: expectedRevision, ...(options.limitsRevision === undefined ? {} : { limits_revision: options.limitsRevision }) };
  const next = parsePhpSettings(await request("save", url, { method: "POST", body, csrf, timeoutMs: actionTimeoutMs, signal: options.signal, note: `expected revision ${expectedRevision}` }));
  if (!next || next.account_id !== accountId) throw unexpected("save", `POST ${url}`);
  return next;
}
