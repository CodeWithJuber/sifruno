// The SFTP guide's steps and words, with made-up example values; no server,
// no key and no state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./sftp-guide.ts", import.meta.url), "utf8");
const guide = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

// Shaped like GET /api/v1/websites/sites/{id}/sftp-keys (sftp_keys.go).
const values = { host: "panel.example.com", port: 22, username: "examplesite", folder: "public_html" };

test("offers FileZilla, WinSCP, Cyberduck and the terminal, FileZilla first", () => {
  assert.deepEqual(guide.guideApps.map((app) => app.id), ["filezilla", "winscp", "cyberduck", "terminal"]);
  assert.equal(guide.defaultApp, "filezilla");
  assert.equal(guide.appById("winscp").name, "WinSCP");
  assert.equal(guide.appById("nonsense").id, "filezilla");
  const systems = guide.guideApps.map((app) => app.systems).join(" ");
  for (const system of ["Windows", "macOS", "Linux"]) assert.match(systems, new RegExp(system));
});

test("every app's connect steps use the website's own server and username", () => {
  for (const app of guide.guideApps) {
    const used = guide.valuesUsed(app.connect);
    assert.ok(used.includes("host"), `${app.id} names the server`);
    assert.ok(used.includes("username"), `${app.id} names the username`);
    const text = app.connect.map((step) => guide.stepText(step, values)).join(" ");
    assert.match(text, /panel\.example\.com/, app.id);
    assert.match(text, /examplesite/, app.id);
    assert.ok(app.sources.length > 0 && app.sources.every((url) => url.startsWith("https://")), `${app.id} names its documentation`);
  }
});

test("each app says which file is the private key and which line to paste", () => {
  const text = (steps) => steps.map((step) => guide.stepText(step, values)).join(" ");
  for (const id of ["filezilla", "cyberduck", "terminal"]) {
    const app = guide.appById(id);
    assert.match(text(app.key), /ssh-keygen -t ed25519/, id);
    assert.match(guide.stepText(app.publicHalf, values), /id_ed25519\.pub/, id);
  }
  const winscp = guide.appById("winscp");
  assert.match(text(winscp.key), /PuTTYgen/);
  assert.match(text(winscp.key), /\.ppk/);
  // PuTTYgen's "Save public key" writes the SSH2 format the server refuses (sshkeys.go).
  assert.match(guide.stepText(winscp.publicHalf, values), /Public key for pasting into OpenSSH authorized_keys file/);
  assert.match(guide.stepText(winscp.publicHalf, values), /refuses that format/);
  assert.match(text(winscp.connect), /Private key file/);
  // FileZilla converts an OpenSSH key to .ppk; Cyberduck reads it as it is.
  assert.match(text(guide.appById("filezilla").connect), /convert the key to its own \.ppk format/);
  assert.match(text(guide.appById("cyberduck").key), /no conversion/);
});

test("ssh-keygen names ed25519 and a comment the server admits", () => {
  assert.equal(guide.keygenCommand, "ssh-keygen -t ed25519 -C my-laptop");
  const comment = guide.keygenCommand.split(" -C ")[1];
  // The account service's comment rule (internal/hostaccounts/sshkeys.go).
  assert.match(comment, /^[A-Za-z0-9@._+=:,/-]+( [A-Za-z0-9@._+=:,/-]+)*$/);
});

test("no step asks for a password or states the port as certain", () => {
  for (const app of guide.guideApps) {
    const all = [...app.key, app.publicHalf, ...app.connect].map((step) => guide.stepText(step, values)).join(" ");
    assert.doesNotMatch(all, /enter (your|the) password/i, app.id);
    assert.doesNotMatch(all, /port is 22/i, app.id);
  }
});

test("the terminal command uses the website's values and adds -P only for another port", () => {
  assert.equal(guide.sftpCommand(values), "sftp examplesite@panel.example.com");
  assert.equal(guide.sftpCommand({ ...values, port: 2222 }), "sftp -P 2222 examplesite@panel.example.com");
  assert.equal(guide.sftpCommand(undefined), "sftp USERNAME@SERVER");
  // Anything that is not a plain name never reaches a command line.
  assert.equal(guide.sftpCommand({ ...values, username: "a b;rm" }), "sftp USERNAME@panel.example.com");
  assert.equal(guide.sftpCommand({ ...values, host: "$(x)" }), "sftp examplesite@SERVER");
  assert.equal(guide.sftpCommand({ ...values, port: 70000 }), "sftp examplesite@panel.example.com");
  assert.equal(guide.stepText(guide.appById("terminal").connect[0], values), "Run sftp examplesite@panel.example.com. sftp finds id_ed25519 in .ssh by itself.");
});

test("a value the panel could not read becomes plain words", () => {
  assert.deepEqual(guide.shownValue("host", values), { name: "host", text: "panel.example.com", known: true });
  assert.deepEqual(guide.shownValue("port", values), { name: "port", text: "22", known: true });
  assert.deepEqual(guide.shownValue("host", undefined), { name: "host", text: "the server address", known: false });
  assert.deepEqual(guide.shownValue("username", { username: "  " }), { name: "username", text: "the username", known: false });
  assert.equal(guide.shownValue("port", { port: 0 }).known, false);
  const step = guide.appById("filezilla").connect[3];
  assert.equal(guide.stepText(step, undefined), "Logon Type: Key file. User: the username.");
});

test("the add step follows what this login may do", () => {
  const base = { changeable: true, restricted: true, host: "your host", state: "active" };
  assert.match(guide.addKeyStep({ ...base, keys: 0 }), /^Press Add SSH key above/);
  assert.doesNotMatch(guide.addKeyStep({ ...base, keys: 0 }), /already has/);
  assert.match(guide.addKeyStep({ ...base, keys: 1 }), /already has 1 SSH key; if it is the key on your computer/);
  assert.match(guide.addKeyStep({ ...base, keys: 3 }), /already has 3 SSH keys;/);
  assert.match(guide.addKeyStep({ ...base, keys: undefined }), /once this section has loaded/);
  assert.match(guide.addKeyStep({ ...base, changeable: false, keys: 0, host: "HostLelo (your host)" }), /Send the line to HostLelo \(your host\)/);
  assert.match(guide.addKeyStep({ ...base, changeable: false, restricted: false, keys: 0 }), /Ask an admin who may/);
  assert.match(guide.addKeyStep({ ...base, changeable: false, state: "recovery_required", keys: 0 }), /needs a check/);
});

test("the sign-in note covers a suspended or paused account only", () => {
  assert.equal(guide.signInNote({ state: "active" }), "");
  assert.equal(guide.signInNote({}), "");
  assert.match(guide.signInNote({ state: "suspended" }), /suspended/);
  assert.match(guide.signInNote({ state: "recovery_required" }), /needs a check/);
});

test("the server address is the domain only when they match", () => {
  assert.equal(guide.hostIsDomain("Example.com", "example.com"), true);
  assert.equal(guide.hostIsDomain("panel.example.com", "example.com"), false);
  assert.equal(guide.hostIsDomain(undefined, "example.com"), false);
});

test("troubles cover the key, the port, the host key, a password and where files go", () => {
  const text = (list) => list.map((t) => `${t.title} ${t.steps.map((s) => guide.stepText(s, values)).join(" ")}`).join("\n");
  const customer = guide.troubles({ restricted: true, host: "your host", hostIsDomain: false });
  assert.deepEqual(customer.map((t) => t.id), ["publickey", "refused", "hostkey", "password", "where"]);
  const words = text(customer);
  assert.match(words, /Permission denied \(publickey\)/);
  assert.match(words, /exactly examplesite/);
  assert.match(words, /Ask your host which port SSH uses/);
  assert.match(words, /so ask your host for the server.s SSH host key fingerprint/);
  assert.match(words, /do not connect: ask your host whether/);
  assert.match(words, /The website's files are in public_html/);
  // No fingerprint is ever made up: the panel cannot read the host key.
  assert.doesNotMatch(words, /SHA256:[A-Za-z0-9+/]/);
  assert.doesNotMatch(words, /DNS/);
  const admin = text(guide.troubles({ restricted: false, host: "your host", hostIsDomain: true }));
  assert.match(admin, /which port sshd listens on/);
  assert.match(admin, /ssh_host_\*_key\.pub/);
  assert.match(admin, /DNS points here/);
  assert.doesNotMatch(admin, /Ask your host/);
});
