// Website backups client checks with synthetic sessions and fetch responses; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const sitesURL = moduleURL(readFileSync(new URL("./sites-api.ts", import.meta.url), "utf8"));
const formatURL = moduleURL(readFileSync(new URL("./format.ts", import.meta.url), "utf8"));
const api = await import(moduleURL(readFileSync(new URL("./site-backups-api.ts", import.meta.url), "utf8").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL))));

const accountId = "0123456789abcdef0123456789abcdef";
const snapshotId = "d".repeat(64);
const hostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl";
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-11-24T10:15:00Z" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const problem = (status, detail, errors) => json({ title: "Problem", status, detail, ...(errors ? { errors } : {}) }, status);

const storage = (extra = {}) => ({
  $schema: "http://127.0.0.1/schemas/BackupStorage.json", ready: true, public_key: "ssh-ed25519 AAAA sifruno-backup", configured: true,
  target: { host: "backup.example.test", port: 22, user: "sifbackup", path: "/srv/backups/web1", host_keys: [hostKey] }, password_saved: false,
  nightly_at: "02:30", timezone: "Asia/Dubai",
  last_drill: { account_id: accountId, domain: "example.test", passed: true, checked_at: "2026-11-23T23:10:00Z", snapshot: snapshotId, snapshot_time: "2026-11-23T22:31:00Z", files: 1830, subset: "1/8", message: "The latest backup restored completely." },
  last_prune: null, ...extra,
});
const snapshot = (id = snapshotId, extra = {}) => ({ id, time: "2026-11-23T22:31:04.123456789Z", bytes: 52428800, files: 1830, databases: ["example_wp"], ...extra });
const site = (extra = {}) => ({
  configured: true, ready: true, domain: "example.test", revision: 7, nightly_at: "02:30", timezone: "Asia/Dubai",
  running: null, last_backup: { kind: "backup", status: "succeeded", started_at: "2026-11-23T22:30:00Z", finished_at: "2026-11-23T22:31:10Z", actor: "scheduler", snapshot: snapshotId, message: "The site and its databases were backed up." },
  last_restore: null, last_drill: null, snapshots: [snapshot()], snapshots_error: "", ...extra,
});

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

function server(answer) {
  const calls = [];
  const mock = async (url, init) => {
    if (url === "/api/v1/session") return json(session);
    calls.push({ url, method: init.method, headers: init.headers, body: init.body === undefined ? undefined : JSON.parse(init.body) });
    return answer(url, init);
  };
  return { calls, mock };
}

test("target fields follow the broker's rules", () => {
  for (const ok of ["backup.example.test", "10.0.0.5", "::1", "fd00::5", "a"]) assert.equal(api.checkHost(ok), undefined, ok);
  for (const bad of ["", "Backup.example.test", "-oProxyCommand=x", "backup example", "0.0.0.0", "a_b.example", "x".repeat(254)]) assert.equal(typeof api.checkHost(bad), "string", bad);
  for (const ok of ["22", "1", "65535", "2222"]) assert.equal(api.checkPort(ok), undefined, ok);
  for (const bad of ["", "0", "65536", "22a", "-1", "1.5", " 22"]) assert.equal(typeof api.checkPort(bad), "string", bad);
  for (const ok of ["sifbackup", "_b", "a.b-c_9"]) assert.equal(api.checkUser(ok), undefined, ok);
  for (const bad of ["", "-l", "Sif", "sif backup", "a".repeat(33)]) assert.equal(typeof api.checkUser(bad), "string", bad);
  for (const ok of ["/srv/backups", "/srv/backups/web-1.x_y"]) assert.equal(api.checkPath(ok), undefined, ok);
  for (const bad of ["", "srv", "/srv/", "/srv//x", "/srv/my backups", "/srv/\"x\"", "/srv/../etc", "/srv/./x"]) assert.equal(typeof api.checkPath(bad), "string", bad);
  for (const ok of [hostKey, `backup.example.test ${hostKey}`, `# backup.example.test:22 SSH-2.0\n[backup.example.test]:2222 ${hostKey}\n`]) assert.equal(api.checkKnownHosts(ok), undefined, ok);
  for (const bad of ["", "# only a comment", "not a key", "ssh-dss AAAA", "ssh-ed25519"]) assert.equal(typeof api.checkKnownHosts(bad), "string", bad);
});

test("a target form sends exactly the five keys, the port as a number", () => {
  const form = { host: " backup.example.test ", port: "22", user: "sifbackup", path: "/srv/backups/web1", known_hosts: `${hostKey}\r\n` };
  assert.deepEqual(api.targetBody(form), { body: { host: "backup.example.test", port: 22, user: "sifbackup", path: "/srv/backups/web1", known_hosts: `${hostKey}\n` } });
  const bad = api.targetBody({ ...form, path: "relative" });
  assert.equal(bad.field, "path");
  assert.deepEqual(api.formFromTarget(null), { host: "", port: "22", user: "", path: "", known_hosts: "" });
  assert.equal(api.formFromTarget(storage().target).known_hosts, hostKey);
});

test("a restore needs the domain typed exactly and sends the page's revision", () => {
  const s = { domain: "example.test", revision: 7 };
  assert.deepEqual(api.restoreBody(s, snapshot(), "both", "example.test"), { body: { snapshot: snapshotId, what: "both", confirm_domain: "example.test", expected_revision: 7 } });
  assert.equal(api.restoreBody(s, snapshot(), "both", "example.test", true).body.backup_first, true);
  for (const typed of ["", "Example.test", "example.test ", "example"]) assert.ok("problem" in api.restoreBody(s, snapshot(), "files", typed), JSON.stringify(typed));
  assert.match(api.restoreBody(s, snapshot(), "files", "").problem, /Type example.test to confirm/);
  assert.match(api.restoreBody(s, snapshot(snapshotId, { databases: [] }), "database", "example.test").problem, /no database/);
  assert.ok("problem" in api.restoreBody(s, snapshot(), "everything", "example.test"));
  assert.match(api.restoreEffect("files"), /Files added since the backup stay/);
  assert.match(api.restoreEffect("database"), /lost/);
  assert.match(api.restoreEffect("both"), /stay.*lost/s);
});

test("numbers, times and lines read plainly", () => {
  // formatBytes and formatWhen are lib/format's now (format.test.mjs covers them).
  const point = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 }).format(1.5);
  assert.equal(api.formatBytes(0), "0\u00a0B");
  assert.equal(api.formatBytes(1), "1\u00a0B");
  assert.equal(api.formatBytes(1536), `${point}\u00a0KB`);
  assert.equal(api.formatBytes(52428800), "50\u00a0MB");
  assert.equal(api.formatBytes(-1), "Unknown size");
  // A server time on the browser's clock (lib/format's rule): 22:31 UTC is
  // 02:31 the next day in Dubai (UTC+4), in either clock. The browser's
  // zone is named only when the server's clock shows another time.
  const zone = process.env.TZ;
  try {
    process.env.TZ = "Asia/Dubai";
    assert.match(api.formatWhen("2026-11-23T22:31:04Z", "Asia/Dubai"), /24.*\b0?2[:.]31\b(\s?AM)?$/);
    process.env.TZ = "UTC";
    assert.match(api.formatWhen("2026-11-23T22:31:04Z", "Asia/Dubai"), /23.*\b(22[:.]31|10[:.]31\s?PM) UTC$/);
    assert.match(api.formatWhen("2026-11-23T22:31:04Z", "Local"), /23.*\b(22[:.]31|10[:.]31\s?PM) UTC$/);
  } finally {
    if (zone === undefined) delete process.env.TZ; else process.env.TZ = zone;
  }
  assert.equal(api.formatWhen("not a date", "UTC"), "Unknown time");
  assert.equal(api.scheduleLine("02:30", "Asia/Dubai"), "Every night at 02:30, Asia/Dubai. Kept: all from the last 7 days, and 4 weekly.");
  assert.match(api.runningLine({ kind: "backup", started_at: "2026-11-23T22:30:00Z", actor: "scheduler" }, "UTC"), /^A backup is running\. Started by the nightly schedule/);
  // The panel's own sessions are recorded as local-operator, which names no person.
  assert.match(api.runningLine({ kind: "drill", started_at: "2026-11-23T22:30:00Z", actor: "local-operator" }, "UTC"), /^A restore test is running\. Started by an admin at /);
  assert.deepEqual(["scheduler", "local-operator", "", "owner", "customer:alice"].map(api.actorLabel), ["the nightly schedule", "an admin", "an admin", "owner", "alice"]);
  assert.equal(api.kindLabel.drill, "Restore test");
  assert.equal(api.resultTechnical({ step: "copy", detail: "cp: cannot create", snapshot: snapshotId }), `step: copy\ncp: cannot create\nbackup id: ${snapshotId}`);
});

test("polling runs only while a job runs, and the password closes only once saved", () => {
  assert.equal(api.shouldPoll(site()), false);
  assert.equal(api.shouldPoll(site({ running: { kind: "restore", started_at: "2026-11-24T08:00:00Z", actor: "admin" } })), true);
  assert.equal(api.shouldPoll(undefined), false);
  assert.equal(api.passwordFrom({ ...storage(), initialized: true, password: "p".repeat(43) }), "p".repeat(43));
  assert.equal(api.passwordFrom({ ...storage(), initialized: false }), undefined);
  assert.equal(api.canClosePassword(false), false);
  assert.equal(api.canClosePassword(true), true);
});

test("answers are read strictly", () => {
  assert.deepEqual(api.parseBackupStorage(storage()).target.host_keys, [hostKey]);
  assert.equal(api.parseBackupStorage(storage({ target: null, configured: false })).target, null);
  assert.equal(api.parseBackupStorage(storage({ ready: "yes" })), undefined);
  assert.equal(api.parseBackupStorage(storage({ last_drill: { passed: true } })), undefined);
  assert.equal(api.parseBackupStorage(storage()).password_saved, false);
  assert.equal(api.parseBackupStorage(storage({ password_saved: undefined })), undefined);
  assert.equal(api.parseShownPassword({ password: "p".repeat(43) }), "p".repeat(43));
  for (const bad of [{}, { password: "" }, { password: "p".repeat(44) }, { password: `${"p".repeat(42)}<` }, null]) assert.equal(api.parseShownPassword(bad), undefined, JSON.stringify(bad));
  const parsed = api.parseSiteBackups(site());
  assert.equal(parsed.snapshots[0].bytes, 52428800);
  assert.equal(parsed.last_backup.status, "succeeded");
  assert.equal(api.parseSiteBackups(site({ snapshots: [snapshot("short")] })), undefined);
  assert.equal(api.parseSiteBackups(site({ running: { kind: "delete", started_at: "2026-11-24T08:00:00Z", actor: "x" } })), undefined);
  assert.equal(api.parseSiteBackups(site({ snapshots: [snapshot(snapshotId, { databases: ["a;drop"] })] })), undefined);
  assert.equal(api.parseSiteBackups(site({ snapshots: [snapshot(snapshotId, { databases: null })] })).snapshots[0].databases.length, 0);
  assert.equal(api.parseBackupStorageSaved({ ...storage(), initialized: true }).password, undefined);
});

// When the last nightly backup that ended began (last_nightly_started_at,
// internal/api/backups.go) is the admin's Backup storage answer's alone: a
// time in RFC 3339, or null before any has ended; a server older than it
// sends nothing, and nothing is made up.
test("backup storage reads when the last nightly backup began: a time, null, or nothing from an older server", () => {
  const began = "2026-11-23T22:30:41Z";
  assert.equal(api.parseBackupStorage(storage({ last_nightly_started_at: began })).last_nightly_started_at, began);
  assert.equal(api.parseBackupStorage(storage({ last_nightly_started_at: null })).last_nightly_started_at, null);
  assert.equal("last_nightly_started_at" in api.parseBackupStorage(storage()), false, "nothing made up for an older server");
  for (const bad of ["", "last night", 7, false, {}, "x".repeat(65)]) assert.equal(api.parseBackupStorage(storage({ last_nightly_started_at: bad })), undefined, JSON.stringify(bad).slice(0, 20));
  assert.equal(api.parseBackupStorageSaved({ ...storage({ last_nightly_started_at: null }), initialized: true }).last_nightly_started_at, null);
});

// A website's own backups answer says whether the website waits for its
// first nightly backup (waits_first_nightly, internal/api/backups.go): the
// server decides it, so the customer reads nothing about the server's
// other websites or its nights. A server older than it sends nothing, and
// the panel keeps the 48-hour rule (awaitsFirstNightly in site-page.ts).
test("a website's backups answer reads whether it waits for its first nightly backup, and nothing about the server's nights", () => {
  assert.equal(api.parseSiteBackups(site({ waits_first_nightly: true })).waits_first_nightly, true);
  assert.equal(api.parseSiteBackups(site({ waits_first_nightly: false })).waits_first_nightly, false);
  assert.equal("waits_first_nightly" in api.parseSiteBackups(site()), false, "nothing made up for an older server");
  for (const bad of ["yes", "true", 1, 0, null, {}]) assert.equal(api.parseSiteBackups(site({ waits_first_nightly: bad })), undefined, JSON.stringify(bad));
  // The website's answer carries no night of the server's; the panel keeps none from it.
  assert.equal("last_nightly_started_at" in api.parseSiteBackups(site({ waits_first_nightly: true, last_nightly_started_at: "2026-11-23T22:30:41Z" })), false);
});

test("only a confirmed first nightly run gives an empty site a schedule, including eligible suspended sites", () => {
  const empty = (extra, admin = false) => api.emptyBackupLine(api.parseSiteBackups(site({ snapshots: [], last_backup: null, ...extra })), admin, "Example Host");
  const waiting = { waits_first_nightly: true, nightly_at: "03:45" };
  assert.match(empty(waiting), /first.*next nightly.*03:45.*Asia\/Dubai/i);
  assert.doesNotMatch(empty(waiting), /tonight|Back up now/i);
  assert.match(empty(waiting, true), /Back up now/);
  for (const extra of [{}, { waits_first_nightly: false }]) {
    assert.doesNotMatch(empty(extra), /night|02:30|Back up now/i);
    assert.match(empty(extra), /Example Host/);
    assert.match(empty(extra, true), /Back up now/);
  }
  for (const extra of [{ ready: false }, { running: { kind: "backup", started_at: session.expires_at, actor: "scheduler" } },
    { last_backup: site().last_backup }, { last_backup: { ...site().last_backup, status: "failed" } }]) {
    assert.doesNotMatch(empty({ ...waiting, ...extra }, true), /first|night|03:45|Back up now/i);
  }
});

test("saving the target sends the CSRF token and the exact body, and returns the password once", async () => {
  const { calls, mock } = server(() => json({ ...storage(), initialized: true, password: "p".repeat(43) }));
  await withFetch(mock, async () => {
    const saved = await api.saveBackupStorage({ host: "backup.example.test", port: "2222", user: "sifbackup", path: "/srv/backups/web1", known_hosts: hostKey });
    assert.equal(saved.password, "p".repeat(43));
    assert.equal(saved.initialized, true);
  });
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, "/api/v1/websites/backup-storage");
  assert.equal(calls[0].method, "POST");
  assert.equal(calls[0].headers["X-CSRF-Token"], session.csrf_token);
  assert.deepEqual(calls[0].body, { host: "backup.example.test", port: 2222, user: "sifbackup", path: "/srv/backups/web1", known_hosts: hostKey });
});

const savedPassword = "Ab3_-".repeat(8) + "xyz";
const form = { host: " backup.example.test ", port: "22", user: "sifbackup", path: "/srv/backups/web1", known_hosts: hostKey };

test("old backups open with the saved password, which goes out once and is in no error", async () => {
  const { calls, mock } = server(() => json(storage({ password_saved: true })));
  await withFetch(mock, async () => {
    const opened = await api.openBackupStorage(form, ` ${savedPassword}\n`, true);
    assert.equal(opened.configured, true);
    assert.deepEqual(calls, [{ url: "/api/v1/websites/backup-storage/open", method: "POST", headers: calls[0].headers, body: { host: "backup.example.test", port: 22, user: "sifbackup", path: "/srv/backups/web1", known_hosts: hostKey, password: savedPassword, replace: true } }]);
    assert.equal(calls[0].headers["X-CSRF-Token"], session.csrf_token);
    for (const bad of ["", savedPassword.slice(1), `${savedPassword}x`, savedPassword.replace("_", " ")]) {
      await assert.rejects(api.openBackupStorage(form, bad, false), (error) => error.status === 422 && !JSON.stringify([error.message, error.why, error.next, error.technical]).includes(bad || savedPassword));
    }
    assert.equal(calls.length, 1);
  });
  const refused = server(() => problem(422, "The password you gave does not open the backups in that folder, so nothing changed.", [{ message: "step: password" }]));
  await withFetch(refused.mock, async () => {
    await assert.rejects(api.openBackupStorage(form, savedPassword, false), (error) => error.message === "The old backups were not opened." && error.why.includes("does not open") && error.technical.includes("step: password") && !error.technical.includes(savedPassword));
  });
});

const oldId = "9".repeat(32);
const oldWebsite = (extra = {}) => ({ account_id: oldId, username: "olduser", domain: "old.example.test", snapshots: [snapshot()], ...extra });
const oldTarget = (extra = {}) => ({ account_id: accountId, domain: "old.example.test", username: "newuser", revision: 4, ...extra });

test("old websites are read strictly, and one without its address keeps its user name", async () => {
  const { calls, mock } = server(() => json({ $schema: "x", old_websites: [oldWebsite(), { account_id: accountId, username: "plain", snapshots: [snapshot()] }], websites: [oldTarget()] }));
  await withFetch(mock, async () => {
    const got = await api.getOldWebsites();
    assert.equal(calls[0].url, "/api/v1/websites/backup-storage/old-websites");
    assert.equal(got.old_websites[0].domain, "old.example.test");
    assert.equal("domain" in got.old_websites[1], false);
    assert.deepEqual(got.websites, [oldTarget()]);
  });
  for (const bad of [undefined, {}, { old_websites: null, websites: [] }, { old_websites: [oldWebsite({ snapshots: [] })], websites: [] }, { old_websites: [oldWebsite({ username: "../x" })], websites: [] }, { old_websites: [], websites: [oldTarget({ revision: "4" })] }]) assert.equal(api.parseOldWebsites(bad), undefined, JSON.stringify(bad));
});

test("an old website goes into the one here with its address, once that address is typed", async () => {
  const old = oldWebsite(), other = oldTarget({ account_id: "8".repeat(32), domain: "other.example.test" });
  assert.equal(api.sameWebsite(old, [other, oldTarget()]).account_id, accountId);
  assert.equal(api.sameWebsite(old, [other]), undefined);
  assert.equal(api.sameWebsite(oldWebsite({ domain: undefined }), [oldTarget({ domain: "" })]), undefined);
  assert.equal(api.oldRestoreBody(old, snapshot(), undefined, "").field, "target");
  assert.equal(api.oldRestoreBody(old, snapshot(), other, "old.example.test").field, "confirm");
  assert.match(api.oldRestoreEffect(old, snapshot(), other), /keeps the old address, old\.example\.test/);
  assert.doesNotMatch(api.oldRestoreEffect(old, snapshot(), oldTarget()), /old address/);
  assert.match(api.oldRestoreEffect(old, snapshot(snapshotId, { databases: [] }), oldTarget()), /holds no database/);
  const { calls, mock } = server(() => json({ running: { kind: "restore", started_at: "2026-11-24T08:00:00Z", actor: "local-operator" } }, 202));
  await withFetch(mock, async () => {
    assert.equal((await api.startOldRestore(old, snapshot(), oldTarget(), "old.example.test")).kind, "restore");
    assert.equal(calls[0].url, "/api/v1/websites/backup-storage/old-websites/restore");
    assert.deepEqual(calls[0].body, { old_account_id: oldId, snapshot: snapshotId, account_id: accountId, confirm_domain: "old.example.test", expected_revision: 4 });
    await assert.rejects(api.startOldRestore(old, snapshot(), oldTarget(), "old.example"), (error) => error.status === 422);
    assert.equal(calls.length, 1);
  });
  const refused = server(() => problem(422, "The backup holds a database that old.example.test does not have yet, so nothing was restored."));
  await withFetch(refused.mock, async () => {
    await assert.rejects(api.startOldRestore(old, snapshot(), oldTarget(), "old.example.test"), (error) => error.why.includes("does not have yet") && error.next === "Put right what the message names, then try again.");
  });
});

test("the password is shown again and confirmed saved with the CSRF token and an empty body", async () => {
  const { calls, mock } = server((url) => url.endsWith("/password") ? json({ password: "p".repeat(43) }) : json(storage({ password_saved: true })));
  await withFetch(mock, async () => {
    assert.equal(await api.showBackupPassword(), "p".repeat(43));
    assert.equal((await api.confirmBackupPasswordSaved()).password_saved, true);
  });
  assert.deepEqual(calls.map((c) => [c.method, c.url, c.headers["X-CSRF-Token"], JSON.stringify(c.body)]), [
    ["POST", "/api/v1/websites/backup-storage/password", session.csrf_token, "{}"],
    ["POST", "/api/v1/websites/backup-storage/password-saved", session.csrf_token, "{}"],
  ]);
  const gone = server(() => problem(409, "The backup password was already marked as saved, so the panel no longer shows it. Use the copy you saved. Nothing changed."));
  await withFetch(gone.mock, async () => {
    await assert.rejects(api.showBackupPassword(), (error) => {
      assert.equal(error.message, "The backup password could not be shown.");
      assert.match(error.why, /already marked as saved/);
      assert.match(error.next, /Use the copy you saved/);
      assert.doesNotMatch(`${error.why} ${error.technical}`, /p{43}/);
      return true;
    });
  });
});

test("a bad target is not sent, and a refused one says why with technical details", async () => {
  const { calls, mock } = server(() => problem(422, "The panel could not reach the backup storage server, so nothing was backed up.", [{ message: "step: connect" }, { message: "Host key verification failed." }]));
  await withFetch(mock, async () => {
    await assert.rejects(api.saveBackupStorage({ host: "-x", port: "22", user: "u", path: "/srv", known_hosts: hostKey }), (error) => error.status === 422 && /not sent/.test(error.technical));
    assert.equal(calls.length, 0);
    await assert.rejects(api.saveBackupStorage({ host: "backup.example.test", port: "22", user: "u", path: "/srv", known_hosts: hostKey }), (error) => {
      assert.equal(error.message, "The backup storage was not saved.");
      assert.match(error.why, /could not reach/);
      assert.match(error.technical, /step: connect; Host key verification failed/);
      return true;
    });
  });
});

test("the site's jobs post to their own addresses", async () => {
  const running = { kind: "backup", started_at: "2026-11-24T08:00:00Z", actor: "admin" };
  const { calls, mock } = server(() => json({ running }, 202));
  await withFetch(mock, async () => {
    assert.deepEqual(await api.startBackup(accountId), running);
    await api.startDrill(accountId);
    await api.startRestore(accountId, { domain: "example.test", revision: 7 }, snapshot(), "database", "example.test");
  });
  assert.deepEqual(calls.map((c) => [c.url, c.body]), [
    [`/api/v1/websites/sites/${accountId}/backups`, {}],
    [`/api/v1/websites/sites/${accountId}/backups/drill`, {}],
    [`/api/v1/websites/sites/${accountId}/backups/restore`, { snapshot: snapshotId, what: "database", confirm_domain: "example.test", expected_revision: 7 }],
  ]);
  await withFetch(mock, async () => {
    await assert.rejects(api.startRestore(accountId, { domain: "example.test", revision: 7 }, snapshot(), "files", "wrong"), (error) => /not sent/.test(error.technical));
    await assert.rejects(api.startBackup("not-an-id"), (error) => error.status === 404);
  });
  assert.equal(calls.length, 3);
  // A dialog that promised a backup first asks for it.
  await withFetch(mock, () => api.startRestore(accountId, { domain: "example.test", revision: 7 }, snapshot(), "files", "example.test", { backupFirst: true }));
  assert.equal(calls[3].body.backup_first, true);
  // A refusal is not always a running job: the website may be suspended.
  await withFetch(server(() => problem(409, "This website is suspended, so its backups can be looked at but not restored.")).mock, async () => {
    await assert.rejects(api.startRestore(accountId, { domain: "example.test", revision: 7 }, snapshot(), "files", "example.test"), (error) => /is suspended/.test(error.why) && error.next === "Reload the page to see how the website is now, then try again.");
  });
});

test("a backup's folder is read, and one file is asked for by its path", async () => {
  const at = "2026-11-23T10:00:00Z";
  const answer = (path, extra = {}) => ({ $schema: "x", path, entries: [{ name: "index.php", type: "file", size: 12, modified: at }, { name: "wp-content", type: "folder", size: 0, modified: at }], skipped: 0, truncated: false, ...extra });
  const list = server((url) => json(answer(new URL(url, "http://x").searchParams.get("path"))));
  await withFetch(list.mock, async () => {
    const got = await api.getBackupFiles(accountId, snapshotId, "public_html/a b&c");
    assert.equal(got.path, "public_html/a b&c");
    assert.deepEqual(got.entries.map((e) => [e.name, e.type, e.size]), [["index.php", "file", 12], ["wp-content", "folder", 0]]);
    await assert.rejects(api.getBackupFiles(accountId, "dddd", ""), (error) => /not sent/.test(error.technical));
    await withFetch(server(() => problem(429, "The server is still reading the files of other backups.")).mock, async () => {
      await assert.rejects(api.getBackupFiles(accountId, snapshotId, ""), (error) => error.status === 429 && error.why === "The server is still reading the files of other backups." && error.next === "Wait a few seconds, then try again.");
    });
  });
  assert.deepEqual(list.calls.map((c) => c.url), [`/api/v1/websites/sites/${accountId}/backups/files?snapshot=${snapshotId}&path=public_html%2Fa+b%26c`]);
  // Another folder's answer, a name that is a path, and an unknown type are no list.
  assert.equal(api.parseBackupFiles(answer("other"), "public_html"), undefined);
  for (const bad of [{ name: "a/b" }, { name: ".." }, { type: "disk" }, { size: -1 }]) assert.equal(api.parseBackupFiles(answer("x", { entries: [{ name: "a", type: "file", size: 1, modified: at, ...bad }] }), "x"), undefined, JSON.stringify(bad));
  assert.deepEqual(api.parseBackupFiles(answer("x", { entries: null }), "x").entries, []);

  const running = { kind: "restore", started_at: "2026-11-24T08:00:00Z", actor: "customer:bakery" };
  const { calls, mock } = server(() => json({ running }, 202));
  await withFetch(mock, () => api.startRestoreFile(accountId, { revision: 7 }, snapshotId, "public_html/index.php", ""));
  assert.deepEqual(calls.map((c) => [c.url, c.body]), [[`/api/v1/websites/sites/${accountId}/backups/restore-file`, { snapshot: snapshotId, path: "public_html/index.php", copy_as: "", expected_revision: 7 }]]);
});

test("one file's restore reads on the tab, and what was in the way says what to do", () => {
  const result = { kind: "restore", status: "succeeded", started_at: "2026-11-24T08:00:00Z", finished_at: "2026-11-24T08:01:00Z", actor: "customer:bakery", snapshot: snapshotId, what: "item", path: "public_html/index.php", copy_as: "index-old.php", message: "Done." };
  const got = api.parseSiteBackups(site({ last_restore: result })).last_restore;
  assert.deepEqual([got.what, got.path, got.copy_as], ["item", "public_html/index.php", "index-old.php"]);
  assert.equal(api.whatLabel[got.what], "One file or folder");
  // It is not something the whole restore can be asked for.
  assert.ok(api.restoreBody({ domain: "example.test", revision: 7 }, snapshot(), "item", "example.test").problem);
  const failed = api.jobFailure({ kind: "restore", step: "place", message: "The website has something else under that name now, which a file cannot replace, so nothing was restored. Restore it as a copy, or rename what is there under Files, then try again." });
  assert.equal(failed.why, "The website has something else under that name now, which a file cannot replace, so nothing was restored.");
  assert.equal(failed.customerNext, "Restore it as a copy, or rename what is there under Files, then try again.");
  assert.equal(failed.adminNext, failed.customerNext);
});

test("a busy site answers 409 with the server's words", async () => {
  const { mock } = server(() => problem(409, "This site already has a backup, restore or drill running. Wait for it to finish, then try again."));
  await withFetch(mock, async () => {
    await assert.rejects(api.startBackup(accountId), (error) => error.status === 409 && /already has a backup/.test(error.why) && error.message === "The backup did not start.");
  });
});

test("reading the site's backups and the storage page", async () => {
  const { calls, mock } = server((url) => url.endsWith("/backups") ? json(site()) : json(storage()));
  await withFetch(mock, async () => {
    const s = await api.getSiteBackups(accountId);
    assert.equal(s.domain, "example.test");
    const st = await api.getBackupStorage();
    assert.equal(st.timezone, "Asia/Dubai");
  });
  assert.deepEqual(calls.map((c) => c.method), ["GET", "GET"]);
  const broken = server(() => json({ configured: true }));
  await withFetch(broken.mock, async () => {
    await assert.rejects(api.getSiteBackups(accountId), (error) => error.status === 0 && /contract/.test(error.technical));
  });
});

const siteExport = (extra = {}) => ({ state: "none", step: "", bytes: 0, name: "", databases: [], certificate: false, has_certificate: true, ...extra });

test("the cPanel backup file's state is read strictly", () => {
  assert.deepEqual(api.parseSiteExport(siteExport()), siteExport());
  const ready = siteExport({ state: "ready", bytes: 52428800, name: "cpmove-examplecom.tar.gz", databases: ["examplecom_wp"], certificate: true, started_at: "2026-12-01T10:00:00Z", expires_at: "2026-12-02T10:00:00Z" });
  assert.deepEqual(api.parseSiteExport(ready), ready);
  const failed = siteExport({ state: "failed", problem: { message: "The server has less than 2.0 GB of disk free.", step: "space" } });
  assert.deepEqual(api.parseSiteExport(failed).problem, { message: "The server has less than 2.0 GB of disk free.", step: "space" });
  for (const bad of [
    siteExport({ state: "done" }), siteExport({ step: "other" }), siteExport({ bytes: -1 }),
    siteExport({ state: "ready", name: "../etc/passwd", expires_at: "2026-12-02T10:00:00Z" }), siteExport({ state: "ready", name: "cpmove-examplecom.tar.gz" }),
    siteExport({ state: "failed" }), siteExport({ problem: { message: "x" } }), siteExport({ databases: ["a b"] }),
  ]) assert.equal(api.parseSiteExport(bad), undefined, JSON.stringify(bad));
  assert.equal(api.exportProgressLine({ step: "files", bytes: 3 << 20 }), "Packing the files: 3\u00a0MB written so far.");
  assert.equal(api.exportProgressLine({ step: "starting", bytes: 0 }), "Starting.");
  assert.match(api.exportHolds({ has_certificate: true }, true)[3], /private key/);
  assert.match(api.exportHolds({ has_certificate: true }, false)[3], /No HTTPS certificate/);
  // Email is hosted elsewhere; the DNS zone may be hosted here, so the line
  // says where its page is and that no backup holds it.
  assert.ok(api.exportLeaves.includes("Email accounts and mail: this file holds none. Mailboxes stay where they are now, on this server or with their email provider."));
  assert.ok(api.exportLeaves.includes("The DNS zone: no backup holds it yet. If this server hosts it, its records are on the website's Domains and SSL page, under DNS zone; if not, they are with the domain's DNS provider."));
  assert.match(readFileSync(new URL("../websites/DnsZoneSection.tsx", import.meta.url), "utf8"), />DNS zone<\/h2>/);
  // GLOSSARY: SSH key, not SFTP key.
  assert.ok(api.exportLeaves.some((line) => /SSH keys/.test(line)) && !api.exportLeaves.some((line) => /SFTP keys?/i.test(line)));
  assert.equal(api.exportDownloadURL(accountId), `/api/v1/websites/sites/${accountId}/backups/export/download`);
});

test("making the file sends include_key alone, with the CSRF token", async () => {
  const { calls, mock } = server(() => json(siteExport({ state: "running", step: "starting", started_at: "2026-12-01T10:00:00Z" }), 202));
  await withFetch(mock, async () => {
    const got = await api.startExport(accountId, true);
    assert.equal(got.state, "running");
    await assert.rejects(api.startExport("not-an-id", false), (error) => error.status === 404);
  });
  assert.deepEqual(calls.map((c) => [c.url, c.method, c.body, c.headers["X-CSRF-Token"]]), [[`/api/v1/websites/sites/${accountId}/backups/export`, "POST", { include_key: true }, session.csrf_token]]);
  const busy = server(() => problem(409, "Another website's export is running on this server, so this one did not start. Wait for it to finish, then try again."));
  await withFetch(busy.mock, async () => {
    await assert.rejects(api.startExport(accountId, false), (error) => error.status === 409 && /Another website's export/.test(error.why));
  });
});

// next is the admin's step and may name the server; customerNext is the part
// a customer's own login can do, and a website's screens add who to ask.
test("a server failure carries the admin's step and the customer's own step", async () => {
  const serverWords = /Sifruno|service log|server's load|account service|[Pp]anel helper/;
  const unavailable = server(() => new Response("<html>unavailable</html>", { status: 503 }));
  await withFetch(unavailable.mock, async () => {
    // A read: reloading is the step for both.
    await assert.rejects(api.getSiteBackups(accountId), (error) => {
      assert.equal(error.why, "A part of the server that this needs is not available right now.");
      assert.equal(error.next, "Reload the page in a minute."); assert.equal(error.customerNext, "Reload the page in a minute.");
      assert.match(error.technical, /HTTP 503; no detail from the server; HTTP 503 here usually means the account service is not running$/);
      assert.doesNotMatch(`${error.message} ${error.why} ${error.customerNext}`, serverWords);
      return true;
    });
    await assert.rejects(api.getSiteExport(accountId), (error) => error.customerNext === "Reload the page in a minute.");
    // A change: the services are the admin's to check.
    await assert.rejects(api.startExport(accountId, false), (error) => {
      assert.match(error.next, /check the Sifruno services on this server/);
      assert.equal(error.customerNext, "Try again in a minute.");
      return true;
    });
  });
  // The server's own explanation stays, and nothing is added under Technical details.
  await withFetch(server(() => problem(503, "Backups cannot run on this server right now.")).mock, async () => {
    await assert.rejects(api.getSiteBackups(accountId), (error) => /cannot run/.test(error.why) && !/no detail from the server/.test(error.technical));
  });
  await withFetch(server(() => new Response("<html>bad gateway</html>", { status: 500 })).mock, async () => {
    await assert.rejects(api.startExport(accountId, false), (error) => /Sifruno service log/.test(error.next) && error.customerNext === "Try again.");
  });
  await withFetch(async () => { throw new TypeError("fetch failed"); }, async () => {
    await assert.rejects(api.getSiteBackups(accountId), (error) => /Check that Sifruno is running/.test(error.next) && error.customerNext === "Check that this computer is online, then try again.");
  });
  await withFetch(server(() => json({ configured: true })).mock, async () => {
    await assert.rejects(api.getSiteBackups(accountId), (error) => /different versions/.test(error.next) && error.customerNext === "Reload the page.");
  });
});

test("a step that suits both readers has no separate customer step, and the words say website", async () => {
  for (const status of [401, 403, 404, 409, 422, 429]) {
    await withFetch(server(() => problem(status, "")).mock, async () => {
      await assert.rejects(api.startExport(accountId, false), (error) => error.status === status && error.next !== "" && error.customerNext === undefined);
    });
  }
  await withFetch(server(() => problem(409, "")).mock, async () => {
    await assert.rejects(api.startExport(accountId, false), (error) => error.why === "Something else is running for this website.");
  });
  await withFetch(server(() => problem(404, "")).mock, async () => {
    await assert.rejects(api.getSiteBackups(accountId), (error) => error.why === "The website or backup was not found.");
  });
});

test("why the backups could not be listed: the reason for both readers, the rest under Technical details", () => {
  const reason = "The backup storage server could not be reached, so the backups cannot be listed.";
  const technical = "step: connect\ncheck the storage server's address, user and host key under Backups\nssh: connect to host backup.example.test port 22: Connection refused";
  // A server that sends the technical part.
  const read = api.parseSiteBackups(site({ snapshots: [], snapshots_error: reason, snapshots_error_technical: technical }));
  assert.equal(read.snapshots_error, reason);
  assert.equal(read.snapshots_error_technical, technical);
  assert.deepEqual(api.listFailure(read), { why: reason, technical, adminNext: "Open Technical details to see what to check, then try again." });
  // An older server sends the reason alone; it reads as before, with nothing
  // under Technical details and the admin's step as it was.
  const old = api.parseSiteBackups(site({ snapshots: [], snapshots_error: "The storage did not answer." }));
  assert.equal(old.snapshots_error, "The storage did not answer.");
  assert.equal("snapshots_error_technical" in old, false);
  assert.deepEqual(api.listFailure(old), { why: "The storage did not answer.", technical: "", adminNext: "Check that the backup storage answers, then try again." });
  // With no reason there is nothing to explain: a stray technical part is dropped.
  assert.equal("snapshots_error_technical" in api.parseSiteBackups(site({ snapshots_error_technical: "step: connect" })), false);
  assert.equal("snapshots_error_technical" in api.parseSiteBackups(site({ snapshots_error: reason, snapshots_error_technical: "" })), false);
  // Read strictly, as the other fields are.
  for (const bad of [42, null, ["step: connect"], "x".repeat(2001)]) assert.equal(api.parseSiteBackups(site({ snapshots_error: reason, snapshots_error_technical: bad })), undefined, JSON.stringify(bad).slice(0, 40));
  // The reason a person reads first names no internal part; those are in the technical part.
  assert.doesNotMatch(api.listFailure(read).why, /restic|broker|account service|panel helper|journalctl|installer/i);
});

// A failed backup or restore as the server now answers it (internal/api's
// GET …/backups, words from sitebackups.JobFailure): the reason in plain
// words for both readers, a next step for each, the rest under Technical
// details.
test("a failed backup or restore: the reason for both readers, a step for each, the rest under Technical details", () => {
  const backup = { kind: "backup", status: "failed", started_at: "2026-12-11T21:15:06Z", finished_at: "2026-12-11T21:15:07Z", actor: "scheduler",
    message: "The backup storage server could not be reached, so nothing was backed up.", step: "connect",
    detail: "check the storage server's address, user and host key under Backups, and that this server's backup key is installed for that user (on storage this server can only add to, with the line Backups shows)\nssh: connect to host backup.example.com port 22: Connection refused Fatal: unable to open repository at sftp:sifbackup@backup.example.com:/srv/restic" };
  const restore = { kind: "restore", status: "failed", started_at: "2026-12-11T21:15:06Z", finished_at: "2026-12-11T21:15:07Z", actor: "local-operator", snapshot: snapshotId, what: "both",
    message: "The database could not be loaded from the backup, so it may be partly restored.", step: "import", detail: "fix the cause, then restore the database again\nERROR 1064 (42000) at line 3" };
  const read = api.parseSiteBackups(site({ last_backup: backup, last_restore: restore }));
  assert.deepEqual(read.last_backup, { snapshot: undefined, what: undefined, ...backup });
  assert.deepEqual(read.last_restore, restore);

  const failed = api.jobFailure(read.last_backup, "HostLelo (your host)");
  assert.equal(failed.why, backup.message);
  assert.equal(failed.adminNext, "Open Technical details to see what to check, then back up again.");
  assert.equal(failed.customerNext, "Ask HostLelo (your host) to check the failure and run another backup.");
  assert.equal(failed.technical, `step: connect\n${backup.detail}`);
  const restored = api.jobFailure(read.last_restore);
  assert.equal(restored.adminNext, "Open Technical details to see what to check, then restore the backup again.");
  assert.equal(restored.customerNext, "Restore the backup again. If it fails again, ask your host for help.");
  assert.equal(restored.technical, `step: import\n${restore.detail}\nbackup id: ${snapshotId}`);
  // An old website's backup is not in this website's own list; and a restore
  // that only could not set the database password is not to be repeated.
  const old = api.jobFailure({ ...read.last_restore, old: true });
  assert.equal(old.adminNext, "Open Technical details to see what to check, then restore the backup again from Server, Backups, Find old websites.");
  assert.equal(old.customerNext, "Ask your host for help.");
  const config = api.jobFailure({ ...read.last_restore, old: true, step: "config" });
  assert.match(config.adminNext, /^On the Databases page, change the password/);
  assert.doesNotMatch(`${config.adminNext} ${config.customerNext}`, /again/);
  // What a person reads first names no internal part and no step only an
  // admin can take; the admin's step and the server's words are technical.
  for (const f of [failed, restored]) {
    assert.doesNotMatch(`${f.why} ${f.customerNext}`, /restic|broker|account service|panel helper|journalctl|installer|MariaDB|under Backups|Sifruno/i);
  }
  assert.match(failed.technical, /under Backups/);
  // An older record with no step or detail: nothing to open, so the admin's
  // step says where to look.
  const bare = api.jobFailure({ kind: "backup", message: "The backup did not finish." });
  assert.equal(bare.technical, "");
  assert.equal(bare.adminNext, "Back up again. If it fails again, check the Sifruno service log.");
});

// A customer's restore backs the website up as it is first: the answer says
// which backup that was, or that it failed, and the step goes back to it.
test("a customer's restore: the backup made before it, and a suspended website", () => {
  const before = "e".repeat(64);
  const restore = { kind: "restore", status: "failed", started_at: "2026-12-26T14:15:06Z", finished_at: "2026-12-26T14:15:07Z", actor: "customer:bakery", snapshot: snapshotId, what: "files",
    message: "Copying the backup's files into this website stopped partway, so some files may already be restored.", step: "copy", detail: "cp: write error", before };
  const read = api.parseSiteBackups(site({ last_restore: restore, suspended: true }));
  assert.deepEqual(read.last_restore, restore);
  assert.equal(read.suspended, true);
  assert.equal(api.jobFailure(read.last_restore, "HostLelo (your host)").customerNext,
    "Restore the backup again. If it fails again, ask HostLelo (your host) for help. To put the website back as it was, restore the backup made just before this restore.");
  const { before: _, ...rest } = restore;
  const failedFirst = api.parseSiteBackups(site({ last_restore: { ...rest, before_failed: true } }));
  assert.equal(failedFirst.last_restore.before_failed, true);
  assert.equal(failedFirst.suspended, undefined);
  assert.equal(api.jobFailure(failedFirst.last_restore).customerNext, "Restore the backup again. If it fails again, ask your host for help.");
  for (const bad of [{ last_restore: { ...restore, before: "e" } }, { last_restore: { ...restore, before_failed: "yes" } }, { suspended: "no" }]) {
    assert.equal(api.parseSiteBackups(site(bad)), undefined);
  }
});

// One file or folder: the server's words say what is there now, and the next
// step fits a full disk, and names the backup made before only when it is.
test("one file or folder that was not brought back says what to do", () => {
  const item = { kind: "restore", status: "failed", what: "item", path: "public_html/index.php", step: "copy", detail: "cp: No space left on device" };
  const here = api.jobFailure({ ...item, message: "Putting index.php back stopped part way.", before: "e".repeat(64) }, "HostLelo (your host)");
  assert.equal(here.why, "Putting index.php back stopped part way.");
  assert.equal(here.customerNext, "Delete files the website does not need, then restore it again. If it fails again, ask HostLelo (your host) for help. To get back what was there, browse the backup made just before this restore.");
  assert.match(here.adminNext, /raise its disk limit, then restore it again\. To get back what was there/);
  assert.match(here.technical, /No space left on device/);
  const copy = api.jobFailure({ ...item, message: "Restoring index.php as a copy stopped part way.", copy_as: "index-old.php" });
  assert.equal(copy.customerNext, "Delete files the website does not need, then restore it again. If it fails again, ask your host for help.");
  assert.match(api.jobFailure({ ...item, message: "It stopped. The access rights of a file or folder there do not let the website change it." }).customerNext, /^Change the access rights under Files, then restore it again\./);
  // Nor is one whose plan leaves Files out sent to Files.
  assert.equal(api.jobFailure({ ...item, message: "It stopped.", copy_as: "index-old.php" }, "HostLelo (your host)", false).customerNext, "Ask HostLelo (your host) to make room for it, then restore it again.");
  // What the backup does not have: the server's reason, then its own step.
  const lacks = api.jobFailure({ ...item, step: "snapshot", detail: "", message: "That file or folder is not in this backup, so the website was not changed. Open the backup's files again and choose it from the list." });
  assert.equal(lacks.why, "That file or folder is not in this backup, so the website was not changed.");
  assert.equal(lacks.customerNext, "Open the backup's files again and choose it from the list.");
  assert.equal(lacks.adminNext, lacks.customerNext);
  assert.equal(api.jobFailure({ kind: "restore", what: "both", step: "snapshot", message: "That backup is not one of this website's backups, so the website was not changed." }).customerNext, "Choose another backup, then restore again.");
});

test("a cPanel backup file that could not be made: the server's reason and its next step, the rest under Technical details", () => {
  const problem = {
    message: "There is not enough free disk space on this server to make the file, so the cPanel backup file was not made.",
    next: "Try again later. If it keeps failing, ask whoever runs this server to free up disk space.",
    step: "space",
    detail: "The server has less than 2.0 GB of disk free, which must stay free for the server itself, so the website was not exported. Free up disk space on the server, then try again.",
  };
  const read = api.parseSiteExport(siteExport({ state: "failed", problem }));
  assert.deepEqual(read.problem, problem);
  assert.deepEqual(api.exportFailure(read.problem), { why: problem.message, next: problem.next, technical: `step: space\n${problem.detail}` });
  // An older server sends no next step: the panel's own.
  const older = api.parseSiteExport(siteExport({ state: "failed", problem: { message: "The server did not finish the cPanel backup file, so there is no file." } }));
  assert.deepEqual(api.exportFailure(older.problem), { why: "The server did not finish the cPanel backup file, so there is no file.", next: "Make the file again. If it fails again, look at Technical details.", technical: "" });
  // next is read strictly, as the other fields are.
  for (const bad of [42, null, "x".repeat(2001)]) assert.equal(api.parseSiteExport(siteExport({ state: "failed", problem: { ...problem, next: bad } })), undefined, JSON.stringify(bad).slice(0, 40));
  assert.equal("next" in api.parseSiteExport(siteExport({ state: "failed", problem: { ...problem, next: "" } })).problem, false);
});

test("a WordPress update sends the parts named and the page's revision, and its result reads back", async () => {
  const { calls, mock } = server(() => json({ running: { kind: "update", started_at: "2026-11-24T10:00:00Z", actor: "local-operator" } }, 202));
  await withFetch(mock, async () => {
    const job = await api.startWordPressUpdate(accountId, 7, { core: true, plugins: ["akismet"], themes: [] });
    assert.equal(job.kind, "update");
  });
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, `/api/v1/websites/sites/${accountId}/wordpress-updates`);
  assert.equal(calls[0].method, "POST");
  // No empty list goes out: the server takes a part left out as not chosen.
  assert.deepEqual(calls[0].body, { expected_revision: 7, core: true, plugins: ["akismet"] });
  assert.match(api.runningLine({ kind: "update", started_at: "2026-11-24T10:00:00Z", actor: "local-operator" }, "UTC"), /^A WordPress update, with a backup first, is running/);

  const update = { kind: "update", status: "failed", started_at: "2026-11-24T10:00:00Z", finished_at: "2026-11-24T10:03:00Z", actor: "local-operator", snapshot: snapshotId, version: "6.8.1", message: "WordPress was updated to 6.8.1, but the home page no longer answers (HTTP 500).", step: "home page", detail: "before the update: HTTP 200; after it: HTTP 500" };
  const read = api.parseSiteBackups(site({ last_update: update }));
  assert.equal(read.last_update.version, "6.8.1");
  assert.equal(read.last_update.snapshot, snapshotId);
  assert.equal(api.kindLabel[read.last_update.kind], "WordPress update");
  // Whether nothing was updated, from a server that says so.
  assert.equal("unchanged" in read.last_update, false);
  assert.equal(api.parseSiteBackups(site({ last_update: { ...update, unchanged: true } })).last_update.unchanged, true);
  assert.equal(api.parseSiteBackups(site({ last_update: { ...update, unchanged: "yes" } })), undefined);
  // An older server sends no last_update; one of another kind is refused.
  assert.equal("last_update" in api.parseSiteBackups(site()), false);
  assert.equal(api.parseSiteBackups(site({ last_update: { ...update, kind: "backup" } })), undefined);
});

test("a WordPress update with nothing to update, or a name the check never listed, sends nothing", async () => {
  const { calls, mock } = server(() => json({}, 500));
  await withFetch(mock, async () => {
    await assert.rejects(api.startWordPressUpdate(accountId, 7, { core: false, plugins: [], themes: [] }), /did not start/);
    await assert.rejects(api.startWordPressUpdate(accountId, 7, { core: false, plugins: ["--all"], themes: [] }), (e) => e.why.includes("not one the update check listed"));
    await assert.rejects(api.startWordPressUpdate("nope", 7, { core: true, plugins: [], themes: [] }), /did not start/);
  });
  assert.equal(calls.length, 0);
});

const goodCopy = { status: "succeeded", started_at: "2026-11-23T22:30:00Z", finished_at: "2026-11-23T22:30:20Z", actor: "scheduler", snapshot: snapshotId, bytes: 5242880, message: "The server's own settings were copied to the backup storage." };
const failedCopy = { status: "failed", started_at: "2026-11-24T22:30:00Z", finished_at: "2026-11-24T22:30:09Z", actor: "local-operator", bytes: 0, message: "The panel could not reach the backup storage server, so nothing was copied.", step: "connect", detail: "no route to host" };

test("the server's own settings: the last copy, the last good one, and an older server's answer without any", () => {
  const copies = { running_since: null, last: failedCopy, last_good: goodCopy };
  const read = (value) => api.parseBackupStorage(storage({ server_copies: value }))?.server_copies;
  assert.equal(api.parseBackupStorage(storage()).server_copies, undefined);
  assert.deepEqual(JSON.parse(JSON.stringify(read(copies))), copies);
  assert.deepEqual(read({ running_since: null, last: null, last_good: null }), { running_since: null, last: null, last_good: null });
  for (const bad of [null, [], {}, { ...copies, running_since: "now" }, { ...copies, last: {} }, { ...copies, last: { ...failedCopy, status: "unknown" } }, { ...copies, last: { ...failedCopy, bytes: -1 } }, { ...copies, last_good: failedCopy }, { running_since: null, last: null }]) {
    assert.equal(api.parseBackupStorage(storage({ server_copies: bad })), undefined, JSON.stringify(bad));
  }
  const none = { running_since: null, last: null, last_good: null };
  assert.deepEqual([api.serverCopyWords(none, false, "UTC").detail, api.serverCopyWords(none, true, "UTC").detail], ["Set up backup storage first.", "The next nightly backup makes the first one, or choose Copy now."]);
  assert.equal(api.serverCopyWords({ ...copies, running_since: "2026-11-25T08:00:00Z" }, true, "UTC").label, "Copying now");
  const good = api.serverCopyWords({ ...copies, last: goodCopy }, true, "UTC");
  assert.deepEqual([good.tone, good.at, good.detail.replaceAll("\u00a0", " "), good.technical], ["success", goodCopy.finished_at, "5 MB. Started by the nightly schedule.", `backup id: ${snapshotId}`]);
  // A failure says why, what is still there, and what to do.
  const failed = api.serverCopyWords(copies, true, "UTC");
  assert.equal(failed.tone, "danger");
  assert.match(failed.detail, /so nothing was copied\. The last good copy is from .*2026.*, 5\u00a0MB\.$/);
  assert.match(failed.next, /Copy now/);
  assert.equal(failed.technical, "step: connect\nno route to host");
  assert.match(api.serverCopyWords({ ...copies, last_good: null }, true, "UTC").detail, /There is no good copy yet\.$/);
});

test("Copy now sends nothing but the request, and a running copy is said as the server says it", async () => {
  const running = { running_since: "2026-11-25T08:00:00Z", last: null, last_good: null };
  const { calls, mock } = server(() => json(storage({ server_copies: running }), 202));
  await withFetch(mock, async () => {
    assert.deepEqual((await api.startServerCopy()).server_copies, running);
    assert.deepEqual([calls[0].url, calls[0].method, calls[0].body, calls[0].headers["X-CSRF-Token"]], ["/api/v1/websites/backup-storage/server-copy", "POST", {}, session.csrf_token]);
  });
  await withFetch(server(() => problem(409, "A copy of the server's own settings is running already, so another was not started.")).mock, async () => {
    await assert.rejects(api.startServerCopy(), (error) => error.message === "The copy of the server's settings did not start." && error.why.includes("running already") && !error.next.includes("website"));
  });
});

// What the real handler answered: internal/api/backup_lock_test.go writes
// this file and fails when the answers change.
const lockAnswers = JSON.parse(readFileSync(new URL("../../../internal/api/testdata/backup-storage-lock.json", import.meta.url), "utf8"));

test("the server's own answers about locked storage read as they are, and nothing else reads as locked", () => {
  const states = Object.fromEntries(Object.entries(lockAnswers).map(([name, answer]) => [name, api.parseBackupStorage(answer)?.lock?.state]));
  assert.deepEqual(states, { home: "not_locked", unknown_after_not_locked: "unknown", locked: "locked", never: "unknown", not_locked: "not_locked", saved: "locked", sftp: undefined, unknown: "unknown" });
  assert.equal(api.parseBackupStorage(lockAnswers.sftp).target.append_only, undefined);
  const locked = api.parseBackupStorage(lockAnswers.locked);
  assert.equal(locked.target.append_only, true);
  assert.deepEqual(locked.lock.stored, { at: "2026-12-30T02:31:00Z", bytes: 52428800, backups: 61, oldest: "2026-10-16T02:31:00Z", overdue: 7 });
  const open = api.parseBackupStorage(lockAnswers.not_locked).lock;
  assert.match(open.message, /opens SFTP/); assert.match(open.technical, /SFTP/); assert.equal(open.stored, null);
  assert.equal(api.parseBackupStorage(lockAnswers.never).lock.checked_at, null);
  assert.equal(api.parseBackupStorageSaved(lockAnswers.saved).lock.state, "locked");
  // An answer with a state it does not know, or Locked without a check, is
  // not in the agreed form: the page then says that, and never Locked.
  for (const lock of [{ state: "Locked" }, { state: "toString" }, { state: true }, { checked_at: null }, { message: "" }, { stored: { at: "x" } }, { stored: undefined }])
    assert.equal(api.parseBackupStorage({ ...lockAnswers.locked, lock: { ...lockAnswers.locked.lock, ...lock } }), undefined, JSON.stringify(lock));
  // A server older than the check sends none.
  assert.equal("lock" in api.parseBackupStorage(storage()), false);
});

test("add-only storage is asked for in so many words, and ordinary storage sends what it always sent", async () => {
  const form = { host: "backup.example.com", port: "22", user: "sifbackup", path: "/srv/backups/web1", known_hosts: hostKey };
  assert.deepEqual(Object.keys(api.targetBody({ ...form, append_only: false }).body), ["host", "port", "user", "path", "known_hosts"]);
  assert.equal(api.targetBody({ ...form, append_only: true }).body.append_only, true);
  assert.equal(api.formFromTarget(api.parseBackupStorage(lockAnswers.locked).target).append_only, true);
  assert.equal("append_only" in api.formFromTarget(api.parseBackupStorage(lockAnswers.sftp).target), false);
  const { calls, mock } = server(() => json(lockAnswers.saved));
  await withFetch(mock, async () => {
    await api.saveBackupStorage({ ...form, append_only: true });
    await api.openBackupStorage({ ...form, append_only: true }, "p".repeat(43), false);
  });
  assert.deepEqual(calls.map((call) => call.body.append_only), [true, true]);
});

test("a check sends nothing but the request, and one that could not start says what to do", async () => {
  const { calls, mock } = server(() => json(lockAnswers.unknown));
  await withFetch(mock, async () => { assert.equal((await api.checkStorageLock()).lock.state, "unknown"); });
  assert.deepEqual([calls[0].url, calls[0].method, calls[0].body, calls[0].headers["X-CSRF-Token"]], ["/api/v1/websites/backup-storage/lock-check", "POST", {}, session.csrf_token]);
  await withFetch(server(() => problem(409, "The storage is being checked already.")).mock, async () => {
    await assert.rejects(api.checkStorageLock(), (error) => error.status === 409 && error.message === "The storage was not checked." && error.next === "Reload the page in a minute.");
  });
  // An answer without a lock is no answer to this question.
  await withFetch(server(() => json(lockAnswers.sftp)).mock, async () => { await assert.rejects(api.checkStorageLock(), (error) => error.status === 0); });
});

test("a website says who removes its old backups", () => {
  assert.equal(api.keptLine(api.parseSiteBackups(site())), "Kept: all from the last 7 days, and 4 weekly.");
  assert.equal(api.keptLine(api.parseSiteBackups(site({ storage_cleans_up: true }))), "How long they are kept is set on the backup storage server.");
  assert.equal(api.parseSiteBackups(site({ storage_cleans_up: "yes" })), undefined);
});

// The helper decides this too, from the same table.
test("storage this server can only add to needs a folder of its own", () => {
  const { user, taken, refused } = JSON.parse(readFileSync(new URL("../../../internal/hostaccounts/testdata/add-only-folders.json", import.meta.url), "utf8"));
  const body = (path, change) => api.targetBody({ host: "backup.example.test", port: "22", user, path, known_hosts: `${hostKey}\n`, append_only: true, ...change });
  for (const path of taken) assert.equal(body(path).body?.path, path, path);
  for (const path of refused) {
    assert.equal(body(path).field, "path", path);
    assert.match(body(path).problem, /only the backups/);
    assert.equal(body(path, { append_only: false }).body?.path, path, `SFTP in ${path}`);
  }
  for (const path of [".", "~", "backups", "~/backups", "/", "/home/", "/srv/../home/other"]) assert.equal(body(path).field, "path", path);
  const root = body("/srv/backups/web1", { user: "root" });
  assert.equal(root.field, "user");
  assert.equal(body("/srv/backups/web1", { user: "root", append_only: false }).body.user, "root");
});

test("not locked stays said while later checks do not get through", () => {
  const { lock } = api.parseBackupStorage(lockAnswers.unknown_after_not_locked);
  assert.equal(lock.state, "unknown");
  assert.equal(lock.not_locked_at, "2026-12-29T00:31:00Z");
  assert.equal(api.parseBackupStorage(lockAnswers.locked).lock.not_locked_at, null);
  assert.equal(api.parseBackupStorage(lockAnswers.home).lock.state, "not_locked");
  const { not_locked_at: _, ...older } = lockAnswers.locked.lock;
  assert.equal(api.parseBackupStorage({ ...lockAnswers.locked, lock: older }).lock.not_locked_at, null);
  assert.equal(api.parseBackupStorage({ ...lockAnswers.locked, lock: { ...older, not_locked_at: "soon" } }), undefined);
});
