// The Delete website dialog's words and rules (delete-website.ts): what
// goes and what stays, the numbers, and where a backup started from the
// dialog stands. Synthetic names only (example.com, "a".repeat(32)).
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const formatURL = moduleURL(read("./format.ts"));
const d = await import(moduleURL(read("./delete-website.ts").replace('"./format"', JSON.stringify(formatURL))));

const site = (change = {}) => ({ account_id: "a".repeat(32), domain: "shop.example.com", username: "shop", state: "active", aliases: [], redirect_count: 0, ...change });
const now = new Date("2026-12-11T10:00:00Z");

test("names are listed in words, and many are counted", () => {
  assert.equal(d.nameList([]), "");
  assert.equal(d.nameList(["a"]), "a");
  assert.equal(d.nameList(["a", "b"]), "a and b");
  assert.equal(d.nameList(["a", "b", "c"]), "a, b and c");
  assert.equal(d.nameList(["a", "b", "c", "d", "e"]), "a, b, c, d and 1 more");
  assert.equal(d.nameList(["a", "b", "c", "d", "e", "f"]), "a, b, c, d and 2 more");
  // A long hostile list ends at once.
  const many = Array.from({ length: 100000 }, (_, i) => `db${i}`);
  const start = Date.now();
  assert.match(d.nameList(many), /and 99996 more$/);
  assert.ok(Date.now() - start < 1000);
});

test("the lists with everything known: other domains, a customer, backups set up", () => {
  const lists = d.deleteLists(site({ aliases: [{}, {}], redirect_count: 1, state: "suspended" }), { logins: ["alice"], backups: true, snapshots: 3 });
  assert.deepEqual(lists.gone, [
    "Its files and the hosting account shop",
    "The database made with the website, or the databases copied in when it was moved here, with their database users",
    "Its 2 other domains and 1 redirect",
    "Its certificate, cron jobs and SSH keys for SFTP access",
    "Its access and error logs on this server, which hold its visitors' requests",
    "The reason it is suspended",
    "Its cPanel backup file, if one is waiting to be downloaded",
  ]);
  assert.deepEqual(lists.stays, [
    "Its backups on your backup storage. An admin can restore them into another website, from the Backups page, under Bring back a deleted website or a lost server.",
    "The customer login alice, without this website",
    "Its entries in Activity",
    "Its DNS records at the domain's registrar or DNS host. Change them there.",
  ]);
});

test("a website's test copies stay, each a website of its own", () => {
  const stays = (copies) => d.deleteLists(site({ copies }), {}).stays;
  assert.ok(stays([{ domain: "test.example.com" }]).includes("Its test copy test.example.com, a website of its own"));
  assert.ok(stays([{ domain: "test.example.com" }, { domain: "new.example.org" }]).includes("Its test copies test.example.com and new.example.org, each a website of its own"));
  assert.deepEqual([undefined, []].map((copies) => stays(copies).filter((line) => line.includes("test cop"))), [[], []]);
});

test("the lists say less, never more, when a part is not known", () => {
  const lists = d.deleteLists(site(), {});
  assert.equal(lists.gone[1], "The database made with the website, or the databases copied in when it was moved here, with their database users");
  assert.ok(!lists.gone.some((line) => line.includes("other domain") || line.includes("suspended")));
  assert.ok(!lists.stays.some((line) => line.includes("backup storage")), "no backups line without knowing backups are set up");
  // Backups set up, and the storage lists none of this website: nothing stays, so no line.
  assert.ok(!d.deleteLists(site(), { backups: true, snapshots: 0 }).stays.some((line) => line.includes("backup")));
  // Backups set up, but the list could not be read: the line says "any".
  assert.equal(d.deleteLists(site(), { backups: true }).stays[0], "Any backups of it on your backup storage. An admin can restore them into another website, from the Backups page, under Bring back a deleted website or a lost server.");
  assert.ok(lists.stays.includes("Any customer login that opens it, without this website"));
  // No customer login opens it: no line about one.
  const moved = d.deleteLists(site(), { logins: [], backups: false });
  assert.ok(!moved.stays.some((line) => line.includes("customer login")));
  const none = d.deleteLists(site(), { logins: ["alice", "bob"] });
  assert.ok(none.stays.includes("The customer logins alice and bob, without this website"));
});

test("other domains and redirects are counted in words", () => {
  assert.equal(d.otherDomainsText(site()), "None");
  assert.equal(d.otherDomainsText(site({ aliases: [{}] })), "1");
  assert.equal(d.otherDomainsText(site({ aliases: [{}], redirect_count: 3 })), "1, 3 redirects");
  assert.equal(d.otherDomainsText(site({ redirect_count: 1 })), "None, 1 redirect");
  assert.equal(d.figureText({ state: "reading" }, String), "Reading…");
  assert.equal(d.figureText({ state: "failed" }, String), "Not known");
  assert.equal(d.figureText({ state: "ready", value: 3 }, (n) => `${n}!`), "3!");
});

test("the newest backup, in words", () => {
  const backups = (change) => ({ configured: true, snapshots: [], snapshots_error: "", ...change });
  assert.equal(d.newestBackupText(backups({ configured: false }), now), "Backups are not set up");
  assert.equal(d.newestBackupText(backups(), now), "No backup exists");
  assert.equal(d.newestBackupText(backups({ snapshots_error: "The storage did not answer." }), now), "Not known");
  assert.equal(d.newestBackupText(backups({ snapshots: [{ time: "2026-12-08T10:00:00Z" }, { time: "2026-12-01T10:00:00Z" }] }), now), "3 days ago");
  // Out of order, the newest still wins.
  assert.equal(d.newestBackupText(backups({ snapshots: [{ time: "2026-12-01T10:00:00Z" }, { time: "2026-12-11T08:00:00Z" }] }), now), "2 hours ago");
});

test("Back up first is offered only when backups can run and the viewer may start one", () => {
  const b = (change) => ({ configured: true, ready: true, snapshots: [], snapshots_error: "", running: null, last_backup: null, ...change });
  assert.deepEqual(d.backupOffer(b(), false, true), { kind: "offer" });
  assert.deepEqual(d.backupOffer(b(), false, false), { kind: "cannot" });
  assert.deepEqual(d.backupOffer(undefined, false, true), { kind: "reading" });
  assert.deepEqual(d.backupOffer(undefined, true, true), { kind: "unread" });
  assert.deepEqual(d.backupOffer(b({ configured: false }), false, true), { kind: "not-set-up" });
  assert.deepEqual(d.backupOffer(b({ ready: false }), false, true), { kind: "not-ready" });
  for (const kind of ["not-set-up", "not-ready", "unread"]) {
    const note = d.offerNote({ kind });
    assert.ok(note.length > 0);
    assert.match(note, /delete/i, `${kind} says the delete is not held up`);
  }
  assert.equal(d.offerNote({ kind: "offer" }), "");
  assert.equal(d.offerNote({ kind: "cannot" }), "");
});

test("a backup started here is done only when the server's result for that job says so", () => {
  const started = { kind: "backup", started_at: "2026-12-11T09:59:00Z", actor: "admin" };
  const result = (status, at = started.started_at) => ({ kind: "backup", status, started_at: at, finished_at: "2026-12-11T10:00:00Z", message: status === "failed" ? "The storage server refused the connection." : "Backed up.", step: "connect", detail: "ssh: refused" });
  assert.deepEqual(d.backupProgress(undefined, undefined), { kind: "idle" });
  assert.deepEqual(d.backupProgress({ running: null, last_backup: null }, undefined), { kind: "idle" });
  // Not read since the start: still running.
  assert.equal(d.backupProgress(undefined, started).kind, "running");
  assert.deepEqual(d.backupProgress({ running: started, last_backup: null }, started), { kind: "running", job: started, ours: true });
  // The same moment written with fractions is the same job.
  assert.equal(d.backupProgress({ running: { ...started, started_at: "2026-12-11T09:59:00.000Z" }, last_backup: null }, started).ours, true);
  assert.equal(d.backupProgress({ running: null, last_backup: result("succeeded") }, started).kind, "done");
  assert.equal(d.backupProgress({ running: null, last_backup: result("failed") }, started).kind, "failed");
  // An older result is not this job's end.
  assert.equal(d.backupProgress({ running: null, last_backup: result("succeeded", "2026-12-10T02:30:00Z") }, started).kind, "unknown");
  assert.equal(d.backupProgress({ running: null, last_backup: null }, started).kind, "unknown");
  // A job someone else started (the nightly run, a restore) also holds the delete.
  const restore = { kind: "restore", started_at: "2026-12-11T09:00:00Z", actor: "scheduler" };
  const other = d.backupProgress({ running: restore, last_backup: null }, undefined);
  assert.deepEqual(other, { kind: "running", job: restore, ours: false });
  assert.equal(d.deleteWaits(other), true);
  assert.equal(d.deleteWaits({ kind: "done", result: result("succeeded") }), false);
  assert.equal(d.deleteWaits({ kind: "failed", result: result("failed") }), false);
  assert.equal(d.deleteWaits({ kind: "unknown" }), false);
  assert.equal(d.deleteWaits({ kind: "idle" }), false);
});

test("the progress words: started, done, unknown; done never before the server says so", () => {
  const job = { kind: "backup", started_at: "2026-12-11T09:58:00Z" };
  assert.equal(d.progressText({ kind: "running", job, ours: true }, now), "Backing up… started 2 minutes ago. The panel checks every 5 seconds.");
  assert.equal(d.progressText({ kind: "running", job: { ...job, kind: "drill" }, ours: false }, now), "A restore test of this website is running, started 2 minutes ago.");
  assert.equal(d.progressText({ kind: "running", job: { ...job, kind: "restore" }, ours: false }, now), "A restore of this website is running, started 2 minutes ago.");
  assert.equal(d.progressText({ kind: "done", result: { finished_at: "2026-12-11T09:59:00Z" } }, now), "Backup done, 1 minute ago. You can delete the website now.");
  assert.match(d.progressText({ kind: "unknown" }, now), /cannot tell its result/);
  assert.equal(d.progressText({ kind: "idle" }, now), "");
  assert.equal(d.progressText({ kind: "failed", result: {} }, now), "");
  assert.match(d.waitText, /^Delete waits until it has ended/);
});

test("a failed backup says what, why (the server's words), next, and keeps the step for Technical details", () => {
  const p = d.backupFailedProblem({ kind: "backup", status: "failed", started_at: "x", finished_at: "x", message: "The storage server refused the connection.", step: "connect", detail: "ssh: refused" });
  assert.equal(p.what, "The backup failed.");
  assert.equal(p.why, "The storage server refused the connection.");
  assert.match(p.next, /delete without a backup/);
  assert.equal(p.technical, "step: connect\nssh: refused");
  assert.ok(!/restic/.test(`${p.what} ${p.why} ${p.next}`));
  assert.equal(d.backupFailedProblem({ message: "" }).why, "The server reported a failed backup without a reason.");
});

test("after the delete: where the backups are, with the repository's words kept for Technical details", () => {
  assert.equal(d.afterDeleteBackups(false), "");
  assert.equal(d.afterDeleteBackups(undefined), "");
  // The page no longer knows whether the website had backups, so it says "if".
  assert.equal(d.afterDeleteBackups(true), "If this website had backups, they are still on your backup storage. To bring it back, make a website, then open Bring back a deleted website or a lost server on the Backups page and restore the backup into it.");
  assert.ok(!/restic/.test(d.afterDeleteBackups(true)));
  assert.equal(d.afterDeleteTechnical("a".repeat(32)), `restic snapshots tagged acct-${"a".repeat(32)}, host sifruno`);
});

test("a long name does not change the rules", () => {
  const long = `${"a".repeat(63)}.example.com`;
  const lists = d.deleteLists(site({ domain: long, username: "u".repeat(32) }), {});
  assert.equal(lists.gone[0], `Its files and the hosting account ${"u".repeat(32)}`);
});
