// Customers page client checks with synthetic answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const api = await import(moduleURL(readFileSync(new URL("./customers-api.ts", import.meta.url), "utf8")));

const siteA = "a".repeat(32);
const siteB = "b".repeat(32);
// A synthetic link secret in the right shape; not a credential for any server.
const secret = "S".repeat(43);
const login = (overrides = {}) => ({ username: "alice", websites: [siteA], disabled: false, setup: "pending", setup_expires_at: "2026-11-25T10:00:00Z", created_at: "2026-11-24T10:00:00Z", ...overrides });
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-11-24T10:15:00Z", role: "admin" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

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

test("the checks mirror the server", () => {
  for (const ok of ["alice", "bob.smith", "c-d_e", "x".repeat(32)]) assert.equal(api.checkUsername(ok), undefined, ok);
  for (const bad of ["", "al", "Alice", "1alice", "x".repeat(33), "ali ce", "alice/"]) assert.equal(typeof api.checkUsername(bad), "string", bad);
  // Two kinds that only an admin may give; the rest of the rule is the same.
  for (const free of ["bakery", "whmcs", "c-d_e", "my-whmcs-1"]) assert.equal(api.keptUsername(free), undefined, free);
  for (const [kept, says] of [["cafe.eve", /a dot is for .* without one/i], ["whmcs-7", /start with whmcs- .* Choose another/]]) {
    assert.match(api.keptUsername(kept), says);
    assert.equal(api.checkUsername(kept), undefined, kept);
  }
  assert.match(api.checkWebsites([]), /at least one/);
  assert.match(api.checkWebsites(Array.from({ length: 65 }, () => siteA)), /at most 64/);
  assert.match(api.checkWebsites(["site-1"]), /from the list/);
  assert.equal(api.checkWebsites([siteA, siteB]), undefined);
});

test("a setup link's secret is read from the address's fragment only", () => {
  assert.equal(api.linkSecret(`#${secret}`), secret);
  assert.equal(api.linkSecret(secret), secret);
  for (const bad of ["", "#", `#${secret}x`, "#short", `#${"S".repeat(42)}=`]) assert.equal(api.linkSecret(bad), undefined, bad);
  assert.equal(api.setupLinkURL(`/setup#${secret}`, "http://127.0.0.1:8080"), `http://127.0.0.1:8080/setup#${secret}`);
  assert.equal(api.setupLinkURL(`https://panel.example.com:2083/setup#${secret}`, "http://127.0.0.1:8080"), `https://panel.example.com:2083/setup#${secret}`);
});

test("answers are read strictly", () => {
  // A server from before names, emails, people and resellers answers without
  // them: they read "", nobody, and no reseller.
  const older = { name: "", email: "", people: [], of: "", reseller: null, under: "" };
  assert.deepEqual(api.parseCustomer(login()), { ...login(), ...older });
  assert.deepEqual(api.parseCustomer(login({ setup: "done", setup_expires_at: null })), { ...login({ setup: "done", setup_expires_at: null }), ...older });
  for (const bad of [login({ username: "Alice" }), login({ websites: ["x"] }), login({ websites: [siteA, siteA] }), login({ setup: "maybe" }), login({ setup: "done" }), login({ setup_expires_at: null }), { ...login(), extra: 1 }, null, []]) {
    assert.equal(api.parseCustomer(bad), undefined, JSON.stringify(bad));
  }
  assert.ok(api.parseSetupLink({ ...login(), setup_link: `/setup#${secret}` }));
  assert.ok(api.parseSetupLink({ ...login(), setup_link: `https://panel.example.com/setup#${secret}` }));
  assert.equal(api.parseSetupLink({ ...login(), setup_link: `/elsewhere#${secret}` }), undefined);
  assert.equal(api.parseSetupLink({ ...login(), setup_link: "/setup#short" }), undefined);
  assert.equal(api.parseCustomerList({ items: [login(), login()], capacity: 500 }), undefined);
  assert.equal(api.parseCustomerList({ items: [login()], capacity: 500 }).items.length, 1);
});

test("the state label names what the admin should do", () => {
  assert.deepEqual(api.loginState(login({ disabled: true })), { label: "Sign-in turned off", tone: "off" });
  assert.deepEqual(api.loginState(login({ setup: "done", setup_expires_at: null })), { label: "Can sign in", tone: "ready" });
  assert.deepEqual(api.loginState(login()), { label: "Waiting for setup", tone: "waiting" });
  assert.deepEqual(api.loginState(login({ setup: "expired" })), { label: "Setup link expired", tone: "attention" });
});

test("changes send the session's CSRF token and only their own fields", async () => {
  const { calls, mock } = server((url) => url.endsWith("/setup-link") || url === "/api/v1/session/customers" ? json({ ...login(), setup_link: `/setup#${secret}` }) : json(login()));
  await withFetch(mock, async () => {
    await api.createCustomer("alice", [siteA]);
    await api.setCustomerWebsites("alice", [siteA, siteB]);
    await api.setCustomerDisabled("alice", true);
    await api.newSetupLink("alice");
    await api.removeCustomer("alice");
  });
  assert.deepEqual(calls.map((c) => [c.method, c.url, c.body]), [
    ["POST", "/api/v1/session/customers", { username: "alice", websites: [siteA] }],
    ["POST", "/api/v1/session/customers/alice/websites", { websites: [siteA, siteB] }],
    ["POST", "/api/v1/session/customers/alice/state", { disabled: true }],
    ["POST", "/api/v1/session/customers/alice/setup-link", {}],
    ["POST", "/api/v1/session/customers/alice/delete", {}],
  ]);
  for (const call of calls) assert.equal(call.headers["X-CSRF-Token"], session.csrf_token);
});

test("a change with nobody signed in says the sign-in ended and sends nothing", async () => {
  for (const signedOut of [json({ authenticated: false }), json({ error: "unauthorized", authenticated: false }, 401)]) {
    let sent = 0;
    await withFetch(async (url) => { if (url === "/api/v1/session") return signedOut.clone(); sent += 1; return json({}); }, async () => {
      await assert.rejects(api.createCustomer("alice", [siteA]), (error) => error.status === 401 && error.why === "Your sign-in has ended." && /Sign in again/.test(error.next));
    });
    assert.equal(sent, 0);
  }
});

test("a refused change says what, why and what next, without the link", async () => {
  const { mock } = server(() => json({ error: "username_taken", detail: "Someone already signs in with this username. Choose another one." }, 409));
  await withFetch(mock, async () => {
    await assert.rejects(api.createCustomer("alice", [siteA]), (error) => {
      assert.equal(error.message, "The login was not made.");
      assert.match(error.why, /already signs in/);
      assert.match(error.next, /try again/);
      assert.match(error.technical, /HTTP 409 \(username_taken\)/);
      return true;
    });
  });
  // Bad values are not sent at all.
  const quiet = server(() => { throw new Error("must not be called"); });
  await withFetch(quiet.mock, async () => {
    await assert.rejects(api.createCustomer("Alice", [siteA]), (error) => error.status === 422 && /lowercase/.test(error.why));
    await assert.rejects(api.setCustomerWebsites("alice", []), (error) => error.status === 422);
  });
  assert.equal(quiet.calls.length, 0);
  // An answer that does not match is not trusted.
  const odd = server(() => json({ ...login(), setup_link: "https://evil.example/" }));
  await withFetch(odd.mock, async () => {
    await assert.rejects(api.newSetupLink("alice"), (error) => /not in the form/.test(error.why));
  });
});

// ---- The name and contact email an admin keeps for a login -----------------------

test("a name is optional, on one line and at most 100 characters", () => {
  for (const ok of ["", "   ", "Alice Baker", "  Bäckerei Müller  ", "مخبز الأمل", "é".repeat(100), "😀".repeat(100)]) assert.equal(api.checkName(ok), undefined, ok);
  assert.match(api.checkName("é".repeat(101)), /at most 100 characters\. This name has 101/);
  // Characters, not UTF-16 units: 101 emoji are 101 characters.
  assert.match(api.checkName("😀".repeat(101)), /This name has 101/);
  for (const bad of ["Alice\tBaker", "Alice\nBaker", "Alice\u0000", "Alice\u007f"]) assert.match(api.checkName(bad), /one line/, JSON.stringify(bad));
});

test("a contact email is optional: one address with no spaces, at most 254 characters", () => {
  const long = `${"a".repeat(64)}@${"b".repeat(185)}.com`;
  assert.equal([...long].length, 254);
  for (const ok of ["", "  ", "owner@example.com", "  owner@example.com  ", "o.w+n-er@sub.example.com", "kontakt@bäckerei.example", long]) assert.equal(api.checkEmail(ok), undefined, ok);
  for (const bad of ["owner", "@example.com", "owner@", "a@b@example.com", "owner@@example.com"]) assert.match(api.checkEmail(bad), /one email address, such as name@example\.com/, bad);
  for (const bad of ["owner @example.com", "owner@example.com, other@example.com", "owner@exa\u00a0mple.com", "owner@example.com\nother", "owner\t@example.com"]) assert.match(api.checkEmail(bad), /Remove the spaces/, JSON.stringify(bad));
  assert.match(api.checkEmail(`a${long}`), /at most 254 characters/);
  assert.deepEqual(api.profileOf("  Alice  ", " owner@example.com "), { name: "Alice", email: "owner@example.com" });
});

test("a login with a name and email is read; a bad one is not trusted", () => {
  const named = login({ name: "Alice Baker", email: "owner@example.com", people: [], of: "", reseller: null, under: "" });
  assert.deepEqual(api.parseCustomer(named), named);
  assert.deepEqual(api.parseCustomer(login({ name: "", email: "" })), login({ name: "", email: "", people: [], of: "", reseller: null, under: "" }));
  assert.deepEqual(api.parseSetupLink({ ...named, setup_link: `/setup#${secret}` }), { ...named, setup_link: `/setup#${secret}` });
  assert.equal(api.parseCustomerList({ items: [named], capacity: 500 }).items[0].name, "Alice Baker");
  // Both or neither: one without the other is not a shape either server sends.
  for (const bad of [login({ name: "Alice" }), login({ email: "owner@example.com" }), login({ name: 1, email: "" }), login({ name: "", email: null }),
    login({ name: "x".repeat(101), email: "" }), login({ name: "", email: `${"a".repeat(250)}@b.co` }), login({ name: "Alice\nBaker", email: "" }), { ...named, extra: 1 }]) {
    assert.equal(api.parseCustomer(bad), undefined, JSON.stringify(bad));
  }
});

test("a new login is sent its name and email only when they are given", async () => {
  const { calls, mock } = server(() => json({ ...login({ name: "Alice Baker", email: "owner@example.com" }), setup_link: `/setup#${secret}` }));
  await withFetch(mock, async () => {
    const made = await api.createCustomer("alice", [siteA], { name: "  Alice Baker ", email: " owner@example.com " });
    assert.equal(made.name, "Alice Baker");
    assert.equal(made.email, "owner@example.com");
    await api.createCustomer("alice", [siteA], { name: "Alice Baker" });
    await api.createCustomer("alice", [siteA], { name: "   ", email: "" });
    await api.createCustomer("alice", [siteA], {});
  });
  assert.deepEqual(calls.map((c) => c.body), [
    { username: "alice", name: "Alice Baker", email: "owner@example.com", websites: [siteA] },
    { username: "alice", name: "Alice Baker", websites: [siteA] },
    { username: "alice", websites: [siteA] },
    { username: "alice", websites: [siteA] },
  ]);
});

test("Edit name and email sends both, trimmed, to the login's profile", async () => {
  const { calls, mock } = server(() => json(login({ name: "Alice Baker", email: "" })));
  await withFetch(mock, async () => {
    const saved = await api.setCustomerProfile("alice", " Alice Baker ", "  ");
    assert.equal(saved.name, "Alice Baker");
    assert.equal(saved.email, "");
    await api.setCustomerProfile("alice", "", "");
  });
  assert.deepEqual(calls.map((c) => [c.method, c.url, c.body]), [
    ["POST", "/api/v1/session/customers/alice/profile", { name: "Alice Baker", email: "" }],
    ["POST", "/api/v1/session/customers/alice/profile", { name: "", email: "" }],
  ]);
  for (const call of calls) assert.equal(call.headers["X-CSRF-Token"], session.csrf_token);
});

test("a bad name or email is not sent, and names its field", async () => {
  const quiet = server(() => { throw new Error("must not be called"); });
  await withFetch(quiet.mock, async () => {
    await assert.rejects(api.setCustomerProfile("alice", "Alice\tBaker", ""), (error) => error.status === 422 && error.message === "The name and email were not saved." && api.profileFieldFor(error.status, error.technical) === "name");
    await assert.rejects(api.setCustomerProfile("alice", "", "owner"), (error) => error.status === 422 && api.profileFieldFor(error.status, error.technical) === "email");
    await assert.rejects(api.createCustomer("alice", [siteA], { email: "owner @example.com" }), (error) => error.status === 422 && error.message === "The login was not made." && api.profileFieldFor(error.status, error.technical) === "email");
    await assert.rejects(api.createCustomer("alice", [siteA], { name: "x".repeat(101) }), (error) => api.profileFieldFor(error.status, error.technical) === "name");
    // A bad username is still said first, and names no profile field.
    await assert.rejects(api.createCustomer("Alice", [siteA], { name: "x".repeat(101) }), (error) => /lowercase/.test(error.why) && api.profileFieldFor(error.status, error.technical) === undefined);
  });
  assert.equal(quiet.calls.length, 0);
});

test("the server's refusal of a name or email names its field; others say what, why and what next", async () => {
  const refuse = (status, error, detail) => server(() => json({ type: "about:blank", title: "Error", status, error, detail }, status));
  for (const [error, field] of [["invalid_name", "name"], ["invalid_email", "email"]]) {
    const { mock } = refuse(422, error, "The server did not accept it.");
    await withFetch(mock, async () => {
      await assert.rejects(api.setCustomerProfile("alice", "Alice", "owner@example.com"), (e) => {
        assert.equal(e.message, "The name and email were not saved.");
        assert.equal(e.why, "The server did not accept it.");
        assert.match(e.technical, new RegExp(`POST /api/v1/session/customers/alice/profile returned HTTP 422 \\(${error}\\)`));
        assert.equal(api.profileFieldFor(e.status, e.technical), field);
        return true;
      });
    });
  }
  for (const [status, error] of [[403, "admin_only"], [404, "customer_not_found"], [503, "operator_customers_unavailable"], [422, "invalid_request"]]) {
    const { mock } = refuse(status, error, "");
    await withFetch(mock, async () => {
      await assert.rejects(api.setCustomerProfile("alice", "Alice", ""), (e) => {
        assert.equal(e.message, "The name and email were not saved.");
        assert.ok(e.why && e.next, `${status}: why and next`);
        assert.match(e.technical, new RegExp(`HTTP ${status} \\(${error}\\)`));
        assert.equal(api.profileFieldFor(e.status, e.technical), undefined);
        // The values are not repeated in what the admin reads.
        assert.ok(!`${e.message} ${e.why} ${e.next} ${e.technical}`.includes("Alice"));
        return true;
      });
    });
  }
  assert.equal(api.profileFieldFor(409, "HTTP 409 (invalid_name)"), undefined);
});
