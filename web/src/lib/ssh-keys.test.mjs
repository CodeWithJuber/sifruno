// SFTP key checks and the keys client, with keys made at run time and
// synthetic answers; no server, and no key material is kept or committed.
import assert from "node:assert/strict";
import { createHash, generateKeyPairSync, randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const sitesURL = moduleURL(readFileSync(new URL("./sites-api.ts", import.meta.url), "utf8"));
const websitesURL = moduleURL(readFileSync(new URL("./websites-api.ts", import.meta.url), "utf8").replace('"./sites-api"', JSON.stringify(sitesURL)));
const keys = await import(moduleURL(readFileSync(new URL("./ssh-keys.ts", import.meta.url), "utf8")
  .replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./websites-api"', JSON.stringify(websitesURL))));

// ---- Keys made here, in the wire format ssh-keygen writes ----------------------

const wire = (bytes) => { const b = Buffer.alloc(4 + bytes.length); b.writeUInt32BE(bytes.length); Buffer.from(bytes).copy(b, 4); return b; };
const text = (s) => wire(Buffer.from(s));
// An RFC 4251 mpint: no leading zero bytes, and one zero byte in front when the top bit is set.
const mpint = (bytes) => { let b = Buffer.from(bytes); while (b.length > 1 && b[0] === 0) b = b.subarray(1); return wire(b[0] & 0x80 ? Buffer.concat([Buffer.from([0]), b]) : b); };
const line = (type, blob, comment = "") => `${type} ${Buffer.from(blob).toString("base64")}${comment ? ` ${comment}` : ""}`;
const fingerprint = (blob) => `SHA256:${createHash("sha256").update(blob).digest("base64").replace(/=+$/, "")}`;

function ed25519Blob() {
  const { publicKey } = generateKeyPairSync("ed25519");
  return Buffer.concat([text("ssh-ed25519"), wire(Buffer.from(publicKey.export({ format: "jwk" }).x, "base64url"))]);
}
function ecdsaBlob(curve) {
  const named = { "P-256": "nistp256", "P-384": "nistp384", "P-521": "nistp521" }[curve];
  const { publicKey } = generateKeyPairSync("ec", { namedCurve: curve });
  const jwk = publicKey.export({ format: "jwk" });
  const point = Buffer.concat([Buffer.from([4]), Buffer.from(jwk.x, "base64url"), Buffer.from(jwk.y, "base64url")]);
  return Buffer.concat([text(`ecdsa-sha2-${named}`), text(named), wire(point)]);
}
const rsa2048 = generateKeyPairSync("rsa", { modulusLength: 2048 });
function rsaRealBlob() {
  const jwk = rsa2048.publicKey.export({ format: "jwk" });
  return Buffer.concat([text("ssh-rsa"), mpint(Buffer.from(jwk.e, "base64url")), mpint(Buffer.from(jwk.n, "base64url"))]);
}
// The server checks an RSA key's shape and size, not its arithmetic, so a
// modulus of any size can be made without the minutes a large key takes.
function rsaBlob(bits) {
  const n = randomBytes(Math.ceil(bits / 8));
  const top = bits % 8 === 0 ? 8 : bits % 8;
  n[0] = (n[0] & ((1 << top) - 1)) | (1 << (top - 1));
  return Buffer.concat([text("ssh-rsa"), mpint(Buffer.from([1, 0, 1])), mpint(n)]);
}
const ed25519Line = (comment = "") => line("ssh-ed25519", ed25519Blob(), comment);

// ---- Checking one line, as the account service does ---------------------------

test("each accepted key type is admitted and written in its canonical form", () => {
  for (const [name, blob] of [["ed25519", ed25519Blob()], ["p256", ecdsaBlob("P-256")], ["p384", ecdsaBlob("P-384")], ["p521", ecdsaBlob("P-521")], ["rsa 2048", rsaRealBlob()], ["rsa 4096", rsaBlob(4096)], ["rsa 3072", rsaBlob(3072)]]) {
    const type = blob.subarray(4, 4 + blob.readUInt32BE(0)).toString();
    const plain = line(type, blob);
    assert.equal(keys.keyProblem(plain), undefined, name);
    assert.deepEqual(keys.admitKeyLine(plain), { type, blob: blob.toString("base64"), comment: "", line: plain }, name);
    const spaced = `${type}   ${blob.toString("base64")}  dev@laptop   2026`;
    assert.deepEqual(keys.admitKeyLine(spaced), { type, blob: blob.toString("base64"), comment: "dev@laptop 2026", line: `${plain} dev@laptop 2026` }, name);
  }
  assert.equal(keys.typeName("ssh-ed25519"), "Ed25519");
  assert.equal(keys.typeName("ecdsa-sha2-nistp384"), "ECDSA P-384");
  assert.equal(keys.typeName("ssh-rsa"), "RSA");
  assert.equal(keys.rsaKeyBits(line("ssh-rsa", rsaBlob(3072))), 3072);
  assert.equal(keys.rsaKeyBits(ed25519Line()), undefined);
});

test("RSA keys are taken from 2048 to 4096 bits, and the refusal says the size", () => {
  assert.equal(keys.keyProblem(line("ssh-rsa", rsaBlob(2048))), undefined);
  assert.equal(keys.keyProblem(line("ssh-rsa", rsaBlob(4096))), undefined);
  for (const bits of [1024, 2047, 4097, 8192]) {
    assert.equal(keys.admitKeyLine(line("ssh-rsa", rsaBlob(bits))), undefined, bits);
    assert.equal(keys.keyProblem(line("ssh-rsa", rsaBlob(bits))), `This RSA key has ${bits} bits. The server accepts RSA keys of 2048 to 4096 bits; a new ed25519 key is better: ssh-keygen -t ed25519.`, bits);
  }
});

test("a private key is refused, and nothing of it is shown again", () => {
  const pems = [
    generateKeyPairSync("ed25519").privateKey.export({ type: "pkcs8", format: "pem" }),
    rsa2048.privateKey.export({ type: "pkcs1", format: "pem" }),
    generateKeyPairSync("ec", { namedCurve: "P-256" }).privateKey.export({ type: "sec1", format: "pem" }),
  ];
  // PuTTYgen's own format; the header is put together here, not written out.
  const putty = ["PuTTY-User-Key", "-File-3: ssh-ed25519"].join("") + "\nEncryption: none\nPrivate-Lines: 1\n" + randomBytes(48).toString("base64") + "\n";
  for (const secret of [...pems, putty, `  ${putty}`, pems[0].trim()]) {
    assert.equal(keys.admitKeyLine(secret), undefined);
    assert.match(keys.keyProblem(secret), /^This is a private key, so it was not saved\./);
    const pasted = keys.checkPastedKey(secret, []);
    assert.equal(pasted.private, true);
    assert.equal(pasted.key, undefined);
    assert.equal(keys.looksPrivate(secret), true);
    // No run of the secret's body comes back in the words.
    for (const part of secret.split(/\s+/).filter((p) => p.length >= 12)) assert.ok(!pasted.problem.includes(part.slice(0, 12)), "the refusal quotes the key");
  }
  assert.equal(keys.looksPrivate(ed25519Line("me")), false);
});

test("options in front of the key are refused, as the server writes its own", () => {
  const good = ed25519Line();
  for (const prefixed of [`restrict,command="internal-sftp" ${good}`, `from="192.0.2.1" ${good}`, `no-pty ${good}`, `environment="A=B" ${good}`]) {
    assert.equal(keys.admitKeyLine(prefixed), undefined, prefixed);
    assert.equal(keys.keyProblem(prefixed), "Remove what comes before the key type (such as restrict or command=). The server puts its own options in front of every key.", prefixed);
  }
});

test("other refusals say what is wrong in the server's own words", () => {
  const blob = ed25519Blob();
  const encoded = blob.toString("base64");
  const accepted = "The server accepts ed25519, ECDSA (nistp256, nistp384 or nistp521) and RSA keys of 2048 to 4096 bits.";
  const cases = [
    ["", "Paste a public key: one line that starts with ssh-ed25519, ecdsa-sha2- or ssh-rsa."],
    ["   ", "Paste a public key: one line that starts with ssh-ed25519, ecdsa-sha2- or ssh-rsa."],
    [`ssh-dss ${encoded}`, `DSA keys are not accepted. ${accepted} To make a new key: ssh-keygen -t ed25519.`],
    [`sk-ssh-ed25519@openssh.com ${encoded}`, `Security key (FIDO) keys are not accepted. ${accepted}`],
    [`ssh-ed25519-cert-v01@openssh.com ${encoded}`, `SSH certificates are not accepted. Paste the plain public key. ${accepted}`],
    [["---- BEGIN SSH2", " PUBLIC KEY ----"].join(""), 'This public key is in the SSH2 format that PuTTYgen saves. Paste its one-line OpenSSH form instead, which PuTTYgen shows under "Public key for pasting into OpenSSH authorized_keys file".'],
    ["ssh-ed25519", "The key text is missing: after the type comes a long run of letters and digits. Copy the whole line again."],
    // A P-256 key's text ends in one "=", which standard base64 needs.
    [`ecdsa-sha2-nistp256 ${ecdsaBlob("P-256").toString("base64").replace(/=+$/, "")}`, "The key text is not valid: it is cut short or was changed. Copy the whole line again."],
    [`ssh-ed25519 ${encoded.slice(0, 40)}`, "The key text is not valid: it is cut short or was changed. Copy the whole line again."],
    [`ssh-rsa ${encoded}`, "The key text is not a valid ssh-rsa key: it holds another type. Copy the whole line again."],
    [`ssh-ed25519 ${encoded}\nssh-ed25519 ${encoded}`, "Paste one key per line."],
    [`ssh-ed25519\t${encoded}`, "Separate the parts of the line with spaces, not tabs."],
    [`ssh-ed25519 ${encoded} dev laptop é`, "The comment after the key may have up to 80 characters: letters A to Z, digits, spaces and @ . _ + = : , / -. Change it or remove it."],
    [`ssh-ed25519 ${encoded} ${"c".repeat(81)}`, "The comment after the key may have up to 80 characters: letters A to Z, digits, spaces and @ . _ + = : , / -. Change it or remove it."],
    [`ssh-ed25519 ${encoded} ${"c ".repeat(600)}`, "The line is longer than 1200 characters, which no accepted key needs. Shorten the comment after the key, or copy the line again."],
    [`ssh-ed25519 ${encoded} it's`, "The comment after the key may have up to 80 characters: letters A to Z, digits, spaces and @ . _ + = : , / -. Change it or remove it."],
    [`ed25519 ${encoded}`, `This is not a public key line the server accepts: the line starts with the key's type. ${accepted}`],
  ];
  for (const [value, words] of cases) {
    assert.equal(keys.admitKeyLine(value), undefined, value);
    assert.equal(keys.keyProblem(value), words, value);
  }
  // An ECDSA point must be uncompressed, as OpenSSH writes it.
  const p256 = ecdsaBlob("P-256");
  const compressed = Buffer.from(p256); compressed[compressed.length - 65] = 2;
  assert.equal(keys.admitKeyLine(line("ecdsa-sha2-nistp256", compressed)), undefined);
  // An 80-character comment is the longest taken.
  assert.equal(keys.keyProblem(`ssh-ed25519 ${encoded} ${"c".repeat(80)}`), undefined);
});

test("a pasted key: the ends are trimmed, a duplicate and the limit are caught", () => {
  const blob = ed25519Blob();
  const kept = line("ssh-ed25519", blob, "dev@laptop");
  const pasted = keys.checkPastedKey(`\n  ${line("ssh-ed25519", blob, "dev@laptop")}\r\n`, []);
  assert.equal(pasted.problem, undefined);
  assert.equal(pasted.key.line, kept);
  // The same key under another comment is still the same key.
  const again = keys.checkPastedKey(line("ssh-ed25519", blob, "other"), [ed25519Line(), kept]);
  assert.equal(again.key, undefined);
  assert.equal(again.problem, "This key is already on the list, as dev@laptop. A key opens SFTP once.");
  const unnamed = keys.checkPastedKey(line("ssh-ed25519", blob), [line("ssh-ed25519", blob)]);
  assert.equal(unnamed.problem, "This key is already on the list, as key 1. A key opens SFTP once.");
  // Two keys pasted at once.
  const two = keys.checkPastedKey(`${ed25519Line()}\n${ed25519Line()}`, []);
  assert.equal(two.problem, "Paste one key at a time. A public key is one line.");
  // The limit: the tenth key is the last.
  const nine = Array.from({ length: 9 }, () => ed25519Line());
  assert.equal(keys.checkPastedKey(ed25519Line(), nine).problem, undefined);
  assert.equal(keys.checkPastedKey(ed25519Line(), [...nine, ed25519Line()]).problem, "A website can have at most 10 SSH keys. Remove one before you add another.");
  assert.equal(keys.maxKeys, 10);
});

test("the list changes: add at the end, remove one, put it back where it was", () => {
  const [a, b, c] = [ed25519Line("a"), ed25519Line("b"), ed25519Line("c")];
  assert.deepEqual(keys.withKey([a, b], c), [a, b, c]);
  assert.deepEqual(keys.withoutKey([a, b, c], 1), [a, c]);
  assert.deepEqual(keys.restoreKey([a, c], b, 1), [a, b, c]);
  assert.deepEqual(keys.restoreKey([a], c, 5), [a, c]);
  // Put back by someone else meanwhile: not twice.
  const sameKey = b.replace(/ b$/, " renamed");
  assert.deepEqual(keys.restoreKey([a, sameKey, c], b, 1), [a, sameKey, c]);
});

// ---- The server's answers ------------------------------------------------------

const accountId = "0123456789abcdef0123456789abcdef";
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-11-23T10:15:00Z" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const keyEntry = (blob, comment = "") => ({ type: blob.subarray(4, 4 + blob.readUInt32BE(0)).toString(), fingerprint: fingerprint(blob), comment, line: line(blob.subarray(4, 4 + blob.readUInt32BE(0)).toString(), blob, comment) });
const answer = (change = {}) => ({ host: "panel.example.com", port: 22, username: "examplecom", folder: "public_html", keys: [keyEntry(ed25519Blob(), "dev@laptop")], max_keys: 10, revision: 7, state: "active", ...change });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("the server's answer is read only in the form the panel expects", () => {
  const good = answer({ keys: [keyEntry(ed25519Blob(), "a"), keyEntry(rsaRealBlob()), keyEntry(ecdsaBlob("P-521"), "ci")] });
  assert.deepEqual(keys.parseWebsiteSftp(good), good);
  assert.deepEqual(keys.parseWebsiteSftp(answer({ keys: [] })).keys, []);
  const entry = keyEntry(ed25519Blob(), "x");
  for (const bad of [
    answer({ keys: [{ ...entry, type: "ssh-rsa" }] }),
    answer({ keys: [{ ...entry, comment: "y" }] }),
    answer({ keys: [{ ...entry, fingerprint: "MD5:00" }] }),
    answer({ keys: [{ ...entry, line: `restrict ${entry.line}` }] }),
    answer({ keys: Array.from({ length: 11 }, () => keyEntry(ed25519Blob())) }),
    answer({ max_keys: 11 }), answer({ revision: 0 }), answer({ username: "Root" }), answer({ host: "" }), answer({ host: "a b" }),
    answer({ port: 0 }), answer({ folder: "" }), answer({ state: "Active!" }), answer({ keys: null }), "nothing",
  ]) assert.equal(keys.parseWebsiteSftp(bad), undefined, JSON.stringify(bad).slice(0, 120));
});

test("reading and saving the keys: the whole list, at the revision read, with the CSRF token", async () => {
  const calls = [];
  const saved = answer({ revision: 8 });
  await withFetch(async (url, init = {}) => {
    calls.push({ url, init });
    if (url === "/api/v1/session") return json(session);
    return json(init.method === "PUT" ? saved : answer());
  }, async () => {
    assert.equal((await keys.getSftp(accountId)).revision, 7);
    const lines = [ed25519Line("a"), ed25519Line("b")];
    assert.equal((await keys.saveSftpKeys(accountId, 7, lines)).revision, 8);
    const put = calls[2];
    assert.equal(calls[0].url, `/api/v1/websites/sites/${accountId}/sftp-keys`);
    assert.equal(put.url, `/api/v1/websites/sites/${accountId}/sftp-keys`);
    assert.equal(put.init.method, "PUT");
    assert.equal(put.init.headers["X-CSRF-Token"], session.csrf_token);
    assert.equal(put.init.headers["Content-Type"], "application/json");
    assert.deepEqual(JSON.parse(put.init.body), { keys: lines, expected_revision: 7 });
  });
  // An address that names no website sends nothing.
  await withFetch(async () => { throw new Error("must not be called"); }, async () => {
    await assert.rejects(keys.getSftp("../etc"), (error) => error.status === 404 && /nothing was sent/.test(error.technical));
  });
});

test("a change made meanwhile is a conflict that says the keys are read again", async () => {
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409, detail: "The website changed after this page was loaded." }, 409), async () => {
    await assert.rejects(keys.saveSftpKeys(accountId, 7, []), (error) => {
      assert.equal(error.status, 409);
      assert.equal(error.message, "The SSH keys were not saved.");
      assert.equal(error.why, "The website changed after this page was loaded.");
      assert.match(error.next, /read the keys again/);
      return true;
    });
  });
  // A refused key: the server's words, which never quote it.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Unprocessable Entity", status: 422, detail: "Key 2: This RSA key has 1024 bits." }, 422), async () => {
    await assert.rejects(keys.saveSftpKeys(accountId, 7, []), (error) => error.status === 422 && error.why === "Key 2: This RSA key has 1024 bits." && /Correct the key/.test(error.next));
  });
  // Signed out: nothing is sent.
  const calls = [];
  await withFetch(async (url, init = {}) => { calls.push(init.method ?? "GET"); return json({ title: "Unauthorized", status: 401 }, 401); }, async () => {
    await assert.rejects(keys.saveSftpKeys(accountId, 7, []), (error) => error.status === 401 && /nothing was sent/.test(error.technical));
  });
  assert.deepEqual(calls, ["GET"]);
  // An answer in another form is not taken as saved.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ keys: "all" }), async () => {
    await assert.rejects(keys.saveSftpKeys(accountId, 7, []), (error) => error.status === 0 && error.message === "The panel could not confirm the change.");
  });
});
