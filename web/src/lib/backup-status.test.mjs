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
const view = await import(moduleURL(read("./website-view.ts").replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-backups-api"', JSON.stringify(apiURL)).replaceAll('"./site-page"', JSON.stringify(pageURL))));
// backup-status.ts loads with its two imports replaced, as Home's tests
// load it (home-model.test.mjs, customer-tools.test.mjs): website-view.ts
// is only a type import there.
const model = await import(moduleURL(read("./backup-status.ts").replaceAll('"./site-backups-api"', JSON.stringify(apiURL)).replaceAll('"./site-page"', JSON.stringify(pageURL))));

const id = (c) => c.repeat(32);
// Each website's hosting account state and when it was made, as the
// Websites list sends them: these were made a month before the reader's now.
const made = "2026-11-12T09:00:00Z";
const failedBeta = {
  account_id: id("b"), domain: "beta.example.com", state: "active", created_at: made, status: "failed", finished_at: "2026-12-12T00:40:47.523556462Z", actor: "scheduler",
  reason: "There is not enough free disk space on this server, so nothing was backed up.",
  next: "Free up disk space on this server, then back up the website again.",
  technical: "step: space\nfree up disk space on the server, then try again\nThe server has less than 2.0 GiB of disk free.",
};
const failedShop = {
  account_id: id("a"), domain: "example.com", state: "active", created_at: made, status: "failed", finished_at: "2026-12-12T00:40:47.523247376Z", actor: "local-operator",
  reason: "The backup storage server could not be reached, so nothing was backed up.",
  next: "Check the storage server's address, user and host key on this page, and that this server's backup key is installed for that user, then back up the website again.",
  technical: "step: connect\nssh: connect to host backup.example.com port 22: Connection refused",
};
const never = { account_id: id("c"), domain: "new.example.com", state: "active", created_at: made, status: "never", finished_at: null, actor: "", reason: "", next: "", technical: "" };
const ok = (c, domain) => ({ account_id: id(c), domain, state: "active", created_at: made, status: "succeeded", finished_at: "2026-12-12T00:40:47.523845456Z", actor: "scheduler", reason: "", next: "", technical: "" });
const storage = (extra = {}) => ({
  $schema: "http://127.0.0.1:8080/BackupStorage.json", ready: true, public_key: "ssh-ed25519 AAAA sifruno-backup", configured: true,
  target: { host: "backup.example.test", port: 22, user: "sifbackup", path: "/srv/restic", host_keys: ["ssh-ed25519 AAAA"] },
  password_saved: true, nightly_at: "02:30", timezone: "Etc/UTC", last_drill: null, last_prune: null,
  websites: [failedBeta, failedShop, never, ok("d", "ok.example.com")], websites_error: "", ...extra,
});
// The answers' times are fixed, so the reader's clock is too: 8 hours after
// the last night's backups.
const now = new Date("2026-12-12T09:00:00Z");
// The page passes the website page's rule for a website too new to have
// had a night (website-view.ts isNew), shared with Home.
const statusOf = (storage) => model.backupStatus(storage, now, view.isNew);
const parsed = (extra) => {
  const value = api.parseBackupStorage(storage(extra));
  assert.ok(value, "the answer parses");
  return value;
};

test("each website whose last backup failed is named with when, why, the next step and its account", () => {
  const status = statusOf(parsed());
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
  const all = statusOf(parsed({ websites: [ok("a", "a.example.com"), ok("b", "b.example.com"), ok("c", "c.example.com")] }));
  assert.deepEqual(all, { failed: [], never: [], old: [], check: [], tone: "success", line: "All 3 websites' last backups succeeded" });
  assert.equal(statusOf(parsed({ websites: [ok("a", "a.example.com")] })).line, "The website's last backup succeeded");
  // A website made a month ago and never backed up has missed its nights,
  // as Home says ("no backup yet", a warning): named, with what to do.
  const missed = statusOf(parsed({ websites: [ok("a", "a.example.com"), never] }));
  assert.equal(missed.failed.length, 0);
  assert.equal(missed.tone, "warning");
  assert.equal(missed.line, "1 not backed up yet, 1 succeeded");
  assert.equal(model.neverLine(missed.never), "Not backed up yet: new.example.com. Back it up from its Backups tab.");
  assert.equal(model.neverLine(["a", "b", "c", "d", "e"].map((c) => ({ accountId: id(c), domain: c }))), "Not backed up yet: a, b, c and 2 more. Back each one up from its Backups tab.");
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
  assert.deepEqual([parts.more, parts.tail, parts.tab], [" and 2 more", ". Back each one up from its Backups tab.", "backups"]);
  assert.equal(model.partsText(parts), model.neverLine(nev));
  assert.deepEqual(model.neverParts(nev.slice(0, 2)).more, "");
  const old = [3, 4, 5, 6].map((days, i) => ({ accountId: id(String(i)), domain: `${i}.example.com`, days }));
  const oldParts = model.oldParts(old);
  assert.equal(oldParts.lead, "Not backed up for over 2 days: ");
  assert.deepEqual(oldParts.names.map((n) => [n.accountId, n.domain, n.note]), [[id("0"), "0.example.com", " (3 days)"], [id("1"), "1.example.com", " (4 days)"], [id("2"), "2.example.com", " (5 days)"]]);
  assert.deepEqual([oldParts.more, oldParts.tail, oldParts.tab], [" and 1 more", ". Back each one up from its Backups tab.", "backups"]);
  assert.equal(model.partsText(oldParts), model.oldLine(old));
  assert.equal(model.oldParts(old.slice(0, 1)).tail, ". Back it up from its Backups tab.");
  assert.equal(model.backUpStep(1), "Back it up from its Backups tab.");
  assert.equal(model.backUpStep(2), "Back each one up from its Backups tab.");
  // The Backups page draws each name as a link to that website's tab: its
  // Backups tab, or for a website that needs a check its Settings tab.
  const screen = read("../BackupStorage.tsx");
  const fact = /function LastBackupsFact[^]*?\n}\n/.exec(screen)?.[0] ?? "";
  assert.ok(fact, "BackupStorage.tsx has LastBackupsFact");
  assert.match(fact, /oldParts\(status\.old\)/);
  assert.match(fact, /neverParts\(status\.never\)/);
  assert.match(fact, /checkParts\(status\.check\)/);
  const named = /function NamedWebsites[^]*?\n}\n/.exec(screen)?.[0] ?? "";
  assert.match(named, /line\.tab === "settings"/);
  assert.match(named, /<Link to="\/websites\/sites\/\$accountId\/backups" params=\{\{ accountId: name\.accountId \}\}/);
  assert.match(named, /<Link to="\/websites\/sites\/\$accountId\/settings" params=\{\{ accountId: name\.accountId \}\}/);
});

// Backups run every night: a last backup that succeeded more than two days
// ago means nights were missed, as the website's own page says.
test("a last backup that succeeded more than two days ago is not called fine, and is named", () => {
  const old = { ...ok("e", "old.example.com"), finished_at: "2026-12-09T00:40:47Z" }; // 3 days before now
  const status = statusOf(parsed({ websites: [ok("a", "a.example.com"), old] }));
  assert.notEqual(status.tone, "success");
  assert.equal(status.tone, "warning");
  assert.equal(status.line, "1 not backed up for over 2 days, 1 succeeded");
  assert.deepEqual(status.old, [{ accountId: id("e"), domain: "old.example.com", days: 3 }]);
  assert.equal(model.oldLine(status.old), "Not backed up for over 2 days: old.example.com (3 days). Back it up from its Backups tab.");
  // 47 hours is a missed night at most: still fine.
  const recent = { ...ok("f", "recent.example.com"), finished_at: "2026-12-10T10:00:00Z" };
  assert.equal(statusOf(parsed({ websites: [recent] })).tone, "success");
  // The edge is the website page's rule (backupDaysOld), which Home shares.
  for (const hours of [47, 48, 48.02, 49, 72, 200]) {
    const at = new Date(now.getTime() - hours * 60 * 60 * 1000).toISOString();
    const named = statusOf(parsed({ websites: [{ ...ok("9", "edge.example.com"), finished_at: at }] })).old;
    const days = page.backupDaysOld(Date.parse(at), now);
    assert.deepEqual(named, days === undefined ? [] : [{ accountId: id("9"), domain: "edge.example.com", days }], `${hours} hours`);
  }
  // A failure still leads; the old one is still named.
  const both = statusOf(parsed({ websites: [failedBeta, old, never] }));
  assert.equal(both.tone, "danger");
  assert.equal(both.line, "1 failed, 1 not backed up for over 2 days, 1 not backed up yet");
  assert.deepEqual(both.old.map((o) => o.domain), ["old.example.com"]);
  // At most three named, then how many more; nothing when none is old.
  const many = [4, 5, 6, 7].map((d, i) => ({ accountId: id(String(i)), domain: `${i}.example.com`, days: d }));
  assert.equal(model.oldLine(many), "Not backed up for over 2 days: 0.example.com (4 days), 1.example.com (5 days), 2.example.com (6 days) and 1 more. Back each one up from its Backups tab.");
  assert.equal(model.oldLine([]), "");
});

// A website made less than recentBackupHours ago has had no night yet, so
// having no backup is expected: the Backups page does not name it, as Home
// and the website's Overview do not (isNew in website-view.ts).
test("a website too new to have had a night is not named as never backed up", () => {
  const hoursAgo = (hours) => new Date(now.getTime() - hours * 60 * 60 * 1000).toISOString();
  const fresh = { ...never, account_id: id("f"), domain: "fresh.example.com", created_at: hoursAgo(2) };
  const missed = { ...never, account_id: id("e"), domain: "month.example.com", created_at: hoursAgo(24 * 30) };
  const status = statusOf(parsed({ websites: [fresh, missed, ok("a", "a.example.com")] }));
  assert.deepEqual(status.never, [{ accountId: id("e"), domain: "month.example.com" }]);
  assert.equal(status.line, "1 not backed up yet, 1 succeeded, 1 new (first backup tonight)");
  assert.equal(status.tone, "warning");
  assert.doesNotMatch(model.neverLine(status.never), /fresh\.example\.com/);
  // Only new ones: nothing is wrong, and nothing is named.
  const onlyNew = statusOf(parsed({ websites: [fresh] }));
  assert.deepEqual([onlyNew.never, onlyNew.tone, onlyNew.line], [[], "neutral", "1 new (first backup tonight)"]);
  const withOk = statusOf(parsed({ websites: [ok("a", "a.example.com"), ok("b", "b.example.com"), fresh, { ...fresh, account_id: id("8"), domain: "g.example.com" }] }));
  assert.deepEqual([withOk.never, withOk.tone, withOk.line], [[], "success", "2 succeeded, 2 new (first backup tonight)"]);
  // The edge is the website page's rule, not a copy of its number.
  for (const hours of [1, 47, 47.99, 48, 48.01, 72]) {
    const edge = { ...never, account_id: id("9"), domain: "edge.example.com", created_at: hoursAgo(hours) };
    const named = statusOf(parsed({ websites: [edge] })).never;
    assert.deepEqual(named, view.isNew(edge.created_at, now) ? [] : [{ accountId: id("9"), domain: "edge.example.com" }], `${hours} hours`);
  }
  // The page passes website-view.ts's isNew; the number is not copied.
  const screen = read("../BackupStorage.tsx");
  assert.match(screen, /import \{ isNew \} from "@\/lib\/website-view";/);
  assert.match(screen, /backupStatus\(storage, new Date\(\), isNew\)/);
  assert.doesNotMatch(read("./backup-status.ts"), /\b48\b|recentBackupHours \*|60 \* 60/);
});

// The nightly backup takes a website whose hosting account is active or
// suspended (liveSites in internal/sitebackups/manager.go). One that needs
// a check (recovery_required) is skipped at night and Back up now refuses
// it (backupReadySite in internal/api/backups.go), so "back it up" is not
// its next step: the page names it on its own line, with its Settings tab,
// which says what the check needs, and no other line names it.
test("a website that needs a check is named for that alone, with its Settings tab", () => {
  const old = (c, domain, state) => ({ ...ok(c, domain), state, finished_at: "2026-12-08T00:40:47Z" }); // 4 days before now
  const repair = old("1", "repair.example.com", "recovery_required");
  const paused = old("2", "paused.example.com", "suspended");
  const older = old("3", "older.example.com", "active");
  const status = statusOf(parsed({ websites: [repair, paused, older] }));
  assert.deepEqual(status.old.map((o) => o.domain), ["paused.example.com", "older.example.com"]);
  assert.equal(model.oldLine(status.old), "Not backed up for over 2 days: paused.example.com (4 days), older.example.com (4 days). Back each one up from its Backups tab.");
  assert.deepEqual(status.check, [{ accountId: id("1"), domain: "repair.example.com" }]);
  assert.equal(status.line, "2 not backed up for over 2 days, 1 waiting for a check");
  assert.equal(status.tone, "warning");
  const one = model.checkParts(status.check);
  assert.deepEqual([one.lead, one.names.map((n) => [n.accountId, n.domain, n.note]), one.more, one.tab], ["Waiting for a check: ", [[id("1"), "repair.example.com", ""]], "", "settings"]);
  assert.equal(model.checkLine(status.check), "Waiting for a check: repair.example.com. Its hosting account needs a check, and until then the panel does not back it up. Its Settings tab says what to do.");
  // Whatever its last backup: failed, never or recent, it is named here alone.
  const failedRepair = { ...failedBeta, account_id: id("4"), domain: "broken.example.com", state: "recovery_required" };
  const neverRepair = { ...never, account_id: id("5"), domain: "blank.example.com", state: "recovery_required" };
  const recentRepair = { ...ok("6", "fine.example.com"), state: "recovery_required" };
  const all = statusOf(parsed({ websites: [failedRepair, neverRepair, recentRepair, ok("a", "a.example.com")] }));
  assert.deepEqual([all.failed, all.never, all.old], [[], [], []]);
  assert.deepEqual(all.check.map((c) => c.domain), ["blank.example.com", "broken.example.com", "fine.example.com"]);
  assert.equal(all.line, "3 waiting for a check, 1 succeeded");
  assert.equal(all.tone, "warning");
  assert.equal(model.checkLine(all.check), "Waiting for a check: blank.example.com, broken.example.com, fine.example.com. Their hosting accounts need a check, and until then the panel does not back them up. Each one's Settings tab says what to do.");
  assert.equal(model.checkLine([]), "");
  // A failure elsewhere still leads.
  assert.equal(statusOf(parsed({ websites: [failedBeta, repair] })).tone, "danger");
  // A suspended website is taken every night like a live one: its failure,
  // its old backup and its missed nights are named as any other's.
  const pausedFailed = { ...failedBeta, state: "suspended" };
  const pausedNever = { ...never, state: "suspended" };
  const both = statusOf(parsed({ websites: [pausedFailed, pausedNever] }));
  assert.deepEqual([both.failed.map((f) => f.domain), both.never.map((n) => n.domain), both.check], [["beta.example.com"], ["new.example.com"], []]);
  // A state the panel does not know (today's server sends none; a partly
  // deleted website is not listed) is not guessed at: the nightly backup
  // does not take it, so it is not named among the backups, but it is
  // counted, so no website drops off the page without a word.
  const gone = { ...never, account_id: id("7"), domain: "gone.example.com", state: "partly_deleted" };
  const left = statusOf(parsed({ websites: [gone, ok("a", "a.example.com")] }));
  assert.deepEqual([left.never, left.check, left.line, left.tone], [[], [], "1 with a state the panel does not know, 1 succeeded", "warning"]);
  const alone = statusOf(parsed({ websites: [gone] }));
  assert.deepEqual([alone.line, alone.tone], ["1 with a state the panel does not know", "warning"]);
});

// An older server sends no state and no created_at: each website is taken
// as active (that server could not tell one that needs a check) and as old
// enough to have had a night, so the page says what it said before.
test("an answer from an older server, without state or created_at, still reads", () => {
  const strip = (w) => { const { state: _s, created_at: _c, ...rest } = w; return rest; };
  const repairOld = { ...ok("1", "repair.example.com"), finished_at: "2026-12-08T00:40:47Z" };
  const value = parsed({ websites: [failedBeta, never, repairOld].map(strip) });
  assert.deepEqual(value.websites.map((w) => [w.state, w.created_at]), [[undefined, undefined], [undefined, undefined], [undefined, undefined]]);
  assert.ok(value.websites.every((w) => !("state" in w) && !("created_at" in w)), "nothing is made up for them");
  const status = statusOf(value);
  assert.deepEqual([status.failed.length, status.never.map((n) => n.domain), status.old.map((o) => o.domain), status.check], [1, ["new.example.com"], ["repair.example.com"], []]);
  assert.equal(status.line, "1 failed, 1 not backed up for over 2 days, 1 not backed up yet");
});

test("nothing is said without backup storage, without websites, or from an older server", () => {
  assert.equal(statusOf(parsed({ configured: false, target: null })), undefined);
  assert.equal(statusOf(parsed({ websites: [] })), undefined);
  const older = storage();
  delete older.websites; delete older.websites_error;
  const value = api.parseBackupStorage(older);
  assert.ok(value && value.websites === undefined);
  assert.equal(statusOf(value), undefined);
});

test("websites that could not be read: what, why, next and Technical details", () => {
  const status = statusOf(parsed({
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
    { websites: [{ ...failedBeta, state: "" }] },
    { websites: [{ ...failedBeta, state: "Active" }] },
    { websites: [{ ...failedBeta, state: 7 }] },
    { websites: [{ ...failedBeta, state: null }] },
    { websites: [{ ...failedBeta, state: "x".repeat(41) }] },
    { websites: [{ ...failedBeta, created_at: "" }] },
    { websites: [{ ...failedBeta, created_at: "yesterday" }] },
    { websites: [{ ...failedBeta, created_at: null }] },
    { websites_error: 3 },
  ];
  for (const extra of bad) assert.equal(api.parseBackupStorage(storage(extra)), undefined, JSON.stringify(extra));
  // A technical part goes with a reason only.
  const kept = parsed({ websites_error_technical: "stray" });
  assert.equal(kept.websites_error_technical, undefined);
  assert.deepEqual(kept.websites.map((w) => w.status), ["failed", "failed", "never", "succeeded"]);
  // state and created_at are kept as sent.
  const sent = parsed({ websites: [{ ...failedBeta, state: "recovery_required", created_at: "2026-12-12T08:00:00Z" }] }).websites[0];
  assert.deepEqual([sent.state, sent.created_at], ["recovery_required", "2026-12-12T08:00:00Z"]);
});

test("the words a person reads use the glossary's words", () => {
  const status = statusOf(parsed());
  const check = [{ accountId: id("1"), domain: "repair.example.com" }];
  const words = [status.line, model.failedHeading(2), model.neverLine(status.never), model.backUpStep(1), model.backUpStep(2), model.oldLine([{ accountId: id("e"), domain: "old.example.com", days: 3 }]),
    model.checkLine(check), model.checkLine([...check, { accountId: id("2"), domain: "s.example.com" }]), "1 waiting for a check", "1 new (first backup tonight)", ...status.failed.flatMap((f) => [f.when, f.next])].join(" ");
  assert.doesNotMatch(words, /\bsites?\b|restic|broker|account service|snapshot|repositor/i);
});
