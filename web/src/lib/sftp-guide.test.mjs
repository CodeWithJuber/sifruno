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
const text = (steps, v = values) => steps.map((step) => guide.stepText(step, v)).join(" ");
const troubleText = (list) => list.map((t) => `${t.title} ${text(t.steps)}`).join("\n");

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
    const words = text(app.connect);
    assert.match(words, /panel\.example\.com/, app.id);
    assert.match(words, /examplesite/, app.id);
    assert.ok(app.sources.length > 0 && app.sources.every((url) => url.startsWith("https://")), `${app.id} names its documentation`);
  }
});

test("each app says which file is the private key and which line to paste", () => {
  for (const id of ["filezilla", "cyberduck", "terminal"]) {
    const app = guide.appById(id);
    assert.match(text(app.key), /ssh-keygen -t ed25519/, id);
    assert.match(text(app.publicHalf), /id_ed25519\.pub/, id);
    assert.match(text(app.publicHalf), /starts with ssh-ed25519/, id);
    assert.match(text(app.publicHalf), /Never paste or send the file without \.pub/, id);
  }
  const winscp = guide.appById("winscp");
  assert.match(text(winscp.key), /PuTTYgen/);
  assert.match(text(winscp.key), /\.ppk/);
  // PuTTYgen's "Save public key" writes the SSH2 format the server refuses (sshkeys.go).
  assert.match(text(winscp.publicHalf), /Public key for pasting into OpenSSH authorized_keys file/);
  assert.match(text(winscp.publicHalf), /refuses that format/);
  // A key from ssh-keygen: its .pub file or Display Public Key (ui_login_authentication).
  assert.match(text(winscp.publicHalf), /\.pub file, or the text WinSCP shows with Display Public Key/);
  assert.match(text(winscp.connect), /Private key file/);
  // FileZilla converts an OpenSSH key to .ppk; Cyberduck reads it as it is.
  assert.match(text(guide.appById("filezilla").connect), /convert the key to its own \.ppk format/);
  assert.match(text(guide.appById("cyberduck").key), /no conversion/);
});

test("the apps' own field and button names", () => {
  const winscp = text(guide.appById("winscp").connect);
  assert.match(winscp, /Hostname: panel\.example\.com/);
  assert.match(winscp, /Username: examplesite/);
  assert.match(winscp, /Port number/);
  const cyberduck = guide.appById("cyberduck");
  assert.match(text(cyberduck.connect), /New Connection in the toolbar/);
  assert.match(text(cyberduck.connect), /Port line for this server in ~\/\.ssh\/config/);
  assert.match(text(guide.appById("filezilla").connect), /Logon Type: Key file/);
  // The hidden .ssh folder is named for Linux as well as macOS.
  assert.match(text(guide.appById("filezilla").connect), /hidden on macOS and Linux/);
});

// An admin and a customer read the same app steps, so a step about the
// port leaves "your host" to the Port line, which is said by who is reading.
test("no app step hands the port to \"your host\"", () => {
  for (const app of guide.guideApps) {
    const words = text([...app.key, ...app.publicHalf, ...app.connect]);
    assert.doesNotMatch(words, /your host/i, app.id);
  }
  assert.match(text(guide.appById("filezilla").connect), /usual port, 22\. If this server's SSH uses another port, type that one\./);
  assert.match(text(guide.appById("terminal").connect), /If this server's SSH uses another port, add -P and the port\./);
});

test("PuTTYgen makes an Ed25519 key of 255 bits, never Ed448", () => {
  const key = text(guide.appById("winscp").key);
  assert.match(key, /255 bits \(Ed25519\)/);
  assert.match(key, /does not accept Ed448/);
});

test("a reader who follows the key steps literally cannot overwrite a key", () => {
  for (const app of guide.guideApps) {
    const steps = app.key.map((step) => guide.stepText(step, values));
    const words = steps.join(" ");
    if (app.id === "winscp") {
      // An existing ssh-keygen key comes first; PuTTYgen writes a new file the person names.
      assert.match(steps[0], /Already have a key from ssh-keygen/);
      assert.match(steps[0], /make no new one/);
    } else {
      // Look before making one, and use what is there.
      const look = steps.findIndex((step) => /First see whether you already have a key/.test(step));
      const make = steps.findIndex((step) => step.includes(guide.keygenCommand));
      assert.ok(look >= 0 && make > look, `${app.id} checks for a key before ssh-keygen`);
      assert.match(words, /ls ~\/\.ssh/);
      assert.match(words, /Get-ChildItem \$env:USERPROFILE\\\.ssh/);
      assert.match(words, /you have a key: use it, make no new one, and go on to “Add its public half to this website” below/);
      assert.match(steps[make], /If there is no key/);
      assert.match(steps[make], /overwrite a file, answer n/);
    }
    // A passphrase is explained and never advised against.
    assert.match(words, /passphrase/, app.id);
    assert.doesNotMatch(words, /leave (it|the passphrase) (empty|blank)/i, app.id);
    assert.doesNotMatch(words, /no passphrase is fine|press Enter twice/i, app.id);
  }
});

test("ssh-keygen names ed25519 and a comment the server admits", () => {
  assert.equal(guide.keygenCommand, "ssh-keygen -t ed25519 -C my-laptop");
  const comment = guide.keygenCommand.split(" -C ")[1];
  // The account service's comment rule (internal/hostaccounts/sshkeys.go).
  assert.match(comment, /^[A-Za-z0-9@._+=:,/-]+( [A-Za-z0-9@._+=:,/-]+)*$/);
});

test("no step asks for a password or states the port as certain", () => {
  for (const app of guide.guideApps) {
    const all = text([...app.key, ...app.publicHalf, ...app.connect]);
    assert.doesNotMatch(all, /enter (your|the) password/i, app.id);
    assert.doesNotMatch(all, /port is 22/i, app.id);
  }
});

test("the connect section says what the host key question is", () => {
  assert.match(guide.hostKeyLine, /first time you connect/);
  assert.match(guide.hostKeyLine, /warns you if the key ever changes/);
});

test("the terminal command uses the website's values and adds -P only for another port", () => {
  assert.deepEqual(guide.sftpCommand(values), { text: "sftp examplesite@panel.example.com", real: true });
  assert.deepEqual(guide.sftpCommand({ ...values, port: 2222 }), { text: "sftp -P 2222 examplesite@panel.example.com", real: true });
  assert.deepEqual(guide.sftpCommand({ ...values, port: 70000 }), { text: "sftp examplesite@panel.example.com", real: true });
  assert.equal(guide.stepText(guide.appById("terminal").connect[0], values), "Run sftp examplesite@panel.example.com. sftp finds id_ed25519 in .ssh by itself.");
});

test("a command with a placeholder is never copyable", () => {
  assert.deepEqual(guide.sftpCommand(undefined), { text: "sftp USERNAME@SERVER", real: false });
  // Anything that is not a plain name never reaches a command line.
  assert.deepEqual(guide.sftpCommand({ ...values, username: "a b;rm" }), { text: "sftp USERNAME@panel.example.com", real: false });
  assert.deepEqual(guide.sftpCommand({ ...values, host: "$(x)" }), { text: "sftp examplesite@SERVER", real: false });
  assert.deepEqual(guide.sftpCommand({ ...values, host: "panel example.com" }), { text: "sftp examplesite@SERVER", real: false });
  assert.deepEqual(guide.sftpCommand({ ...values, username: "" }), { text: "sftp USERNAME@panel.example.com", real: false });
});

test("an IPv6 server goes in square brackets, as sftp(1) requires", () => {
  assert.equal(guide.commandHost("2001:db8::1"), "[2001:db8::1]");
  assert.equal(guide.commandHost("[2001:db8::1]"), "[2001:db8::1]");
  assert.equal(guide.commandHost("::ffff:192.0.2.1"), "[::ffff:192.0.2.1]");
  assert.equal(guide.commandHost("192.0.2.1"), "192.0.2.1");
  assert.equal(guide.commandHost("[2001:db8::1"), undefined);
  assert.equal(guide.commandHost("a:b"), undefined);
  assert.deepEqual(guide.sftpCommand({ ...values, host: "2001:db8::1" }), { text: "sftp examplesite@[2001:db8::1]", real: true });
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

const add = (state) => guide.stepText(guide.addKeyStep(state), values);

test("the add step for an active website", () => {
  const base = { changeable: true, restricted: true, host: "your host", state: "active", maxKeys: 10 };
  assert.match(add({ ...base, keys: 0 }), /^Press Add SSH key above and paste it there\. It can sign in as soon as it is added\.$/);
  assert.match(add({ ...base, keys: 1 }), /already has 1 SSH key; if it is the key on your computer, skip this step/);
  assert.match(add({ ...base, keys: 3 }), /already has 3 SSH keys; if one of them/);
  assert.match(add({ ...base, keys: undefined }), /once that section shows this website's keys/);
});

test("a suspended website's key signs in only once it is resumed", () => {
  const base = { changeable: true, restricted: true, host: "your host", state: "suspended", maxKeys: 10 };
  const words = add({ ...base, keys: 0 });
  assert.match(words, /^Press Add SSH key above/);
  assert.match(words, /once the website is resumed/);
  assert.doesNotMatch(words, /as soon as it is added/);
  assert.match(add({ ...base, keys: 10 }), /once the website is resumed/);
});

test("a full key list says to remove a key, since Add SSH key is not offered", () => {
  const words = add({ changeable: true, restricted: true, host: "your host", state: "active", keys: 10, maxKeys: 10 });
  assert.match(words, /has 10 SSH keys, the most it can have, so Add SSH key is not offered/);
  assert.match(words, /remove a key you no longer use above, then press Add SSH key/);
  assert.doesNotMatch(words, /^Press Add SSH key above and paste/);
  // Nine keys still leave room.
  assert.match(add({ changeable: true, restricted: true, host: "your host", state: "active", keys: 9, maxKeys: 10 }), /^Press Add SSH key above/);
});

test("a login that cannot add keys sends only the .pub line to the host", () => {
  const step = guide.addKeyStep({ changeable: false, restricted: true, host: "HostLelo (your host)", state: "active", keys: 0, maxKeys: 10 });
  // The host's name is a name the panel did not write: kept in <bdi>.
  assert.ok(step.some((part) => typeof part === "object" && part.bdi === "HostLelo (your host)"));
  const words = guide.stepText(step, values);
  assert.match(words, /Send HostLelo \(your host\) the line/);
  assert.match(words, /Only that one line, never the file without \.pub/);
});

test("an account that needs a check offers no Add, by who reads", () => {
  const base = { changeable: false, host: "your host", state: "recovery_required", keys: 0, maxKeys: 10 };
  assert.match(add({ ...base, restricted: true }), /needs a check\. Send your host the line once the account is checked/);
  assert.match(add({ ...base, restricted: false }), /Check the hosting account first/);
  // The removed branch for an admin who may not change keys: an admin always may (auth-api.ts allows).
  assert.doesNotMatch(add({ ...base, state: "active", restricted: false }), /admin who may/);
});

test("the sign-in note covers a suspended account only", () => {
  assert.equal(guide.signInNote({ state: "active" }), "");
  assert.equal(guide.signInNote({}), "");
  assert.match(guide.signInNote({ state: "suspended" }), /cannot sign in while the website is suspended/);
  // Nothing in hostaccounts locks a recovery_required account, so the guide claims no pause.
  assert.equal(guide.signInNote({ state: "recovery_required" }), "");
});

test("the unread note never promises that trying again helps a lasting failure", () => {
  for (const status of [404, 409]) assert.match(guide.unreadNote(status), /trying again will not bring them back/, String(status));
  for (const status of [503, 500, 0]) {
    assert.match(guide.unreadNote(status), /The alert above says why and what to do/, String(status));
    assert.doesNotMatch(guide.unreadNote(status), /Try again/, String(status));
  }
});

test("the server address is the domain only when they match", () => {
  assert.equal(guide.hostIsDomain("Example.com", "example.com"), true);
  assert.equal(guide.hostIsDomain("panel.example.com", "example.com"), false);
  assert.equal(guide.hostIsDomain(undefined, "example.com"), false);
});

test("troubles cover the key, the port, the host key, a password and where files go", () => {
  const customer = guide.troubles({ restricted: true, host: "your host", hostIsDomain: false });
  assert.deepEqual(customer.map((t) => t.id), ["publickey", "refused", "hostkey", "password", "where"]);
  const words = troubleText(customer);
  assert.match(words, /Permission denied \(publickey\)/);
  assert.match(words, /exactly examplesite/);
  assert.match(words, /Ask your host which port to use for SFTP on this server/);
  assert.match(words, /so ask your host for the server.s SSH host key fingerprint/);
  assert.match(words, /do not connect: ask your host whether/);
  assert.match(words, /The website's files are in public_html/);
  assert.match(words, /signs in but gives no command line/);
  // No fingerprint is ever made up: the panel cannot read the host key.
  assert.doesNotMatch(words, /SHA256:[A-Za-z0-9+/]/);
  assert.doesNotMatch(words, /DNS/);
  // The host's name sits in <bdi>.
  assert.ok(customer.flatMap((t) => t.steps.flat()).some((part) => typeof part === "object" && part.bdi === "your host"));
});

test("a customer's text names no server internals", () => {
  const customer = guide.troubles({ restricted: true, host: "your host", hostIsDomain: true });
  const words = `${troubleText(customer)} ${guide.guideApps.map((app) => text([...app.key, ...app.publicHalf, ...app.connect])).join(" ")}`;
  for (const term of [/\/etc\/ssh/, /sshd/, /firewall/i, /ssh_host_/]) assert.doesNotMatch(words, term);
});

test("an admin gets the server step and never the question for the host", () => {
  const admin = troubleText(guide.troubles({ restricted: false, host: "your host", hostIsDomain: true }));
  assert.match(admin, /which port sshd listens on/);
  assert.match(admin, /ssh-keygen -l -f \/etc\/ssh\/ssh_host_ed25519_key\.pub/);
  assert.match(admin, /DNS points here/);
  assert.doesNotMatch(admin, /Ask your host/i);
});
