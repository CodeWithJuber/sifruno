// A website's PHP settings client: the strict reading of the server's
// answer, the table of allowed values (each edge in and out), what a save
// sends, and the problems in the panel's words; synthetic answers and
// fetch, no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const api = await import(moduleURL(read("./php-settings-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL))));
const host = await import(moduleURL(read("./your-host.ts")));

const accountId = "0123456789abcdef0123456789abcdef";
const six = ["memory_limit", "upload_max_filesize", "post_max_size", "max_execution_time", "max_input_time", "max_input_vars"];
// The contract's example answer, with a moved setting outside the six.
const answer = (change = {}) => ({
  $schema: "http://127.0.0.1/schemas/PhpSettings.json",
  account_id: accountId, revision: 8, memory_limit_max: "512M", editable: [...six], limits: [],
  settings: [
    { name: "display_errors", value: "off", source: "move", locked: false },
    { name: "max_execution_time", value: "120", source: "move", locked: true },
    { name: "memory_limit", value: "256M", source: "panel", locked: false },
  ],
  raised_by_ai: [],
  ...change,
});
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-11T10:15:00Z" };
const json = (value, status = 200, type = "application/json") => new Response(JSON.stringify(value), { status, headers: { "Content-Type": type } });
const problem = (status, detail, errors) => json({ title: { 409: "Conflict", 422: "Unprocessable Entity", 503: "Service Unavailable" }[status] ?? "Error", status, detail, ...(errors ? { errors } : {}) }, status, "application/problem+json");

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}
// A fetch that answers the session check, then the save with answerSave;
// it keeps what was sent.
function saving(answerSave) {
  const sent = [];
  const mock = async (url, init = {}) => {
    sent.push({ url, method: init.method ?? "GET", csrf: init.headers?.["X-CSRF-Token"], body: init.body ? JSON.parse(init.body) : undefined });
    if (url === "/api/v1/session") return json(session);
    return answerSave(JSON.parse(init.body));
  };
  return { sent, mock };
}

test("the contract's answer is read as it is", () => {
  const view = api.parsePhpSettings(answer());
  assert.deepEqual(view, {
    account_id: accountId, revision: 8, memory_limit_max: "512M", editable: six, limits: [],
    settings: [
      { name: "display_errors", value: "off", source: "move", locked: false },
      { name: "max_execution_time", value: "120", source: "move", locked: true },
      { name: "memory_limit", value: "256M", source: "panel", locked: false },
    ],
    raised_by_ai: [],
  });
  // No setting at all, and a time zone the move brought, are fine.
  assert.deepEqual(api.parsePhpSettings(answer({ settings: [] })).settings, []);
  assert.equal(api.parsePhpSettings(answer({ settings: [{ name: "date.timezone", value: "Europe/Berlin", source: "move", locked: false }] })).settings[0].value, "Europe/Berlin");
  // A moved value the panel would not take (no limit) is still shown.
  assert.equal(api.parsePhpSettings(answer({ settings: [{ name: "max_input_time", value: "-1", source: "move", locked: false }] })).settings[0].value, "-1");
  // A memory_limit capped at a large account's memory.
  assert.equal(api.parsePhpSettings(answer({ memory_limit_max: "131072M", settings: [{ name: "memory_limit", value: "131072M", source: "panel", locked: false }] })).memory_limit_max, "131072M");
});

test("anything else in the answer is refused", () => {
  const setting = (s) => ({ settings: [{ name: "memory_limit", value: "256M", source: "panel", locked: false, ...s }] });
  for (const bad of [
    { account_id: "nope" }, { account_id: accountId.toUpperCase() }, { revision: 0 }, { revision: "8" }, { revision: 1.5 },
    { memory_limit_max: "512" }, { memory_limit_max: 512 }, { memory_limit_max: "-1" }, { memory_limit_max: "512MB" },
    { editable: "memory_limit" }, { editable: ["memory_limit", "memory_limit"] }, { editable: ["open_basedir"] }, { editable: [...six, "memory_limit"] },
    { settings: null }, { settings: {} }, { settings: Array.from({ length: 65 }, (_, i) => ({ name: `a${i}`, value: "1", source: "move", locked: false })) },
    setting({ source: "php" }), setting({ source: undefined }), setting({ locked: "false" }), setting({ locked: undefined }),
    setting({ name: "Memory_Limit" }), setting({ name: "memory limit" }), setting({ name: "" }), setting({ name: 7 }),
    setting({ value: "256M\nphp_admin_value open_basedir /" }), setting({ value: "/etc/passwd" }), setting({ value: "" }), setting({ value: 256 }), setting({ value: "a".repeat(65) }),
    // The panel sets only the six, each in its own form.
    setting({ name: "display_errors", value: "on" }), setting({ value: "-1" }), setting({ value: "256" }),
    setting({ name: "max_execution_time", value: "0" }), setting({ name: "max_input_vars", value: "1e3" }),
    { settings: [{ name: "memory_limit", value: "256M", source: "panel", locked: false }, { name: "memory_limit", value: "128M", source: "move", locked: false }] },
  ]) assert.equal(api.parsePhpSettings(answer(bad)), undefined, JSON.stringify(bad));
  for (const bad of [null, [], "x", 7]) assert.equal(api.parsePhpSettings(bad), undefined);
});

test("the table of values, each edge in and out", () => {
  const rule = (name) => api.ruleOf(name);
  const ok = (name, value, max = "512M") => assert.equal(api.checkValue(rule(name), value, max), undefined, `${name}=${value} should be allowed`);
  const no = (name, value, part, max = "512M") => assert.match(api.checkValue(rule(name), value, max) ?? "", part, `${name}=${value} should be refused`);
  // memory_limit: 32M up to the website's memory.
  ok("memory_limit", "32M"); ok("memory_limit", "32768K"); ok("memory_limit", "512M"); ok("memory_limit", "256m"); ok("memory_limit", " 256M ");
  no("memory_limit", "31M", /must be from 32M to 512M \(this website's memory\)\./); no("memory_limit", "32767K", /from 32M to 512M/);
  no("memory_limit", "513M", /from 32M to 512M/); no("memory_limit", "1G", /from 32M to 512M/); ok("memory_limit", "1G", "1024M"); no("memory_limit", "2G", /to 1024M/, "1024M");
  // Without the website's memory, only its least is checked; the server checks the rest.
  assert.equal(api.checkValue(rule("memory_limit"), "99999G"), undefined);
  assert.equal(api.checkValue(rule("memory_limit"), "31M"), "Memory per request must be 32M or more.");
  // A website with less memory than PHP's least cannot set it here.
  no("memory_limit", "32M", /cannot be set here: this website's memory \(16M\) is less than PHP's 32M/, "16M");
  // upload_max_filesize and post_max_size: 1M to 2G.
  for (const name of ["upload_max_filesize", "post_max_size"]) {
    ok(name, "1M"); ok(name, "1024K"); ok(name, "2G"); ok(name, "2048M"); ok(name, "99999K"); ok(name, "64m");
    no(name, "1023K", /from 1M to 2G/); no(name, "0M", /from 1M to 2G/); no(name, "2049M", /from 1M to 2G/); no(name, "3G", /from 1M to 2G/); no(name, "99999M", /from 1M to 2G/);
    // 2G in K is 7 digits: a size has at most 5.
    no(name, "2097152K", /up to 5 digits/);
  }
  // A size: 1 to 5 digits, then K, M or G. Nothing else.
  for (const v of ["256", "256MB", "256 M", "M", "123456M", "-1", "1.5G", "0x10M", "256T", "２５６M", "256M;", "256M php_admin_value"]) no("upload_max_filesize", v, /Write a size as a number of up to 5 digits, then K, M or G, such as 64M\. Largest upload can be 1M to 2G\./);
  // Seconds: 1 to 3600, plain digits, no leading zero.
  for (const name of ["max_execution_time", "max_input_time"]) {
    ok(name, "1"); ok(name, "3600"); ok(name, "120");
    no(name, "3601", /must be from 1 to 3600 seconds\./);
    for (const v of ["0", "-1", "01", "60s", "1.5", "1e3", " ", "+5", "120 "]) if (v.trim() && v.trim() !== "120") no(name, v, /Write whole seconds in digits only|must be from/);
  }
  // Counts: 100 to 100000.
  ok("max_input_vars", "100"); ok("max_input_vars", "100000"); ok("max_input_vars", "3000");
  no("max_input_vars", "99", /must be from 100 to 100000\./); no("max_input_vars", "100001", /must be from 100 to 100000\./);
  no("max_input_vars", "0100", /Write a whole number in digits only/); no("max_input_vars", "1,000", /Write a whole number/); no("max_input_vars", "-1", /Write a whole number/);
  // Empty is "not set here", always allowed.
  for (const name of six) ok(name, ""), ok(name, "   ");
});

test("the form's values become the set to send, in the table's order, with the post at least the upload", () => {
  const view = api.parsePhpSettings(answer());
  const draft = { max_input_vars: "3000", memory_limit: "256m", upload_max_filesize: " 64M ", post_max_size: "", max_execution_time: "", max_input_time: "" };
  assert.deepEqual(api.readPhpDraft(draft, view), { settings: [{ name: "memory_limit", value: "256M" }, { name: "upload_max_filesize", value: "64M" }, { name: "max_input_vars", value: "3000" }], errors: {} });
  // Both set here: the post must hold the upload.
  const small = api.readPhpDraft({ upload_max_filesize: "64M", post_max_size: "32M" }, view);
  assert.match(small.errors.post_max_size, /^Largest form post must be at least the largest upload \(64M\)/);
  assert.deepEqual(small.settings, [{ name: "upload_max_filesize", value: "64M" }]);
  assert.deepEqual(api.readPhpDraft({ upload_max_filesize: "1G", post_max_size: "1024M" }, view).errors, {}, "equal sizes in other units are fine");
  assert.deepEqual(api.readPhpDraft({ post_max_size: "8M" }, view).errors, {}, "only one of them set here: nothing to compare");
  // A name the server does not list as editable is not sent.
  assert.deepEqual(api.readPhpDraft({ memory_limit: "256M", max_input_vars: "3000" }, { ...view, editable: ["memory_limit"] }).settings, [{ name: "memory_limit", value: "256M" }]);
  // What the form opens with: the panel's own values, the rest empty.
  assert.deepEqual(api.draftOf(view), { memory_limit: "256M", upload_max_filesize: "", post_max_size: "", max_execution_time: "", max_input_time: "", max_input_vars: "" });
  assert.deepEqual(api.panelSet(view), [{ name: "memory_limit", value: "256M" }]);
  assert.equal(api.sameSet(api.panelSet(view), [{ name: "memory_limit", value: "256m" }]), true);
  assert.equal(api.sameSet(api.panelSet(view), []), false);
});

test("a customer's form: what an admin allows, up to its limit, and what is in force already", () => {
  const settings = [{ name: "memory_limit", value: "512M", source: "panel", locked: false }, { name: "post_max_size", value: "32M", source: "panel", locked: false }, { name: "max_input_vars", value: "20000", source: "panel", locked: false }];
  const editable = ["memory_limit", "upload_max_filesize", "max_input_vars"];
  const limits = [{ name: "memory_limit", value: "512M" }, { name: "upload_max_filesize", value: "64M" }, { name: "max_input_vars", value: "5000" }];
  const view = api.parsePhpSettings(answer({ editable, limits, settings }));
  assert.deepEqual([view.editable, view.limits], [editable, limits]);
  assert.equal(api.limitOf(view, "max_input_vars"), "5000");
  assert.equal(api.limitOf(view, "post_max_size"), undefined);
  assert.deepEqual(editable.map((name) => api.rangeText(api.ruleOf(name), "512M", api.limitOf(view, name))), ["32M to 512M (this website's memory)", "1M to 64M", "100 to 5000"]);
  assert.equal(api.rangeText(api.ruleOf("max_input_time"), "512M", "300"), "1 to 300 seconds");
  // The form is compared with, and sends, only its own part.
  assert.deepEqual(api.editableSet(view), [{ name: "memory_limit", value: "512M" }, { name: "max_input_vars", value: "20000" }]);
  // The value in force may stay above the limit; another one may not.
  assert.deepEqual(api.readPhpDraft(api.draftOf(view), view), { settings: api.editableSet(view), errors: {} });
  assert.equal(api.readPhpDraft({ max_input_vars: "20001" }, view).errors.max_input_vars, "Most form fields must be from 100 to 5000. Your host can allow more.");
  // The largest form post is the host's: a larger upload is refused on the upload.
  assert.match(api.readPhpDraft({ upload_max_filesize: "64M" }, view).errors.upload_max_filesize, /^Largest upload must be at most the largest form post \(32M\).*Your host can raise that\.$/);
  assert.deepEqual(api.readPhpDraft({ upload_max_filesize: "16M" }, view), { settings: [{ name: "upload_max_filesize", value: "16M" }], errors: {} });
  // Sizes compare as sizes, in any unit.
  assert.deepEqual(["65536K", "64m", "65M", "1G"].map((v) => api.overLimit(api.ruleOf("upload_max_filesize"), v, "64M")), [false, false, true, true]);
  // An answer whose limits do not go with what may be changed is not used.
  for (const wrong of [undefined, limits.slice(1), [...limits.slice(1), limits[1]], [{ name: "post_max_size", value: "64M" }, ...limits.slice(1)], [{ name: "memory_limit", value: "lots" }, ...limits.slice(1)]]) assert.equal(api.parsePhpSettings(answer({ editable, limits: wrong, settings })), undefined);
  // A customer cannot resume its website, so it is not told to.
  assert.doesNotMatch(api.phpSettingsChange("suspended", true).why, /Resume/);
});

test("what the list shows: where each value came from, the range, the lock, the rest of the move", () => {
  const view = api.parsePhpSettings(answer());
  const rows = api.rowsOf(view);
  assert.deepEqual(rows.map((r) => r.rule.name), six);
  assert.deepEqual(rows.map((r) => r.rule.label), ["Memory per request", "Largest upload", "Largest form post", "Longest run time", "Longest input time", "Most form fields"]);
  assert.deepEqual(rows.map((r) => api.sourceText(r.setting)), ["Set here", "PHP's default", "PHP's default", "From the move", "PHP's default", "PHP's default"]);
  assert.deepEqual(rows.map((r) => api.rangeText(r.rule, view.memory_limit_max)), ["32M to 512M (this website's memory)", "1M to 2G", "1M to 2G", "1 to 3600 seconds", "1 to 3600 seconds", "100 to 100000"]);
  assert.equal(api.lockNote(rows[3].setting), "Locked by the move: the website's own PHP code cannot change it with ini_set.");
  assert.equal(api.lockNote(rows[0].setting), undefined);
  assert.match(api.lockNote({ source: "panel", locked: true }), /^Locked, as the move left it/);
  assert.deepEqual(api.otherSettings(view).map((s) => s.name), ["display_errors"]);
  assert.equal(api.valueText("seconds", "120"), "120 seconds");
  assert.equal(api.valueText("seconds", "1"), "1 second");
  assert.equal(api.valueText("seconds", "0"), "0 (no limit of its own)");
  assert.equal(api.valueText("size", "256m"), "256M");
  assert.equal(api.phpReadsFromHere, "PHP reads these settings from here. php_value lines in .htaccess and .user.ini files are ignored on this server.");
  assert.equal(api.savedSentence("example.com", view), "Saved the PHP settings of example.com: memory per request 256M.");
  assert.equal(api.savedSentence("example.com", { settings: [] }), "Saved. No PHP setting of example.com is set here now: each comes from the move or is PHP's default.");
  assert.deepEqual(api.phpSettingsChange("active"), { kind: "ready" });
  for (const state of ["suspended", "recovery_required", "partly_deleted", "something_new"]) assert.equal(api.phpSettingsChange(state).kind, "blocked", state);
  // A customer reads who can change them, by the host's name when one is set.
  assert.equal(host.onlyYourHostCan("change these"), "Only your host can change these.");
  assert.equal(host.onlyYourHostCan("change these", "Example Hosting"), "Only Example Hosting (your host) can change these.");
});

test("a save sends exactly the set and the revision, with the session's CSRF token", async () => {
  const { sent, mock } = saving(() => json(answer({ revision: 9, settings: [{ name: "memory_limit", value: "256M", source: "panel", locked: false }, { name: "upload_max_filesize", value: "64M", source: "panel", locked: false }] })));
  await withFetch(mock, async () => {
    const next = await api.savePhpSettings(accountId, [{ name: "memory_limit", value: "256m" }, { name: "upload_max_filesize", value: "64M" }], 8, { memoryLimitMax: "512M" });
    assert.equal(next.revision, 9);
  });
  assert.deepEqual(sent.map((r) => `${r.method} ${r.url}`), ["GET /api/v1/session", `POST /api/v1/websites/sites/${accountId}/php-settings`]);
  assert.equal(sent[1].csrf, "c".repeat(43));
  assert.deepEqual(sent[1].body, { settings: [{ name: "memory_limit", value: "256M" }, { name: "upload_max_filesize", value: "64M" }], expected_revision: 8 });
  // A customer's change says which limits its form was made from.
  const own = saving(() => json(answer({ limits_revision: 3 })));
  await withFetch(own.mock, async () => assert.equal((await api.savePhpSettings(accountId, [], 8, { limitsRevision: 0 })).limits_revision, 3));
  assert.deepEqual(own.sent[1].body, { settings: [], expected_revision: 8, limits_revision: 0 });
  assert.equal("limits_revision" in api.parsePhpSettings(answer()), false);
  for (const wrong of [-1, 1.5, "3", null]) assert.equal(api.parsePhpSettings(answer({ limits_revision: wrong })), undefined);
  // An empty list clears the panel's set.
  const cleared = saving(() => json(answer({ settings: [] })));
  await withFetch(cleared.mock, () => api.savePhpSettings(accountId, [], 8));
  assert.deepEqual(cleared.sent[1].body, { settings: [], expected_revision: 8 });
});

test("a value the table refuses is never sent", async () => {
  for (const [settings, part] of [
    [[{ name: "memory_limit", value: "1G" }], { memory_limit: /from 32M to 512M/ }],
    [[{ name: "max_execution_time", value: "-1" }], { max_execution_time: /digits only/ }],
    [[{ name: "upload_max_filesize", value: "64M" }, { name: "post_max_size", value: "8M" }], { post_max_size: /at least the largest upload/ }],
    [[{ name: "max_input_vars", value: "" }], { max_input_vars: /Enter a value, or leave the setting out/ }],
  ]) {
    const { sent, mock } = saving(() => json(answer()));
    await withFetch(mock, async () => {
      const error = await api.savePhpSettings(accountId, settings, 8, { memoryLimitMax: "512M" }).catch((e) => e);
      assert.ok(error instanceof api.PhpSettingsApiError, JSON.stringify(settings));
      assert.equal(error.sent, false);
      assert.equal(error.status, 422);
      assert.equal(error.message, "The PHP settings were not changed.");
      assert.equal(error.next, "Change the values marked below, then save again.");
      for (const [name, re] of Object.entries(part)) assert.match(error.fields[name], re);
      assert.match(error.technical, /^nothing was sent/);
    });
    assert.equal(sent.length, 0, `nothing sent for ${JSON.stringify(settings)}`);
  }
  for (const settings of [[{ name: "open_basedir", value: "/" }], [{ name: "memory_limit", value: "256M" }, { name: "memory_limit", value: "128M" }], six.concat("memory_limit").map((name) => ({ name, value: "1" }))]) {
    const { sent, mock } = saving(() => json(answer()));
    await withFetch(mock, async () => {
      const error = await api.savePhpSettings(accountId, settings, 8).catch((e) => e);
      assert.equal(error.sent, false);
      assert.equal(error.next, "Reload the page, then try again.");
    });
    assert.equal(sent.length, 0);
  }
  // A bad address or revision sends nothing either.
  await withFetch(async () => { throw new Error("must not be called"); }, async () => {
    assert.equal((await api.savePhpSettings("nope", [], 8).catch((e) => e)).sent, false);
    assert.equal((await api.savePhpSettings(accountId, [], 0).catch((e) => e)).sent, false);
    assert.equal((await api.getPhpSettings("../x").catch((e) => e)).status, 404);
  });
});

test("a setting that was left out has its message at its own row", async () => {
  const errors = [
    { location: "body.max_execution_time", message: "Left empty, max_execution_time goes back to 0, which the website's move brought and which is more than you may set. Enter a value up to 120.", value: "0" },
    { location: "body.open_basedir", message: "Not one of the six." },
    { location: "max_input_vars", message: "Not in the body." },
  ];
  const { mock } = saving(() => problem(422, "Nothing was saved.", errors));
  await withFetch(mock, async () => {
    const error = await api.savePhpSettings(accountId, [], 8, { limitsRevision: 1 }).catch((e) => e);
    assert.deepEqual(Object.keys(error.fields), ["max_execution_time"]);
    assert.match(error.fields.max_execution_time, /goes back to 0/);
    assert.equal(error.next, "Change the values marked below, then save again.");
  });
});

test("the server's 422 puts each message by the row it is about", async () => {
  const errors = [
    { location: "body.settings[1].value", message: "max_input_vars must be from 100 to 100000.", value: "100" },
    { location: "body.settings[0].value", message: "memory_limit must be from 32M to 512M (this website's memory).", value: "256M" },
  ];
  const { mock } = saving(() => problem(422, "Two values are outside what this server allows, so nothing changed.", errors));
  await withFetch(mock, async () => {
    const error = await api.savePhpSettings(accountId, [{ name: "memory_limit", value: "256M" }, { name: "max_input_vars", value: "100" }], 8).catch((e) => e);
    assert.equal(error.status, 422);
    assert.equal(error.sent, true);
    assert.deepEqual(error.fields, { max_input_vars: "max_input_vars must be from 100 to 100000.", memory_limit: "memory_limit must be from 32M to 512M (this website's memory)." });
    assert.equal(error.why, "Two values are outside what this server allows, so nothing changed.");
    assert.equal(error.next, "Change the values marked below, then save again.");
    assert.match(error.technical, /^POST \/api\/v1\/websites\/sites\/0123456789abcdef0123456789abcdef\/php-settings returned HTTP 422 \(Unprocessable Entity\); body\.settings\[1\]\.value \(100\): max_input_vars must be/);
    assert.match(error.technical, /expected revision 8$/);
  });
  // A refusal about no row (the web server's config test) keeps its words, with no row marked.
  const rejected = saving(() => problem(422, "The web server refused these settings, so nothing changed. Whoever runs this server can check the web server's config test.", [{ message: "account service: web config rejected" }]));
  await withFetch(rejected.mock, async () => {
    const error = await api.savePhpSettings(accountId, [{ name: "memory_limit", value: "256M" }], 8).catch((e) => e);
    assert.deepEqual(error.fields, {});
    assert.equal(error.next, "Change what you entered, then try again.");
    assert.match(error.technical, /account service: web config rejected/);
    // A customer reads the host's name where the server hands the step on.
    assert.match(host.serverWordsForCustomer(error.why, "Example Hosting"), /Example Hosting \(your host\) can check/);
  });
});

test("a stale page, a busy server and a lost connection, in the panel's words", async () => {
  const stale = saving(() => problem(409, "This website changed after the page loaded it, so nothing changed. Reload the page, check the website, then try again."));
  await withFetch(stale.mock, async () => {
    const error = await api.savePhpSettings(accountId, [], 8).catch((e) => e);
    assert.equal(error.status, 409);
    assert.equal(error.message, "The PHP settings were not changed.");
    assert.match(error.why, /^This website changed after the page loaded it/);
    assert.equal(error.next, "The page has read the website again and shows it as it is now. Check the values, then change them again if you still want to.");
  });
  const down = saving(() => problem(503, ""));
  await withFetch(down.mock, async () => {
    const error = await api.savePhpSettings(accountId, [], 8).catch((e) => e);
    assert.equal(error.why, "A part of the server that this needs is not available right now.");
    assert.match(error.next, /check the Sifruno services on this server\.$/);
    assert.equal(error.customerNext, "Reload the page to see the website as it is now before you try again.");
    assert.match(error.technical, /HTTP 503 here usually means the account service is not running/);
  });
  // The save's answer that is not a PHP settings answer: the change may have been made.
  await withFetch(saving(() => json({ ok: true })).mock, async () => {
    const error = await api.savePhpSettings(accountId, [], 8).catch((e) => e);
    assert.equal(error.message, "The panel could not confirm the change.");
  });
  // The session check refused: nothing was sent.
  await withFetch(async () => json({ title: "Unauthorized", status: 401 }, 401), async () => {
    const error = await api.savePhpSettings(accountId, [], 8).catch((e) => e);
    assert.equal(error.status, 401);
    assert.equal(error.sent, false);
  });
  // Reading: another customer's website answers 404; the panel's read sentence.
  await withFetch(async () => problem(404, "That website was not found. It may have been removed, or it was not made with New website."), async () => {
    const error = await api.getPhpSettings(accountId).catch((e) => e);
    assert.equal(error.status, 404);
    assert.equal(error.message, "This website's PHP settings could not be loaded.");
    assert.match(error.next, /^Go back to Websites/);
  });
  await withFetch(async () => { throw new TypeError("Failed to fetch"); }, async () => {
    const error = await api.getPhpSettings(accountId).catch((e) => e);
    assert.equal(error.why, "The panel could not reach its server.");
    assert.equal(error.customerNext, "Check that this computer is online, then try again.");
  });
  // Another website's answer is not this one's.
  await withFetch(async () => json(answer({ account_id: "f".repeat(32) })), async () => {
    assert.match((await api.getPhpSettings(accountId).catch((e) => e)).technical, /did not match the PHP settings contract/);
  });
  await withFetch(async () => json(answer()), async () => assert.equal((await api.getPhpSettings(accountId)).revision, 8));
});

test("the routes the section is gated on are the server's, and a customer may use both", () => {
  const table = JSON.parse(read("./customer-routes.json"));
  assert.deepEqual(api.phpSettingsRoutes, { read: "GET /api/v1/websites/sites/{account_id}/php-settings", save: "POST /api/v1/websites/sites/{account_id}/php-settings" });
  assert.equal(table[api.phpSettingsRoutes.read], "ownWebsite");
  // How far a customer may change them is in the answer's editable and limits.
  assert.equal(table[api.phpSettingsRoutes.save], "ownWebsite");
});

test("a limit AI help raised says from what, to what and why, and what puts it back", () => {
  const raised = { name: "memory_limit", from: "128M", to: "256M", at: "2026-12-27T10:00:00Z", because: "Allowed memory size of 134217728 bytes exhausted", also: "", can_put_back: true, no_way_back: "", put_back: [{ name: "max_input_vars", value: "3000" }] };
  assert.deepEqual(api.parsePhpSettings(answer({ raised_by_ai: [raised] })).raised_by_ai, [raised]);
  assert.equal(`${api.raisedLead(raised)} on X, ${api.raisedWhy(raised)}`, "AI help raised memory_limit from 128M to 256M on X, because the log said “Allowed memory size of 134217728 bytes exhausted”.");
  assert.match(api.putBackSentence("bakery.example.com", raised), /^Put back: memory_limit of bakery\.example\.com is 128M again\./);
  // The website has less memory than it had before the raise.
  assert.match(api.putBackSentence("bakery.example.com", { ...raised, from: "384M", put_back: [{ name: "memory_limit", value: "256M" }] }), / is 256M again\./);
  // What else was saved with it is the server's sentence, when there is one.
  const also = "memory_limit was saved as 512M, more than this website's memory.";
  assert.deepEqual(api.parsePhpSettings(answer({ raised_by_ai: [{ ...raised, also }] })).raised_by_ai, [{ ...raised, also }]);
  assert.deepEqual(api.parsePhpSettings(answer({ raised_by_ai: [{ ...raised, also: undefined }] })).raised_by_ai, [raised]);
  // Another setting stands in the way of putting it back: why, and no set.
  const stuck = { ...raised, can_put_back: false, no_way_back: "This raise cannot be put back by itself any more: x.", put_back: [] };
  assert.deepEqual(api.parsePhpSettings(answer({ raised_by_ai: [stuck] })).raised_by_ai, [stuck]);
  for (const bad of [undefined, {}, [{ ...raised, name: "disable_functions" }], [{ ...raised, to: "a lot" }], [{ ...raised, at: "then" }], [{ ...raised, put_back: [{ name: "x", value: "1" }] }], [raised, raised], [{ ...raised, can_put_back: undefined }], [{ ...raised, also: 1 }], [{ ...raised, no_way_back: "x".repeat(401) }]]) {
    assert.equal(api.parsePhpSettings(answer({ raised_by_ai: bad })), undefined, JSON.stringify(bad));
  }
});

test("the list says PHP's sizes as a person writes them", () => {
  assert.equal(api.plainSizes("32M to 1024M (this website's memory)"), "32 MB to 1 GB (this website's memory)");
  assert.equal(api.plainSizes("1M to 2G"), "1 MB to 2 GB");
  assert.equal(api.plainSizes("512K"), "512 KB");
  for (const same of ["60 seconds", "-1 (no limit)", "1 to 3600 seconds", "1000"]) assert.equal(api.plainSizes(same), same);
});
