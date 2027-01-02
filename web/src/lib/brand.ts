// The brand customers see in place of Sifruno's: a name, a logo, where to ask
// for help and an accent colour. An admin sets the server's on Settings
// (/api/v1/brand/server), a reseller its own on Account (/api/v1/brand/mine),
// and every page reads the one it shows: /api/v1/brand with a session, and
// /api/v1/session/brand on the sign-in page. The checks are the server's
// (internal/brand), so the form says what is wrong before it sends; the server
// stays the authority. Pure pieces, the requests, and the one that turns a
// chosen picture into the PNG the server takes; no React.

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

export interface Brand { name: string; logo: string; support: string; accent: string }
export interface SavedBrand extends Brand { revision: number }
// Whose brand a form sets.
export type BrandOwner = "server" | "mine";

export const brandURL: Record<BrandOwner, string> = { server: "/api/v1/brand/server", mine: "/api/v1/brand/mine" };
export const shownURL = "/api/v1/brand";
export const signInURL = "/api/v1/session/brand";

export type BrandField = "name" | "logo" | "support" | "accent";
// What is typed. support is an address with or without mailto:, or a page.
export interface BrandValues { name: string; support: string; accent: string }
export const emptyValues: BrandValues = { name: "", support: "", accent: "" };
export const valuesOf = (b: Brand): BrandValues => ({ name: b.name, support: b.support.replace(/^mailto:/, ""), accent: b.accent });
export const sameValues = (a: BrandValues, b: BrandValues) => a.name === b.name && a.support === b.support && a.accent.toLowerCase() === b.accent.toLowerCase();

const byteLength = (s: string) => new TextEncoder().encode(s).length;
export const maxName = 80;
const maxSupport = 2048;
// Control characters, line separators, and the marks that only change how the
// text around them is drawn, but for the two joiners some scripts need.
const hidden = /[\p{Cc}\u2028\u2029]|(?![\u200c\u200d])\p{Cf}/u;

export function nameProblem(name: string): string {
  if (name === "") return msg("Enter the name customers see.");
  if (hidden.test(name)) return msg("The name has a hidden character. Write it again without it.");
  if (byteLength(name) > maxName) return msg("The name is longer than 80 bytes. Shorten it.");
  if (!/[\p{L}\p{N}]/u.test(name)) return msg("The name needs at least one letter or number.");
  return "";
}

const address = /^[A-Za-z0-9.!$'*+/=^_{|}~-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*$/;

// What is typed as the server keeps it: an email address becomes mailto:.
export function supportValue(typed: string): string {
  return address.test(typed) ? `mailto:${typed}` : typed;
}

export function supportProblem(typed: string): string {
  const value = supportValue(typed);
  if (value === "") return "";
  const why = msg("The support link must be a whole https:// or http:// address, or an email address.");
  if (byteLength(value) > maxSupport) return msg("The support link is longer than 2048 bytes.");
  if (/[\s\\]/.test(value) || hidden.test(value)) return why;
  if (value.startsWith("mailto:")) return value.length <= 254 + 7 && address.test(value.slice(7)) ? "" : why;
  const scheme = /^https?:\/\//.exec(value);
  if (!scheme) return why;
  const authority = value.slice(scheme[0].length).split(/[/?#]/)[0];
  if (authority === "" || authority.includes("@")) return why;
  try { return new URL(value).hostname ? "" : why; } catch { return why; }
}

// WCAG's contrast of two #rrggbb colours.
function luminance(hex: string): number {
  const part = (at: number) => {
    const v = parseInt(hex.slice(at, at + 2), 16) / 255;
    return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * part(1) + 0.7152 * part(3) + 0.0722 * part(5);
}
export function contrast(a: string, b: string): number {
  const [x, y] = [luminance(a), luminance(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

// The panel's own surfaces (assets/design-tokens.json), light and dark. The
// accent is a line on them, never text, so it needs 3:1 on each.
export const lightSurfaces = ["#ffffff", "#f4f8f7"];
export const darkSurfaces = ["#1d3b41", "#142f35"];

export function accentProblem(accent: string): string {
  if (accent === "") return "";
  const value = accent.toLowerCase();
  if (!/^#[0-9a-f]{6}$/.test(value)) return msg("The accent colour must be # and six digits or letters a to f, such as #e8590c.");
  if (lightSurfaces.some((s) => contrast(value, s) < 3)) return msg("The accent colour is too light: it would be hard to see on the panel's light pages. Choose a darker shade.");
  if (darkSurfaces.some((s) => contrast(value, s) < 3)) return msg("The accent colour is too dark: it would be hard to see in the panel's dark theme. Choose a lighter shade.");
  return "";
}

export const trimValues = (v: BrandValues): BrandValues => ({ name: v.name.trim(), support: v.support.trim(), accent: v.accent.trim() });

export function brandProblems(v: BrandValues): Partial<Record<BrandField, string>> {
  const out: Partial<Record<BrandField, string>> = {};
  for (const [field, why] of [["name", nameProblem(v.name)], ["support", supportProblem(v.support)], ["accent", accentProblem(v.accent)]] as const) if (why) out[field] = why;
  return out;
}

// ---- The logo ---------------------------------------------------------------

export const maxLogoBytes = 128 * 1024;
// The server writes the picture anew, which can take more bytes than were sent:
// up to this many (maxKept in internal/brand/look.go).
const maxKeptLogoBytes = 2 * maxLogoBytes;
const maxSourceBytes = 8 * 1024 * 1024;
// Twice the size the panel draws it at, for sharp screens.
const drawn = { width: 640, height: 160 };

// What a chosen file is, by its first bytes and never by its name.
export function pictureKind(head: Uint8Array): "png" | "webp" | "svg" | "other" {
  const ascii = String.fromCharCode(...head.slice(0, 256));
  if (ascii.startsWith("\x89PNG\r\n\x1a\n")) return "png";
  if (ascii.startsWith("RIFF") && ascii.slice(8, 12) === "WEBP") return "webp";
  return /<svg[\s>]|<\?xml/i.test(ascii) ? "svg" : "other";
}

// The size a picture is sent in: shrunk to fit, never enlarged. Undefined when
// that leaves a side under 16 pixels, the least the server takes.
export function logoFit(width: number, height: number, scale = 1): { width: number; height: number } | undefined {
  const by = Math.min(1, drawn.width / width, drawn.height / height) * scale;
  const out = { width: Math.round(width * by), height: Math.round(height * by) };
  return out.width >= 16 && out.height >= 16 ? out : undefined;
}

// A PNG's size, from its header; the server's own PNGs always have one.
export function logoSize(logo: string): { width: number; height: number } | undefined {
  let head: string;
  try { head = atob(logo.slice(0, 32)); } catch { return undefined; }
  if (!head.startsWith("\x89PNG\r\n\x1a\n") || head.length < 24) return undefined;
  const at = (i: number) => head.charCodeAt(i) * 2 ** 24 + head.charCodeAt(i + 1) * 65536 + head.charCodeAt(i + 2) * 256 + head.charCodeAt(i + 3);
  const size = { width: at(16), height: at(20) };
  return size.width >= 16 && size.width <= 1024 && size.height >= 16 && size.height <= 1024 ? size : undefined;
}

// A logo this much wider than it is high is taken to hold the name itself, so
// the name is not written beside it again.
export const logoHoldsName = (logo: string): boolean => { const s = logoSize(logo); return Boolean(s && s.width >= 2 * s.height); };
export const logoSource = (logo: string): string | undefined => logo && logoSize(logo) ? `data:image/png;base64,${logo}` : undefined;

async function drawLogo(picture: ImageBitmap, size: { width: number; height: number }): Promise<Blob | null> {
  const canvas = document.createElement("canvas");
  canvas.width = size.width; canvas.height = size.height;
  const pen = canvas.getContext("2d");
  if (!pen) return null;
  pen.imageSmoothingQuality = "high";
  pen.drawImage(picture, 0, 0, size.width, size.height);
  return new Promise((done) => canvas.toBlob(done, "image/png"));
}

// The chosen file as the server takes it: a PNG in base64, made here from the
// picture's own pixels, so a WebP works and nothing else in the file is sent.
// problem is a sentence to show when there is none.
export async function readLogo(file: File): Promise<{ logo: string; problem?: undefined } | { problem: string }> {
  const unreadable = msg("This picture could not be read: the file is damaged. Save it again as PNG or WebP, then choose it again.");
  if (file.size > maxSourceBytes) return { problem: msg("This picture is larger than 8 MB. Save a smaller one.") };
  let kind: ReturnType<typeof pictureKind>;
  try { kind = pictureKind(new Uint8Array(await file.slice(0, 256).arrayBuffer())); } catch { return { problem: unreadable }; }
  if (kind === "svg") return { problem: msg("This is an SVG. It can carry a program that runs in your customers' browsers, so the panel takes none. Save the logo as PNG or WebP.") };
  if (kind === "other") return { problem: msg("This is not a PNG or WebP picture. Save the logo as PNG or WebP.") };
  let picture: ImageBitmap;
  try { picture = await createImageBitmap(file); } catch { return { problem: unreadable }; }
  try {
    for (const scale of [1, 0.7, 0.5, 0.35]) {
      const size = logoFit(picture.width, picture.height, scale);
      if (!size) return { problem: scale === 1 ? msg("This picture is too small or too narrow: each side needs at least 16 pixels. Choose another.") : msg("This picture is too detailed for a logo. Choose a simpler one.") };
      const blob = await drawLogo(picture, size);
      if (!blob) return { problem: unreadable };
      if (blob.size > maxLogoBytes) continue;
      const bytes = new Uint8Array(await blob.arrayBuffer());
      let text = "";
      for (let i = 0; i < bytes.length; i += 8192) text += String.fromCharCode(...bytes.subarray(i, i + 8192));
      return { logo: btoa(text) };
    }
    return { problem: msg("This picture is too detailed for a logo. Choose a simpler one.") };
  } finally { picture.close(); }
}

// ---- What a page shows ------------------------------------------------------

export interface BrandLink { href: string; text: string; mail: boolean }
// Only an address that passes the checks becomes a link.
export function supportLink(support: string): BrandLink | undefined {
  if (!support || supportProblem(support)) return undefined;
  if (support.startsWith("mailto:")) return { href: support, text: support.slice(7), mail: true };
  const u = new URL(support);
  return { href: support, text: `${u.host}${u.pathname === "/" ? "" : u.pathname}`, mail: false };
}
export const accentColour = (accent: string): string | undefined => accent && !accentProblem(accent) ? accent : undefined;

// The browser tab's icon: the logo when it is about square, else the name's
// first letter on the brand's ink. Made here, so the letter is escaped.
export function tabIcon(b: Brand): string {
  const size = logoSize(b.logo);
  if (size && size.width < 1.5 * size.height && size.height < 1.5 * size.width) return `data:image/png;base64,${b.logo}`;
  const letter = [...(/[\p{L}\p{N}]/u.exec(b.name)?.[0] ?? "")][0]?.toUpperCase() ?? "";
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#142F35"/><text x="16" y="22.5" font-family="Inter,system-ui,sans-serif" font-size="19" font-weight="600" text-anchor="middle" fill="#fff">${letter.replace(/[<>&"']/g, "")}</text></svg>`;
  return `data:image/svg+xml,${encodeURIComponent(svg)}`;
}

// ---- Reading the server's answer --------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";

// The answer when it is a brand; a name that fails the check makes it none at
// all, since the page would be named by it. A link, colour or logo is checked
// where it is shown.
export function parseBrand(v: unknown): Brand | undefined {
  if (!object(v) || !text(v.name) || !text(v.logo) || !text(v.support) || !text(v.accent)) return undefined;
  if (v.logo.length > maxKeptLogoBytes * 1.4 || !/^[A-Za-z0-9+/]*={0,2}$/.test(v.logo)) return undefined;
  if (v.name !== "" && (nameProblem(v.name) || v.name.trim() !== v.name)) return undefined;
  return { name: v.name, logo: v.logo, support: v.support, accent: v.accent };
}

export function parseSavedBrand(v: unknown): SavedBrand | undefined {
  const brand = parseBrand(v);
  const revision = object(v) ? v.revision : undefined;
  return brand && Number.isSafeInteger(revision) && (revision as number) >= 0 ? { ...brand, revision: revision as number } : undefined;
}

// ---- Requests ---------------------------------------------------------------

export type Operation = "read" | "save" | "reset";
export const whatFailed: Record<Operation, string> = {
  read: msg("The brand could not be loaded"),
  save: msg("The brand was not saved"),
  reset: msg("The brand was not removed"),
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". field is the field the server refused. stale:
// someone saved after the page loaded the brand.
export class BrandError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly field?: BrandField;
  readonly stale: boolean;
  // Every step here is one a reseller can take too (websites/state.ts).
  readonly customerNext = undefined;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: BrandField) {
    super(what);
    this.name = "BrandError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = status === 409;
    if (field) this.field = field;
  }
}

const clean = (v: unknown, limit: number): string => text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
export const timeoutMs = 30000;

async function request(operation: Operation, url: string, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<unknown> {
  const method = operation === "read" ? "GET" : "POST";
  const where = `${method} ${url}`;
  const what = whatFailed[operation];
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(method === "POST" ? { "Content-Type": "application/json", "X-CSRF-Token": options.csrf ?? "" } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      throw new BrandError(0, what, timedOut ? msg("The server did not answer in time.") : msg("The panel could not reach its server."),
        method === "POST" ? msg("Check that this computer is online, then reload the page to see what is saved.") : msg("Check that this computer is online, then try again."),
        `${where}: ${timedOut ? "no answer in time" : options.signal?.aborted ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (response.ok) return value;
    const problem = object(value) ? value : {};
    const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
    const at = text(first.location) ? first.location.replace(/^body\./, "") : "";
    const field = (["name", "logo", "support", "accent"] as const).find((f) => f === at);
    const detail = clean(problem.detail, 900);
    const ended = response.status === 401;
    throw new BrandError(response.status, what, ended ? msg("Your sign-in has ended.") : detail || msg("The server answered with an error."),
      ended ? msg("Sign in again.") : detail ? "" : msg("Try again in a minute."),
      `${where} returned HTTP ${response.status}${text(problem.error) ? ` (${clean(problem.error, 60)})` : ""}${first.message ? `; ${clean(first.message, 600)}` : ""}`, field);
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

const mismatch = (operation: Operation, url: string) => new BrandError(0, whatFailed[operation], msg("The server's answer was not in the form the panel expects."), msg("Reload the page. If it happens again, the panel and the server may be different versions."), `${url}: response did not match the brand contract`);

// The brand a page shows: with a session the viewer's, without one the sign-in
// page's. A server from before brands has no such route, and no brand.
export async function getShownBrand(signedIn: boolean, signal?: AbortSignal): Promise<Brand> {
  const url = signedIn ? shownURL : signInURL;
  try {
    const brand = parseBrand(await request("read", url, { signal }));
    if (brand) return brand;
  } catch (error) {
    if (error instanceof BrandError && error.status === 404) return { name: "", logo: "", support: "", accent: "" };
    throw error;
  }
  throw mismatch("read", url);
}

async function saved(operation: Operation, url: string, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<SavedBrand> {
  const brand = parseSavedBrand(await request(operation, url, options));
  if (!brand) throw mismatch(operation, url);
  return brand;
}

export const getBrand = (owner: BrandOwner, signal?: AbortSignal) => saved("read", brandURL[owner], { signal });

// The body a save sends. logo undefined keeps the saved one, "" removes it.
export function saveBody(values: BrandValues, logo: string | undefined, expectedRevision: number) {
  const v = trimValues(values);
  return { name: v.name, support: supportValue(v.support), accent: v.accent.toLowerCase(), ...(logo === undefined ? {} : { logo }), expected_revision: expectedRevision };
}
export const saveBrand = (owner: BrandOwner, values: BrandValues, logo: string | undefined, expectedRevision: number, csrf: string) => saved("save", brandURL[owner], { body: saveBody(values, logo, expectedRevision), csrf });
export const resetBrand = (owner: BrandOwner, expectedRevision: number, csrf: string) => saved("reset", `${brandURL[owner]}/reset`, { body: { expected_revision: expectedRevision }, csrf });
