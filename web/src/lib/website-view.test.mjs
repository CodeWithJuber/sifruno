// A website's page header: its status lights and its sections. Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const formatURL = moduleURL(read("./format.ts"));
const websitesURL = moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)));
const toolsURL = moduleURL(read("./site-tools-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const backupsURL = moduleURL(read("./site-backups-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const pageURL = moduleURL(read("./site-page.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-tools-api"', JSON.stringify(toolsURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)));
const view = await import(moduleURL(read("./website-view.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)).replaceAll('"./site-page"', JSON.stringify(pageURL))));

const now = new Date("2026-11-24T10:00:00Z");
const backups = (change = {}) => ({
  configured: true, ready: true, domain: "example.com", revision: 4, nightly_at: "02:30", timezone: "UTC",
  running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "", ...change,
});
const snapshot = (time) => ({ id: "a".repeat(64), time, bytes: 1024, files: 3, databases: [] });

test("the state light names each website state in words", () => {
  assert.deepEqual(view.stateFact("active"), { id: "state", tone: "ok", text: "Live" });
  assert.equal(view.stateFact("suspended").tone, "attention");
  assert.equal(view.stateFact("recovery_required").text, "Needs review");
  assert.equal(view.stateFact("partly_deleted").tone, "problem");
  assert.equal(view.stateFact("something-new").tone, "neutral");
});

test("the certificate light says until when, and warns when renewal is late", () => {
  assert.deepEqual(view.certificateFact({ on: false }, now), { id: "https", tone: "attention", text: "No certificate yet" });
  const valid = view.certificateFact({ on: true, not_after: "2027-02-21T12:30:00Z" }, now);
  assert.equal(valid.tone, "ok");
  assert.equal(valid.text, "HTTPS until");
  assert.ok(valid.when && valid.when.length > 0);
  assert.equal(view.certificateFact({ on: true, not_after: "2026-12-01T00:00:00Z" }, now).tone, "attention");
  const expired = view.certificateFact({ on: true, not_after: "2026-11-01T00:00:00Z" }, now);
  assert.equal(expired.tone, "problem");
  assert.equal(expired.text, "Certificate expired");
  assert.equal(view.certificateFact({ on: true }, now).text, "HTTPS");
});

test("the backup light says when the website was last backed up, or why not", () => {
  assert.equal(view.backupFact(undefined, false, now).text, "Reading backups");
  assert.equal(view.backupFact(undefined, true, now).text, "Backups not read");
  assert.equal(view.backupFact(backups({ configured: false }), false, now).tone, "problem");
  assert.equal(view.backupFact(backups({ ready: false }), false, now).text, "Backups cannot run");
  assert.deepEqual(view.backupFact(backups(), false, now), { id: "backup", tone: "attention", text: "No backup yet" });
  assert.deepEqual(view.backupFact(backups(), false, now, "2026-11-24T08:00:00Z"), { id: "backup", tone: "neutral", text: "First backup tonight at 02:30" }, "a website made today has had no night yet");
  assert.equal(view.backupFact(backups(), false, now, "2026-11-20T08:00:00Z").tone, "attention");
  const fresh = view.backupFact(backups({ snapshots: [snapshot("2026-11-24T02:30:00Z")] }), false, now);
  assert.equal(fresh.tone, "ok");
  assert.equal(fresh.text, "Backed up");
  // On the browser's clock; named only where the server's (UTC) differs.
  const zone = process.env.TZ;
  try {
    process.env.TZ = "UTC";
    assert.match(view.backupFact(backups({ snapshots: [snapshot("2026-11-24T02:30:00Z")] }), false, now).when, /24.*2026.*\b(0?2[:.]30)(\s?AM)?$/);
    process.env.TZ = "Asia/Dubai";
    assert.match(view.backupFact(backups({ snapshots: [snapshot("2026-11-24T02:30:00Z")] }), false, now).when, /24.*2026.*\b(0?6[:.]30)(\s?AM)? \S+$/);
  } finally {
    if (zone === undefined) delete process.env.TZ; else process.env.TZ = zone;
  }
  assert.equal(view.backupFact(backups({ snapshots: [snapshot("2026-11-20T02:30:00Z")] }), false, now).tone, "attention");
  const failed = view.backupFact(backups({ snapshots: [snapshot("2026-11-20T02:30:00Z")], last_backup: { kind: "backup", status: "failed", started_at: "2026-11-24T02:30:00Z", finished_at: "2026-11-24T02:31:00Z", actor: "scheduler", message: "no space" } }), false, now);
  assert.equal(failed.tone, "problem");
  assert.equal(failed.text, "Last backup failed");
});

test("the header shows state, certificate and backup, or only the state of a partly deleted website", () => {
  const live = view.headerFacts({ state: "active", https: { on: true, not_after: "2027-02-21T12:30:00Z" }, created_at: "2026-11-01T00:00:00Z" }, backups(), false, now);
  assert.deepEqual(live.map((fact) => fact.id), ["state", "https", "backup"]);
  assert.deepEqual(view.headerFacts({ state: "partly_deleted", https: { on: false } }, undefined, false, now).map((fact) => fact.id), ["state"]);
});

test("every section is a tab, and a customer's login has no Settings tab", () => {
  const ids = (tabs) => tabs.map((tab) => tab.id);
  assert.deepEqual(ids(view.websiteSections("active", true)), ["overview", "domains", "files", "databases", "backups", "cron", "logs", "settings"]);
  assert.deepEqual(ids(view.websiteSections("active", false)), ["overview", "domains", "files", "databases", "backups", "cron", "logs"]);
  assert.deepEqual(ids(view.websiteSections("active", false, "settings")).at(-1), "settings");
  assert.deepEqual(ids(view.websiteSections("partly_deleted", true)), ["overview", "settings"]);
});

test("an alias's certificate light says on, on its way, waiting for DNS or http only", () => {
  assert.deepEqual(view.aliasFact("on"), { tone: "ok", text: "HTTPS" });
  assert.equal(view.aliasFact("pending").text, "Certificate on its way");
  assert.equal(view.aliasFact("waiting_for_dns").tone, "attention");
  assert.equal(view.aliasFact("off").text, "http only");
});

test("only the checklist lines that need the person are kept", () => {
  const lines = [
    { id: "serving", label: "Serving visitors", state: "ok", detail: "" },
    { id: "https", label: "HTTPS certificate", state: "problem", detail: "", fix: "domains" },
    { id: "disk", label: "Disk space", state: "checking", detail: "" },
    { id: "backups", label: "Recent backup", state: "attention", detail: "", fix: "backups" },
  ];
  assert.deepEqual(view.needsAttention(lines).map((line) => line.id), ["https", "backups"]);
  const noBackup = [{ id: "backups", label: "Recent backup", state: "attention", detail: "No backup yet. Backups run every night at 02:30.", fix: "backups" }];
  assert.deepEqual(view.needsAttention(noBackup, "2026-11-24T08:00:00Z", now), [], "a new website's first backup is not due yet");
  assert.equal(view.needsAttention(noBackup, "2026-11-20T08:00:00Z", now).length, 1);
});
