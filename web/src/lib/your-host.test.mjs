// The words for a customer's host, with synthetic values; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./your-host.ts", import.meta.url), "utf8");
const words = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

test("says who can act, as one sentence", () => {
  assert.equal(words.onlyYourHostCan("resume this website"), "Only your host can resume this website.");
  assert.equal(words.onlyYourHostCan(" change the PHP version. "), "Only your host can change the PHP version.");
});

test("gives the admin its own next step and a customer one it can take", () => {
  assert.equal(words.nextStepFor(false, "Resume the website in Settings."), "Resume the website in Settings.");
  assert.equal(words.nextStepFor(true, "Resume the website in Settings."), "Contact your host.");
  assert.equal(words.nextStepFor(true, "Open Server.", words.onlyYourHostCan("restart PHP")), "Only your host can restart PHP.");
});

test("a customer's step never names an admin screen by default", () => {
  for (const screen of ["Settings", "Server", "Customers", "Security"]) assert.ok(!words.contactYourHost.includes(screen));
  assert.ok(words.contactYourHost.includes(words.yourHost));
});

test("names the host when the admin set a name, and keeps the words otherwise", () => {
  assert.equal(words.hostLabel("HostLelo"), "HostLelo (your host)");
  assert.equal(words.hostLabel(""), "your host");
  assert.equal(words.hostLabel(undefined), "your host");
  assert.equal(words.hostLabel("   "), "your host");
  // The fixed words keep their meaning for the screens that use them.
  assert.equal(words.yourHost, "your host");
  assert.equal(words.contactYourHost, "Contact your host.");
});

test("each sentence names the host when a name is given, and keeps today's words without one", () => {
  assert.equal(words.onlyYourHostCan("resume it", "HostLelo"), "Only HostLelo (your host) can resume it.");
  assert.equal(words.onlyYourHostCan("resume it", ""), "Only your host can resume it.");
  assert.equal(words.onlyYourHostCan("resume it", undefined), "Only your host can resume it.");
  assert.equal(words.contactHost("HostLelo"), "Contact HostLelo (your host).");
  assert.equal(words.contactHost(), words.contactYourHost);
  assert.equal(words.contactHost("  "), words.contactYourHost);
  assert.equal(words.hostLabelStart("HostLelo"), "HostLelo (your host)");
  assert.equal(words.hostLabelStart(), "Your host");
  // A name in another script keeps its letters and its place.
  assert.equal(words.onlyYourHostCan("check it", "होस्टलेलो"), "Only होस्टलेलो (your host) can check it.");
});

test("the name in use is the one the host's card shows: the same check as contactView", async () => {
  const contactSource = readFileSync(new URL("./host-contact.ts", import.meta.url), "utf8");
  const contact = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(contactSource, { mode: "transform" })).toString("base64")}`);
  const names = ["HostLelo", "", " HostLelo", "HostLelo ", "Host\nLelo", "Host\u0085Lelo", " Host", "Host　", "a".repeat(80), "a".repeat(81),
    "ह".repeat(26), "ह".repeat(27), "Café & Co.", "مضيف", "🙂".repeat(20), "🙂".repeat(21), " ".repeat(4000) + "x"];
  for (const name of names) {
    assert.equal(words.hostNameOf({ name }), contact.contactView({ name, email: "", phone: "", url: "" }).name, JSON.stringify(name.slice(0, 20)));
  }
  assert.equal(words.hostNameOf(undefined), undefined);
  assert.equal(words.hostNameOf({ name: 7 }), undefined);
});

test("a server's reason names the host where it hands a step to whoever runs the server", () => {
  const disk = "The server's disk is full, so nothing was written. Ask whoever runs this server to free space.";
  assert.equal(words.serverWordsForCustomer(disk), "The server's disk is full, so nothing was written. Ask your host to free space.");
  assert.equal(words.serverWordsForCustomer(disk, "HostLelo"), "The server's disk is full, so nothing was written. Ask HostLelo (your host) to free space.");
  // At the start of a sentence, with a capital.
  const suspended = "This website is suspended, so its files can be looked at and downloaded but not changed. Whoever runs this server can resume it.";
  assert.equal(words.serverWordsForCustomer(suspended), "This website is suspended, so its files can be looked at and downloaded but not changed. Your host can resume it.");
  assert.equal(words.serverWordsForCustomer(suspended, "HostLelo"), "This website is suspended, so its files can be looked at and downloaded but not changed. HostLelo (your host) can resume it.");
  // Every mention, and nothing else: the server's other words stay as sent.
  const twice = "Whoever runs this server can check it. Or ask whoever runs this server again.";
  assert.equal(words.serverWordsForCustomer(twice), "Your host can check it. Or ask your host again.");
  const plain = "The website's disk quota is full, so nothing was written.";
  assert.equal(words.serverWordsForCustomer(plain), plain);
  assert.equal(words.serverWordsForCustomer(""), "");
  // A name that looks like a replacement pattern is shown as written.
  assert.equal(words.serverWordsForCustomer("Ask whoever runs this server.", "$& Co"), "Ask $& Co (your host).");
});
