// What a customer reads at the start of its login (the setup page's
// refusals, the welcome, a turned-off login on Account) and the message an
// admin copies with a setup link, with synthetic values; no server or state.
// The setup link's secret is 43 letters "s".
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const hostURL = moduleURL(read("./your-host.ts"));
const jobURL = moduleURL(read("./new-customer.ts"));
const welcome = await import(moduleURL(read("./setup-welcome.ts").replace('"./your-host"', JSON.stringify(hostURL)).replace('"./new-customer"', JSON.stringify(jobURL))));

const link = `https://panel.example.com:2083/setup#${"s".repeat(43)}`;
// Phrases GLOSSARY.md retires for the host (Your host, Avoid).
const retired = /whoever runs this server|whoever gave you|whoever sent|hosting provider|server's owner/i;

test("the panel's address is the origin of the page or link, in full", () => {
  assert.equal(welcome.signInAddress(link), "https://panel.example.com:2083");
  assert.equal(welcome.signInAddress("https://panel.example.com/setup"), "https://panel.example.com");
  assert.equal(welcome.signInAddress("http://203.0.113.10:8080/setup?x=1"), "http://203.0.113.10:8080");
  assert.equal(welcome.signInAddress("https://bücher.example/setup"), "https://xn--bcher-kva.example");
  for (const bad of ["", "/setup", "panel.example.com", "file:///setup", "javascript:alert(1)", "data:text/plain,x"]) {
    assert.equal(welcome.signInAddress(bad), undefined, bad);
  }
});

test("a setup refusal names the host when the admin set a name, and keeps the generic words without one", () => {
  const invalid = "This setup link does not work. It may be cut short, already used, turned off, or more than a day old. Ask whoever sent it for a new link.";
  const named = welcome.setupRefusal(404, "setup_link_invalid", invalid, "HostLelo");
  assert.deepEqual(named, {
    what: "This setup link does not work",
    why: "This setup link does not work. It may be cut short, already used, turned off, or more than a day old. Ask HostLelo (your host) for a new link.",
    // The page cannot tell whose dead link it is, so a server's own admin
    // reads how to get another too.
    next: "Ask HostLelo (your host) for a new link, then open the new one. If it was for an admin login, ask another admin for a new one, or run panelctl admin reset on the server.",
    technical: "HTTP 404 (setup_link_invalid)",
    status: 404,
  });
  const generic = welcome.setupRefusal(404, "setup_link_invalid", invalid);
  assert.equal(generic.next, "Ask your host for a new link, then open the new one. If it was for an admin login, ask another admin for a new one, or run panelctl admin reset on the server.");
  assert.equal(generic.why.endsWith("Ask your host for a new link."), true, generic.why);

  const unsaved = "Your login could not be saved on the server, so nothing changed. Try again; if it keeps failing, tell whoever sent the link.";
  const failed = welcome.setupRefusal(503, "operator_unavailable", unsaved, "HostLelo");
  assert.equal(failed.what, "Setup stopped");
  assert.equal(failed.why, "Your login could not be saved on the server, so nothing changed. Try again; if it keeps failing, tell HostLelo (your host).");
  assert.equal(failed.next, "Try again in a minute. If it keeps failing, tell HostLelo (your host).");
  assert.equal(welcome.setupRefusal(503, "operator_unavailable", unsaved).next, "Try again in a minute. If it keeps failing, tell your host.");
  // At the start of a sentence the generic words start with a capital.
  assert.equal(welcome.setupReasonForCustomer("Whoever sent it can make a new one."), "Your host can make a new one.");
  assert.equal(welcome.setupReasonForCustomer("Whoever runs this server can help.", "HostLelo"), "HostLelo (your host) can help.");

  for (const name of [undefined, "HostLelo"]) {
    for (const [status, code, message] of [[404, "setup_link_invalid", invalid], [503, "operator_unavailable", unsaved], [500, "", "Ask whoever runs this server."]]) {
      const p = welcome.setupRefusal(status, code, message, name);
      assert.doesNotMatch(`${p.why} ${p.next}`, retired, `${code} ${name}`);
    }
  }
});

test("the other refusals keep their steps, and the technical line is the same as before", () => {
  assert.deepEqual(welcome.setupRefusal(429, "rate_limited", "Too many tries.", "HostLelo"), { what: "Too many tries", why: "Too many tries.", next: "Wait a minute, then open the link again.", technical: "HTTP 429 (rate_limited)", status: 429 });
  assert.deepEqual(welcome.setupRefusal(403, "origin_not_allowed", "Open the setup link in the browser at the panel's own address."), { what: "Setup was refused", why: "Open the setup link in the browser at the panel's own address.", next: "Open the link exactly as you got it, in the browser's address bar.", technical: "HTTP 403 (origin_not_allowed)", status: 403 });
  const offline = welcome.setupRefusal(0, "connection_failed", "The panel did not answer.");
  assert.equal(offline.status, 0);
  assert.equal(offline.technical, "HTTP none (connection_failed)");
  assert.equal(offline.next, "Check that this device is online, then try again.");
  assert.equal(welcome.setupRefusal(500, "", "Broken.").technical, "HTTP 500");
});

test("a link without its code says to ask the host, by name when set, and how to sign in when setup is done", () => {
  assert.equal(welcome.missingLinkNext(), "open the link again from the message you got, or ask your host for a new one.");
  assert.equal(welcome.missingLinkNext("HostLelo"), "open the link again from the message you got, or ask HostLelo (your host) for a new one.");
  assert.equal(welcome.alreadySetUp, "Already set up your login? Sign in at");
});

test("the welcome says what each sign-in needs and who to ask, by name when set", () => {
  assert.equal(welcome.welcomeHeading, "Your login is ready");
  assert.equal(welcome.welcomeWho(true), "You are signed in as");
  assert.equal(welcome.welcomeWho(false), "Your username is");
  assert.equal(welcome.nextTimeTitle, "Sign in here next time");
  assert.match(welcome.bookmarkLine, /^Bookmark this address/);
  assert.deepEqual(welcome.eachTimeNeeds("alice"), [
    { label: "Your username", value: "alice" },
    { label: "Your password" },
    { label: "The 6-digit code from the authenticator app you just connected" },
  ]);
  assert.match(welcome.passkeyLine, /passkey.*replaces the password and the code.*Account/);
  assert.equal(welcome.lostLine("HostLelo"), "Ask HostLelo (your host) for a new setup link. With it you choose a new password and connect your authenticator app again.");
  assert.equal(welcome.lostLine(), "Ask your host for a new setup link. With it you choose a new password and connect your authenticator app again.");
  assert.equal(welcome.lostLine("  "), welcome.lostLine());
  for (const words of [welcome.bookmarkLine, welcome.passkeyLine, welcome.lostLine(), welcome.lostLine("HostLelo"), welcome.toWebsites, welcome.toAccount]) {
    assert.doesNotMatch(words, retired);
    // GLOSSARY.md: no TOTP, 2FA or OTP; the device is a passkey, not a security key.
    assert.doesNotMatch(words, /\bTOTP\b|\b2FA\b|\bOTP\b|security key/);
  }
});

test("a copy says it worked, or where the text is selected for the keyboard", () => {
  assert.equal(welcome.copyOutcome(true, "The address"), "Copied");
  assert.equal(welcome.copyOutcome(false, "The address"), "Copy failed. The address is selected: press Ctrl+C or ⌘C.");
  assert.equal(welcome.copyOutcome(false, "The message", "is selected below"), "Copy failed. The message is selected below: press Ctrl+C or ⌘C.");
});

test("the finished setup is kept for the tab, and a refused storage keeps nothing without throwing", () => {
  const store = new Map();
  const storage = { getItem: (k) => store.has(k) ? store.get(k) : null, setItem: (k, v) => { store.set(k, String(v)); }, removeItem: (k) => { store.delete(k); } };
  assert.equal(welcome.keptWelcome(storage), undefined);
  assert.equal(welcome.keepWelcome(storage, "alice"), true);
  assert.deepEqual([...store], [["sifruno-setup-welcome", "alice"]], "only the username, under one key");
  assert.equal(welcome.keptWelcome(storage), "alice");
  welcome.forgetWelcome(storage);
  assert.equal(welcome.keptWelcome(storage), undefined);
  // A value that is not a username, put there by anything else, is not shown.
  for (const bad of ["", "Alice", "a", "<b>x</b>", "a".repeat(33), "alice\n"]) {
    store.set("sifruno-setup-welcome", bad);
    assert.equal(welcome.keptWelcome(storage), undefined, JSON.stringify(bad));
  }
  const refusing = { getItem: () => { throw new DOMException("denied", "SecurityError"); }, setItem: () => { throw new DOMException("full", "QuotaExceededError"); }, removeItem: () => { throw new DOMException("denied", "SecurityError"); } };
  assert.equal(welcome.keepWelcome(refusing, "alice"), false);
  assert.equal(welcome.keptWelcome(refusing), undefined);
  assert.doesNotThrow(() => welcome.forgetWelcome(refusing));
  assert.equal(welcome.keepWelcome(undefined, "alice"), false);
  assert.equal(welcome.keptWelcome(undefined), undefined);
});

test("a turned-off login is told its host can turn sign-in on, never to sign in again", () => {
  assert.deepEqual(welcome.loginOffWords("HostLelo"), {
    why: "Sign-in is off for your login, or your login was removed, so this browser was signed out.",
    next: "Ask HostLelo (your host) to turn sign-in on again or to send you a new setup link.",
  });
  const generic = welcome.loginOffWords();
  assert.equal(generic.next, "Ask your host to turn sign-in on again or to send you a new setup link.");
  assert.doesNotMatch(`${generic.why} ${generic.next}`, /sign in again|Reload/);
});

test("the admin's message greets by the name kept, else the username, and holds every fact the customer needs", () => {
  const named = welcome.setupMessage({ username: "alice", name: "Alice Baker", link });
  const lines = named.split("\n");
  assert.equal(lines[0], "Hello Alice Baker,");
  assert.equal(lines.filter((line) => line === link).length, 1, "the link stands on a line of its own, once");
  assert.match(named, /works once, and only for 24 hours/);
  assert.match(named, /authenticator app on your phone/);
  assert.match(named, /Your username is alice\./);
  assert.match(named, /After setup, sign in here: https:\/\/panel\.example\.com:2083$/m);
  assert.match(named, /Keep this message to yourself/);
  assert.doesNotMatch(named, retired);
  assert.doesNotMatch(named, /\bTOTP\b|\b2FA\b|\bOTP\b/);
  assert.equal(named, [
    "Hello Alice Baker,",
    "",
    "Your login to your website panel is ready to set up. Open this link to choose a password and connect an authenticator app:",
    link,
    "",
    "The link works once, and only for 24 hours. Before you open it, have an authenticator app on your phone, such as Google Authenticator, Microsoft Authenticator or 1Password.",
    "",
    "Your username is alice.",
    "",
    "After setup, sign in here: https://panel.example.com:2083",
    "",
    "Keep this message to yourself: whoever opens the link first gets the login.",
  ].join("\n"));

  assert.equal(welcome.setupMessage({ username: "alice", name: "", link }).split("\n")[0], "Hello alice,");
  assert.equal(welcome.setupMessage({ username: "alice", link }).split("\n")[0], "Hello alice,");
  assert.equal(welcome.setupMessage({ username: "alice", name: "   ", link }).split("\n")[0], "Hello alice,");
  // An address the link does not give leaves the sign-in line out rather than guess one.
  const relative = welcome.setupMessage({ username: "alice", link: `/setup#${"s".repeat(43)}` });
  assert.doesNotMatch(relative, /sign in here/);
});

test("a sign-in link refusal reads the panel's reason, names the host only for other failures, and never echoes a link", () => {
  const reason = "This sign-in link does not work. It works once and for one minute only, or the login it was made for has changed. Go back to where you opened it and open the panel from there again.";
  assert.deepEqual(welcome.signInLinkRefusal(404, "sign_in_link_invalid", reason, "HostLelo"), {
    what: "This sign-in link does not work",
    why: reason,
    next: "Go back to where you opened it and open the panel from there again, or sign in with your password.",
    technical: "HTTP 404 (sign_in_link_invalid)",
    status: 404,
  });
  assert.equal(welcome.signInLinkRefusal(429, "rate_limited", "Too many tries.").what, "Too many tries");
  assert.equal(welcome.signInLinkRefusal(0, "connection_failed", "offline").status, 0);
  assert.match(welcome.signInLinkRefusal(500, "", "boom", "HostLelo").next, /tell HostLelo \(your host\)/);
  assert.doesNotMatch(JSON.stringify(welcome.signInLinkRefusal(404, "sign_in_link_invalid", reason)), /#/);
});

test("a sign-in link asks first when someone is signed in, goes at once when nobody is, and needs its code", () => {
  const admin = { authenticated: true, username: "juber", role: "admin" };
  assert.equal(welcome.signInLinkStep(true, admin), "ask");
  assert.equal(welcome.signInLinkStep(true, { authenticated: true, role: "admin" }), "ask");
  assert.equal(welcome.signInLinkStep(true, null), "go");
  assert.equal(welcome.signInLinkStep(true, undefined), "go");
  assert.equal(welcome.signInLinkStep(false, admin), "missing");
  assert.equal(welcome.signInLinkStep(false, null), "missing");
  assert.equal(welcome.signedInAs(admin), "juber");
  assert.equal(welcome.signedInAs({}), "this browser's login");
});

// The server writes the email that brings a setup link (setupLinkText in
// internal/api/outgoing_email.go); its test reads the same file.
test("the emailed message and the copied one say the same", () => {
  assert.equal(`${welcome.setupMessage({ username: "alice", name: "Alice Baker", link: "https://panel.example.test:2083/setup#LINK" })}\n`, read("../../../internal/api/testdata/setup-email.txt"));
});

test("what stopped a new password from an emailed link, and the next step", () => {
  assert.deepEqual(welcome.newPasswordRefusal(404, "reset_link_invalid", "This link was used.", "HostLelo"), { what: "This link does not work", why: "This link was used.", next: "Ask for a new link on the sign-in page, or ask HostLelo (your host) for a new setup link.", technical: "HTTP 404 (reset_link_invalid)", status: 404 });
  assert.equal(welcome.newPasswordRefusal(409, "password_changed", "x").what, "Your password was changed");
  assert.equal(welcome.newPasswordRefusal(409, "password_reset_off", "x").next, "Ask your host for a new setup link.");
  assert.equal(welcome.newPasswordRefusal(429, "rate_limited", "x").next, "Wait a minute, then try again.");
  assert.equal(welcome.newPasswordRefusal(0, "connection_failed", "x").what, "The password was not changed");
  assert.match(welcome.newPasswordRefusal(503, "operator_unavailable", "x").next, /tell your host\.$/);
});
