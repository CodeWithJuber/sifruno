import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import * as counts from "./plan-counts.ts";

test("a plan's numbers read as one sentence", () => {
  const all = { max_mailboxes: 5, max_databases: 1, max_domains: 3 };
  assert.equal(counts.planCountsSentence(all), "Up to 5 mailboxes, 1 database and 3 extra domains on a website.");
  assert.equal(counts.planCountsSentence({ ...all, max_databases: 0 }), "Up to 5 mailboxes and 3 extra domains on a website.");
  assert.equal(counts.planCountsSentence({ max_mailboxes: 1 }), "Up to 1 mailbox on a website.");
  assert.equal(counts.planCountsSentence(all, ["email", "databases", "domains"]), "");
  assert.equal(counts.planCountsSentence(counts.noPlanCounts), "");
  assert.equal(counts.planCountsSentence({ traffic_gib: 1000 }), "1,000 GB of traffic a month.");
  assert.equal(counts.planCountsSentence({ ...all, traffic_gib: 50 }, ["email"]), "50 GB of traffic a month. Up to 1 database and 3 extra domains on a website.");
});

test("only a customer's view is stopped, and each says where the website stands", () => {
  const plan = { max_mailboxes: 5, max_domains: 1 };
  const room = (id, has, restricted) => counts.planRoom(plan, id, has, restricted, "Harbour Hosting");
  assert.deepEqual(room("max_mailboxes", 3, true), { full: false, words: "This website has 3 of the 5 mailboxes its plan allows." });
  assert.deepEqual(room("max_mailboxes", 5, true), { full: true, words: "This website’s plan allows 5 mailboxes, and it has 5. To add another, remove one you do not need, or ask Harbour Hosting for a larger plan." });
  assert.deepEqual(room("max_mailboxes", 7, false), { full: false, words: "This website has 7 mailboxes, and its plan allows its customers 5. You can add more." });
  assert.equal(room("max_domains", 0, true).words, "This website has 0 of the 1 extra domain its plan allows.");
  assert.equal(room("max_domains", 1, true).words, "This website’s plan allows 1 extra domain, and it has 1. To add another, remove one you do not need, or ask Harbour Hosting for a larger plan.");
  assert.equal(room("max_databases", 9, true), undefined);
  assert.equal(counts.planRoom(undefined, "max_mailboxes", 9, true, "x"), undefined);
});

test("the numbers' names, tools and most are the server's", () => {
  const go = readFileSync(new URL("../../../internal/plans/plans.go", import.meta.url), "utf8");
  assert.equal(Number(/MaxCount = (\d+)/.exec(go)[1]), counts.maxPlanCount);
  assert.ok(go.includes("MaxTrafficGiB = 1 << 20"));
  assert.equal(counts.maxPlanTraffic, 1 << 20);
  assert.ok(go.includes('"traffic_gib"'));
  for (const { id, tool } of counts.planCounts) {
    assert.ok(go.includes(`"${id}"`), id);
    assert.ok(new RegExp(`= "${tool}"`).test(go), tool);
  }
});

test("a domain with and without www counts once", () => {
  assert.equal(counts.extraDomains("example.com", []), 0);
  assert.equal(counts.extraDomains("example.com", ["www.example.com"]), 0);
  assert.equal(counts.extraDomains("www.example.com", ["example.com", "www.example.net"]), 1);
  assert.equal(counts.extraDomains("example.com", ["www.example.com", "shop.example.com", "example.net", "www.example.net"]), 2);
});
