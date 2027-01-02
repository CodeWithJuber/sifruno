import type { Say } from "@/lib/i18n";
import type { WebsiteOwnCertificate } from "./websites-api";

// A website's own certificate (internal/api/own_certificate.go): one its
// owner bought elsewhere, or got from their own authority, installed on
// the website's Domains and SSL page. The form checks only what it can say
// before anything is sent (a box left empty, a file that is too large, the
// certificate and the key in each other's boxes); the server reads both
// and says the rest in plain words. The key goes to this server only, once:
// the form forgets it when the server has answered.

// As the server caps each (owncert.MaxPEM).
export const maxPemBytes = 64 * 1024;

const english: Say = (text, params) => text.replace(/\{(\w+)\}/g, (whole, name: string) => params && name in params ? String(params[name]) : whole);

export type PemBox = "certificate" | "key";

const bytes = (text: string) => new TextEncoder().encode(text).length;
const holdsKey = (text: string) => /-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(text);
const holdsCertificate = (text: string) => text.includes("-----BEGIN CERTIFICATE-----");

// Why the text in one box cannot be sent yet, or undefined.
export function checkPem(box: PemBox, text: string, say: Say = english): string | undefined {
  const value = text.trim();
  if (!value) return box === "certificate" ? say("Paste the certificate, or choose its file.") : say("Paste the private key, or choose its file.");
  if (bytes(text) > maxPemBytes) return say("This is larger than 64 KB, so it is not a certificate or a key. Choose the file your certificate provider gave you.");
  if (box === "certificate") {
    if (holdsKey(value)) return say("This box holds a private key. Put it in the Private key box, and the certificate here.");
    if (!holdsCertificate(value)) return say("Paste the certificate in PEM form: the text that starts with -----BEGIN CERTIFICATE-----.");
    return undefined;
  }
  if (!holdsKey(value)) {
    return holdsCertificate(value)
      ? say("This box holds a certificate. Put it in the Certificate box, and the private key here.")
      : say("Paste the private key in PEM form: the text that starts with -----BEGIN PRIVATE KEY----- or a similar line.");
  }
  if (value.includes("ENCRYPTED PRIVATE KEY") || /Proc-Type:\s*4,ENCRYPTED/.test(value)) return say("This key has a passphrase. Remove it on your computer first, then paste the key without it.");
  return undefined;
}

// A file chosen in a box is read as text; one that is too large is not
// read at all.
export function fileTooLarge(size: number): boolean {
  return size > maxPemBytes;
}

// The certificate's end, in words, from the website's https.
export function ownEnds(notAfter: string, now: Date, locale?: string): { day: string; ended: boolean; daysLeft: number } | undefined {
  const until = new Date(notAfter);
  if (!notAfter || Number.isNaN(until.getTime())) return undefined;
  const day = (globalThis.panelDate ?? String)(new Intl.DateTimeFormat(locale ?? globalThis.panelLocale, { year: "numeric", month: "long", day: "numeric", timeZone: "UTC" }).format(until));
  const left = until.getTime() - now.getTime();
  return { day, ended: left <= 0, daysLeft: Math.ceil(left / 86_400_000) };
}

// What the page says of the certificate's end: that the panel does not
// renew it, and from 30 days before its end that a new one is needed.
export function ownEndWords(own: Pick<WebsiteOwnCertificate, "free_asked">, ends: { day: string; ended: boolean; daysLeft: number } | undefined, say: Say = english): string {
  if (own.free_asked) return say("A free certificate was asked for. This certificate stays in force until the free one is installed, usually within a few minutes once the domains point here.");
  if (!ends) return say("The panel does not renew your own certificate.");
  if (ends.ended) return say("It ended on {day}, so visitors get a security warning. Install a new one below, or go back to a free certificate.", { day: ends.day });
  if (ends.daysLeft <= 30) return say("It ends on {day}. The panel does not renew your own certificate: install a new one before then, or go back to a free certificate.", { day: ends.day });
  return say("It ends on {day}. The panel does not renew your own certificate.", { day: ends.day });
}
