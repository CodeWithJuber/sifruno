// install.sh's --dns: PowerDNS for the DNS zones this server hosts. Each
// case runs bash on the installer's own functions
// (SIFRUNO_INSTALL_FUNCTIONS_ONLY=1, so main does not run by itself), with
// a stand-in `ss` where port 53 matters. Nothing is installed; it runs as
// any user. DNS is opt-in: an update from the panel runs the next
// release's install.sh with the options this server was installed with, so
// a server installed without --dns must stay without PowerDNS.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const installer = fileURLToPath(new URL("./install/install.sh", import.meta.url));
const source = readFileSync(installer, "utf8");
const updaterSource = readFileSync(fileURLToPath(new URL("./install/sifruno-update", import.meta.url)), "utf8");
const readOptions = /\nread_options\(\) \{\n[^]*?\n\}\n/.exec(updaterSource)?.[0];
assert.ok(readOptions, "sifruno-update has read_options");

// sh SCRIPT [ARGS] with the installer sourced first; ss: what a stand-in
// `ss` prints (null: the real PATH only).
function sh(script, { args = [], ss = null } = {}) {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-dns-"));
  try {
    let path = process.env.PATH;
    if (ss !== null) {
      const bin = join(dir, "bin");
      mkdirSync(bin);
      writeFileSync(join(bin, "ss"), `#!/bin/sh\n${ss}\n`);
      chmodSync(join(bin, "ss"), 0o755);
      path = `${bin}:${path}`;
    }
    const result = spawnSync("bash", ["-c", `source "$INSTALLER"\n${script}`, "install-dns", ...args], {
      encoding: "utf8",
      env: { ...process.env, PATH: path, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1", INSTALLER: installer, CASE: dir },
    });
    return { status: result.status, stdout: result.stdout, stderr: result.stderr };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test("DNS is off unless --dns is given, and --dns opens the dns service in firewalld", () => {
  const off = sh('parse_args "$@"; echo "DNS=$DNS"; firewall_wanted; firewall_words; echo');
  assert.equal(off.stdout, "DNS=no\nservice http\nservice https\nhttp and https\n");
  const on = sh('parse_args "$@"; echo "DNS=$DNS"; firewall_wanted; firewall_words; echo', { args: ["--dns"] });
  assert.equal(on.stdout, "DNS=yes\nservice http\nservice https\nservice dns\nhttp, https and dns\n");
});

test("the API key's hash goes into PowerDNS's config as it is, $ signs and all, with the API on loopback", () => {
  const hash = "$scrypt$ln=10,p=1,r=8$Guf3TPnJlP6qO1M0rc4cqw==$OabcXYZ+/=";
  const out = sh('pdns_conf "$1"', { args: [hash] });
  assert.equal(out.status, 0, out.stderr);
  const lines = out.stdout.split("\n");
  assert.ok(lines.includes(`api-key=${hash}`), out.stdout);
  for (const line of ["launch=lmdb", "api=yes", "webserver-address=127.0.0.1", "webserver-port=18053", "webserver-allow-from=127.0.0.1,::1", "disable-axfr=yes", "version-string=anonymous"]) {
    assert.ok(lines.includes(line), `${line} in ${out.stdout}`);
  }
  assert.ok(!lines.some((line) => /^(local-port|webserver-address=0|api-key=.*[^=]\$$)/.test(line)));
  // Its statistics pages ask for no key, and every website's processes share loopback.
  assert.ok(!lines.some((line) => /^webserver=/.test(line)), out.stdout);
});

test("preflight refuses --dns when another program holds port 53, and lets a PowerDNS an earlier run installed keep it", () => {
  const resolved = 'printf \'%s\\n\' \'udp UNCONN 0 0 127.0.0.53%lo:53 0.0.0.0:* users:(("systemd-resolve",pid=600,fd=13))\'';
  const refused = sh('parse_args "$@"; preflight_dns; echo "REFUSALS=$REFUSALS"', { args: ["--dns"], ss: `case "$*" in *":53"*) ${resolved} ;; esac` });
  assert.match(refused.stdout, /^REFUSALS=1$/m);
  assert.match(refused.stderr, /^REFUSED: Another program listens on port 53: udp 127\.0\.0\.53%lo:53 users:\(\("systemd-resolve".*\.$/m);
  assert.match(refused.stderr, /DNSStubListener=no/);
  const pdns = 'printf \'%s\\n\' \'udp UNCONN 0 0 0.0.0.0:53 0.0.0.0:* users:(("pdns_server",pid=700,fd=5)) uid:998 ino:40 sk:1 cgroup:/ <->\'';
  const ok = sh('id() { [ "$*" = "-u pdns" ] && echo 998; }; parse_args "$@"; preflight_dns; echo "REFUSALS=$REFUSALS"', { args: ["--dns"], ss: `case "$*" in *":53"*) ${pdns} ;; esac` });
  assert.equal(ok.stdout, "ok: port 53 is free for PowerDNS\nREFUSALS=0\n");
  const off = sh('parse_args "$@"; preflight_dns; echo "REFUSALS=$REFUSALS"', { ss: resolved });
  assert.equal(off.stdout, "DNS hosting: not installed (it needs --dns)\nREFUSALS=0\n");
});

test("the plan has PowerDNS's steps only with --dns", () => {
  assert.match(source, /\n  if \[ "\$DNS" = yes \]; then\n    step "Make PowerDNS's API key once: [^\n]+" step_pdns_key\n    step "Write \$PDNS_CONF [^\n]+" step_pdns\n  fi\n/);
});

test("install-options records --dns as dns=yes, and an update from the panel passes it on and refuses any other value", () => {
  assert.match(sh('parse_args "$@"; install_options_text', { args: ["--dns"] }).stdout, /\ndns=yes\n$/);
  assert.doesNotMatch(sh("parse_args; install_options_text").stdout, /dns/);
  // sifruno-update's read_options alone: install.sh has a readonly
  // INSTALL_OPTIONS of its own (the file's path).
  const read = (text) => {
    const dir = mkdtempSync(join(tmpdir(), "sifruno-dns-options-"));
    try {
      return spawnSync("bash", ["-c", [
        'printf \'%s\' "$1" > "$CASE/install-options"',
        'OPTIONS="$CASE/install-options"',
        "INSTALL_OPTIONS=()",
        readOptions,
        "read_options",
        "printf '%s\\n' \"${INSTALL_OPTIONS[*]}\"",
      ].join("\n"), "read-options", text], { encoding: "utf8", env: { ...process.env, CASE: dir } });
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  };
  const yes = read("# Written by Sifruno's install.sh\nfirewall=no\ndns=yes\n");
  assert.equal(yes.status, 0, yes.stdout);
  assert.equal(yes.stdout, "--no-firewall --dns\n");
  const no = read("dns=no\n");
  assert.equal(no.status, 1);
  assert.match(no.stdout, /only dns=yes is written/);
});

// --dns-ns1 and --dns-ns2 name the name servers of the zones --dns hosts.
// The panel takes them as its own --dns-ns1 and --dns-ns2 (without them it
// names ns1.hostlelo.com and ns2.hostlelo.com), install-options keeps them,
// and an update from the panel passes them on.
test("--dns-ns1 and --dns-ns2 are taken only both, with --dns, as two lowercase host names", () => {
  const take = (...args) => sh('parse_args "$@"; echo "[$DNS_NS1] [$DNS_NS2]"', { args });
  const ok = take("--dns", "--dns-ns1", "ns1.example.com", "--dns-ns2", "ns2.example.com");
  assert.equal(ok.status, 0, ok.stderr);
  assert.equal(ok.stdout, "[ns1.example.com] [ns2.example.com]\n");
  assert.equal(take("--dns").stdout, "[] []\n");
  for (const [args, words] of [
    [["--dns-ns1", "a.example.com", "--dns-ns2", "b.example.com"], "without --dns"],
    [["--dns", "--dns-ns1", "a.example.com"], "Only one of --dns-ns1 and --dns-ns2"],
    [["--dns", "--dns-ns2", "b.example.com"], "Only one of --dns-ns1 and --dns-ns2"],
    [["--dns", "--dns-ns1", "NS1.example.com", "--dns-ns2", "b.example.com"], "not a name server host name"],
    [["--dns", "--dns-ns1", "ns1.example.com.", "--dns-ns2", "b.example.com"], "not a name server host name"],
    [["--dns", "--dns-ns1", "ns1", "--dns-ns2", "b.example.com"], "not a name server host name"],
    [["--dns", "--dns-ns1", "a.1", "--dns-ns2", "b.example.com"], "not a name server host name"],
    [["--dns", "--dns-ns1", "-a.example.com", "--dns-ns2", "b.example.com"], "not a name server host name"],
    [["--dns", "--dns-ns1", "a_b.example.com", "--dns-ns2", "b.example.com"], "not a name server host name"],
    [["--dns", "--dns-ns1", "a.example.com --listen 0.0.0.0:80", "--dns-ns2", "b.example.com"], "not a name server host name"],
    [["--dns", "--dns-ns1", "a.example.com", "--dns-ns2", "a.example.com"], "the same name"],
    [["--dns", "--dns-ns1", "", "--dns-ns2", ""], "--dns-ns1 was given with no name"],
    [["--dns-ns2", ""], "--dns-ns2 was given with no name"],
  ]) {
    const out = take(...args);
    assert.equal(out.status, 1, `${args.join(" ")}: ${out.stdout}`);
    assert.match(out.stderr, new RegExp(words), args.join(" "));
  }
});

test("the panel's unit names the name servers only when they were given", () => {
  const unit = (...args) => sh('parse_args "$@"; panel_unit 990 | grep "^ExecStart="', { args }).stdout;
  assert.match(unit("--dns", "--dns-ns1", "ns1.example.com", "--dns-ns2", "ns2.example.com"), / --dns-ns1 ns1\.example\.com --dns-ns2 ns2\.example\.com\n$/);
  assert.doesNotMatch(unit("--dns"), /--dns-ns/);
});

test("install-options keeps the name servers, and an update from the panel passes them on", () => {
  // The text install.sh writes, read back as sifruno-update reads it.
  const written = sh('parse_args "$@"; install_options_text', { args: ["--dns", "--dns-ns1", "ns1.example.com", "--dns-ns2", "ns2.example.com"] });
  assert.equal(written.status, 0, written.stderr);
  assert.match(written.stdout, /\ndns=yes\ndns_ns1=ns1\.example\.com\ndns_ns2=ns2\.example\.com\n$/);
  const dir = mkdtempSync(join(tmpdir(), "sifruno-dns-ns-"));
  try {
    const out = spawnSync("bash", ["-c", [
      'printf \'%s\' "$1" > "$CASE/install-options"',
      'OPTIONS="$CASE/install-options"',
      "INSTALL_OPTIONS=()",
      readOptions,
      "read_options",
      "printf '%s\\n' \"${INSTALL_OPTIONS[*]}\"",
    ].join("\n"), "read-options", written.stdout], { encoding: "utf8", env: { ...process.env, CASE: dir } });
    assert.equal(out.status, 0, out.stdout);
    assert.equal(out.stdout, "--dns --dns-ns1 ns1.example.com --dns-ns2 ns2.example.com\n");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// A stand-in `ss` that answers for port 53 and for the API port 18053.
const ssBy = (port53, port18053) => `case "$*" in *":53"*) ${port53} ;; *":18053"*) ${port18053} ;; esac`;
// What ss -Hltne prints: the socket owner's uid; the pdns user is 998 here.
const squatter = 'printf \'%s\\n\' \'LISTEN 0 5 127.0.0.1:18053 0.0.0.0:* uid:1000 ino:41 sk:3 cgroup:/ <->\'';
const pdnsApi = 'printf \'%s\\n\' \'LISTEN 0 10 127.0.0.1:18053 0.0.0.0:* uid:998 ino:42 sk:2 cgroup:/ <->\'';
const pdnsUser = 'id() { [ "$*" = "-u pdns" ] && echo 998; }; ';

test("preflight refuses --dns when another program already listens on PowerDNS's API port", () => {
  const out = sh('parse_args "$@"; preflight_dns; echo "REFUSALS=$REFUSALS"', { args: ["--dns"], ss: ssBy(":", squatter) });
  assert.match(out.stdout, /^REFUSALS=1$/m);
  assert.match(out.stderr, /^REFUSED: Another program listens on PowerDNS's API port 18053: 127\.0\.0\.1:18053 uid:1000\.$/m);
});

test("the API key is sent only while pdns_server alone listens on the API port", () => {
  // curl stands in as a marker: it must not run unless pdns_server owns the port.
  const probe = pdnsUser + 'curl() { echo CURL-RAN; cat >/dev/null; }; if pdns_api_answers 2>/dev/null; then echo ANSWERED; else echo "rc=$?"; fi';
  const none = sh(probe, { ss: ssBy(":", ":") });
  assert.equal(none.stdout, "rc=1\n", "nobody listens yet: no key sent");
  const squat = sh(pdnsUser + 'curl() { echo CURL-RAN; }; pdns_api_answers', { ss: ssBy(":", `${squatter}; ${pdnsApi}`) });
  assert.equal(squat.status, 1);
  assert.equal(squat.stdout, "", "a second listener beside pdns_server: no key sent");
  assert.match(squat.stderr, /so the key was not sent/);
  const own = sh(probe, { ss: ssBy(":", pdnsApi) });
  assert.equal(own.stdout, "CURL-RAN\nANSWERED\n");
});

// semanage as a stand-in that keeps its local ports in a file, as
// `semanage port -l -C` prints them, and records what it was asked.
const semanage = [
  "semanage() {",
  '  printf "%s\\n" "$*" >> "$CASE/semanage-args"',
  '  case "$2" in',
  '    -l) [ ! -f "$CASE/ports" ] || { printf "SELinux Port Type              Proto    Port Number\\n\\n"; cat "$CASE/ports"; } ;;',
  '    -a) [ -z "${REFUSE:-}" ] || { echo "ValueError: Port tcp/18053 already defined" >&2; return 1; }; printf "%s              tcp      %s\\n" "$4" "$7" > "$CASE/ports" ;;',
  "  esac",
  "}; ",
].join("\n");
const labelled = 'echo "restart=$PDNS_RESTART changes=${#CHANGES[@]}"; ';

test("under SELinux the API's port gets the type PowerDNS may listen on, once, and a running PowerDNS restarts for it", () => {
  const out = sh(`${semanage}selinuxenabled() { :; }; label_pdns_port; ${labelled}PDNS_RESTART=no; label_pdns_port; ${labelled}grep -c -- "-a -t" "$CASE/semanage-args"; cat "$CASE/ports"`);
  assert.equal(out.status, 0, out.stderr);
  assert.match(out.stdout, /^restart=yes changes=1$[^]*^restart=no changes=1$/m);
  assert.match(out.stdout, /^1\ntransproxy_port_t +tcp +18053$/m, "added once, and only once");
  // A line that only holds the digits, or the other protocol, is not this port.
  const other = sh(`${semanage}selinuxenabled() { :; }; printf 'transproxy_port_t tcp 1805, 118053\\ntransproxy_port_t udp 18053\\n' > "$CASE/ports"; label_pdns_port; ${labelled}`);
  assert.match(other.stdout, /^restart=yes changes=1$/m);
});

test("without SELinux no port is labelled, and a refused label stops the installer with what to do", () => {
  const off = sh(`${semanage}selinuxenabled() { return 1; }; label_pdns_port; ${labelled}ls "$CASE"`);
  assert.equal(off.stdout, "restart=no changes=0\n");
  const refused = sh(`${semanage}REFUSE=1; selinuxenabled() { :; }; label_pdns_port; echo GOES-ON`);
  assert.equal(refused.status, 1);
  assert.doesNotMatch(refused.stdout, /GOES-ON/);
  assert.match(refused.stderr, /SELinux did not take TCP port 18053/);
  assert.match(refused.stderr, /semanage port -d -p tcp 18053/);
});

// step_pdns_key on a copy of the installer whose key paths are in the
// case's folder, with stand-ins: `pdnsutil` hashes what it reads on stdin
// and records its arguments, `setsid -w` runs it, and `install` leaves out
// the owner, which only root may set.
test("the API key and its hash are made once, as a matching pair, and the key is never a command argument", () => {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-dns-key-"));
  try {
    const bin = join(dir, "bin");
    mkdirSync(bin);
    writeFileSync(join(bin, "pdnsutil"), `#!/bin/sh\nprintf '%s\\n' "$*" >> '${dir}/pdnsutil-args'\nread -r k\nprintf '$scrypt$ln=10,p=1,r=8$%s\\n' "$(printf '%s' "$k" | od -An -tx1 | tr -d ' \\n')"\n`);
    writeFileSync(join(bin, "setsid"), `#!/bin/sh\nprintf '%s\\n' "$*" >> '${dir}/setsid-args'\n[ "$1" = -w ] && shift\nexec "$@"\n`);
    chmodSync(join(bin, "pdnsutil"), 0o755);
    chmodSync(join(bin, "setsid"), 0o755);
    const copy = join(dir, "install.sh");
    writeFileSync(copy, source
      .replace("readonly PDNS_KEY=/etc/sifruno/pdns-api.key", `readonly PDNS_KEY='${dir}/pdns-api.key'`)
      .replace("readonly PDNS_KEY_HASH=/etc/sifruno/pdns-api.hash", `readonly PDNS_KEY_HASH='${dir}/pdns-api.hash'`));
    const once = [
      'source "$1"',
      "relabel() { :; }",
      'install() { while [ "$1" = -o ] || [ "$1" = -g ]; do shift 2; done; command install "$@"; }',
      'step_pdns_key; echo "changes=${#CHANGES[@]}"',
    ].join("\n");
    const run = () => spawnSync("bash", ["-c", once, "pdns-key", copy], {
      encoding: "utf8",
      env: { ...process.env, PATH: `${bin}:${process.env.PATH}`, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1" },
    });
    const first = run();
    assert.equal(first.status, 0, first.stderr);
    assert.match(first.stdout, /changes=1\n$/);
    const key = readFileSync(join(dir, "pdns-api.key"), "utf8").trim();
    const hash = readFileSync(join(dir, "pdns-api.hash"), "utf8").trim();
    assert.match(key, /^[A-Za-z0-9]{40}$/);
    assert.equal(hash, `$scrypt$ln=10,p=1,r=8$${Buffer.from(key).toString("hex")}`, "the hash is of the saved key");
    assert.equal(readFileSync(join(dir, "pdnsutil-args"), "utf8"), "hash-password\n", "pdnsutil got the key on stdin, not as an argument");
    assert.equal(readFileSync(join(dir, "setsid-args"), "utf8"), "-w pdnsutil hash-password\n", "pdnsutil runs without a terminal");
    const second = run();
    assert.equal(second.status, 0, second.stderr);
    assert.match(second.stdout, /changes=0\n$/);
    assert.equal(readFileSync(join(dir, "pdns-api.key"), "utf8").trim(), key, "a second run keeps the key");
    assert.equal(readFileSync(join(dir, "pdnsutil-args"), "utf8"), "hash-password\n", "and does not hash again");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
