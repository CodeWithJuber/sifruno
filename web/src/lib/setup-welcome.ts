import type { Problem } from "@/components/problem-alert";
import { setupLinkHours } from "./new-customer";
import { hostLabel, hostLabelStart, serverWordsForCustomer } from "./your-host";

// What a customer reads about its own login at the start: the setup page's
// refusals, the welcome when setup is finished, the words a turned-off login
// gets on Account, and the message an admin copies to send with a setup
// link. Pure pieces, so node tests check them without a browser.
//
// hostName is the host's name as the admin set it (useHostName), or
// undefined: every sentence then keeps the generic "your host".

// ---- The panel's address ------------------------------------------------------

// Where a customer signs in from now on: the origin of the page it is on, or
// of its setup link, in full ("https://panel.example.com:2083"). undefined
// for anything but a whole http(s) address.
export function signInAddress(url: string): string | undefined {
  let parsed: URL;
  try { parsed = new URL(url); } catch { return undefined; }
  return parsed.protocol === "https:" || parsed.protocol === "http:" ? parsed.origin : undefined;
}

// ---- The setup page's refusals ------------------------------------------------

// A server's reason as the person on the setup page reads it. Setup's
// answers hand a step to "whoever sent it" (the link) and, like the rest
// of the panel, to "whoever runs this server"; both are the host, by its
// name when the admin set one (GLOSSARY.md, Your host).
export function setupReasonForCustomer(text: string, hostName?: string): string {
  return serverWordsForCustomer(text, hostName)
    .replace(/\b([Ww])hoever sent (it|the link)\b/g, (_, w: string) => w === "W" ? hostLabelStart(hostName) : hostLabel(hostName));
}

// What stopped the setup, in the panel's three parts, from the server's
// answer: its HTTP status (0 when none came), its error code and its
// reason. The next step that needs the host names it.
export function setupRefusal(status: number, code: string, message: string, hostName?: string): Problem {
  const host = hostLabel(hostName);
  const why = setupReasonForCustomer(message, hostName);
  const technical = `HTTP ${status || "none"}${code ? ` (${code})` : ""}`;
  switch (code) {
    case "setup_link_invalid": return { what: "This setup link does not work", why, next: `Ask ${host} for a new link, then open the new one. If it was for an admin login, ask another admin for a new one, or run panelctl admin reset on the server.`, technical, status };
    case "rate_limited": return { what: "Too many tries", why, next: "Wait a minute, then open the link again.", technical, status };
    case "origin_not_allowed": return { what: "Setup was refused", why, next: "Open the link exactly as you got it, in the browser's address bar.", technical, status };
    case "connection_failed": return { what: "Setup stopped", why, next: "Check that this device is online, then try again.", technical, status: 0 };
    default: return { what: "Setup stopped", why, next: `Try again in a minute. If it keeps failing, tell ${host}.`, technical, status };
  }
}

// What /sign-in does with a link. Opening it signs the browser in as that
// customer, which would silently replace whoever is signed in already (a
// link can be sent to anyone), so a session present means ask first.
export type SignInStep = "missing" | "ask" | "go";
export function signInLinkStep(hasToken: boolean, session: unknown): SignInStep {
  if (!hasToken) return "missing";
  return session ? "ask" : "go";
}

// Who a session is, for the question above.
export function signedInAs(session: { username?: string }): string {
  return session.username ?? "this browser's login";
}

// What stopped a sign-in from the control panel link, in three parts. The
// panel's reason already says what to do; the next step names the host.
export function signInLinkRefusal(status: number, code: string, message: string, hostName?: string): Problem {
  const host = hostLabel(hostName);
  const why = setupReasonForCustomer(message, hostName);
  const technical = `HTTP ${status || "none"}${code ? ` (${code})` : ""}`;
  switch (code) {
    case "sign_in_link_invalid": return { what: "This sign-in link does not work", why, next: "Go back to where you opened it and open the panel from there again, or sign in with your password.", technical, status };
    case "rate_limited": return { what: "Too many tries", why, next: "Wait a minute, then open the panel from where you came.", technical, status };
    case "connection_failed": return { what: "Sign-in stopped", why, next: "Check that this device is online, then open the panel again.", technical, status: 0 };
    default: return { what: "Sign-in stopped", why, next: `Try again in a minute. If it keeps failing, tell ${host}.`, technical, status };
  }
}

// What stopped a new password from an emailed link, in three parts. The
// link alone is never enough, so a lost phone is the host's to help with.
export function newPasswordRefusal(status: number, code: string, message: string, hostName?: string): Problem {
  const host = hostLabel(hostName);
  const why = setupReasonForCustomer(message, hostName);
  const technical = `HTTP ${status || "none"}${code ? ` (${code})` : ""}`;
  switch (code) {
    case "rate_limited": return { what: "Too many tries", why, next: "Wait a minute, then try again.", technical, status };
    case "connection_failed": return { what: "The password was not changed", why, next: "Check that this device is online, then try again.", technical, status: 0 };
    case "password_changed": return { what: "Your password was changed", why, next: "Sign in with the new password and a new code from your app.", technical, status };
    case "password_reset_off": return { what: "This link does not work", why, next: `Ask ${host} for a new setup link.`, technical, status };
    case "": case "reset_link_invalid": return { what: "This link does not work", why, next: `Ask for a new link on the sign-in page, or ask ${host} for a new setup link.`, technical, status };
    default: return { what: "The password was not changed", why, next: `Try again in a minute. If it keeps failing, tell ${host}.`, technical, status };
  }
}

// The next step when the address has no setup code after its #, and the way
// on for someone whose setup is already finished (a bookmark of /setup).
export function missingLinkNext(hostName?: string): string {
  return `open the link again from the message you got, or ask ${hostLabel(hostName)} for a new one.`;
}
export const alreadySetUp = "Already set up your login? Sign in at";

// ---- The welcome --------------------------------------------------------------

export const welcomeHeading = "Your login is ready";
// Before the username, by whether this browser is signed in with it now (a
// reload, or Back after signing out, shows the welcome again).
export function welcomeWho(signedIn: boolean): string {
  return signedIn ? "You are signed in as" : "Your username is";
}
export const nextTimeTitle = "Sign in here next time";
export const bookmarkLine = "Bookmark this address, or save it in your password manager with your password. The setup link does not work again.";
export const eachTimeTitle = "What you need each time";
// What each sign-in asks for, in order; value is shown as typed.
export function eachTimeNeeds(username: string): { label: string; value?: string }[] {
  return [
    { label: "Your username", value: username },
    { label: "Your password" },
    { label: "The 6-digit code from the authenticator app you just connected" },
  ];
}
export const passkeyLine = "A passkey is quicker: it replaces the password and the code on the device that keeps it. You can add one on Account.";
export const lostTitle = "If you lose your phone or password";
export function lostLine(hostName?: string): string {
  return `Ask ${hostLabel(hostName)} for a new setup link. With it you choose a new password and connect your authenticator app again.`;
}
export const toWebsites = "Go to your websites";
export const toAccount = "Add a passkey on Account";

// What a copy button says after a press. what names the thing copied ("The
// address"); where says where it is selected for the keyboard when the
// clipboard refused it.
export function copyOutcome(copied: boolean, what: string, where = "is selected"): string {
  return copied ? "Copied" : `Copy failed. ${what} ${where}: press Ctrl+C or ⌘C.`;
}

// The finished setup, kept for this browser tab (sessionStorage): the shell
// mounts the setup page again when it signs the new login in, without the
// link, and a reload or Back comes to /setup again. The router replaces
// the history entry's state as it signs in, so the tab's storage keeps it.
// Only the username is kept; it is not a secret. A storage the browser
// refuses keeps nothing, and these say so instead of throwing.
type TabStorage = Pick<Storage, "getItem" | "setItem" | "removeItem">;
export const welcomeKey = "sifruno-setup-welcome";
// The rule of validUsername in customers-api.ts.
const usernamePattern = /^[a-z][a-z0-9._-]{2,31}$/;

export function keepWelcome(storage: TabStorage | undefined, username: string): boolean {
  try { storage?.setItem(welcomeKey, username); return storage?.getItem(welcomeKey) === username; } catch { return false; }
}

export function keptWelcome(storage: TabStorage | undefined): string | undefined {
  let username: string | null | undefined;
  try { username = storage?.getItem(welcomeKey); } catch { return undefined; }
  return typeof username === "string" && usernamePattern.test(username) ? username : undefined;
}

export function forgetWelcome(storage: TabStorage | undefined): void {
  try { storage?.removeItem(welcomeKey); } catch { /* Nothing was kept. */ }
}

// ---- A turned-off login on Account --------------------------------------------

// A customer whose login was turned off or removed cannot sign in again on
// its own: only its host can turn sign-in on or send a new setup link. The
// same words as the customer's sessions list (own-sessions.ts).
export function loginOffWords(hostName?: string): { why: string; next: string } {
  return {
    why: "Sign-in is off for your login, or your login was removed, so this browser was signed out.",
    next: `Ask ${hostLabel(hostName)} to turn sign-in on again or to send you a new setup link.`,
  };
}

// ---- The admin's message --------------------------------------------------------

// A message the admin copies and sends to the customer with its setup link,
// built from what the link step shows: the customer's name when the admin
// kept one (else the username), the link, that it works once for
// setupLinkHours, the authenticator app they need, their username, and
// where they sign in afterwards (the link's own address). Plain text, so
// it pastes into any email or chat. The link is a credential until used,
// so the message asks them to keep it to themselves.
export function setupMessage({ username, name, link }: { username: string; name?: string; link: string }): string {
  const greeting = (name ?? "").trim() || username;
  const address = signInAddress(link);
  return [
    `Hello ${greeting},`,
    "",
    "Your login to your website panel is ready to set up. Open this link to choose a password and connect an authenticator app:",
    link,
    "",
    `The link works once, and only for ${setupLinkHours} hours. Before you open it, have an authenticator app on your phone, such as Google Authenticator, Microsoft Authenticator or 1Password.`,
    "",
    `Your username is ${username}.`,
    ...address ? ["", `After setup, sign in here: ${address}`] : [],
    "",
    "Keep this message to yourself: whoever opens the link first gets the login.",
  ].join("\n");
}
