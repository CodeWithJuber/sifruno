// Several websites at once in the Websites list (several-websites.ts): which
// are ticked, what the bar says, who is left out of a change of plan, and the
// list as a file; and the words of a suspension of ticked websites.
// Synthetic values; no server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const swap = (source, names) => Object.entries(names).reduce((text, [name, url]) => text.replace(`"./${name}"`, JSON.stringify(url)), source);
const host = moduleURL(read("./your-host.ts"));
const reason = moduleURL(swap(read("./suspend-reason.ts"), { "your-host": host }));
const owners = moduleURL(read("./website-customers.ts"));
const customer = moduleURL(swap(read("./customer-websites.ts"), { "suspend-reason": reason, "website-customers": owners }));
const viewStub = moduleURL(`export const stateFact = (state) => ({ text: { active: "Live", suspended: "Suspended" }[state] ?? "Needs attention" });`);
const sitesApi = moduleURL(read("./sites-api.ts"));
const websitesApi = moduleURL(swap(read("./websites-api.ts"), { "sites-api": sitesApi }));
const limitsApi = moduleURL(swap(read("./site-limits.ts"), { "sites-api": sitesApi, "websites-api": websitesApi }));
const plansApi = moduleURL(swap(read("./plans-api.ts"), { "plan-counts": moduleURL(read("./plan-counts.ts")), "site-limits": limitsApi, "websites-api": websitesApi }));
const many = await import(moduleURL(swap(read("./several-websites.ts"), { "customer-websites": customer, "website-view": viewStub, "plans-api": plansApi })));
const cw = await import(customer);

const site = (id, state = "active", more = {}) => ({ account_id: id, domain: `${id}.example.com`, state, ...more });
const sites = [site("a"), site("b", "suspended"), site("c", "partly_deleted"), site("d", "recovery_required"), site("e")];
const ids = (list) => list.map((one) => one.account_id).join("");

test("ticks: a half-deleted website has none, a hidden one keeps its own, one that is gone is no longer counted", () => {
  assert.equal(ids(many.tickedSites(sites, new Set(["e", "c", "a", "gone"]))), "ae");
  const shown = [sites[0], sites[2]];
  assert.equal(many.tickedOf(shown, new Set()), "none");
  assert.equal(many.tickedOf(shown, new Set(["a"])), "all");
  assert.equal(many.tickedOf(sites, new Set(["a", "gone"])), "some");
  assert.equal(many.tickedOf([sites[2]], new Set(["c"])), "none");
  const all = many.tickShown(shown, new Set(["e"]), true);
  assert.deepEqual([...all].sort(), ["a", "e"]);
  assert.deepEqual([...many.tickShown(shown, all, false)], ["e"]);
});

test("the bar counts them, says how many the list does not show, and offers only what changes some", () => {
  assert.equal(many.tickedText([sites[0]], sites), "1 website ticked");
  assert.equal(many.tickedText([sites[0], sites[4]], [sites[0]]), "2 websites ticked, 1 not in this list");
  assert.deepEqual(many.jobsOf([sites[0], sites[1], sites[3], sites[4]]), { suspend: 2, resume: 1 });
});

test("another plan: a website that is on it, or cannot change, is left out with the reason", () => {
  const on = (standing) => site("x", "active", { plan: { id: "p1", name: "Starter", standing } });
  assert.match(many.planLeftOut(on("same"), "p1"), /on this plan already/);
  assert.match(many.planLeftOut(on(undefined), "p1"), /on this plan already/);
  for (const standing of ["earlier", "own"]) assert.equal(many.planLeftOut(on(standing), "p1"), "", standing);
  assert.equal(many.planLeftOut(on("same"), "p2"), "");
  assert.equal(many.planLeftOut(on("same"), ""), "");
  assert.equal(many.planLeftOut(on("same"), many.noPlan), "");
  assert.match(many.planLeftOut(sites[0], many.noPlan), /on no plan/);
  assert.equal(many.planLeftOut(site("x", "active", { plan_unknown: true }), many.noPlan), "");
  assert.equal(many.planLeftOut(sites[1], "p1"), "");
  // A suspended website's disk limit cannot change; its other limits can.
  const paused = (state) => site("x", state, { usage: { disk_limit_bytes: 5120 * 1024 * 1024 } });
  assert.match(many.planLeftOut(paused("suspended"), "p1", 20480), /only change while it is live/);
  assert.equal(many.planLeftOut(paused("suspended"), "p1", 5120), "");
  assert.equal(many.planLeftOut(paused("active"), "p1", 20480), "");
  assert.notEqual(many.planLeftOut(sites[3], "p1"), "");
  assert.equal(many.planNow(on("own")), "Starter, with other limits");
  assert.equal(many.planNow(on("same")), "Starter");
  assert.equal(many.planNow(sites[0]), "Custom");
  assert.equal(many.planNow(site("x", "active", { plan_unknown: true })), "Not known");
});

test("the report of a change of plan", () => {
  const run = (done, more = {}) => ({ done, unsure: 0, untried: 0, halted: "", ...more });
  assert.equal(many.planRunText(run(3), 3, "Business"), "All 3 websites are on Business now.");
  assert.equal(many.planRunText(run(2), 2, "Business"), "Both websites are on Business now.");
  assert.equal(many.planRunText(run(1), 1, "Business"), "The website is on Business now.");
  assert.equal(many.planRunText(run(1), 3, "Business"), "1 of 3 websites is on Business now.");
  assert.equal(many.planRunText(run(2), 3, undefined), "2 of 3 websites are on no plan now.");
  // One that was left out may be on the plan, so none is not said of it.
  assert.equal(many.planRunText(run(0), 1, "Business", 1), "No website was changed. 1 ticked website was left out.");
  assert.equal(many.planRunText(run(1), 1, "Business", 2), "The website is on Business now. 2 ticked websites were left out.");
  assert.equal(many.planRunText(run(0, { unsure: 1, untried: 2, halted: "your sign-in ended" }), 3, "Business"), "No website is known to be changed. It is not known whether 1 was changed. 2 were not tried because your sign-in ended.");
  assert.equal(many.planRunText(run(1, { untried: 1 }), 2, "Business"), "1 of 2 websites is on Business now. 1 was not tried because you stopped.");
});

test("another PHP version: who is left out, and why", () => {
  const on = (version, state = "active", more = {}) => site("x", state, { php_version: version, ...more });
  assert.equal(many.phpLeftOut(on("8.1"), "8.3"), "");
  assert.equal(many.phpLeftOut(on("8.1"), ""), "");
  assert.equal(many.phpLeftOut(on(""), "8.3"), "");
  assert.match(many.phpLeftOut(on("8.3"), "8.3"), /runs PHP 8\.3 already/);
  // Said before a version is chosen, too: no version would change it.
  for (const version of ["", "8.3"]) {
    assert.match(many.phpLeftOut(on("8.1", "suspended"), version), /only change while it is live/);
    assert.match(many.phpLeftOut(on("8.1", "recovery_required"), version), /needs review first/);
    assert.match(many.phpLeftOut(on("8.1", "active", { site_folder_changed: true }), version), /its folder was changed/);
  }
  assert.equal(many.phpNow(on("8.1")), "PHP 8.1");
  assert.equal(many.phpNow(on("")), "Not reported");
  const run = (done, more = {}) => ({ done, unsure: 0, untried: 0, halted: "", ...more });
  assert.equal(many.phpRunText(run(3), 3, "8.3"), "All 3 websites run PHP 8.3 now.");
  assert.equal(many.phpRunText(run(2), 2, "8.3"), "Both websites run PHP 8.3 now.");
  assert.equal(many.phpRunText(run(1), 1, "8.3", 2), "The website runs PHP 8.3 now. 2 ticked websites were left out.");
  assert.equal(many.phpRunText(run(1, { untried: 2 }), 3, "8.3"), "1 of 3 websites runs PHP 8.3 now. 2 were not tried because you stopped.");
  assert.equal(many.phpRunText(run(0), 2, "8.3"), "No website was changed.");
});

test("another PHP version: one refusal leaves the rest to be tried, a lost answer or an ended sign-in does not", async () => {
  const { WebsitesApiError } = await import(websitesApi), { applyPlan } = await import(plansApi);
  const error = (status, what = "The PHP version was not changed.", why = "", technical = "") => new WebsitesApiError(status, what, why, "", technical);
  for (const status of [404, 409, 422]) assert.deepEqual(many.phpFailure(error(status)), { unsure: false, halt: "" }, String(status));
  assert.deepEqual(many.phpFailure(new TypeError("x")), { unsure: false, halt: "" });
  assert.deepEqual(many.phpFailure(undefined), { unsure: false, halt: "" });
  assert.deepEqual(many.phpFailure(error(401)), { unsure: false, halt: "your sign-in ended" });
  const lost = many.phpFailure(error(0, cw.notConfirmedWhat, "", "POST …: network error"));
  assert.equal(lost.unsure, true);
  assert.match(lost.halt, /could not tell whether the last change was made/);
  assert.equal(many.phpFailure(error(503, undefined, "The account service did not answer, so the panel cannot tell whether the change was made.")).unsure, true);
  // The server's words when a website's disk quota is not known (websites.go, websiteNoQuota): refused, not unknown, and the helper says the same of each.
  assert.deepEqual(many.phpFailure(error(503, undefined, "The Panel helper did not report this site's disk quota, so the panel cannot change PHP and keep the quota. Nothing changed. Update and restart the Panel helper, then try again.")), { unsure: false, halt: "the server cannot change websites right now, and each would get the same answer" });
  const checked = many.phpFailure(error(503, undefined, "The server refuses every other change until someone has checked it. Nothing changed."));
  assert.deepEqual([checked.unsure, /until someone has checked it/.test(checked.halt)], [false, true]);

  const list = ["a", "b", "c", "d"].map((id) => site(id));
  const go = async (answers) => {
    const seen = {};
    const run = await applyPlan(list, async (one) => { const answer = answers[one.account_id]; if (answer) throw answer; }, () => false, (id, outcome) => { seen[id] = outcome.state; }, many.phpFailure);
    return { run, seen };
  };
  const refused = await go({ b: error(422) });
  assert.deepEqual(refused.seen, { a: "done", b: "failed", c: "done", d: "done" });
  assert.equal(many.phpRunText(refused.run, 4, "8.3"), "3 of 4 websites run PHP 8.3 now.");
  const ended = await go({ b: error(401) });
  assert.deepEqual(ended.seen, { a: "done", b: "failed", c: "skipped", d: "skipped" });
  assert.equal(many.phpRunText(ended.run, 4, "8.3"), "1 of 4 websites runs PHP 8.3 now. 2 were not tried because your sign-in ended.");
});

test("the list as a file: a line each, no cell a spreadsheet would run, customers only where the list has them", () => {
  const MB = 1024 * 1024;
  const list = [
    { ...site("shop"), username: "shop", kind: "wordpress", php_version: "8.3", created_at: "2026-12-01T10:00:00Z", aliases: [{ name: "www.shop.example.com" }, { name: "shop.example.net" }],
      plan: { id: "p", name: '=cmd|"x", Gold', standing: "same" }, usage: { disk_used_bytes: 1.6 * MB, disk_limit_bytes: 5 * MB, traffic_bytes: 9 * MB, traffic_month: "2026-12" } },
    { ...site("files", "suspended"), kind: "app", app: { name: "Nextcloud" }, php_version: "8.2", created_at: "2026-12-02T10:00:00Z", aliases: [], note: { text: "+1 555: call \"Sam\"\nfirst" } },
  ];
  const lines = (customers) => many.websitesFile(list, customers).split("\r\n");
  const [head, shop, files, end] = lines(new Map([["shop", ["alice", "bob"]]]));
  assert.equal(head, "\uFEFFDomain,Hosting account,Other domains,Status,Customers,Plan,Type,PHP version,Disk used (MB),Disk limit (MB),Traffic (MB),Traffic month,Created,Note");
  assert.equal(shop, `shop.example.com,shop,www.shop.example.com shop.example.net,Live,alice bob,"'=cmd|""x"", Gold",WordPress,8.3,2,5,9,2026-12,2026-12-01T10:00:00Z,`);
  assert.equal(files, `files.example.com,,,Suspended,,Custom,Nextcloud,8.2,,,,,2026-12-02T10:00:00Z,"'+1 555: call ""Sam""\nfirst"`);
  assert.equal(end, "");
  assert.match(lines("unknown")[1], /,Live,Not known,/);
  // A viewer without the Customer column gets no notes either.
  assert.doesNotMatch(lines("none")[0], /Customers|Note/);
  assert.doesNotMatch(many.websitesFile(list, "none"), /Sam/);
  assert.match(many.websitesFile([{ ...list[0], note_unknown: true }], "unknown"), /Z,Not known\r\n$/);
  assert.equal(lines("none")[1].split(",").length, lines("none")[0].split(",").length + 1); // the plan's own comma
  assert.equal(many.websitesFileName(new Date("2027-01-02T23:00:00Z")), "websites-2027-01-02.csv");
});

test("suspending ticked websites names no customer, and sign-ins are told apart", () => {
  const offers = cw.offersOf("suspend", ["a", "b", "d", "gone"], (id) => sites.find((one) => one.account_id === id));
  assert.equal(offers.missing, 1);
  assert.deepEqual([...cw.defaultTicks("suspend", offers.offers)], ["a"]);
  assert.equal(cw.dialogTitle("suspend", undefined, 3), "Suspend these websites?");
  assert.equal(cw.dialogTitle("resume", undefined, 1), "Resume this website?");
  assert.match(cw.signInLine("suspend", undefined, false), /not sign-ins/);
  assert.equal(cw.signInLine("resume", undefined, false), "");
  const tally = (more) => ({ total: 3, reached: 3, done: 3, notDone: 0, unchecked: 0, untried: 0, warnings: 0, ...more });
  for (const job of ["suspend", "resume"]) for (const t of [tally(), tally({ reached: 1, done: 1, notDone: 2 }), tally({ reached: 0, done: 0, notDone: 3 }), tally({ total: 1, reached: 1, done: 1 })]) {
    const text = cw.runSummary(job, undefined, t);
    assert.doesNotMatch(text, /undefined|'s/, text);
    assert.match(text, /^[A-Z]/, text);
  }
  assert.equal(cw.runSummary("suspend", undefined, tally()), "Suspended all 3 websites.");
  assert.equal(cw.runSummary("resume", undefined, tally({ total: 2, reached: 2, done: 2 })), "Resumed both websites.");
});

test("the screen: boxes and the bar are the admin's, and the words are these", () => {
  const screen = read("../websites/SeveralWebsites.tsx"), page = read("../WebsitesPage.tsx");
  assert.match(screen, /const canState = !viewer\.restricted && viewer\.can\(stateRoute\);/);
  assert.match(screen, /const canPlan = !viewer\.restricted && viewer\.can\(setPlanRoute\) && viewer\.can\(readPlansRoute\);/);
  assert.match(screen, /const canPhp = !viewer\.restricted && viewer\.can\(phpRoute\) && viewer\.can\(phpVersionsRoute\);/);
  const routes = JSON.parse(read("./customer-routes.json"));
  for (const route of [many.phpRoute, many.phpVersionsRoute]) assert.ok(JSON.stringify(routes).includes(route.split(" ")[1]), route);
  assert.match(page, /several=\{several\.offered && many \? several : undefined\}/);
});
