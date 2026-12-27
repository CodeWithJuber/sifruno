// install.sh's --dns-second and nameserver.sh, which makes the second name
// server. Each case runs bash on the script's own functions; nothing is
// installed and it runs as any user.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const path = (name) => fileURLToPath(new URL(`./install/${name}`, import.meta.url));
const installer = path("install.sh");
const nameserver = path("nameserver.sh");
const source = readFileSync(installer, "utf8");
const second = readFileSync(nameserver, "utf8");
const readOptions = /\nread_options\(\) \{\n[^]*?\n\}\n/.exec(readFileSync(path("sifruno-update"), "utf8"))[0];

function sh(script, args = [], file = installer) {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-dns-second-"));
  try {
    return spawnSync("bash", ["-c", `source "$SCRIPT"\n${script}`, "dns-second", ...args], {
      encoding: "utf8",
      env: { ...process.env, SCRIPT: file, CASE: dir, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1", SIFRUNO_NAMESERVER_FUNCTIONS_ONLY: "1" },
    });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}
const ns = (script, args = []) => sh(script, args, nameserver);
const full = ["--dns", "--dns-ns1", "ns1.example.com", "--dns-ns2", "ns2.example.com", "--dns-second", "198.51.100.20"];

test("--dns-second needs --dns, both names and another server's public IPv4 address", () => {
  const take = (args) => sh('parse_args "$@"; echo "[$DNS_SECOND]"', args);
  assert.equal(take(full).stdout, "[198.51.100.20]\n");
  for (const [args, words] of [
    [["--dns-second", "198.51.100.20"], "needs --dns"],
    [["--dns", "--dns-second", "198.51.100.20"], "needs --dns"],
    [[...full.slice(0, -1), ""], "given with no address"],
    [[...full.slice(0, -1), "10.0.0.2"], "not a public IPv4"],
    [[...full.slice(0, -1), "2001:db8::1"], "not a public IPv4"],
    [[...full.slice(0, -1), "ns2.example.com"], "not a public IPv4"],
    [[...full, "--panel-host", "ns2.example.com"], "also this server's name"],
  ]) {
    const out = take(args);
    assert.equal(out.status, 1, `${args.join(" ")}: ${out.stdout}`);
    assert.match(out.stderr, new RegExp(words), args.join(" "));
  }
  const own = sh('parse_args "$@"; PUBLIC_IP=198.51.100.20; ss() { :; }; timedatectl() { echo yes; }; preflight_dns; echo "REFUSALS=$REFUSALS"', full);
  assert.match(own.stdout, /^REFUSALS=1$/m);
});

test("without --dns-second PowerDNS's config, the units and install-options are as they were", () => {
  const without = full.slice(0, -2);
  const conf = sh('parse_args "$@"; pdns_conf HASH', without).stdout;
  assert.equal(conf.split("\n").filter((line) => !line.startsWith("#")).join("\n"),
    "setuid=pdns\nsetgid=pdns\nlaunch=lmdb\nlmdb-filename=/var/lib/pdns/pdns.lmdb\napi=yes\nwebserver-address=127.0.0.1\nwebserver-port=18053\nwebserver-allow-from=127.0.0.1,::1\ndisable-axfr=yes\nversion-string=anonymous\napi-key=HASH\n");
  const text = sh('parse_args "$@"; panel_unit 990; broker_unit 990 nobody; install_options_text', without).stdout;
  assert.doesNotMatch(text, /dns.second|DNS_SECOND/);
});

test("with --dns-second a zone is given only for the key, to nobody by address", () => {
  const lines = sh('parse_args "$@"; pdns_conf HASH', full).stdout.split("\n");
  for (const line of ["primary=yes", "also-notify=198.51.100.20", "only-notify=", "allow-axfr-ips=", "disable-axfr=no", "xfr-cycle-interval=10", "webserver-address=127.0.0.1"]) {
    assert.ok(lines.includes(line), `${line} in ${lines.join("\n")}`);
  }
  assert.ok(!lines.includes("disable-axfr=yes"));
});

test("the units and install-options carry the second server, and an update passes it on", () => {
  assert.match(sh('parse_args "$@"; panel_unit 990 | grep "^ExecStart="', full).stdout, / --dns-ns2 ns2\.example\.com --dns-second 198\.51\.100\.20/);
  assert.match(sh('parse_args "$@"; broker_unit 990 nobody | grep "^ExecStart="', full).stdout, / --dns-second 198\.51\.100\.20 --dns-second-name ns2\.example\.com/);
  const written = sh('parse_args "$@"; install_options_text', full).stdout;
  assert.match(written, /\ndns_second=198\.51\.100\.20\n/);
  const read = sh(['printf \'%s\' "$1" > "$CASE/o"', 'OPTIONS="$CASE/o"', "OPTS=()", readOptions.replaceAll("INSTALL_OPTIONS", "OPTS"), "read_options", "echo \"${OPTS[*]}\""].join("\n").replace(/^/, "set +u\n"), [written], nameserver);
  assert.equal(read.stdout, "--dns --dns-ns1 ns1.example.com --dns-ns2 ns2.example.com --dns-second 198.51.100.20\n", read.stderr);
});

test("the transfer key is never a command argument of a program", () => {
  const step = /\nstep_dns_second\(\) \{\n[^]*?\n\}\n/.exec(source)[0];
  // printf is bash's own, so its arguments show in no process list.
  for (const line of step.split("\n").filter((l) => l.includes("$key"))) {
    assert.match(line.trim(), /^(printf |key=|if \[ "\$status" = 200 \] && grep -qF -f <\(printf )/, line);
  }
});

test("nameserver.sh installs what install.sh does, from the same repository, and names the same key", () => {
  for (const name of ["PDNS_REPO", "PDNS_GPG_KEY", "PDNS_PACKAGES", "PDNS_CONF"]) {
    const of = (text) => new RegExp(`^readonly ${name}=(.*)$`, "m").exec(text)[1];
    assert.equal(of(second), of(source), name);
  }
  const repo = (text) => /<<'REPO'\n(\[powerdns-auth-51\]\n[^]*?)\nREPO\n/.exec(text)[1];
  assert.equal(repo(second), repo(source));
  // The broker's names (internal/hostaccounts/dns_second.go), here without
  // their final dots.
  const broker = readFileSync(fileURLToPath(new URL("../internal/hostaccounts/dns_second.go", import.meta.url)), "utf8");
  const key = /dnsTransferKey\s*= "([^"]+)\."/.exec(broker)[1];
  const catalog = /dnsCatalogZone\s*= "([^"]+)\."/.exec(broker)[1];
  assert.match(second, new RegExp(`^readonly KEY_NAME=${key}$`, "m"));
  assert.match(second, new RegExp(`^readonly CATALOG=${catalog.replaceAll(".", "\\.")}$`, "m"));
  assert.match(source, new RegExp(`^readonly DNS_TRANSFER_KEY_NAME=${key}$`, "m"));
});

test("the second server's PowerDNS has no API, gives no zone away and takes word of changes from the first only", () => {
  const lines = ns("pdns_conf 203.0.113.10").stdout.split("\n");
  for (const line of ["secondary=yes", "allow-notify-from=203.0.113.10", "disable-axfr=yes", "allow-axfr-ips="]) {
    assert.ok(lines.includes(line), line);
  }
  assert.ok(!lines.some((line) => /^(api|webserver)/.test(line)), lines.join("\n"));
});

test("a second name server that only PowerDNS's config names is kept, and one taken away stays away", () => {
  const recall = (options, conf) => sh('DNS=yes; DNS_NS2=ns2.example.com; printf "%b" "$1" > "$CASE/options"; printf "%b" "$2" > "$CASE/conf"; recall_dns_second "$CASE/options" "$CASE/conf" >/dev/null; echo "[$DNS_SECOND]"', [options, conf]).stdout;
  const sending = "primary=yes\\nalso-notify=198.51.100.20\\n";
  // After going back to a release without the option.
  assert.equal(recall("dns=yes\\ndns_ns2=ns2.example.com\\n", sending), "[198.51.100.20]\n");
  // The last run had the option, and this one takes it away.
  assert.equal(recall("dns_second=198.51.100.20\\n", sending), "[]\n");
  assert.equal(recall("dns=yes\\n", "disable-axfr=yes\\n"), "[]\n");
});

test("nameserver.sh takes the key from a file or stdin only, in its form", () => {
  const good = `${"A".repeat(43)}=`;
  assert.equal(ns('KEY_FILE=-; printf "%s\\n" "$1" | read_key', [good]).stdout, `${good}\n`);
  assert.equal(ns('printf "%s\\n" "$1" > "$CASE/k"; KEY_FILE="$CASE/k"; read_key', [good]).stdout, `${good}\n`);
  for (const bad of ["", "short=", `${good} --x`, `${"A".repeat(44)}`]) {
    const out = ns('KEY_FILE=-; printf "%s\\n" "$1" | read_key', [bad]);
    assert.equal(out.status, 1, bad);
    assert.match(out.stderr, /not in its form/);
  }
  assert.equal(ns('parse_args --primary 203.0.113.10 --key "$1"', [good]).status, 2);
});

test("nameserver.sh needs the first server's IPv4 address, and the key service is valid bash", () => {
  assert.equal(ns("parse_args --primary 203.0.113.10; echo ok").stdout, "ok\n");
  for (const bad of ["example.com", "203.0.113", "203.0.113.256", "203.0.113.10;x", "2001:db8::1"]) {
    assert.equal(ns('parse_args --primary "$1"', [bad]).status, 1, bad);
  }
  assert.equal(ns("parse_args").status, 2);
  const check = ns("keys_script | bash -n && echo ok");
  assert.equal(check.stdout, "ok\n", check.stderr);
});

test("nameserver.sh --dry-run changes nothing and stops before any step", () => {
  const out = ns('preflight() { :; }; install_packages() { echo CHANGED; }; put() { echo CHANGED; }; main --primary 203.0.113.10 --dry-run');
  assert.equal(out.status, 0, out.stderr);
  assert.match(out.stdout, /Plan \(dry run/);
  assert.doesNotMatch(out.stdout, /CHANGED/);
});
