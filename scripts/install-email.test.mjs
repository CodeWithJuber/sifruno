// install.sh's --email: the Stalwart mail server for the domains this
// server hosts. As in install-dns.test.mjs, each case runs bash on the
// installer's own functions with stand-ins for the programs that look at or
// change the server; stalwart-setup.py runs against a stand-in for
// Stalwart's API that keeps what it is told. Nothing is installed, no port
// is opened, and it runs as any user. Email is opt-in: without --email a
// server stays as it is.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, utimesSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { cleanBash } from "./clean-bash.mjs";

const at = (path) => fileURLToPath(new URL(path, import.meta.url));
const installer = at("./install/install.sh");
const setupProgram = at("./install/email/stalwart-setup.py");
const backupsProgram = at("./install/email/stalwart-backups");
const source = readFileSync(installer, "utf8");
const readOptions = /\nread_options\(\) \{\n[^]*?\n\}\n/.exec(readFileSync(at("./install/sifruno-update"), "utf8"))?.[0];
assert.ok(readOptions, "sifruno-update has read_options");

function inTemp(run) {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-email-"));
  try {
    return run(dir);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

// The installer with its paths inside DIR, and programs the cases do not
// want run: file owners need root, and SELinux and systemd are the server's.
function copyIn(dir) {
  const paths = {
    PREFIX: "prefix", UNIT_DIR: "units", MAIL_ETC: "mail", STALWART_ETC: "etc", STALWART_DATA: "data", STALWART_BACKUPS: "backups", STALWART_WORK: "work",
  };
  let text = source;
  for (const [name, folder] of Object.entries(paths)) {
    const line = new RegExp(`^readonly ${name}=.*$`, "m");
    assert.match(text, line);
    text = text.replace(line, `readonly ${name}='${dir}/${folder}'`);
    mkdirSync(join(dir, folder), { recursive: true });
  }
  mkdirSync(join(dir, "etc/tls"), { recursive: true });
  const copy = join(dir, "install.sh");
  writeFileSync(copy, text);
  return copy;
}
const standIns = [
  "relabel() { :; }",
  "label_stalwart() { :; }",
  'chown() { :; }',
  'install() { while [ "$1" = -o ] || [ "$1" = -g ]; do shift 2; done; command install "$@"; }',
  'stat() { echo "root:stalwart 640"; }',
  "sync() { :; }",
  "",
].join("\n");

// sh SCRIPT with the installer sourced first; programs: stand-ins by name,
// which go before the real ones in PATH.
function sh(script, { args = [], programs = {}, dir = null, script: file = installer, env = {} } = {}) {
  const run = (home) => {
    const bin = join(home, "bin");
    mkdirSync(bin, { recursive: true });
    for (const [name, body] of Object.entries(programs)) {
      writeFileSync(join(bin, name), `#!/bin/bash\n${body}\n`);
      chmodSync(join(bin, name), 0o755);
    }
    const result = cleanBash(["-c", `source "$INSTALLER"\n${script}`, "install-email", ...args], {
      encoding: "utf8",
      env: { PATH: `${bin}:${process.env.PATH}`, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1", INSTALLER: file, CASE: home, ...env },
    });
    return { status: result.status, stdout: result.stdout, stderr: result.stderr };
  };
  return dir ? run(dir) : inTemp(run);
}
const email = ["--email", "--mail-host", "mail.example.com"];

test("email is off unless --email is given, and --email opens the four mail ports in firewalld", () => {
  const show = 'parse_args "$@"; echo "EMAIL=$EMAIL"; firewall_wanted; firewall_words; echo';
  assert.equal(sh(show).stdout, "EMAIL=no\nservice http\nservice https\nhttp and https\n");
  assert.equal(sh(show, { args: email }).stdout, [
    "EMAIL=yes", "service http", "service https", "port 25/tcp", "port 465/tcp", "port 587/tcp", "port 993/tcp",
    "http, https, 25/tcp, 465/tcp, 587/tcp and 993/tcp", "",
  ].join("\n"));
  const plan = /\n  if \[ "\$EMAIL" = yes \]; then\n((?:    step "[^\n]+\n)+)  fi\n/.exec(source)?.[1] ?? "";
  assert.deepEqual([...plan.matchAll(/" (\w+)$/gm)].map((m) => m[1]), ["step_stalwart_files", "step_stalwart_tls", "step_stalwart_setup", "step_stalwart_start"]);
  assert.equal((source.match(/^ +step "[^\n]*" step_stalwart/gm) ?? []).length, 4, "and nowhere else");
});

test("--mail-host is one lowercase host name, and neither option goes without the other", () => {
  const take = (...args) => sh('parse_args "$@"; echo "[$MAIL_HOST]"', { args });
  assert.equal(take(...email).stdout, "[mail.example.com]\n");
  assert.equal(take("--panel-host", "mail.example.com", ...email).stdout, "[mail.example.com]\n", "the panel's own name will do");
  for (const [args, words] of [
    [["--email"], "without --mail-host"],
    [["--mail-host", "mail.example.com"], "without --email"],
    [["--email", "--mail-host", ""], "with no name"],
    ...["Mail.example.com", "mail.example.com.", "mail", "203.0.113.10", "a_b.example.com", "-a.example.com", "mail.example.com,b.example.com",
      "mail.example.com --state /", "stalwart.sifruno.internal", `${"a.".repeat(130)}com`].map((name) => [["--email", "--mail-host", name], "not a host name the mail server can use"]),
  ]) {
    const out = take(...args);
    assert.equal(out.status, 1, `${args.join(" ")}: ${out.stdout}`);
    assert.match(out.stderr, new RegExp(words), args.join(" "));
  }
});

// What preflight looks at, all well: no listener, memory for it, no other
// Stalwart, DNS set. Each case changes one of them.
const well = {
  ss: ":",
  systemctl: "exit 1",
  getent: 'case "$*" in *ahostsv4*) echo "203.0.113.10 STREAM mail.example.com" ;; *hosts*) echo "203.0.113.10 mail.example.com" ;; esac',
};
const preflight = (programs = {}, { args = email, before = "" } = {}) =>
  inTemp((dir) => sh(`mem_mib() { [ "$1" = MemTotal ] && echo 1800 || echo 900; }\n${before}\nparse_args --public-ip 203.0.113.10 "$@"; preflight_email; echo "REFUSALS=$REFUSALS"`,
    { args, programs: { ...well, ...programs }, dir, script: copyInFresh(dir) }));
// Folders that are not there yet, as on a server without email.
function copyInFresh(dir) {
  const copy = copyIn(dir);
  for (const name of ["mail", "etc", "data", "backups"]) rmSync(join(dir, name), { recursive: true });
  return copy;
}

test("preflight takes a server with free ports, memory and DNS, and looks at nothing without --email", () => {
  const ok = preflight();
  assert.equal(ok.stderr, "");
  assert.match(ok.stdout, /^ok: the mail ports are free for Stalwart$/m);
  assert.match(ok.stdout, /^ok: mail\.example\.com points at 203\.0\.113\.10$/m);
  assert.match(ok.stdout, /block outgoing port 25/);
  assert.match(ok.stdout, /^REFUSALS=0$/m);
  const off = preflight({ ss: "echo LISTEN 0 5 0.0.0.0:25 x y" }, { args: [] });
  assert.equal(off.stdout, "Email hosting: not installed (it needs --email)\nREFUSALS=0\n");
  assert.equal(off.stderr, "");
});

test("preflight refuses when another mail server holds a port, and lets the stalwart user keep them", () => {
  const listener = (port, who, uid) => `echo 'LISTEN 0 100 ${port} 0.0.0.0:* users:(("${who}",pid=700,fd=13))${uid ? ` uid:${uid}` : ""} ino:40 sk:1 <->'`;
  const postfix = preflight({ ss: `[[ "$*" == *"sport = :25 or sport = :465 or sport = :587 or sport = :993 or sport = :18054"* ]] && ${listener("127.0.0.1:25", "master", "")}` });
  assert.match(postfix.stdout, /^REFUSALS=1$/m);
  assert.match(postfix.stderr, /^REFUSED: Another program listens on a port the mail server needs: 127\.0\.0\.1:25 users:\(\("master"/m);
  assert.match(postfix.stderr, /never stops or removes a mail server/);
  const user = 'id() { case "$*" in "-u stalwart") echo 990 ;; *) command id "$@" ;; esac; }';
  assert.match(preflight({ ss: listener("127.0.0.1:18054", "squatter", 1000) }, { before: user }).stdout, /^REFUSALS=1$/m, "the management port too");
  assert.match(preflight({ ss: listener("0.0.0.0:25", "stalwart", 990) }, { before: user }).stdout, /^REFUSALS=0$/m, "its own");
  assert.match(preflight({ ss: listener("0.0.0.0:25", "stalwart", 9901) }, { before: user }).stdout, /^REFUSALS=1$/m, "an ID that only starts like it");
});

test("preflight refuses too little memory, a Stalwart that is not Sifruno's, and one newer than the release's", () => {
  const small = preflight({}, { before: "mem_mib() { echo 960; }" });
  assert.match(small.stderr, /^REFUSED: This server has 960 MiB of memory/m);
  const full = preflight({}, { before: 'mem_mib() { [ "$1" = MemTotal ] && echo 1800 || echo 300; }' });
  assert.match(full.stderr, /^REFUSED: Only 300 of this server's 1800 MiB/m);
  assert.match(preflight({ systemctl: '[ "$1" = is-active ]' }, { before: 'mem_mib() { [ "$1" = MemTotal ] && echo 1800 || echo 300; }' }).stdout, /^REFUSALS=0$/m, "the mail server already runs");
  assert.match(preflight({ systemctl: '[ "$1" = cat ]' }).stderr, /^REFUSED: This server already has a Stalwart that Sifruno did not set up \(the service stalwart\.service\)/m);
  assert.match(preflight({}, { before: 'mkdir -p "$STALWART_DATA/x"' }).stderr, /did not set up \(the folder .*\/data\)/);
  assert.match(preflight({ systemctl: '[ "$1" = cat ]' }, { before: 'mkdir -p "$MAIL_ETC" "$STALWART_DATA/x"' }).stdout, /^REFUSALS=0$/m, "an earlier run's own");
  const version = (v) => preflight({}, { before: `mkdir -p "$PREFIX" "$MAIL_ETC"; printf '#!/bin/sh\\necho ${v}\\n' > "$STALWART_BIN"; chmod 755 "$STALWART_BIN"; id() { echo 0; }` });
  assert.match(version("1.10.0").stderr, /^REFUSED: The mail server here is Stalwart 1\.10\.0, newer than this release's 1\.4\.0/m);
  for (const v of ["1.4.0", "1.3.2"]) assert.match(version(v).stdout, /^REFUSALS=0$/m, v);
});

test("preflight refuses to set up an empty mail server beside the mail of the one that was here", () => {
  // root reads the data folder, and this test may run as another user.
  const beside = (before) => preflight({}, { before: `mkdir -p "$MAIL_ETC" "$PREFIX"; ${before}` });
  const refused = /^REFUSED: The mail's folder \S+\/data is (missing|empty), but mail of this server is beside it: ([^\n]*)\.\n {2}Why: [^\n]*without any mailbox[^\n]*\n {2}What to do: Run those commands again[^\n]*docs\/installation\.md[^\n]*move these folders away first/m;
  // Each is what a power cut can leave of the commands on the page.
  for (const name of ["before-upgrade", "before-upgrade-20261224-102030", "newer-2026-12-24-102030", "failed-20261224-1020", "aside-2026-12-24-102030", "older"]) {
    for (const [state, data] of [["missing", ""], ["empty", 'mkdir "$STALWART_DATA"; ']]) {
      const out = beside(`${data}mkdir "$STALWART_DATA.${name}"; echo mail > "$STALWART_DATA.${name}/CURRENT"`);
      assert.match(out.stdout, /^REFUSALS=1$/m, `${name}, ${state}`);
      const [, said, folders] = refused.exec(out.stderr) ?? assert.fail(out.stderr);
      assert.equal(said, state);
      assert.match(folders, new RegExp(`^\\S+/data\\.${name}$`));
    }
  }
  const two = beside('mkdir "$STALWART_DATA.before-upgrade" "$STALWART_DATA.newer-1"; touch "$STALWART_DATA.before-upgrade/x" "$STALWART_DATA.newer-1/x"');
  assert.match(two.stderr, /beside it: \S+\/data\.before-upgrade and \S+\/data\.newer-1\./);
  for (const [what, before] of Object.entries({
    "a server that never had mail": "rmdir \"$MAIL_ETC\"",
    "a first install that was cut off": 'mkdir "$STALWART_DATA"; touch "$MAIL_ETC/api.key"',
    "a first install that was cut off with data": 'mkdir "$STALWART_DATA" "$STALWART_DATA.before-upgrade"; touch "$STALWART_DATA/x" "$STALWART_DATA.before-upgrade/x"',
    "one whose copies were removed": 'touch "$MAIL_ETC/setup"; mkdir "$STALWART_BACKUPS"',
    "an empty folder": 'mkdir "$STALWART_DATA.older"',
    "a way back the installer itself had begun, which it finishes": 'mkdir "$STALWART_DATA.before-upgrade" "$STALWART_DATA.failed-1"; touch "$STALWART_DATA.before-upgrade/x" "$STALWART_DATA.failed-1/x" "$STALWART_UPGRADING"',
  })) {
    const out = beside(before);
    assert.match(out.stdout, /^REFUSALS=0$/m, `${what}: ${out.stderr}`);
  }
});

test("preflight only warns when DNS or the reverse name is not set yet", () => {
  const none = preflight({ getent: "exit 2" });
  assert.match(none.stdout, /^REFUSALS=0$/m);
  assert.match(none.stderr, /^WARNING: mail\.example\.com does not resolve in DNS\.$/m);
  assert.match(none.stderr, /^WARNING: The reverse name \(PTR\) of 203\.0\.113\.10 is not set, not mail\.example\.com\.$/m);
  const other = preflight({ getent: 'case "$*" in *ahostsv4*) printf "198.51.100.7 STREAM x\\n198.51.100.7 DGRAM\\n" ;; *) echo "203.0.113.10 VPS7.provider.example" ;; esac' });
  assert.match(other.stderr, /^WARNING: mail\.example\.com points at 198\.51\.100\.7, not at this server \(203\.0\.113\.10\)\.$/m);
  assert.match(other.stderr, /is vps7\.provider\.example, not mail\.example\.com/);
});

test("install-options keeps the mail host, and an update from the panel passes both options on", () => {
  assert.doesNotMatch(sh("parse_args; install_options_text").stdout, /mail/);
  const written = sh('parse_args "$@"; install_options_text', { args: email }).stdout;
  assert.match(written, /\nemail=yes\nmail_host=mail\.example\.com\n$/);
  const read = (text) => inTemp((dir) => cleanBash(["-c", [
    'printf \'%s\' "$1" > "$CASE/install-options"', 'OPTIONS="$CASE/install-options"', "INSTALL_OPTIONS=()", readOptions, "read_options",
    "printf '%s\\n' \"${INSTALL_OPTIONS[*]}\"",
  ].join("\n"), "read-options", text], { encoding: "utf8", env: { CASE: dir } }));
  assert.equal(read(written).stdout, "--email --mail-host mail.example.com\n");
  const no = read("email=no\n");
  assert.equal(no.status, 1);
  assert.match(no.stdout, /only email=yes is written/);
});

test("the panel and the broker get the mail host, each name once", () => {
  const units = (...args) => sh('parse_args "$@"; panel_unit 990 | grep "^ExecStart="; broker_unit 991 lswrkr | grep "^ExecStart="', { args }).stdout.split("\n");
  const [panel, broker] = units("--panel-host", "panel.acme.io,203.0.113.10", "--acme-email", "me@acme.io", "--email", "--mail-host", "mail.acme.io");
  assert.match(panel, / --mail-host mail\.acme\.io --webmail$/);
  assert.match(broker, / --web-user lswrkr --panel-host panel\.acme\.io,mail\.acme\.io --webmail-host mail\.acme\.io --panel-public$/);
  assert.match(units("--panel-host", "mail.acme.io", "--acme-email", "me@acme.io", "--email", "--mail-host", "mail.acme.io")[1], / --panel-host mail\.acme\.io --panel-public$/);
  assert.match(units("--email", "--mail-host", "mail.acme.io")[1], / --panel-host mail\.acme\.io --webmail-host mail\.acme\.io$/, "without a --panel-host too");
  const without = units("--panel-host", "panel.acme.io");
  assert.doesNotMatch(without.join("\n"), /mail/);
  assert.match(without[1], / --web-user lswrkr --panel-public$/);
});

test("the mail server's unit has one capability, its two folders, a memory limit and no recovery variable", () => {
  const unit = sh('parse_args "$@"; stalwart_unit', { args: email }).stdout.split("\n");
  for (const line of [
    "User=stalwart", "ExecStart=/usr/local/lib/sifruno/stalwart --config /etc/stalwart/config.json", "Restart=on-failure",
    "AmbientCapabilities=CAP_NET_BIND_SERVICE", "CapabilityBoundingSet=CAP_NET_BIND_SERVICE", "NoNewPrivileges=yes",
    "ProtectSystem=strict", "ReadWritePaths=/var/lib/stalwart /var/lib/stalwart-backups", "ProtectHome=yes", "PrivateTmp=yes",
    "MemoryHigh=40%", "MemoryMax=50%",
  ]) assert.ok(unit.includes(line), line);
  assert.ok(!unit.some((line) => /^(Environment|EnvironmentFile|PassEnvironment)=/.test(line) || /RECOVERY/.test(line)));
  // The variable is stalwart-setup.py's alone; install.sh only looks for it.
  assert.deepEqual([...source.matchAll(/STALWART_RECOVERY\w*/g)].map((m) => m[0]), ["STALWART_RECOVERY", "STALWART_RECOVERY"]);
  assert.ok(unit.includes("AssertDirectoryNotEmpty=/var/lib/stalwart"), "on an empty folder Stalwart would open its own default ports");
  assert.match(source, /unshare --net -- \/usr\/bin\/python3 -I "\$HERE\/email\/stalwart-setup\.py" setup/);
});

const openssl = (...args) => spawnSync("openssl", args, { encoding: "utf8" });

test("the management certificates are made once, checked as strict clients do, and the CA's key is not kept", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const make = (host = "mail.example.com") => {
    const out = sh(`${standIns}parse_args --email --mail-host "$1"; step_stalwart_tls; echo "changes=\${#CHANGES[@]} restart=$STALWART_RESTART,$RESTART_NEEDED"`, { args: [host], dir, script: copy });
    assert.equal(out.status, 0, out.stderr);
    return out.stdout;
  };
  const file = (name) => join(dir, name);
  const all = ["mail/ca.pem", "mail/client.pem", "mail/client.key", "etc/tls/ca.pem", "etc/tls/mgmt.pem", "etc/tls/mgmt.key"];
  const read = () => all.map((name) => readFileSync(file(name), "utf8")).join("");
  assert.match(make(), /changes=2 restart=yes,yes\n$/);
  assert.deepEqual(readdirSync(join(dir, "mail")).sort(), ["ca.pem", "client.key", "client.pem"]);
  assert.deepEqual(readdirSync(join(dir, "etc/tls")).sort(), ["ca.pem", "mail.pem", "mgmt.key", "mgmt.pem"]);
  assert.ok(!readdirSync(dir).some((name) => name.startsWith("work.")), "the folder with the CA's key is gone");
  for (const [cert, purpose, name] of [["etc/tls/mgmt.pem", "sslserver", "stalwart.sifruno.internal"], ["mail/client.pem", "sslclient", "broker.sifruno.internal"]]) {
    assert.equal(openssl("verify", "-x509_strict", "-purpose", purpose, "-verify_hostname", name, "-CAfile", file("mail/ca.pem"), file(cert)).status, 0, cert);
    assert.notEqual(openssl("verify", "-purpose", purpose === "sslserver" ? "sslclient" : "sslserver", "-CAfile", file("mail/ca.pem"), file(cert)).status, 0, `${cert} is for one purpose`);
  }
  assert.match(openssl("x509", "-in", file("mail/ca.pem"), "-noout", "-text").stdout, /CA:TRUE[^]*Certificate Sign, CRL Sign/);
  for (const name of ["mail/client.key", "mail/client.pem", "mail/ca.pem"]) assert.equal(statSync(file(name)).mode & 0o777, 0o600, name);
  for (const name of ["etc/tls/mgmt.key", "etc/tls/mail.pem"]) assert.equal(statSync(file(name)).mode & 0o777, 0o640, name);

  // mail.pem: the certificate, then its key, for exactly the mail host.
  const mail = readFileSync(file("etc/tls/mail.pem"), "utf8");
  assert.match(mail, /^-----BEGIN CERTIFICATE-----[^]+-----END CERTIFICATE-----\n-----BEGIN PRIVATE KEY-----[^]+-----END PRIVATE KEY-----\n$/);
  assert.match(openssl("x509", "-in", file("etc/tls/mail.pem"), "-noout", "-ext", "subjectAltName").stdout, /\n\s+DNS:mail\.example\.com\n$/);

  const before = read();
  assert.match(make(), /changes=0 restart=no,no\n$/);
  assert.equal(read(), before, "a second run keeps them");
  assert.equal(readFileSync(file("etc/tls/mail.pem"), "utf8"), mail);
  // Another mail host: a new certificate for it, and the management ones stay.
  assert.match(make("mx.example.org"), /changes=1 restart=yes,no\n$/);
  assert.equal(read(), before);
  assert.match(openssl("x509", "-in", file("etc/tls/mail.pem"), "-noout", "-ext", "subjectAltName").stdout, /\n\s+DNS:mx\.example\.org\n$/);
  // One the panel put there, a wildcard say, covers the host and stays.
  assert.equal(openssl("req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-noenc", "-subj", "/CN=x", "-addext", "subjectAltName=DNS:*.example.net",
    "-keyout", file("key"), "-out", file("cert")).status, 0);
  const wildcard = readFileSync(file("cert"), "utf8") + readFileSync(file("key"), "utf8");
  writeFileSync(file("etc/tls/mail.pem"), wildcard);
  assert.match(make("mail.example.net"), /changes=0 restart=no,no\n$/);
  assert.equal(readFileSync(file("etc/tls/mail.pem"), "utf8"), wildcard);
  // A cut-off run leaves a pair that does not fit: all are made again.
  writeFileSync(file("mail/client.key"), readFileSync(file("etc/tls/mgmt.key")));
  mkdirSync(file("work.cutoff"));
  writeFileSync(file("work.cutoff/ca.key"), "left by the run that was cut off");
  assert.match(make("mail.example.net"), /changes=1 restart=yes,yes\n$/);
  assert.notEqual(read(), before);
  assert.ok(!existsSync(file("work.cutoff")), "with the CA's key that run left");
}));

// ---- stalwart-setup.py against a stand-in for Stalwart's API ---------------

// It keeps objects by kind, adds Stalwart's own defaults, and has the
// built-in roles, the route and the spam rules only after start(), as the
// real one has them only after its first normal start.
const fakeStalwart = String.raw`
import importlib.util, json, os, sys, types
spec = importlib.util.spec_from_file_location("setup", sys.argv[1])
m = importlib.util.module_from_spec(spec)
sys.dont_write_bytecode = True
spec.loader.exec_module(m)
folder = sys.argv[2]

class Fake(m.Jmap):
    def __init__(self):
        self.kinds, self.sets, self.next, self.refuse = {}, [], 0, None
        for kind in ("Security", "ReportSettings", "DmarcReportSettings", "TlsReportSettings", "SpfReportSettings",
                     "DkimReportSettings", "Asn", "MtaExtensions", "MtaStageData", "SpamPyzor", "DataRetention", "SystemSettings", "SpamSettings", "Authentication"):
            self.kinds[kind] = {"singleton": {"id": "singleton"}}
        # Never set, it is off, and reads so.
        self.kinds["Exchange"] = {"singleton": {"id": "singleton", "enable": False}}
        self.kinds["Tracer"] = {"t1": {"id": "t1", "@type": "Log"}}
        self.kinds["Application"] = {"a1": {"id": "a1", "enable": True}}
        self.kinds["NetworkListener"] = {"l1": {"id": "l1", "name": "pop3s", "protocol": "pop3", "bind": {"[::]:995": True}}}
        self.kinds["Domain"] = {"d0": {"id": "d0", "name": "customer.example", "enable": True}}
        self.kinds["Account"] = {"u0": {"id": "u0", "name": "info", "domainId": "d0"}}
    def start(self):
        self.kinds["Role"] = {"r1": {"id": "r1", "description": "User"}}
        self.kinds["Authentication"]["singleton"]["defaultUserRoleIds"] = {"r1": True}
        self.kinds["MtaRoute"] = {"m1": {"id": "m1", "@type": "Mx", "ipLookupStrategy": "v4ThenV6"}, "m2": {"id": "m2", "@type": "Local"}}
        self.kinds["MtaVirtualQueue"] = {"q1": {"id": "q1", "name": "local", "threadsPerNode": 25}, "q2": {"id": "q2", "name": "remote", "threadsPerNode": 50}}
        # Its own limits only where a kind has none yet.
        empty = [kind for kind in ("MtaInboundThrottle", "MtaQueueQuota") if not self.kinds.get(kind)]
        for kind, ident, value in (
            ("MtaInboundThrottle", "s1", {"description": "Sender IP throttle", "key": {"remoteIp": True}, "match": {"match": {}, "else": "true"}, "rate": {"count": 5, "period": 1000}}),
            ("MtaInboundThrottle", "s2", {"description": "Sender address to recipient throttle", "key": {"senderDomain": True, "rcpt": True}, "match": {"match": {}, "else": "true"}, "rate": {"count": 25, "period": 3600000}}),
            ("MtaQueueQuota", "s1", {"description": "Global queue quota", "key": {}, "match": {"match": {}, "else": ""}, "messages": 100000, "size": 10 << 30}),
        ):
            if kind in empty:
                self.kinds.setdefault(kind, {})[ident] = dict(value, id=ident, enable=True)
        self.kinds["SpamRule"] = {"s1": {"id": "s1"}}
        self.kinds["HttpLookup"] = {"h1": {"id": "h1", "enable": True}}
        self.kinds["Task"] = {}
    def exchange(self, method, a):
        kind, verb = method[2:].split("/")
        have = self.kinds.setdefault(kind, {})
        if verb == "query":
            wanted = (a.get("filter") or {}).get("domainId")
            return {"ids": [k for k, v in have.items() if wanted is None or v.get("domainId") == wanted]}
        if verb == "get":
            ids = a["ids"]
            if kind == "ApiKey":
                # An account's own, and never with the secret.
                return {"list": [{k: w for k, w in v.items() if k != "accountId"} for v in have.values() if v["accountId"] == a["accountId"]]}
            return {"list": [dict(v) for k, v in have.items() if ids is None or k in ids]}
        self.sets.append(method + " " + json.dumps(a, sort_keys=True))
        if self.refuse == kind:
            return {"notCreated": {"n": {"type": "invalidProperties"}}, "notUpdated": {"singleton": {"type": "invalidProperties"}}}
        answer = {"created": {}, "updated": {}, "destroyed": []}
        for ref, value in (a.get("create") or {}).items():
            self.next += 1
            ident = "n%d" % self.next
            have[ident] = dict(value, id=ident)
            answer["created"][ref] = {"id": ident}
            if kind == "ApiKey":
                have[ident]["accountId"] = a["accountId"]
                answer["created"][ref]["secret"] = "API_secret-%d" % self.next
        for ident, value in (a.get("update") or {}).items():
            have[ident].update(value)
            answer["updated"][ident] = None
        for ident in a.get("destroy") or []:
            del have[ident]
            answer["destroyed"].append(ident)
        return answer

# The HTTP layer below Jmap.call stays the real one's shape: it answers 200.
class Connection:
    def __init__(self, fake): self.fake = fake
    def request(self, verb, path, body, headers):
        assert (verb, path, headers["Authorization"]) == ("POST", "/jmap/", "Basic x")
        (method, a, ref), = json.loads(body)["methodCalls"]
        self.body = json.dumps({"methodResponses": [[method, self.fake.exchange(method, a), ref]]}).encode()
    def getresponse(self): return types.SimpleNamespace(status=200, read=lambda: self.body)
    def close(self): pass

fake = Fake()
jmap = m.Jmap(lambda: Connection(fake), "Basic x")
options = types.SimpleNamespace(mail_host="mail.example.com", tls="/etc/stalwart/tls", rules="/etc/stalwart/rules.json.gz",
                                backups="/var/lib/stalwart-backups", key_file=folder + "/api.key", settings_key_file=folder + "/settings.key", new_key=False, own_ips=[])
# What a round was missing, and its changes. Exchange is written off in every
# round, so that is not counted, but it has to be there.
def rounds():
    before = len(fake.sets)
    missing = m.converge(jmap, options)
    made = fake.sets[before:]
    off = 'x:Exchange/set {"update": {"singleton": {"enable": false}}}'
    assert made.count(off) == 1 and not any("Exchange" in s and s != off for s in made), made
    return missing, len(made) - 1
`;
const python = (script) => inTemp((dir) => {
  const run = spawnSync("python3", ["-I", "-", setupProgram, dir], { encoding: "utf8", input: `${fakeStalwart}\n${script}` });
  assert.equal(run.status, 0, run.stderr);
  return { out: JSON.parse(run.stdout.trim().split("\n").at(-1)), text: run.stdout, key: existsSync(join(dir, "api.key")) ? readFileSync(join(dir, "api.key"), "utf8") : null };
});

test("setup sets the mail server up in two rounds, then changes nothing", () => {
  const { out, text, key } = python(String.raw`
first = rounds()
key_after_first = os.path.exists(options.key_file)
fake.start()
second = rounds()
mode = os.stat(options.key_file).st_mode & 0o777
third = rounds()
print(json.dumps({"first": first, "second": second[0], "third": third, "early": key_after_first, "mode": mode, "kinds": fake.kinds, "sets": fake.sets}))`);
  assert.deepEqual(out.first[0], ["the spam filter's rules", "the delivery route", "the built-in roles"], "what only a normal start makes");
  assert.equal(out.early, false, "no key before the roles are there");
  assert.deepEqual(out.second, []);
  assert.deepEqual(out.third, [[], 0], "a further run sends no change");
  assert.match(key, /^API_secret-\d+\n$/);
  assert.equal(out.mode, 0o600);
  assert.ok(!text.split("\n").slice(0, -2).join("\n").includes("API_secret"), "the key is not printed");

  const list = (kind) => Object.values(out.kinds[kind]);
  const listeners = Object.fromEntries(list("NetworkListener").map((l) => [l.name, l]));
  assert.deepEqual(Object.fromEntries(Object.entries(listeners).map(([name, l]) => [name, [Object.keys(l.bind).join(), l.protocol, l.implicitTls]])), {
    smtp: ["0.0.0.0:25", "smtp", false], submissions: ["0.0.0.0:465", "smtp", true], submission: ["0.0.0.0:587", "smtp", false],
    imaps: ["0.0.0.0:993", "imap", true], management: ["127.0.0.1:18054", "http", true],
  }, "these five, without POP3");
  assert.deepEqual(listeners.management.tlsClientAuth, { "@type": "Required", caCertificates: { "@type": "File", filePath: "/etc/stalwart/tls/ca.pem" } });
  for (const period of ["authBanPeriod", "abuseBanPeriod", "loiterBanPeriod", "scanBanPeriod"]) assert.ok(out.kinds.Security.singleton[period] > 0, `${period} ends`);
  assert.deepEqual(out.kinds.Security.singleton.abuseBanRate, { count: 200, period: 3600000 });
  assert.equal(out.kinds.MtaStageData.singleton.maxMessages.else, "1000", "more than a website sends in an hour");
  assert.deepEqual(list("Tracer").map((t) => t["@type"]), ["Journal"]);
  assert.deepEqual(list("Application").map((a) => a.enable), [false]);
  assert.deepEqual(list("HttpLookup").map((h) => h.enable), [false]);
  assert.equal(out.kinds.Asn.singleton["@type"], "Disabled");
  assert.equal(out.kinds.SpamSettings.singleton.spamFilterRulesUrl, "file:///etc/stalwart/rules.json.gz");
  assert.equal(out.kinds.MtaRoute.m1.ipLookupStrategy, "v4Only");
  assert.equal(out.kinds.MtaExtensions.singleton.expn.else, "false", "no mailbox reads another website's forwarders");
  assert.deepEqual(list("MtaOutboundThrottle").map((t) => [Object.keys(t.key).join(), t.match.else, t.rate.count, t.rate.period]), [
    ["senderDomain", "source == 'authenticated'", 300, 3600000],
    ["rcptDomain", "(source == 'unauthenticated' || source == 'dmarc_pass') && !is_local_domain(rcpt_domain)", 1000, 3600000],
  ]);
  assert.deepEqual(list("MtaInboundThrottle").map((t) => [Object.keys(t.key), t.match.else, t.rate.count, t.rate.period]), [
    [["remoteIp"], "!contains(['127.0.0.1'], remote_ip)", 5, 1000],
    [["rcpt", "remoteIp"], "local_port == 25", 200, 3600000],
    [["rcptDomain", "remoteIp"], "local_port == 25 && contains(rcpt, '+')", 200, 3600000],
  ], "never by the address alone: anyone could then hold up a mailbox's mail");

  // One website or one address cannot fill the queue all share.
  assert.deepEqual(list("MtaQueueQuota").map((q) => [q.enable, Object.keys(q.key).join(), q.match?.else, q.messages, q.size]), [
    [true, "", undefined, 100000, 10 * 2 ** 30],
    [true, "senderDomain", "source == 'authenticated' && !is_empty(rcpt)", 20000, 2 ** 31],
    [true, "rcpt", "!is_empty(rcpt)", null, 2 ** 30],
  ]);
  assert.deepEqual(list("MtaVirtualQueue").map((q) => [q.name, q.threadsPerNode]), [["local", 25], ["remote", 500]]);

  const own = list("Domain").find((d) => d.name === "panel.sifruno.internal");
  assert.equal(own.enable, false);
  const mail = list("Certificate").find((c) => c.certificate.filePath === "/etc/stalwart/tls/mail.pem");
  assert.equal(mail.privateKey.filePath, "/etc/stalwart/tls/mail.pem");
  assert.deepEqual([out.kinds.SystemSettings.singleton].map((s) => [s.defaultHostname, s.defaultDomainId, s.defaultCertificateId]), [["mail.example.com", own.id, mail.id]]);

  const role = list("Role").find((r) => r.description === "Sifruno panel");
  assert.deepEqual(role.roleIds, { r1: true });
  assert.deepEqual(Object.keys(role.enabledPermissions).sort(), [
    "actionReloadTlsCertificates", "sysAccountCreate", "sysAccountDestroy", "sysAccountGet", "sysAccountQuery", "sysAccountUpdate", "sysActionCreate",
    "sysDkimSignatureDestroy", "sysDkimSignatureGet", "sysDkimSignatureQuery", "sysDomainCreate", "sysDomainDestroy", "sysDomainGet", "sysDomainQuery", "sysDomainUpdate",
    "sysMailingListCreate", "sysMailingListDestroy", "sysMailingListGet", "sysMailingListQuery", "sysMailingListUpdate",
    "sysQueuedMessageDestroy", "sysQueuedMessageGet", "sysQueuedMessageQuery", "sysQueuedMessageUpdate",
  ]);
  const account = list("Account").find((a) => a.name === "sifruno-broker");
  assert.deepEqual([account.domainId, account.roles, account.permissions], [own.id, { "@type": "Custom", roleIds: { [role.id]: true } }, { "@type": "Inherit" }]);

  // The second key: these rights and no built-in role's.
  const narrow = list("Role").find((r) => r.description === "Sifruno mailbox settings");
  assert.deepEqual([narrow.roleIds, narrow.disabledPermissions], [{}, {}]);
  assert.deepEqual(Object.keys(narrow.enabledPermissions).sort(), [
    "authenticate", "impersonate", "jmapVacationResponseGet", "jmapVacationResponseUpdate", "sysBlockedSenderCreate", "sysBlockedSenderDestroy", "sysBlockedSenderGet",
    "sysMailRuleCreate", "sysMailRuleDestroy", "sysMailRuleGet", "sysSafeSenderCreate", "sysSafeSenderDestroy", "sysSafeSenderGet",
  ]);
  assert.ok(!role.enabledPermissions.impersonate, "the first key stays without it");
  const second = list("Account").find((a) => a.name === "sifruno-settings");
  assert.deepEqual([second["@type"], second.domainId, second.roles, second.permissions, second.credentials], ["User", own.id, { "@type": "Custom", roleIds: { [narrow.id]: true } }, { "@type": "Inherit" }, {}]);
  assert.deepEqual(list("ApiKey").map((k) => [k.accountId, k.permissions, k.allowedIps]), [account, second].map((a) => [a.id, { "@type": "Inherit" }, { "127.0.0.1": true }]), "one key each, from this server only");
  assert.deepEqual(out.kinds.Exchange.singleton, { id: "singleton", enable: false });

  // The customer's domain and mailbox are there as before.
  assert.deepEqual(out.kinds.Domain.d0, { id: "d0", name: "customer.example", enable: true });
  assert.deepEqual(out.kinds.Account.u0, { id: "u0", name: "info", domainId: "d0" });
  for (const line of out.sets) assert.doesNotMatch(line, /^x:(Domain|Account|Certificate|DkimSignature)\/set .*"destroy"/);
});

test("setup turns Exchange off in every run, and stops when it stays on", () => {
  const { out } = python(String.raw`
rounds(); fake.start(); rounds()
exchange = fake.kinds["Exchange"]["singleton"]
exchange["enable"] = True
m.converge(jmap, options)
said = {"off": exchange["enable"], "stays": []}
# An answer that is not plainly false counts as on.
class Stuck(dict):
    def update(self, value): pass
for value in (True, None, "false", 0):
    fake.kinds["Exchange"]["singleton"] = Stuck(id="singleton", enable=value)
    keys = [dict(k) for k in fake.kinds["ApiKey"].values()]
    options.new_key = True
    try: m.converge(jmap, options); said["stays"].append("went on")
    except m.SetupError as error: said["stays"].append(str(error))
    assert keys == list(fake.kinds["ApiKey"].values()), "no new key while it is on"
print(json.dumps(said))`);
  assert.equal(out.off, false);
  assert.equal(out.stays.length, 4);
  for (const said of out.stays) assert.match(said, /^Stalwart did not turn Exchange off\. While it is on, one of the broker's keys could open every mailbox$/);
});

test("a server of an older release gets the second key and keeps the first, and a run that was cut off is finished", () => {
  const { out, text } = python(String.raw`
rounds(); fake.start(); rounds()
role = next(k for k, r in fake.kinds["Role"].items() if r["description"] == "Sifruno mailbox settings")
account = next(k for k, a in fake.kinds["Account"].items() if a["name"] == "sifruno-settings")
def keys(): return [k for k, v in fake.kinds["ApiKey"].items() if v["accountId"] == account]
def files(): return [open(f).read() for f in (options.key_file, options.settings_key_file)]
before = files()
# As an older release left it.
for ident in keys(): del fake.kinds["ApiKey"][ident]
del fake.kinds["Role"][role], fake.kinds["Account"][account]
os.unlink(options.settings_key_file)
said = {"older": rounds(), "again": rounds(), "mode": os.stat(options.settings_key_file).st_mode & 0o777}
role = next(k for k, r in fake.kinds["Role"].items() if r["description"] == "Sifruno mailbox settings")
account = next(k for k, a in fake.kinds["Account"].items() if a["name"] == "sifruno-settings")
said["first kept"] = files()[0] == before[0]
# Cut off after the key and before its file, before the key, before the account.
second = files()[1]
os.unlink(options.settings_key_file); said["no file"] = rounds()[1]; said["one key"] = len(keys()); said["new"] = files()[1] != second
for ident in keys(): del fake.kinds["ApiKey"][ident]
said["no key"] = rounds()[1]; said["still one"] = len(keys())
for ident in keys(): del fake.kinds["ApiKey"][ident]
del fake.kinds["Account"][account]; said["no account"] = rounds()[1]
# What somebody added to the role or the account goes again.
account = next(a for a in fake.kinds["Account"].values() if a["name"] == "sifruno-settings")
fake.kinds["Role"][role]["enabledPermissions"]["jmapEmailGet"] = True
fake.kinds["Role"][role]["roleIds"] = {"r1": True}
account["permissions"] = {"@type": "Replace", "enabledPermissions": {"emailSend": True}}
said["added"] = rounds()[1]
said["narrow"] = [len(fake.kinds["Role"][role]["enabledPermissions"]), fake.kinds["Role"][role]["roleIds"], account["permissions"]["@type"]]
said["end"] = [rounds(), files()[0] == before[0]]
print(json.dumps(said))`);
  assert.deepEqual(out, {
    older: [[], 3], again: [[], 0], mode: 0o600, "first kept": true, "no file": 2, "one key": 1, new: true, "no key": 1, "still one": 1, "no account": 2,
    added: 2, narrow: [13, {}, "Inherit"], end: [[[], 0], true],
  });
  assert.match(text, /^API key made for the broker, for the mailboxes' automatic replies and spam: \S+\/settings\.key \(root, 0600\)$/m);
  assert.ok(!text.includes("API_secret"), "no key is printed");
});

test("the check wants both keys to work, the second one to be narrow, and Exchange off", () => {
  const { out } = python(String.raw`
import contextlib, io
settings = {"SafeSender"}
state = {"rights": settings, "known": {"Bearer one", "Bearer two"}, "exchange": 404}
class Port:
    def request(self, verb, path, body=None, headers={}):
        if path != "/jmap/":
            self.status, self.body = state["exchange"] if path == "/EWS/Exchange.asmx" and "Authorization" not in headers else 500, b""
            return
        self.status, caller = 200, headers["Authorization"]
        (method, a, ref), = json.loads(body)["methodCalls"]
        kind = method[2:].split("/")[0]
        if caller not in state["known"]: self.status = 401
        may = {"Domain"} if caller == "Bearer one" else state["rights"]
        answer = [method, {"list": [{"name": "panel.sifruno.internal"}]}, ref] if kind in may else ["error", {"type": state.get("error", "forbidden")}, ref]
        self.body = json.dumps({"methodResponses": [answer]}).encode()
    def getresponse(self): return types.SimpleNamespace(status=self.status, read=lambda: self.body)
    def close(self): pass
class Stranger:
    def request(self, *_): raise OSError("certificate required")
    def close(self): pass
# check() makes its connections from ssl and socket: this stands in for both.
class Context:
    def __init__(self): self.known = False
    def load_cert_chain(self, *_): self.known = True
    def wrap_socket(self, raw, server_hostname): return self.known
m.ssl.create_default_context = lambda cafile: Context()
m.socket.create_connection = lambda *_: types.SimpleNamespace(close=lambda: None)
class Connection2:
    def __init__(self, *_, timeout): self.sock = None
    def real(self): return self.port if hasattr(self, "port") else self.__dict__.setdefault("port", Port() if self.sock else Stranger())
    def request(self, *a): self.real().request(*a)
    def getresponse(self): return self.real().getresponse()
    def close(self): pass
m.http.client.HTTPConnection = Connection2
for name, key in (("api.key", "one"), ("settings.key", "two")):
    with open(folder + "/" + name, "w") as out: out.write(key + "\n")
def run(**change):
    old = dict(state); state.update(change)
    sys.argv = ["setup", "check", "--mail-dir", folder]
    text = io.StringIO()
    with contextlib.redirect_stderr(text): status = m.main()
    state.clear(); state.update(old)
    return [status, text.getvalue()]
said = {"well": run(), "first unknown": run(known={"Bearer two"}), "second unknown": run(known={"Bearer one"}), "wide": run(rights=settings | {"Account"}),
        "odd refusal": run(error="serverFail"), "on": run(exchange=401), "useless": run(rights=set())}
os.unlink(folder + "/settings.key")
said["no file"] = run()[0]
print(json.dumps(said))`);
  assert.deepEqual(out.well, [0, ""]);
  assert.equal(out["first unknown"][0], 3);
  assert.equal(out["second unknown"][0], 3, "install.sh makes new keys");
  assert.deepEqual(out.wide, [1, "The API key for the mailboxes' settings can also read x:Account\n"]);
  assert.equal(out["odd refusal"][0], 1, "only a refusal for want of a right counts as one");
  assert.deepEqual(out.on, [4, "Exchange is on in the mail server (HTTP 401): one of the broker's keys could open every mailbox\n"]);
  assert.equal(out.useless[0], 1);
  assert.equal(out["no file"], 1);
});

test("setup turns off Stalwart's limit by sender and recipient, also on a server that is set up, which gets the limits of a new one", () => {
  const { out } = python(String.raw`
def limits():
    return sorted([t["description"], t["match"]["else"], t["rate"], t["enable"]] for t in fake.kinds["MtaInboundThrottle"].values()) + \
           sorted([q["description"], q["messages"], q["size"], q["enable"]] for q in fake.kinds["MtaQueueQuota"].values())
rounds(); fake.start(); rounds()
new = limits()
fake.kinds["MtaInboundThrottle"].clear(); fake.kinds["MtaQueueQuota"].clear(); fake.start()
stock = [l[0] for l in limits()]
first = rounds()
off = fake.kinds["MtaInboundThrottle"]["s2"]["enable"]
print(json.dumps({"stock": stock, "first": first[0], "again": rounds(), "off": off, "same": [l for l in limits() if l[-1]] == new}))`);
  assert.deepEqual(out, { stock: ["Sender IP throttle", "Sender address to recipient throttle", "Global queue quota"], first: [], again: [[], 0], off: false, same: true });
});

test("setup keeps the server's own address clear of the limits for one sender outside", () => {
  const { out } = python(String.raw`
fake.kinds["AllowedIp"] = {"a0": {"id": "a0", "address": "192.0.2.77", "reason": "the office"}}
def state():
    return [sorted(a["address"] for a in fake.kinds["AllowedIp"].values()),
            next(t for t in fake.kinds["MtaInboundThrottle"].values() if t["description"] == "Sender IP throttle")["match"]["else"]]
options.own_ips = m.addresses("10.0.0.5,203.0.113.10")
rounds(); fake.start(); rounds()
said = {"behind NAT": state(), "again": rounds()[1]}
options.own_ips = m.addresses("192.0.2.77,203.0.113.11")
rounds()
said["moved"] = state()
options.own_ips = m.addresses("")
rounds()
said["unknown"] = state()
said["refused"] = []
for text in ("203.0.113.10'], x) || contains(['", "2001:db8::1", "mail.example.com", "203.0.113.0/24"):
    try: m.addresses(text)
    except ValueError: said["refused"].append(text)
print(json.dumps(said))`);
  assert.deepEqual(out["behind NAT"], [["10.0.0.5", "192.0.2.77", "203.0.113.10"], "!contains(['127.0.0.1', '10.0.0.5', '203.0.113.10'], remote_ip)"]);
  assert.equal(out.again, 0);
  assert.deepEqual(out.moved, [["192.0.2.77", "203.0.113.11"], "!contains(['127.0.0.1', '192.0.2.77', '203.0.113.11'], remote_ip)"], "the old addresses go");
  assert.deepEqual(out.unknown, [["192.0.2.77"], "!contains(['127.0.0.1'], remote_ip)"], "the administrator's own entry stays");
  assert.equal(out.refused.length, 4, "only IPv4 addresses reach the rule");
});

test("the installer passes the server's own addresses on, and a changed one sets the mail server up again", () => {
  const ips = (route, publicIp) => sh(`ip() { [ -z "$1" ] || printf '%s' '${route}'; }; PUBLIC_IP="${publicIp}"; own_ips`).stdout;
  const from = (ip) => `1.1.1.1 via ${ip.replace(/\d+$/, "1")} dev eth0 src ${ip} uid 0 \\    cache`;
  assert.equal(ips(from("203.0.113.10"), "203.0.113.10"), "203.0.113.10\n");
  assert.equal(ips(from("10.0.0.5"), "203.0.113.10"), "10.0.0.5,203.0.113.10\n", "behind NAT, with --public-ip");
  assert.equal(ips(from("10.0.0.5"), ""), "10.0.0.5\n", "behind NAT, without it");
  assert.equal(ips("", ""), "\n");
  const id = (ip) => sh(`ip() { :; }; PUBLIC_IP="${ip}"; stalwart_setup_id`).stdout;
  assert.notEqual(id("203.0.113.10"), id("203.0.113.11"));
  assert.match(source, / --own-ips "\$\(own_ips\)" --settings-key-file "\$MAIL_ETC\/settings\.key" --key-file "\$MAIL_ETC\/api\.key" /);
});

test("setup keeps the key unless it is gone or refused, and follows a new mail host and new spam rules", () => {
  const { out, key } = python(String.raw`
rounds(); fake.start(); rounds()
first = open(options.key_file).read()
options.mail_host = "mx.example.org"
moved = rounds()
host = [fake.kinds["SystemSettings"]["singleton"]["defaultHostname"], fake.kinds["ReportSettings"]["singleton"]["outboundReportDomain"]]
kept = open(options.key_file).read() == first
options.rules = "/etc/stalwart/rules-2.json.gz"
update = m.converge(jmap, options)
tasks = list(fake.kinds["Task"].values())
os.unlink(options.key_file); options.new_key = False
m.converge(jmap, options)
lost = open(options.key_file).read()
second = open(options.settings_key_file).read()
options.new_key = True
m.converge(jmap, options)
again = open(options.key_file).read()
both = second != open(options.settings_key_file).read() and options.new_key is False
print(json.dumps({"moved": moved, "host": host, "kept": kept, "update": update, "tasks": tasks, "keys": len(fake.kinds["ApiKey"]), "both": both, "differ": len({first, lost, again})}))`);
  assert.deepEqual(out.moved, [[], 2]);
  assert.deepEqual(out.host, ["mx.example.org", "mx.example.org"]);
  assert.equal(out.kept, true);
  assert.deepEqual(out.update, ["the spam filter's rules"], "a normal start imports them");
  assert.deepEqual(out.tasks.map((t) => [t["@type"], t.maintenanceType]), [["SpamFilterMaintenance", "updateRules"]]);
  assert.equal(out.differ, 3);
  assert.equal(out.keys, 2, "one for each account: the key before it no longer works");
  assert.equal(out.both, true, "--new-key makes both, once");
  assert.match(key, /^API_secret-/);
});

test("setup gives a mail server of an older release the forwarders' permissions once, and says so", () => {
  const { out } = python(String.raw`
import contextlib, io
def said():
    text = io.StringIO()
    with contextlib.redirect_stdout(text): result = rounds()
    return [result, text.getvalue()]
said(); fake.start(); new = said()
role = next(r for r in fake.kinds["Role"].values() if r["description"] == "Sifruno panel")
for name in list(role["enabledPermissions"]):
    if name.startswith(("sysMailingList", "sysQueuedMessage")): del role["enabledPermissions"][name]
for ident in [k for k, v in fake.kinds["MtaOutboundThrottle"].items() if "rcptDomain" in v["key"]]: del fake.kinds["MtaOutboundThrottle"][ident]
fake.kinds["MtaInboundThrottle"].clear()
fake.kinds["MtaExtensions"]["singleton"]["expn"] = {"match": {"0": {"if": "!is_empty(authenticated_as)", "then": "true"}}, "else": "false"}
key = open(options.key_file).read()
print(json.dumps({"new": new[1], "older": said(), "again": said(), "kept": key == open(options.key_file).read(),
                  "has": sorted(p for p in role["enabledPermissions"] if "MailingList" in p or "Queued" in p),
                  "expn": fake.kinds["MtaExtensions"]["singleton"]["expn"], "limits": [len(fake.kinds[k]) for k in ("MtaOutboundThrottle", "MtaInboundThrottle")]}))`);
  assert.doesNotMatch(out.new, /role/, "a new server's role is not reported as a change");
  assert.deepEqual(out.older, [[[], 6], "The broker's role in the mail server got: sysMailingListCreate, sysMailingListDestroy, sysMailingListGet, sysMailingListQuery, sysMailingListUpdate, sysQueuedMessageDestroy, sysQueuedMessageGet, sysQueuedMessageQuery, sysQueuedMessageUpdate\n"]);
  assert.deepEqual(out.again, [[[], 0], ""], "a second run changes nothing");
  assert.equal(out.kept, true, "the broker's key stays");
  assert.deepEqual(out.has, [...["Create", "Destroy", "Get", "Query", "Update"].map((verb) => `sysMailingList${verb}`), ...["Destroy", "Get", "Query", "Update"].map((verb) => `sysQueuedMessage${verb}`)]);
  assert.deepEqual(out.expn, { match: {}, else: "false" });
  assert.deepEqual(out.limits, [2, 3]);
});

test("setup stops at a change Stalwart refuses, although the answer is HTTP 200", () => {
  const { out } = python(String.raw`
said = {}
for kind in ("NetworkListener", "Certificate", "Security", "Domain"):
    fake = Fake(); fake.kinds["NetworkListener"] = {}
    fake.refuse = kind
    try:
        m.converge(m.Jmap(lambda: Connection(fake), "Basic x"), options)
        said[kind] = None
    except m.SetupError as error:
        said[kind] = str(error)
print(json.dumps(said))`);
  for (const [kind, said] of Object.entries(out)) assert.match(said ?? "went on", new RegExp(`^Stalwart refused ${kind}/set: .*invalidProperties`), kind);
});

test("setup runs in a network namespace of its own only", () => inTemp((dir) => {
  const args = ["binary", "config", "user", "tls", "mail-host", "rules", "backups", "key-file", "settings-key-file"].flatMap((name) => [`--${name}`, join(dir, name)]);
  const out = spawnSync("python3", ["-I", setupProgram, "setup", ...args], { encoding: "utf8" });
  assert.equal(out.status, 1);
  assert.match(out.stderr, /^setup runs in a network namespace of its own only/);
  const text = readFileSync(setupProgram, "utf8");
  assert.match(text, /"--no-new-privs", "--inh-caps=-all", "--bounding-set=-all"/);
  assert.match(text, /STALWART_RECOVERY_MODE_BIND="127\.0\.0\.1"/);
  // Stalwart reads a recovery password that begins with "_", "$" or "{" as a hash.
  assert.match(text, /self\.password = secrets\.token_hex\(32\)\n/);
}));

test("a run that finds this release's settings in place leaves the mail server alone", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const log = join(dir, "ran");
  const run = (args = email, extra = "") => sh(`${standIns}parse_args "$@"; HERE="$SETUP_FROM"; systemctl() { echo "systemctl $*" >> "$CASE/ran"; }
unshare() { echo "unshare $*" >> "$CASE/ran"; echo key > "$MAIL_ETC/api.key"; echo key > "$MAIL_ETC/settings.key"; ${extra || ":"}; }
step_stalwart_setup; echo "changes=\${#CHANGES[@]} restart=$STALWART_RESTART"`, { args, dir, script: copy, env: { SETUP_FROM: at("./install") } });
  const ran = () => (existsSync(log) ? readFileSync(log, "utf8") : "");
  // A first setup that fails: the settings were never complete, so the
  // service must not run on them, unit or not.
  const refused = "echo 'Stalwart refused NetworkListener/set'; return 1";
  writeFileSync(join(dir, "units/stalwart.service"), "");
  const never = run(email, refused);
  assert.equal(never.status, 1);
  assert.match(never.stderr, /The mail server is stopped\. No mail was deleted\./);
  assert.match(ran(), /systemctl stop stalwart\.service\n$/);
  assert.doesNotMatch(ran(), /systemctl start/);
  assert.ok(!existsSync(join(dir, "mail/setup")));
  for (const path of [log, join(dir, "mail/api.key"), join(dir, "units/stalwart.service")]) rmSync(path);

  writeFileSync(join(dir, "data/CURRENT"), "x");
  const first = run();
  assert.match(first.stdout, /changes=1 restart=yes\n$/, first.stderr);
  assert.match(ran(), /^unshare --net -- \/usr\/bin\/python3 -I \S+\/email\/stalwart-setup\.py setup .* --mail-host mail\.example\.com .*--key-file \S+\/api\.key\n$/);
  rmSync(log);
  assert.match(run().stdout, /not touched\nchanges=0 restart=no\n$/);
  assert.equal(ran(), "");
  // Another mail host, or a lost key, sets it up again.
  run(["--email", "--mail-host", "mx.example.org"]);
  assert.match(ran(), /--mail-host mx\.example\.org/);
  for (const key of ["api.key", "settings.key"]) {
    rmSync(log);
    rmSync(join(dir, "mail", key));
    run(["--email", "--mail-host", "mx.example.org"]);
    assert.match(ran(), /^unshare/, key);
  }
  // A later one that fails leaves no word that it worked, and starts the
  // service again: its settings were complete before.
  writeFileSync(join(dir, "units/stalwart.service"), "");
  const failed = run(email, refused);
  assert.equal(failed.status, 1);
  assert.match(failed.stderr, /The mail server's settings could not be set\.[^]*The mail server runs with the settings it has[^]*Technical details:\n +Stalwart refused NetworkListener\/set/);
  assert.match(ran(), /systemctl stop stalwart\.service\nunshare[^\n]+\nsystemctl start stalwart\.service\n$/);
  assert.equal(readFileSync(join(dir, "mail/setup"), "utf8"), "");
  run();
  assert.match(readFileSync(join(dir, "mail/setup"), "utf8"), / mail\.example\.com /);
  // Without the data folder's content the settings are gone, whatever the file says.
  rmSync(join(dir, "data/CURRENT"));
  rmSync(log);
  run();
  assert.match(ran(), /unshare/);
}));

test("a key the mail server does not know is made again, Exchange is turned off again, and each once only", () => {
  // The answers of the check after each start, one after the other.
  const start = (...answers) => {
    const out = sh(`write_unit() { :; }; systemctl() { :; }; mail_port_squatters() { :; }; stalwart_run() { :; }; stalwart_older() { :; }
stalwart_setup() { echo "setup [$*]"; }; stalwart_failed() { echo "failed: $3"; exit 1; }
stalwart_check() { local now="\${ANSWERS%% *}"; ANSWERS="\${ANSWERS#* }"; STALWART_WRONG="wrong $now"; return "$now"; }
step_stalwart_start`, { env: { ANSWERS: `${answers.join(" ")} ` } });
    assert.equal(out.stderr, "");
    return out.stdout.replace(/The mail server listens on [^\n]+\n$/, "listens\n");
  };
  assert.equal(start(0), "listens\n");
  assert.equal(start(3, 0), "setup [--new-key]\nlistens\n");
  assert.equal(start(4, 0), "wrong 4. It is turned off again.\nsetup []\nlistens\n", "with the keys it has");
  assert.equal(start(4, 4), "wrong 4. It is turned off again.\nsetup []\nfailed: wrong 4\n");
  assert.equal(start(1), "failed: wrong 1\n");
});

test("the check after the start wants the stalwart user on all five ports and no recovery administrator", () => {
  const sockets = (ports, uid = 990) => ports.map((p) => `echo 'LISTEN 0 1024 ${p} 0.0.0.0:* uid:${uid} ino:1 sk:1 <->'`).join("; ");
  const five = ["0.0.0.0:25", "0.0.0.0:465", "0.0.0.0:587", "0.0.0.0:993", "127.0.0.1:18054"];
  const missing = (ss) => sh('id() { echo 990; }; stalwart_ports_missing', { programs: { ss: `case "$*" in *sport*) ;; *) ${ss} ;; esac` } }).stdout;
  assert.equal(missing(sockets(five)), "");
  assert.equal(missing(sockets(five.slice(0, 4))), "127.0.0.1:18054\n");
  assert.equal(missing(sockets(five, 1000)), `${five.join("\n")}\n`);
  assert.equal(missing(sockets(["[::]:25", ...five.slice(1)])), "0.0.0.0:25\n");
  // $$ is a shell whose environment the case sets.
  const check = (env) => sh('id() { echo 990; }; stalwart_ports_missing() { :; }; systemctl() { echo $$; }; status=0; stalwart_check || status=$?; echo "$status"; echo "$STALWART_WRONG"',
    { env, programs: { python3: "exit 0" } }).stdout;
  assert.match(check({ STALWART_RECOVERY_ADMIN: "admin:not-shown" }), /^1\nIts environment has a STALWART_RECOVERY variable/);
  // Such a server is not left running.
  const unsafe = inTemp((dir) => {
    const copy = copyIn(dir);
    writeFileSync(join(dir, "units/stalwart.service"), "");
    writeFileSync(join(dir, "mail/setup"), "x");
    return sh('systemctl() { echo "systemctl $*" >&2; }; STALWART_UNSAFE=yes; stalwart_failed "What." "Why." "details"', { dir, script: copy });
  });
  assert.match(unsafe.stderr, /^systemctl stop stalwart\.service\n[^]*The mail server is stopped/);
  assert.doesNotMatch(check({ STALWART_RECOVERY_ADMIN: "admin:not-shown" }), /not-shown/);
  assert.doesNotMatch(check({}), /RECOVERY/);
});

test("an update to a newer Stalwart keeps the old program and the mail, and a failed one puts both back", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const calls = join(dir, "calls");
  writeFileSync(join(dir, "data/mail"), "old mail");
  writeFileSync(join(dir, "prefix/stalwart"), "old program");
  writeFileSync(join(dir, "mail/setup"), "x");
  writeFileSync(join(dir, "units/stalwart.service"), "");
  const run = (script) => sh(`${standIns}relabel() { :; }; systemctl() { echo "$*" >> "$CASE/calls"; }; parse_args "$@"\n${script}`, { args: email, dir, script: copy });
  const text = (name) => (existsSync(join(dir, name)) ? readFileSync(join(dir, name), "utf8") : null);
  // KILL is a power cut here: nothing of the run's own ends it in order.
  const kept = run('stalwart_keep_old "$CASE/none"; echo "new program" > "$STALWART_BIN"; kill -KILL $$');
  assert.equal(kept.status, null, kept.stderr);
  assert.equal(text("data.before-upgrade/mail"), "old mail");
  assert.equal(text("prefix/stalwart.previous"), "old program");
  assert.equal(text("mail/setup"), "", "the settings are looked at again");
  assert.equal(readFileSync(calls, "utf8"), "stop stalwart.service\n");
  // The newer one writes something and then does not work, all in one run.
  writeFileSync(join(dir, "prefix/stalwart"), "old program");
  const failed = run(`stalwart_keep_old "$CASE/none"; echo "new program" > "$STALWART_BIN"; printf "new mail" > "$STALWART_DATA/mail"
stalwart_failed "It does not work." "Because." "the details"`);
  assert.equal(failed.status, 1);
  assert.match(failed.stderr, /The older version is back and running[^]*the details/);
  assert.equal(text("data/mail"), "old mail");
  assert.equal(text("prefix/stalwart"), "old program");
  const aside = readdirSync(dir).find((name) => name.startsWith("data.failed-"));
  assert.equal(text(`${aside}/mail`), "new mail", "moved aside, not deleted");
  assert.equal(text("prefix/stalwart.upgrading"), null);
  assert.match(readFileSync(calls, "utf8"), /stop stalwart\.service\nstart stalwart\.service\n$/);
  // A newer version that is unsafe makes the older one unsafe too (the unit's
  // environment carries over), so the way back leaves it stopped, not running.
  rmSync(calls);
  writeFileSync(join(dir, "prefix/stalwart"), "old program");
  const unsafe = run(`stalwart_keep_old "$CASE/none"; echo "new program" > "$STALWART_BIN"; printf "new mail" > "$STALWART_DATA/mail"
STALWART_UNSAFE=yes; STALWART_WRONG="Its environment has a STALWART_RECOVERY variable."
stalwart_failed "It does not work." "Because." "the details"`);
  assert.equal(unsafe.status, 1);
  assert.equal(text("data/mail"), "old mail", "the older mail is back");
  assert.equal(text("prefix/stalwart"), "old program");
  assert.match(unsafe.stderr, /The older version is back, but the mail server is left stopped\. Its environment has a STALWART_RECOVERY variable\./);
  assert.doesNotMatch(readFileSync(calls, "utf8"), /start stalwart\.service/, "the unsafe older version is not started");
  assert.match(readFileSync(calls, "utf8"), /stop stalwart\.service/);
  // Without room for the copy nothing stops.
  rmSync(calls);
  const full = run(`df() { printf 'h\\nx 1 1 7 1%% /\\n'; }; stalwart_keep_old "$CASE/none"`);
  assert.equal(full.status, 1);
  assert.match(full.stderr, /There is no room for a copy of the mail/);
  assert.equal(existsSync(calls), false, "the mail server ran on");
}));

test("a run after an update that was cut off does not put the mail aside that the newer version took in since", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const calls = join(dir, "calls");
  // The power went after the newer program took its place. The server came
  // back with it, and it has taken mail in since.
  const cutOff = () => {
    for (const [name, text] of Object.entries({
      "data/mail": "the mail since", "data.before-upgrade/mail": "old mail", "prefix/stalwart": "new program", "prefix/stalwart.previous": "old program",
      "prefix/stalwart.upgrading": "", "mail/setup": "", "units/stalwart.service": "",
    })) {
      mkdirSync(join(dir, name, ".."), { recursive: true });
      writeFileSync(join(dir, name), text);
    }
  };
  // Then a run whose setup Stalwart refuses.
  const run = (listens, before = "") => sh(`${standIns}systemctl() { echo "$*" >> "$CASE/calls"; }; stalwart_user() { :; }; stalwart_program() { :; }; stalwart_fetch() { :; }; put_file() { return 1; }; ensure_dir() { :; }
stalwart_ports_missing() { ${listens ? ":" : "echo 0.0.0.0:25"}; }
unshare() { echo "Stalwart refused a setting"; return 1; }
parse_args "$@"; ${before}
step_stalwart_files; stalwart_setup`, { args: email, dir, script: copy });
  const text = (name) => readFileSync(join(dir, name), "utf8");
  // It may listen now or not: stopped by the admin or by a run that was
  // killed, it is silent, and has the mail of days all the same.
  for (const listens of [false, true]) {
    cutOff();
    const failed = run(listens);
    assert.equal(failed.status, 1);
    assert.equal(text("data/mail"), "the mail since", `listens: ${listens}`);
    assert.equal(text("prefix/stalwart"), "new program");
    assert.equal(text("data.before-upgrade/mail"), "old mail", "the way back stays");
    assert.equal(text("prefix/stalwart.previous"), "old program");
    assert.deepEqual(readdirSync(dir).filter((name) => name.startsWith("data.")), ["data.before-upgrade"], "nothing is moved");
    assert.match(readFileSync(calls, "utf8"), /start stalwart\.service\n$/);
    assert.match(failed.stderr, /The mail server runs with the settings it has\. An earlier run was cut off in its update/);
    assert.match(failed.stderr, /the mail that is in use stays: \S+\/data\. The mail as it was before that update is in \S+\/data\.before-upgrade, and the older program in \S+\/stalwart\.previous\. "Going back to the older mail server" in docs\/installation\.md has the commands/);
  }
  // Where it must not run, the message says the same about the mail.
  cutOff();
  const unsafe = run(false, "STALWART_UNSAFE=yes");
  assert.match(readFileSync(calls, "utf8"), /stop stalwart\.service\n$/);
  assert.match(unsafe.stderr, /The mail server is stopped\. No mail was deleted\. An earlier run was cut off[^]*before-upgrade/);
  assert.equal(text("data/mail"), "the mail since");
}));

// An update from an older Stalwart, up to where the newer program is in
// place: the download is a stand-in, and so is its checksum.
const anUpdate = `${standIns}systemctl() { echo "$*" >> "$CASE/calls"; }; stalwart_user() { :; }; ensure_dir() { :; }; put_file() { return 1; }
stalwart_fetch() { [ "$4" != stalwart.tar.gz ] || { echo "new program" > "$1/stalwart"; tar -czf "$1/$4" -C "$1" stalwart; }; }
sha256sum() { case "$(cat "$1" 2>/dev/null)" in "new program") echo "$STALWART_X86_64_PROGRAM_SHA256 $1" ;; *) command sha256sum "$1" ;; esac; }
uname() { echo x86_64; }
parse_args "$@"
`;
function olderServer(dir) {
  for (const [name, text] of Object.entries({ "data/mail": "old mail", "prefix/stalwart": "old program", "mail/setup": "x", "units/stalwart.service": "" })) writeFileSync(join(dir, name), text);
}

test("a run that ends after it stopped the mail server puts it back and starts it", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const calls = join(dir, "calls");
  const text = (name) => (existsSync(join(dir, name)) ? readFileSync(join(dir, name), "utf8") : null);
  // Each ends the run at another step; none is an error that step expects.
  for (const [what, script, status, back] of [
    ["the disk of the programs is full", 'install() { case "$*" in *stalwart.new) echo "half of it" > "$STALWART_BIN.new"; echo "No space left on device" >&2; return 1 ;; esac; while [ "$1" = -o ] || [ "$1" = -g ]; do shift 2; done; command install "$@"; }; step_stalwart_files', 1, true],
    ["the certificates cannot be made", 'step_stalwart_files; stalwart_make_certs() { return 1; }; step_stalwart_tls', 1, true],
    ["the SSH connection is lost during the setup", 'unshare() { kill -HUP $$; sleep 1; }; step_stalwart_files; step_stalwart_setup', 129, true],
    ["the update is stopped during the copy", 'cp() { command cp "$@"; kill -TERM $$; }; step_stalwart_files', 143, false],
  ]) {
    olderServer(dir);
    const run = sh(`${anUpdate}${script}; echo "went on"`, { args: email, dir, script: copy });
    assert.doesNotMatch(run.stdout, /went on/, what);
    assert.notEqual(run.status, 0, what);
    if (run.status !== null) assert.equal(run.status, status, what);
    assert.match(readFileSync(calls, "utf8"), /^stop stalwart\.service\n(?:stop stalwart\.service\n)*start stalwart\.service\n$/, what);
    assert.equal(text("prefix/stalwart"), "old program", what);
    assert.equal(text("data/mail"), "old mail", what);
    assert.match(run.stderr, back ? /This run ended while the mail server was stopped[^]*The older version is back and running/ : /This run ended while the mail server was stopped[^]*runs with the settings it has/, what);
    for (const left of ["prefix/stalwart.new", "prefix/stalwart.upgrading", "data.before-upgrade.partial"]) assert.equal(existsSync(join(dir, left)), false, `${what}: ${left}`);
    assert.deepEqual(readdirSync(join(dir, "prefix")).filter((name) => name.startsWith(".stalwart.")), [], what);
    rmSync(calls);
  }
  // A signal does not end what the installer waits for: the setup, and the
  // Stalwart it started, still write to the data folder by its name.
  olderServer(dir);
  const busy = sh(`${anUpdate}unshare() {
  bash -c 'trap "sleep 0.5; exit" TERM; for _ in {1..60}; do echo late > "$1/late"; sleep 0.1; done' "$STALWART_BIN --config" "$STALWART_DATA" >/dev/null 2>&1 &
  sleep 0.5; kill -HUP $$; wait
}; step_stalwart_files; step_stalwart_setup`, { args: email, dir, script: copy });
  assert.match(busy.stderr, /The older version is back and running/);
  spawnSync("sleep", ["0.5"]);
  assert.deepEqual(readdirSync(join(dir, "data")), ["mail"], "nothing else is in the older version's data");
}));

test("a first install that was cut off before the unit was there goes on with a newer Stalwart", () => inTemp((dir) => {
  const copy = copyIn(dir);
  olderServer(dir);
  rmSync(join(dir, "units/stalwart.service"));
  // systemctl's own answer for a unit that is not there.
  const run = sh(`${anUpdate}systemctl() { echo "Failed to $1 $2: Unit $2 not loaded." >&2; return 5; }; step_stalwart_files; cat "$STALWART_BIN"; kill -KILL $$`, { args: email, dir, script: copy });
  assert.match(run.stdout, /new program\n$/, run.stderr);
  assert.equal(readFileSync(join(dir, "data.before-upgrade/mail"), "utf8"), "old mail");
}));

// du over the data of a mail server that runs: it removes files as it goes on.
const fileGone = `printf '500\\t%s\\n' "$3"; echo "du: cannot access '$3/000123.sst': No such file or directory" >&2; return 1`;

test("the mail server may remove files while its data is measured for an update", () => inTemp((dir) => {
  const copy = copyIn(dir);
  olderServer(dir);
  const measure = (free) => sh(`${anUpdate}du() { ${fileGone}; }; df() { printf 'h\\nx 1 1 ${free} 1%% /\\n'; }
step_stalwart_files; cat "$STALWART_BIN"; kill -KILL $$`, { args: email, dir, script: copy });
  const short = measure(1523);
  assert.match(short.stderr, /There is no room for a copy of the mail[^]*may need 1524 MiB/, "its total counts");
  assert.match(measure(1524).stdout, /new program\n$/);
}));

test("the documented way back to the older mail server stops at a line that fails, and can be run again", () => inTemp((dir) => {
  const doc = readFileSync(at("../docs/installation.md"), "utf8");
  const block = /\n\*\*Going back to the older mail server\.\*\*[^]*?\n```bash\n([^]*?)```\n/.exec(doc)?.[1];
  assert.ok(block, "docs/installation.md has the commands");
  const lib = join(dir, "var/lib");
  const programs = join(dir, "usr/local/lib/sifruno");
  const commands = block.replaceAll("/var/lib", lib).replaceAll("/usr/local/lib/sifruno", programs).replaceAll("/etc/sifruno", join(dir, "etc/sifruno")).replaceAll("-o root -g root ", "");
  const text = (path) => (existsSync(path) ? readFileSync(path, "utf8") : null);
  // What runs: a program on the mail it found when it started. FAIL names the
  // command that fails the first time: half a copy, half a program, a stop
  // that does not work, a folder that cannot move.
  const shell = `restorecon() { :; }
sync() { :; }
systemctl() { case "$1" in
  stop) fails stop && return 1; echo stopped > "$CASE/state" ;;
  start) [ -e "${lib}/stalwart/mail" ] || return 1; echo "$(cat "${programs}/stalwart") on $(cat "${lib}/stalwart/mail")" > "$CASE/state" ;;
esac; }
fails() { [ "$FAIL" = "$1" ] && [ ! -e "$CASE/failed" ] && : > "$CASE/failed"; }
cp() { local to="\${*: -1}"; if fails cp; then mkdir -p "$to"; echo half > "$to/mail"; return 1; fi; command cp "$@"; }
install() { local to="\${*: -1}"; if fails install; then echo half > "$to"; return 1; fi; command install "$@"; }
mv() { case "$*" in *stalwart.newer-*) fails mv && return 1 ;; esac; command mv "$@"; }
`;
  for (const fail of ["", "cp", "install", "stop", "mv"]) {
    for (const [path, body] of [[join(lib, "stalwart/mail"), "newer mail"], [join(lib, "stalwart.before-upgrade/mail"), "older mail"], [join(programs, "stalwart"), "newer"],
      [join(programs, "stalwart.previous"), "older"], [join(dir, "etc/sifruno/mail/setup"), "x"], [join(dir, "state"), "newer on newer mail\n"]]) {
      mkdirSync(join(path, ".."), { recursive: true });
      writeFileSync(path, body);
    }
    // Pasted: no set -e.
    const paste = () => cleanBash(["-c", shell + commands], { env: { CASE: dir, FAIL: fail } });
    const first = paste();
    if (fail) {
      assert.match(text(join(dir, "state")), fail === "mv" ? /^stopped$/m : /^newer on newer mail$/m, `after ${fail} failed`);
      assert.equal(text(join(lib, "stalwart/mail")), "newer mail", fail);
      assert.equal(paste().status, 0, fail);
    }
    assert.equal(text(join(dir, "state")), "older on older mail\n", `${fail}: ${first.stderr}`);
    assert.equal(text(join(lib, "stalwart.before-upgrade/mail")), "older mail");
    assert.equal(text(join(dir, "etc/sifruno/mail/setup")), "");
    const newer = readdirSync(lib).filter((name) => name.startsWith("stalwart.newer-"));
    assert.deepEqual(newer.map((name) => text(join(lib, name, "mail"))), ["newer mail"], "the newer mail is kept");
    rmSync(join(dir, "var"), { recursive: true });
    rmSync(join(dir, "failed"), { force: true });
  }
}));

test("the new program and the way back are on the disk before the new one takes its place", () => inTemp((dir) => {
  const copy = copyIn(dir);
  olderServer(dir);
  const run = sh(`${anUpdate}sync() { echo "sync $*" >> "$CASE/calls"; }; mv() { echo "mv $*" >> "$CASE/calls"; command mv "$@"; }
step_stalwart_files; kill -KILL $$`, { args: email, dir, script: copy });
  const calls = readFileSync(join(dir, "calls"), "utf8").replaceAll(`${dir}/`, "").split("\n");
  const place = calls.indexOf("mv -f -- prefix/stalwart.new prefix/stalwart");
  assert.ok(place > 0, run.stderr);
  for (const name of ["sync -f data.before-upgrade.partial", "sync -- prefix/stalwart.previous", "sync -- prefix/stalwart.new"]) {
    assert.ok(calls.slice(0, place).includes(name), `${name} in ${calls.join("; ")}`);
  }
}));

test("the room for the copy is looked for on the disk the copy goes to", () => inTemp((dir) => {
  const copy = copyIn(dir);
  // Two disks, so that the answer says which one was asked for.
  const run = (own, beside) => {
    olderServer(dir);
    return sh(`${anUpdate}df() { case "$3" in "$STALWART_DATA") set -- ${own} ;; *) set -- ${beside} ;; esac; printf 'h\\nx 1 1 %s 1%% /\\n' "$1"; }
step_stalwart_files; cat "$STALWART_BIN"; kill -KILL $$`, { args: email, dir, script: copy });
  };
  assert.match(run(900000, 7).stderr, /There is no room for a copy of the mail[^]*has 7 MiB free/);
  assert.equal(existsSync(join(dir, "calls")), false, "the mail server ran on");
  assert.match(run(7, 900000).stdout, /new program\n$/);
}));

test("an update does not begin when the mail's folder is a mount point, which nothing can move back", () => inTemp((dir) => {
  const copy = copyIn(dir);
  olderServer(dir);
  for (const name of ["data.before-upgrade", "data.before-upgrade.partial"]) mkdirSync(join(dir, name));
  const run = sh(`${anUpdate}mountpoint() { [ "$*" = "-q -- $STALWART_DATA" ]; }; step_stalwart_files`, { args: email, dir, script: copy });
  assert.equal(run.status, 1);
  assert.match(run.stderr, /The mail's folder \S+\/data is a mount point, so an update to Stalwart [\d.]+ would have no way back\.\n {2}Why: [^\n]*The mail server runs on as it was\.\n {2}What to do: [^\n]*systemctl stop stalwart/);
  // The folder under the disk is still there, so root's mv would ask.
  assert.match(run.stderr, /&& umount \S+\/data && mv -fT \S+\/data\.aside-copy \S+\/data && systemctl start stalwart\.service\. If mv says that the folder is not empty, all of the mail is in \S+\/data\.aside-copy/);
  assert.equal(existsSync(join(dir, "calls")), false, "the mail server ran on");
  assert.deepEqual(readdirSync(dir).filter((name) => name.startsWith("data")), ["data", "data.before-upgrade", "data.before-upgrade.partial"], "nothing is deleted");
  assert.deepEqual(readdirSync(join(dir, "prefix")), ["stalwart"]);
  assert.equal(readFileSync(join(dir, "prefix/stalwart"), "utf8"), "old program");
  assert.match(readFileSync(at("../docs/installation.md"), "utf8"), /`\/var\/lib\/stalwart`[^\n]* must not be a mount point/);
}));

test("a copy of the mail that was cut off does not take the room of the next one", () => inTemp((dir) => {
  const copy = copyIn(dir);
  // A disk with room for the mail and one copy: 3100 MiB are free beside the
  // mail, which has 1000, and none of its copies shares a block with it.
  const disk = `du() { printf '1000\\t%s\\n' "$3"; }
df() { local free=3100 at; for at in "$STALWART_DATA".*; do [ ! -d "$at" ] || free=$((free - 1000)); done; printf 'h\\nx 1 1 %s 1%% /\\n' "$free"; }`;
  const run = (left, marker) => {
    olderServer(dir);
    for (const name of left) mkdirSync(join(dir, name), { recursive: true });
    if (marker) for (const [name, text] of Object.entries({ "prefix/stalwart.upgrading": "", "prefix/stalwart.previous": marker })) writeFileSync(join(dir, name), text);
    return sh(`${anUpdate}${disk}
step_stalwart_files; cat "$STALWART_OLD_DATA/mail" "$STALWART_BIN"; kill -KILL $$`, { args: email, dir, script: copy });
  };
  const end = () => { for (const name of ["data.before-upgrade", "data.before-upgrade.partial", "prefix/stalwart.upgrading"]) rmSync(join(dir, name), { recursive: true, force: true }); };
  for (const [what, left, marker] of [
    ["during the copy", ["data.before-upgrade.partial", "data.failed-1"]],
    ["after the copy, before the newer program", ["data.before-upgrade", "data.failed-1"], "old program"],
  ]) {
    const next = run(left, marker);
    assert.match(next.stdout, /old mailnew program\n$/, `cut off ${what}: ${next.stderr}`);
    end();
  }
  // The one copy of a version before the one that runs now stays without room.
  const kept = run(["data.before-upgrade", "data.failed-1"], "still older program");
  assert.match(kept.stderr, /There is no room for a copy of the mail/);
  assert.ok(existsSync(join(dir, "data.before-upgrade")));
}));

test("an update past a version that never worked keeps the program and the mail from before that one", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const text = (name) => (existsSync(join(dir, name)) ? readFileSync(join(dir, name), "utf8").trim() : null);
  // The first update was cut off in its setup, and its version never worked.
  const cutOff = () => {
    for (const name of readdirSync(dir).filter((entry) => entry.startsWith("data"))) rmSync(join(dir, name), { recursive: true });
    for (const name of readdirSync(join(dir, "prefix"))) rmSync(join(dir, "prefix", name));
    for (const [name, body] of Object.entries({ "data/mail": "half changed", "data.before-upgrade/mail": "old mail", "prefix/stalwart": "middle program", "prefix/stalwart.previous": "old program",
      "prefix/stalwart.upgrading": "", "mail/setup": "", "units/stalwart.service": "" })) {
      mkdirSync(join(dir, name, ".."), { recursive: true });
      writeFileSync(join(dir, name), body);
    }
  };
  // Where each program and each mail is, dates left out.
  const state = () => Object.fromEntries([...readdirSync(dir).filter((name) => name.startsWith("data")).map((name) => [name, text(`${name}/mail`)]),
    ...readdirSync(join(dir, "prefix")).map((name) => [name, text(`prefix/${name}`)])].map(([name, body]) => [name.replace(/\d{8}-\d{4}(\d\d)?$/, "DATE"), body]));
  const pair = { "data.before-upgrade-DATE": "old mail", "stalwart.previous-DATE": "old program" };
  const named = /The mail from before an earlier update that did not finish is in \S+\/data\.before-upgrade-(\d{8}-\d{6}), and its program in \S+\/stalwart\.previous-\1: "Going back to the older mail server" in docs\/installation\.md/;
  const run = (script) => sh(`${anUpdate}${script}`, { args: email, dir, script: copy });
  // The next version does not work either.
  cutOff();
  const failed = run('unshare() { echo refused; return 1; }; step_stalwart_files; printf "changed twice" > "$STALWART_DATA/mail"; step_stalwart_setup');
  assert.deepEqual(state(), { ...pair, data: "half changed", "data.failed-DATE": "changed twice", stalwart: "middle program" });
  assert.match(failed.stderr, /The older version is back and running/);
  assert.match(failed.stderr, named);
  // Or it does.
  cutOff();
  const worked = run(`step_stalwart_files
write_unit() { :; }; mail_port_squatters() { :; }; stalwart_run() { :; }; stalwart_check() { :; }; step_stalwart_start; printf '%s\\n' "\${CHANGES[@]}"`);
  assert.deepEqual(state(), { ...pair, data: "half changed", "data.before-upgrade": "half changed", stalwart: "new program", "stalwart.previous": "middle program" });
  assert.match(worked.stdout, named, worked.stderr);
  // Or the copy cannot be made.
  cutOff();
  const short = run("cp() { return 1; }; step_stalwart_files");
  assert.deepEqual(state(), { ...pair, data: "half changed", stalwart: "middle program" });
  assert.match(short.stderr, /The mail could not be copied/);
  assert.match(short.stderr, named);
  // Or there is no room: that pair is not what makes some.
  cutOff();
  const full = run(`df() { printf 'h\\nx 1 1 7 1%% /\\n'; }; step_stalwart_files`);
  assert.match(full.stderr, /There is no room for a copy of the mail[^]*The mail as it was before that update is in \S+\/data\.before-upgrade, and the older program in \S+\/stalwart\.previous\./);
  assert.equal(text("data.before-upgrade/mail"), "old mail");
  // Or the power goes after one of the moves, and the run after that ends it.
  for (const moves of [1, 2, 3, 4]) {
    cutOff();
    const cut = run(`moves=0; mv() { command mv "$@"; moves=$((moves + 1)); [ "$moves" -lt ${moves} ] || kill -KILL $$; }; step_stalwart_files`);
    assert.equal(cut.status, null, cut.stderr);
    spawnSync("sleep", ["1.1"]);
    const next = run("step_stalwart_files; kill -KILL $$");
    assert.deepEqual(state(), { ...pair, data: "half changed", "data.before-upgrade": "half changed", stalwart: "new program", "stalwart.previous": "middle program", "stalwart.upgrading": "" }, `after move ${moves}: ${next.stderr}`);
    const dates = [...readdirSync(dir), ...readdirSync(join(dir, "prefix"))].map((name) => /(?:upgrade|previous)-(.*)$/.exec(name)?.[1]).filter(Boolean);
    assert.equal(dates.length, 2);
    assert.equal(dates[0], dates[1], "one date for both");
  }
}));

test("mail that an older Stalwart left without its program is copied too before a newer one opens it", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const old = join(dir, "data.before-upgrade");
  const run = (setup, script = "kill -KILL $$") => {
    rmSync(old, { recursive: true, force: true });
    olderServer(dir);
    // As the installer's own last words say to end email hosting here.
    for (const name of ["units/stalwart.service", "prefix/stalwart"]) rmSync(join(dir, name));
    writeFileSync(join(dir, "mail/setup"), setup);
    return sh(`${anUpdate}step_stalwart_files; ${script}`, { args: email, dir, script: copy });
  };
  const version = /^readonly STALWART_VERSION=(.*)$/m.exec(source)[1];
  for (const setup of ["1.3.2 mail.example.com x y 203.0.113.10\n", ""]) {
    const kept = run(setup);
    assert.equal(existsSync(old) && readFileSync(join(old, "mail"), "utf8"), "old mail", `setup ${JSON.stringify(setup)}: ${kept.stderr}`);
  }
  const failed = run("", 'unshare() { return 1; }; step_stalwart_setup');
  assert.match(failed.stderr, /The mail server is stopped: its older version could not be put back\. The mail as it was before is safe in \S+before-upgrade; do not remove it/);
  assert.equal(readFileSync(join(old, "mail"), "utf8"), "old mail");
  // Data of this very version needs no way back.
  rmSync(join(dir, "prefix/stalwart.upgrading"));
  run(`${version} mail.example.com x y 203.0.113.10\n`);
  assert.equal(existsSync(old), false);
}));

test("a way back that ends in trouble says which folder holds which mail", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const text = (name) => (existsSync(join(dir, name)) ? readFileSync(join(dir, name), "utf8").trim() : null);
  const run = (trouble) => {
    for (const name of readdirSync(dir).filter((entry) => entry.startsWith("data"))) rmSync(join(dir, name), { recursive: true });
    for (const name of readdirSync(join(dir, "prefix"))) rmSync(join(dir, "prefix", name));
    mkdirSync(join(dir, "data"));
    olderServer(dir);
    const failed = sh(`${anUpdate}step_stalwart_files; printf "newer mail" > "$STALWART_DATA/mail"
${trouble}
stalwart_failed "It does not work." "Because." "the details"`, { args: email, dir, script: copy });
    const aside = readdirSync(dir).find((name) => name.startsWith("data.failed-"));
    return { why: /Why: ([^\n]*)/.exec(failed.stderr)[1].replaceAll(`${dir}/`, ""), aside, newer: aside && text(`${aside}/mail`) };
  };
  // The mail is back, but systemd does not start the service.
  const still = run('systemctl() { [ "$1" != start ]; }');
  assert.equal(still.newer, "newer mail");
  assert.equal(text("data/mail"), "old mail");
  assert.equal(text("prefix/stalwart"), "old program");
  assert.equal(still.why, `Because. The older version is back, with the mail it had before the update, but it did not start: the mail server is stopped. What the newer one left is in ${still.aside}; remove it once you do not need it.`);
  // The program or the mail cannot be put in place once the newer mail is aside.
  const program = run('mv() { case "$*" in *stalwart.previous*) return 1 ;; esac; command mv "$@"; }');
  assert.equal(program.newer, "newer mail");
  assert.equal(program.why, `Because. The mail server is stopped: its older version could not be put back. The mail as it was before is safe in data.before-upgrade, and the older program in prefix/stalwart.previous; do not remove it. What the newer one left is in ${program.aside}.`);
  const mail = run('mv() { case "$*" in *data.before-upgrade*) return 1 ;; esac; command mv "$@"; }');
  assert.equal(mail.newer, "newer mail");
  assert.equal(text("data.before-upgrade/mail"), "old mail");
  assert.equal(mail.why, `Because. The mail server is stopped: its older version could not be put back. The mail as it was before is safe in data.before-upgrade; do not remove it. What the newer one left is in ${mail.aside}.`);
  // Nothing was moved: there is no such folder to name.
  const none = run('mv() { return 1; }');
  assert.equal(none.aside, undefined);
  assert.equal(none.why, "Because. The mail server is stopped: its older version could not be put back. The mail as it was before is safe in data.before-upgrade, and the older program in prefix/stalwart.previous; do not remove it. What the newer one left is in data.");
}));

test("a way back that is cut off is finished by the next run, and until then neither version opens the other's data", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const text = (name) => (existsSync(join(dir, name)) ? readFileSync(join(dir, name), "utf8") : null);
  // The power goes after the first, the second and the third move.
  for (const moves of [1, 2, 3]) {
    olderServer(dir);
    const cut = sh(`${anUpdate}step_stalwart_files; printf "new mail" > "$STALWART_DATA/mail"
moves=0; mv() { command mv "$@"; moves=$((moves + 1)); [ "$moves" -lt ${moves} ] || kill -KILL $$; }
stalwart_failed "It does not work." "Because." "the details"`, { args: email, dir, script: copy });
    assert.equal(cut.status, null, cut.stderr);
    // What the unit starts at the next boot, if it finds data at all.
    const boot = `${text("prefix/stalwart")} on ${text("data/mail")}`;
    assert.ok(text("data/mail") === null || boot === "old program on old mail", `after move ${moves}: ${boot}`);
    // The next run finishes it, and only then updates again.
    const next = sh(`${anUpdate}step_stalwart_files; printf '%s\\n' "\${CHANGES[@]}"; echo "before=$(cat "$STALWART_OLD_BIN") on $(cat "$STALWART_OLD_DATA/mail")"; echo "now=$(cat "$STALWART_BIN") on $(cat "$STALWART_DATA/mail")"; kill -KILL $$`, { args: email, dir, script: copy });
    assert.match(next.stdout, /before=old program on old mail\nnow=new program on old mail\n$/, `after move ${moves}: ${next.stderr}`);
    assert.doesNotMatch(next.stdout, /renamed to/, "no such folder");
    for (const name of readdirSync(dir).filter((entry) => entry.startsWith("data"))) rmSync(join(dir, name), { recursive: true });
    mkdirSync(join(dir, "data"));
  }
}));

test("each run names the folders with mail that was set aside and is not in use", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const run = (script) => sh(`${anUpdate}${script}`, { args: email, dir, script: copy });
  const works = 'write_unit() { :; }; mail_port_squatters() { :; }; stalwart_run() { :; }; stalwart_check() { :; }; step_stalwart_start';
  olderServer(dir);
  assert.doesNotMatch(run(`step_stalwart_files; ${works}`).stdout, /set aside/, "none");
  // The power goes after the newer mail is aside. That run can say nothing,
  // so the next one does, and the ones after it.
  olderServer(dir);
  const cut = run(`step_stalwart_files; printf "newer mail" > "$STALWART_DATA/mail"
mv() { command mv "$@"; kill -KILL $$; }; stalwart_failed "It does not work." "Because." "the details"`);
  assert.equal(cut.status, null);
  const aside = readdirSync(dir).find((name) => name.startsWith("data.failed-"));
  for (const again of [1, 2]) {
    const next = run(`step_stalwart_files; ${works}`);
    assert.match(next.stdout, new RegExp(`^Mail that was set aside before is in \\S+/${aside}\\. The mail server does not use it; remove it once you do not need it\\.$`, "m"), `run ${again}: ${next.stderr}`);
  }
  // The same for what the commands on the page leave, in a failed run too.
  for (const name of ["data.newer-1", "data.aside-1"]) {
    mkdirSync(join(dir, name));
    writeFileSync(join(dir, name, "mail"), "x");
  }
  const failed = run('STALWART_BEGUN=no; stalwart_failed "It does not work." "Because." "the details"');
  assert.match(failed.stderr, new RegExp(`Why: [^\\n]*Mail that was set aside before is in \\S+/${aside}, \\S+/data\\.newer-1 and \\S+/data\\.aside-1\\.`));
}));

test("the older version starts again when the newer one crashed until systemd refused to start it", () => inTemp((dir) => {
  const copy = copyIn(dir);
  olderServer(dir);
  // After five starts within 300 seconds systemd refuses every start of the
  // unit, also of another program, until reset-failed or the time is over.
  const limit = `systemctl() { echo "$*" >> "$CASE/calls"; case "$1" in
  start) [ ! -e "$CASE/limit" ] || { echo "Start request repeated too quickly." >&2; return 1; } ;;
  reset-failed) rm -f "$CASE/limit" ;;
esac; }
`;
  const crashed = sh(`${anUpdate}${limit}step_stalwart_files; : > "$CASE/limit"; stalwart_failed "It does not work." "Because." "the details"`, { args: email, dir, script: copy });
  assert.match(crashed.stderr, /The older version is back and running/);
  assert.match(readFileSync(join(dir, "calls"), "utf8"), /reset-failed stalwart\.service\nstart stalwart\.service\n$/);
  // The next run may come within that time as well.
  const next = sh(`${anUpdate}${limit}: > "$CASE/limit"
systemctl() { case "$1" in is-active) return 1 ;; start) [ ! -e "$CASE/limit" ] ;; reset-failed) rm -f "$CASE/limit" ;; esac; }
stalwart_run && echo started`, { args: email, dir, script: copy });
  assert.equal(next.stdout, "started\n", next.stderr);
  const block = /\n\*\*Going back to the older mail server\.\*\*[^]*?\n```bash\n([^]*?)```\n/.exec(readFileSync(at("../docs/installation.md"), "utf8"))[1];
  assert.match(block, /systemctl reset-failed stalwart[^\n]*\n?[^\n]*systemctl start stalwart/, "nor do the commands on the page stop there");
}));

test("a finished update names the older mail only where it is still there", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const finish = (script) => sh(`${anUpdate}${script}
write_unit() { :; }; mail_port_squatters() { :; }; stalwart_run() { :; }; stalwart_check() { :; }; step_stalwart_start`, { args: email, dir, script: copy }).stdout;
  olderServer(dir);
  assert.match(finish("step_stalwart_files"), /^The mail server runs Stalwart [\d.]+\. The older version's data stays in \S+before-upgrade and its program in \S+previous until the next update/m);
  // Somebody needed the room while the update was cut off.
  writeFileSync(join(dir, "prefix/stalwart.upgrading"), "");
  rmSync(join(dir, "data.before-upgrade"), { recursive: true });
  assert.match(finish("step_stalwart_files"), /^The mail server runs Stalwart [\d.]+\.$/m);
  assert.equal(existsSync(join(dir, "prefix/stalwart.upgrading")), false);
}));

// The programs and the mail may be on two disks, such as /usr and /var. Each
// disk keeps its own order through a power cut, not that of the other: DISKS
// is a copy of both as the last sync of each left them.
const twoDisks = `disk() { case "$1" in "$PREFIX"*) echo prefix ;; *) echo mail-disk ;; esac; }
saved() { # saved DISK: what is on it for certain
  rm -rf "$CASE/disks/$1"; mkdir -p "$CASE/disks/$1"
  if [ "$1" = prefix ]; then command cp -a "$PREFIX/." "$CASE/disks/prefix"; else command cp -a "$STALWART_DATA"* "$CASE/disks/mail-disk"; fi
}
sync() { command true; saved "$(disk "\${*: -1}")"; }
steps=0
step_done() { steps=$((steps + 1)); [ "$steps" != "$CUT" ] || kill -KILL $$; }
mv() { command mv "$@" && step_done; }
rm() { command rm "$@"; case "$*" in *upgrading) step_done ;; esac; }
unshare() { printf "newer mail" > "$STALWART_DATA/mail"; saved mail-disk; step_done; echo refused; return 1; }
systemctl() { [ "$1" != start ] || { printf "+more" >> "$STALWART_DATA/mail"; saved mail-disk; step_done; }; }
`;

test("a power cut leaves no program with the other version's mail when the two are on different disks", () => inTemp((dir) => {
  const copy = copyIn(dir);
  const text = (name) => (existsSync(join(dir, name)) ? readFileSync(join(dir, name), "utf8") : null);
  const clean = () => {
    for (const name of readdirSync(dir).filter((entry) => entry.startsWith("data") || entry === "disks")) rmSync(join(dir, name), { recursive: true });
    for (const name of readdirSync(join(dir, "prefix"))) rmSync(join(dir, "prefix", name), { recursive: true });
    mkdirSync(join(dir, "data"));
    olderServer(dir);
  };
  let cut = true;
  for (let at = 1; cut; at++) {
    // One disk has all of it, and the other only what was synced.
    for (const late of ["prefix", "mail-disk"]) {
      clean();
      const run = sh(`${anUpdate}${twoDisks}saved prefix; saved mail-disk; step_stalwart_files; step_stalwart_setup`, { args: email, dir, script: copy, env: { CUT: String(at) } });
      cut = run.status === null;
      if (!cut) break;
      if (late === "prefix") {
        rmSync(join(dir, "prefix"), { recursive: true });
        spawnSync("cp", ["-a", join(dir, "disks/prefix"), join(dir, "prefix")]);
      } else {
        for (const name of readdirSync(dir).filter((entry) => entry.startsWith("data"))) rmSync(join(dir, name), { recursive: true });
        spawnSync("cp", ["-a", `${join(dir, "disks/mail-disk")}/.`, dir]);
      }
      const what = `step ${at}, ${late} is late: ${readdirSync(join(dir, "prefix"))}; ${readdirSync(dir).filter((name) => name.startsWith("data"))}`;
      // What the next boot starts, if there is a folder with mail.
      const mail = text("data/mail");
      if (mail !== null && text("prefix/stalwart") === "old program") assert.doesNotMatch(mail, /newer/, what);
      // The older mail and its program are both still there.
      const folders = readdirSync(dir).filter((name) => /^data(\.before-upgrade)?$/.test(name) && /^old mail/.test(text(`${name}/mail`) ?? ""));
      assert.ok(folders.length > 0, `the older mail, ${what}`);
      assert.ok(["prefix/stalwart", "prefix/stalwart.previous"].some((name) => text(name) === "old program"), `the older program, ${what}`);
      // The newer program does not get the only older mail to change.
      if (text("prefix/stalwart") === "new program" && /^old mail/.test(mail ?? "")) assert.equal(text("data.before-upgrade/mail"), "old mail", what);
      // And the installer knows where it was.
      if (mail === null) assert.ok(existsSync(join(dir, "prefix/stalwart.upgrading")), `the next run finishes it, ${what}`);
    }
  }
}));

test("the nightly helper keeps one finished copy before the next, and closes the folder when the disk is short", () => inTemp((dir) => {
  const data = join(dir, "data");
  const backups = join(dir, "backups");
  mkdirSync(data);
  const copyOf = (name, finished, hours) => {
    const folder = join(backups, name);
    mkdirSync(folder, { recursive: true });
    const chunk = join(folder, "chunk");
    writeFileSync(chunk, "x");
    if (finished) writeFileSync(join(folder, "manifest.json"), "{}");
    const when = Date.now() / 1000 - hours * 3600;
    utimesSync(chunk, when, when);
    utimesSync(folder, when, when);
  };
  copyOf("backup-20261223T030000Z", true, 48);
  copyOf("backup-20261224T030000Z", true, 24);
  copyOf("backup-20261224T150000Z", false, 12);
  copyOf("backup-20261225T020000Z", false, 1);
  mkdirSync(join(backups, "notes"));
  const run = (programs = {}) => {
    mkdirSync(join(dir, "bin"), { recursive: true });
    let text = readFileSync(backupsProgram, "utf8");
    for (const [name, body] of Object.entries(programs)) text = text.replace("set -euo pipefail\n", `set -euo pipefail\n${name}() { ${body}; }\n`);
    writeFileSync(join(dir, "bin/helper"), text);
    return cleanBash([join(dir, "bin/helper"), data, backups], { encoding: "utf8" });
  };
  const roomy = { df: "printf 'h\\nx 1 1 900000 1%% /\\n'" };
  const ok = run(roomy);
  assert.equal(ok.status, 0, ok.stderr);
  assert.deepEqual(readdirSync(backups).sort(), ["backup-20261224T030000Z", "backup-20261225T020000Z", "notes"], "the newest finished one, and one still being written");
  const short = run({ df: "printf 'h\\nx 1 1 7 1%% /\\n'" });
  assert.equal(short.status, 1);
  assert.match(short.stderr, /No copy of the mail is made tonight: \S+ has 7 MiB free/);
  assert.equal(statSync(backups).mode & 0o777, 0o500);
  assert.ok(existsSync(join(backups, "backup-20261224T030000Z/manifest.json")), "the finished copy stays");
  assert.equal(run(roomy).status, 0);
  assert.equal(statSync(backups).mode & 0o777, 0o700, "open again");
  const gone = run({ ...roomy, du: fileGone });
  assert.equal(gone.status, 0, "a file that went while du counted");
  assert.match(gone.stdout, /up to 1524 MiB needed/);
}));

test("the release holds both programs, and install.sh wants them", () => {
  const build = readFileSync(at("./install/build-release.sh"), "utf8");
  assert.match(build, /cp -- "\$HERE\/email\/stalwart-setup\.py" "\$HERE\/email\/stalwart-backups" "\$root\/email\/"/);
  assert.match(build, /find bin ui phpmyadmin email webmail (?:waf )?install\.sh LICENSE NOTICE LICENSING\.md LICENSES third-party -type f/);
  assert.match(source, /for name in [^;]*email\/stalwart-setup\.py email\/stalwart-backups [^;]*; do/);
  assert.match(sh("print_email_rollback").stdout, /^ 11\. Email: not installed \(it needs --email\)\.\n$/);
  const rollback = sh('parse_args "$@"; print_email_rollback', { args: email }).stdout;
  assert.match(rollback, /systemctl disable --now stalwart\.service sifruno-mail-backups\.timer/);
  // The mail stays, so the folder that says it is Sifruno's stays with it.
  const docs = readFileSync(at("../docs/installation.md"), "utf8");
  for (const text of [rollback, /\n7\. With `--email`[^]*?\n   ```\n/.exec(docs)[0]]) {
    assert.match(text, /rm -rf \/etc\/stalwart$/m);
    // Its API keys go: with the first, the broker waits for a mail server.
    assert.match(text, /rm -f \/etc\/sifruno\/mail\/api\.key \/etc\/sifruno\/mail\/settings\.key$/m);
    assert.doesNotMatch(text, /\brm\b[^\n]*(\/etc\/sifruno(\/mail)?\/?( |$)|\/var\/lib)/m);
  }
});
