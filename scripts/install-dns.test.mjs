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
  for (const line of ["launch=lmdb", "api=yes", "webserver-address=127.0.0.1", "webserver-port=18053", "webserver-allow-from=127.0.0.1,::1", "version-string=anonymous"]) {
    assert.ok(lines.includes(line), `${line} in ${out.stdout}`);
  }
  assert.ok(!lines.some((line) => /^(local-port|webserver-address=0|api-key=.*[^=]\$$)/.test(line)));
});

test("preflight refuses --dns when another program holds port 53, and lets a PowerDNS an earlier run installed keep it", () => {
  const resolved = 'printf \'%s\\n\' \'udp UNCONN 0 0 127.0.0.53%lo:53 0.0.0.0:* users:(("systemd-resolve",pid=600,fd=13))\'';
  const refused = sh('parse_args "$@"; preflight_dns; echo "REFUSALS=$REFUSALS"', { args: ["--dns"], ss: resolved });
  assert.match(refused.stdout, /^REFUSALS=1$/m);
  assert.match(refused.stderr, /^REFUSED: Another program listens on port 53: udp 127\.0\.0\.53%lo:53 users:\(\("systemd-resolve".*\.$/m);
  assert.match(refused.stderr, /DNSStubListener=no/);
  const pdns = 'printf \'%s\\n\' \'udp UNCONN 0 0 0.0.0.0:53 0.0.0.0:* users:(("pdns_server",pid=700,fd=5))\'';
  const ok = sh('parse_args "$@"; preflight_dns; echo "REFUSALS=$REFUSALS"', { args: ["--dns"], ss: pdns });
  assert.equal(ok.stdout, "ok: port 53 is free for PowerDNS\nREFUSALS=0\n");
  const off = sh('parse_args "$@"; preflight_dns; echo "REFUSALS=$REFUSALS"', { ss: resolved });
  assert.equal(off.stdout, "DNS hosting: not installed (it needs --dns)\nREFUSALS=0\n");
});

test("the plan has PowerDNS's steps only with --dns", () => {
  assert.match(source, /\n  if \[ "\$DNS" = yes \]; then\n    step "Make PowerDNS's API key once: [^\n]+" step_pdns_key\n    step "Write \$PDNS_CONF [^\n]+" step_pdns\n  fi\n/);
});

test("install-options records --dns as dns=yes, and an update from the panel passes it on and refuses any other value", () => {
  assert.match(source, /\n    \[ "\$DNS" = no \] \|\| echo "dns=yes"\n/);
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
