// The Backups page's words for the websites' last backups (backup-status.ts)
// and the reading of the server's list (site-backups-api.ts). The answers
// are in the shape the Go server sends (internal/api/backup_websites.go,
// captured from its test). Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const formatURL = moduleURL(read("./format.ts"));
const apiURL = moduleURL(read("./site-backups-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const api = await import(apiURL);
// The age rule is the website page's (site-page.ts backupDaysOld), shared with Home.
const websitesURL = moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)));
const toolsURL = moduleURL(read("./site-tools-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const pageURL = moduleURL(read("./site-page.ts").replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-tools-api"', JSON.stringify(toolsURL)).replaceAll('"./site-backups-api"', JSON.stringify(apiURL)));
const page = await import(pageURL);
const model = await import(moduleURL(read("./backup-status.ts").replaceAll('"./site-backups-api"', JSON.stringify(apiURL)).replaceAll('"./site-page"', JSON.stringify(pageURL))));

const id = (c) => c.repeat(32);
const failedBeta = {
  account_id: id("b"), domain: "beta.example.com", status: "failed", finished_at: "2026-12-12T00:40:47.523556462Z", actor: "scheduler",
  reason: "There is not enough free disk space on this server, so nothing was backed up.",
  next: "Free up disk space on this server, then back up the website again.",
  technical: "step: space\nfree up disk space on the server, then try again\nThe server has less than 2.0 GiB of disk free.",
};
const failedShop = {
  account_id: id("a"), domain: "example.com", status: "failed", finished_at: "2026-12-12T00:40:47.523247376Z", actor: "local-operator",
  reason: "The backup storage server could not be reached, so nothing was backed up.",
  next: "Check the storage server's address, user and host key on this page, and that this server's backup key is installed for that user, then back up the website again.",
  technical: "step: connect\nssh: connect to host backup.example.com port 22: Connection refused",
};
const never = { account_id: id("c"), domain: "new.example.com", status: "never", finished_at: null, actor: "", reason: "", next: "", technical: "" };
const ok = (c, domain) => ({ account_id: id(c), domain, status: "succeeded", finished_at: "2026-12-12T00:40:47.523845456Z", actor: "scheduler", reason: "", next: "", technical: "" });
const storage = (extra = {}) => ({
  $schema: "http://127.0.0.1:8080/BackupStorage.json", ready: true, public_key: "ssh-ed25519 AAAA sifruno-backup", configured: true,
  target: { host: "backup.example.test", port: 22, user: "sifbackup", path: "/srv/restic", host_keys: ["ssh-ed25519 AAAA"] },
  password_saved: true, nightly_at: "02:30", timezone: "Etc/UTC", last_drill: null, last_prune: null,
  websites: [failedBeta, failedShop, never, ok("d", "ok.example.com")], websites_error: "", ...extra,
});
// The answers' times are fixed, so the reader's clock is too: 8 hours after
// the last night's backups.
const now = new Date("2026-12-12T09:00:00Z");
const parsed = (extra) => {
  const value = api.parseBackupStorage(storage(extra));
  assert.ok(value, "the answer parses");
  return value;
};

test("each website whose last backup failed is named with when, why, the next step and its account", () => {
  const status = model.backupStatus(parsed(), now);
  assert.equal(status.failed.length, 2);
  assert.deepEqual(status.failed.map((f) => [f.domain, f.accountId]), [["beta.example.com", id("b")], ["example.com", id("a")]]);
  const [beta, shop] = status.failed;
  assert.match(beta.when, /^The nightly backup failed on .+2026.+\.$/);
  assert.match(shop.when, /^A backup started by an admin failed on .+\.$/);
  assert.equal(beta.why, failedBeta.reason);
  assert.equal(beta.next, failedBeta.next);
  assert.equal(shop.technical, failedShop.technical);
  assert.equal(status.tone, "danger");
  assert.equal(status.line, "2 failed, 1 not backed up yet, 1 succeeded");
  assert.deepEqual(status.never, [{ accountId: id("c"), domain: "new.example.com" }]);
  assert.equal(model.failedHeading(2), "2 websites' last backups failed");
  assert.equal(model.failedHeading(1), "1 website's last backup failed");
});

test("nothing extra when all is well: one line in the facts", () => {
  const all = model.backupStatus(parsed({ websites: [ok("a", "a.example.com"), ok("b", "b.example.com"), ok("c", "c.example.com")] }), now);
  assert.deepEqual(all, { failed: [], never: [], old: [], tone: "success", line: "All 3 websites' last backups succeeded" });
  assert.equal(model.backupStatus(parsed({ websites: [ok("a", "a.example.com")] }), now).line, "The website's last backup succeeded");
  const fresh = model.backupStatus(parsed({ websites: [ok("a", "a.example.com"), never] }), now);
  assert.equal(fresh.failed.length, 0);
  assert.equal(fresh.tone, "neutral");
  assert.equal(fresh.line, "1 not backed up yet, 1 succeeded");
  assert.equal(model.neverLine(fresh.never), "Not backed up yet: new.example.com.");
  assert.equal(model.neverLine(["a", "b", "c", "d", "e"].map((c) => ({ accountId: id(c), domain: c }))), "Not backed up yet: a, b, c and 2 more.");
  assert.equal(model.neverLine([]), "");
});

// Each website the facts name is a link to its Backups tab, as each failed
// one is: the named ones only, at most three, then how many more, as
// before.
test("the websites named in the facts each carry the account their Backups tab opens", () => {
  const nev = ["a", "b", "c", "d", "e"].map((c) => ({ accountId: id(c), domain: `${c}.example.com` }));
  const parts = model.neverParts(nev);
  assert.equal(parts.lead, "Not backed up yet: ");
  assert.deepEqual(parts.names.map((n) => [n.accountId, n.domain, n.note]), [[id("a"), "a.example.com", ""], [id("b"), "b.example.com", ""], [id("c"), "c.example.com", ""]]);
  assert.deepEqual([parts.more, parts.tail], [" and 2 more", "."]);
  assert.equal(model.partsText(parts), model.neverLine(nev));
  assert.deepEqual(model.neverParts(nev.slice(0, 2)).more, "");
  const old = [3, 4, 5, 6].map((days, i) => ({ accountId: id(String(i)), domain: `${i}.example.com`, days }));
  const oldParts = model.oldParts(old);
  assert.equal(oldParts.lead, "Not backed up for over 2 days: ");
  assert.deepEqual(oldParts.names.map((n) => [n.accountId, n.domain, n.note]), [[id("0"), "0.example.com", " (3 days)"], [id("1"), "1.example.com", " (4 days)"], [id("2"), "2.example.com", " (5 days)"]]);
  assert.deepEqual([oldParts.more, oldParts.tail], [" and 1 more", ". Back each one up from its Backups tab."]);
  assert.equal(model.partsText(oldParts), model.oldLine(old));
  assert.equal(model.oldParts(old.slice(0, 1)).tail, ". Back it up from its Backups tab.");
  assert.equal(model.backUpStep(1), "Back it up from its Backups tab.");
  assert.equal(model.backUpStep(2), "Back each one up from its Backups tab.");
  // The Backups page draws each name as a link to that website's Backups tab.
  const screen = read("../BackupStorage.tsx");
  const fact = /function LastBackupsFact[^]*?\n}\n/.exec(screen)?.[0] ?? "";
  assert.ok(fact, "BackupStorage.tsx has LastBackupsFact");
  assert.match(fact, /oldParts\(status\.old\)/);
  assert.match(fact, /neverParts\(status\.never\)/);
  assert.match(screen, /function NamedWebsites[^]*?<Link to="\/websites\/sites\/\$accountId\/backups" params=\{\{ accountId: name\.accountId \}\}/);
});

// Backups run every night: a last backup that succeeded more than two days
// ago means nights were missed, as the website's own page says.
test("a last backup that succeeded more than two days ago is not called fine, and is named", () => {
  const old = { ...ok("e", "old.example.com"), finished_at: "2026-12-09T00:40:47Z" }; // 3 days before now
  const status = model.backupStatus(parsed({ websites: [ok("a", "a.example.com"), old] }), now);
  assert.notEqual(status.tone, "success");
  assert.equal(status.tone, "warning");
  assert.equal(status.line, "1 not backed up for over 2 days, 1 succeeded");
  assert.deepEqual(status.old, [{ accountId: id("e"), domain: "old.example.com", days: 3 }]);
  assert.equal(model.oldLine(status.old), "Not backed up for over 2 days: old.example.com (3 days). Back it up from its Backups tab.");
  // 47 hours is a missed night at most: still fine.
  const recent = { ...ok("f", "recent.example.com"), finished_at: "2026-12-10T10:00:00Z" };
  assert.equal(model.backupStatus(parsed({ websites: [recent] }), now).tone, "success");
  // The edge is the website page's rule (backupDaysOld), which Home shares.
  for (const hours of [47, 48, 48.02, 49, 72, 200]) {
    const at = new Date(now.getTime() - hours * 60 * 60 * 1000).toISOString();
    const named = model.backupStatus(parsed({ websites: [{ ...ok("9", "edge.example.com"), finished_at: at }] }), now).old;
    const days = page.backupDaysOld(Date.parse(at), now);
    assert.deepEqual(named, days === undefined ? [] : [{ accountId: id("9"), domain: "edge.example.com", days }], `${hours} hours`);
  }
  // A failure still leads; the old one is still named.
  const both = model.backupStatus(parsed({ websites: [failedBeta, old, never] }), now);
  assert.equal(both.tone, "danger");
  assert.equal(both.line, "1 failed, 1 not backed up for over 2 days, 1 not backed up yet");
  assert.deepEqual(both.old.map((o) => o.domain), ["old.example.com"]);
  // At most three named, then how many more; nothing when none is old.
  const many = [4, 5, 6, 7].map((d, i) => ({ accountId: id(String(i)), domain: `${i}.example.com`, days: d }));
  assert.equal(model.oldLine(many), "Not backed up for over 2 days: 0.example.com (4 days), 1.example.com (5 days), 2.example.com (6 days) and 1 more. Back each one up from its Backups tab.");
  assert.equal(model.oldLine([]), "");
});

test("nothing is said without backup storage, without websites, or from an older server", () => {
  assert.equal(model.backupStatus(parsed({ configured: false, target: null }), now), undefined);
  assert.equal(model.backupStatus(parsed({ websites: [] }), now), undefined);
  const older = storage();
  delete older.websites; delete older.websites_error;
  const value = api.parseBackupStorage(older);
  assert.ok(value && value.websites === undefined);
  assert.equal(model.backupStatus(value, now), undefined);
});

test("websites that could not be read: what, why, next and Technical details", () => {
  const status = model.backupStatus(parsed({
    websites: [], websites_error: "The hosting accounts wait for a check after an unfinished change, so the panel cannot say which websites' last backups failed.",
    websites_error_technical: "account service: native account recovery required; it refuses to list until it is checked",
  }), now);
  assert.equal(status.failed.length, 0);
  assert.equal(status.unread.what, "The websites' last backups could not be checked.");
  assert.match(status.unread.why, /^The hosting accounts wait for a check/);
  assert.equal(status.unread.next, "Reload the page in a minute.");
  assert.match(status.unread.technical, /recovery required/);
  assert.doesNotMatch(`${status.unread.what} ${status.unread.why} ${status.unread.next}`, /restic|broker|account service|journalctl/i);
});

test("the list is read only in the agreed form", () => {
  const bad = [
    { websites: "none" },
    { websites: [{ ...failedBeta, account_id: "../etc" }] },
    { websites: [{ ...failedBeta, status: "broken" }] },
    { websites: [{ ...failedBeta, finished_at: null }] },
    { websites: [{ ...never, finished_at: "2026-12-12T00:40:47Z" }] },
    { websites: [{ ...failedBeta, reason: "" }] },
    { websites: [{ ...failedBeta, next: 7 }] },
    { websites: [{ ...failedBeta, domain: "" }] },
    { websites_error: 3 },
  ];
  for (const extra of bad) assert.equal(api.parseBackupStorage(storage(extra)), undefined, JSON.stringify(extra));
  // A technical part goes with a reason only.
  const kept = parsed({ websites_error_technical: "stray" });
  assert.equal(kept.websites_error_technical, undefined);
  assert.deepEqual(kept.websites.map((w) => w.status), ["failed", "failed", "never", "succeeded"]);
});

test("the words a person reads use the glossary's words", () => {
  const status = model.backupStatus(parsed(), now);
  const words = [status.line, model.failedHeading(2), model.neverLine(status.never), model.backUpStep(1), model.backUpStep(2), model.oldLine([{ accountId: id("e"), domain: "old.example.com", days: 3 }]), ...status.failed.flatMap((f) => [f.when, f.next])].join(" ");
  assert.doesNotMatch(words, /\bsites?\b|restic|broker|account service|snapshot|repositor/i);
});
