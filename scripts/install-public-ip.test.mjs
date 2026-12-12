// install.sh's public address: --public-ip as parse_args takes it,
// find_public_ip, which reads the default route's IPv4 source address when
// --public-ip was not given, and the preflight check after it
// (preflight_public_ip). Each case runs bash on the installer's own
// functions (SIFRUNO_INSTALL_FUNCTIONS_ONLY=1, so main does not run by
// itself), under the installer's own set -euo pipefail, with a stand-in
// `ip` first on PATH: one that fails as on a server with no IPv4 default
// route, one that prints nothing, and one that gives a source address; or
// with no `ip` at all, on a PATH that holds only the few tools the
// functions use. Nothing is installed and no real route is read; it runs as
// any user.
//
// Websites are served over IPv4 only (OpenLiteSpeed's listeners are "*",
// internal/hostaccounts/web.go; the Compat tier's Apache listens on one IPv4
// address), so a server with no IPv4 address on its default route cannot
// serve a website, and an IPv6 --public-ip names an address no website is
// served on: the installer stops before it changes anything and says what
// to do. Behind NAT the address on the server is private, websites are
// still served, and the install goes on as before.
//
// An update from the panel (sifruno-update) runs the next release's
// install.sh, through get.sh, with the options install.sh recorded in
// /etc/sifruno/install-options, --public-ip among them. So a server
// installed earlier with an IPv6 --public-ip stops there too: the last
// cases run sifruno-update's own read_options on such a file and then the
// installer's real main, with the release check and every step replaced by
// a marker, to show it stops before any of them.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const installer = fileURLToPath(new URL("./install/install.sh", import.meta.url));
const source = readFileSync(installer, "utf8");
const updaterSource = readFileSync(fileURLToPath(new URL("./install/sifruno-update", import.meta.url)), "utf8");
const getSource = readFileSync(fileURLToPath(new URL("./install/get.sh", import.meta.url)), "utf8");

// The tools the sourced functions run besides `ip` (HERE and STAMP at the
// top of install.sh, find_public_ip's sed, usage's here-document), found on
// this machine's PATH once, so a case can run with a PATH that has no `ip`.
const where = (tool) => spawnSync("bash", ["-c", `command -v ${tool}`], { encoding: "utf8" }).stdout.trim();
const bash = where("bash");
const tools = Object.fromEntries(["dirname", "date", "sed", "cat"].map((tool) => [tool, where(tool)]));
for (const [tool, path] of Object.entries({ bash, ...tools })) assert.ok(path.startsWith("/"), `${tool} is on PATH`);

// A folder for one case: the stand-in `ip` (unless ip is null: no `ip` at
// all, and PATH is the folder's own tools only), the file of its calls, and
// PATH for the case.
function caseDir(ip) {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-public-ip-"));
  const calls = join(dir, "ip-calls");
  const bin = join(dir, "bin");
  mkdirSync(bin);
  let path = `${bin}:${process.env.PATH}`;
  if (ip === null) {
    for (const [tool, target] of Object.entries(tools)) symlinkSync(target, join(bin, tool));
    path = bin;
  } else {
    writeFileSync(join(bin, "ip"), `#!/bin/sh\nprintf '%s\\n' "$*" >> '${calls}'\n${ip}\n`);
    chmodSync(join(bin, "ip"), 0o755);
  }
  const read = (file) => existsSync(join(dir, file)) ? readFileSync(join(dir, file), "utf8") : "";
  return { dir, path, calls: () => read("ip-calls"), marks: () => read("marks"), remove: () => rmSync(dir, { recursive: true, force: true }) };
}

// What `ip -4 -o route get 1.1.1.1` prints on a server whose public address
// is on its own interface, and behind NAT.
const routeLine = (src) => `printf '%s\\n' '1.1.1.1 via 203.0.113.1 dev eth0 src ${src} uid 0 \\    cache '`;
const noRoute = "echo 'RTNETLINK answers: Network is unreachable' >&2; exit 2";

// run IP ARGS: the installer's functions with `ip` doing IP (null: no
// `ip`), parse_args given ARGS. Prints the variables after the lookup, the
// refusals after the check, and the end of the run's note about the
// address.
function run(ip, args = []) {
  const c = caseDir(ip);
  try {
    const script = [
      'source "$1"; shift',
      'parse_args "$@"',
      "find_public_ip",
      "printf 'PUBLIC_IP=%s\\nPUBLIC_IP_FROM=%s\\n' \"$PUBLIC_IP\" \"$PUBLIC_IP_FROM\"",
      "preflight_public_ip",
      "printf 'REFUSALS=%s\\n' \"$REFUSALS\"",
      "print_public_ip",
    ].join("\n");
    const result = spawnSync(bash, ["-c", script, "install-public-ip", installer, ...args], {
      encoding: "utf8",
      env: { ...process.env, PATH: c.path, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1" },
    });
    return { status: result.status, stdout: result.stdout, stderr: result.stderr, calls: c.calls() };
  } finally {
    c.remove();
  }
}

// The installer's real main, with what it would change replaced: the
// release check and every step_ function only write their name to a marks
// file, and preflight writes "preflight" and runs only its public address
// check (the others read the real server). What main itself does is
// unchanged: parse_args first, the lookup, the preflight's refusals stop a
// real run, then the release check and the steps. lead: bash run before
// the installer is sourced, with the case's folder in $CASE (the update's
// option reading); args: main's arguments, as bash words.
function runMain(ip, { lead = "", args = '"$@"', argv = [], env = {} } = {}) {
  const c = caseDir(ip);
  try {
    const script = [
      "set -euo pipefail",
      lead,
      'source "$INSTALLER"',
      "mark() { printf '%s\\n' \"$1\" >> \"$CASE/marks\"; }",
      "preflight() { mark preflight; preflight_public_ip; }",
      "verify_release() { mark verify_release; }",
      "print_units() { :; }; print_first_run() { :; }; print_rollback() { :; }",
      "log() { printf '== %s\\n' \"$*\"; }",
      "firewall_words() { printf 'http and https'; }",
      "while read -r _ _ f; do case \"$f\" in step_*) eval \"$f() { mark $f; }\" ;; esac; done < <(declare -F)",
      `main ${args}`,
    ].join("\n");
    const result = spawnSync(bash, ["-c", script, "install-main", ...argv], {
      encoding: "utf8",
      env: { ...process.env, ...env, PATH: c.path, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1", INSTALLER: installer, CASE: c.dir },
    });
    return { status: result.status, stdout: result.stdout, stderr: result.stderr, calls: c.calls(), marks: c.marks() };
  } finally {
    c.remove();
  }
}

// die's words, as install.sh prints them (to stderr, before it exits 1).
const died = (what, why, todo) => `\ninstall.sh: ${what}\n  Why: ${why}\n  What to do: ${todo}\n`;

const value = (out, name) => new RegExp(`^${name}=(.*)$`, "m").exec(out.stdout)?.[1];
const refusal = [
  "REFUSED: This server has no IPv4 address on its default route, and --public-ip was not given.",
  "  Why: Sifruno serves websites over IPv4 only, so it needs the public IPv4 address visitors reach this server at.",
  "  What to do: Run this again with --public-ip and that address, such as --public-ip 203.0.113.10. If the server has no IPv4 address at all, ask your provider for one first.",
].join("\n");

test("no IPv4 default route: the failed lookup is not fatal, and the check refuses with what, why and what to do", () => {
  const out = run(noRoute);
  assert.equal(out.status, 0, `the lookup ended the run: status ${out.status}, stderr ${JSON.stringify(out.stderr)}`);
  assert.equal(out.calls, "-4 -o route get 1.1.1.1\n");
  assert.equal(value(out, "PUBLIC_IP"), "");
  assert.equal(value(out, "PUBLIC_IP_FROM"), "no-ipv4");
  assert.equal(value(out, "REFUSALS"), "1");
  assert.equal(out.stderr, `${refusal}\n`, "the refusal, and nothing of ip's own");
  // A dry run reaches the end note: it names the refusal, not NAT.
  assert.match(out.stdout, /Public address: none\. This server has no IPv4 address on its default route, so a real run stops at the refused check above\./);
  assert.doesNotMatch(out.stdout, /behind NAT/);
});

test("the lookup prints no source address: the same refusal", () => {
  const out = run("exit 0");
  assert.equal(out.status, 0);
  assert.equal(value(out, "PUBLIC_IP"), "");
  assert.equal(value(out, "PUBLIC_IP_FROM"), "no-ipv4");
  assert.equal(value(out, "REFUSALS"), "1");
  assert.equal(out.stderr, `${refusal}\n`);
});

test("a public source address on the default route is the public address", () => {
  const out = run(routeLine("203.0.113.10"));
  assert.equal(out.status, 0, out.stderr);
  assert.equal(value(out, "PUBLIC_IP"), "203.0.113.10");
  assert.equal(value(out, "PUBLIC_IP_FROM"), "route");
  assert.equal(value(out, "REFUSALS"), "0");
  assert.equal(out.stderr, "");
  assert.match(out.stdout, /Public address: 203\.0\.113\.10 \(the default route's address\)/);
});

test("behind NAT (a private source address): no public address, no refusal, the install goes on and the end says what to do", () => {
  for (const src of ["10.0.0.5", "192.168.122.10", "172.16.4.2", "100.64.0.9"]) {
    const out = run(routeLine(src));
    assert.equal(out.status, 0, out.stderr);
    assert.equal(value(out, "PUBLIC_IP"), "", src);
    assert.equal(value(out, "PUBLIC_IP_FROM"), "", src);
    assert.equal(value(out, "REFUSALS"), "0", src);
    assert.equal(out.stderr, "", src);
    assert.match(out.stdout, /Public address: not set\. This server's own address is private \(behind NAT\?\)/, src);
  }
});

test("--public-ip given: the route is not read and nothing is refused", () => {
  const out = run(noRoute, ["--public-ip", "203.0.113.10"]);
  assert.equal(out.status, 0, out.stderr);
  assert.equal(out.calls, "", "ip was not run");
  assert.equal(value(out, "PUBLIC_IP"), "203.0.113.10");
  assert.equal(value(out, "PUBLIC_IP_FROM"), "option");
  assert.equal(value(out, "REFUSALS"), "0");
  assert.equal(out.stderr, "");
});

test("the check is part of the preflight, which runs before anything changes", () => {
  // main: the lookup, then the preflight, whose refusals stop a real run
  // ("Nothing was changed") before the release is checked or a step runs.
  assert.match(source, /\nmain\(\) \{\n  parse_args "\$@"\n  find_public_ip\n  preflight\n  if \[ "\$REFUSALS" -gt 0 \] && \[ "\$DRY_RUN" = no \]; then\n/, "main runs find_public_ip, then preflight, then stops on its refusals");
  assert.match(source, /\n  preflight_firewall\n  preflight_panel_host\n  preflight_public_ip\n\}\n/, "preflight ends with preflight_public_ip");
  // The lookup's failure is caught where it happens.
  assert.match(source, /src="\$\(ip -4 -o route get 1\.1\.1\.1 2>\/dev\/null \| sed -n '[^']+'\)" \|\| src=""/, "find_public_ip catches the failed lookup");
});

// ---- --public-ip as parse_args takes it -----------------------------------------

// Websites are served over IPv4 only, so an IPv6 --public-ip names an
// address no website is served on. The words also fit an update from the
// panel on a server installed with one (below): it is the command line, once,
// that records an IPv4 address in its place.
const ipv6Words = (address) => died(`--public-ip is an IPv6 address: ${address}`,
  "Sifruno serves websites over IPv4 only, so DNS records must point at this server's public IPv4 address. An update from the panel passes the --public-ip recorded at the last install, so on a server installed with an IPv6 address it stops here too, before it changes anything.",
  "Run the installer once from the command line, as root, with --public-ip and this server's public IPv4 address, such as --public-ip 203.0.113.10, and the other options you use (an update's command and options are in docs/installation.md, \"Update Sifruno\"). That run records the address, so updates from the panel use it from then on. If the server has no IPv4 address, ask your provider for one first.");
const emptyWords = died("--public-ip was given with no address.",
  "It is the public IPv4 address that DNS records and a moved website's cutover point at, and the installer records it for updates from the panel, which refuse an empty one.",
  "Run this again with --public-ip and this server's public IPv4 address, such as --public-ip 203.0.113.10, or leave --public-ip out to use the address of the default route.");
const notPublicWords = (address) => died(`--public-ip is not a public IPv4 address: ${address}`,
  "It becomes the panel's --dns-ip option: the address DNS records point at when a moved website is ready for cutover, so a loopback, private or unspecified address would send visitors nowhere.",
  "Give this server's public IPv4 address, such as --public-ip 203.0.113.10.");

test("an IPv6 --public-ip is refused while the options are read: what, why and what to do, and the route is not read", () => {
  for (const address of ["2001:db8::10", "2606:4700:4700::1111", "::ffff:203.0.113.10", "fd00::1"]) {
    const out = run(routeLine("203.0.113.10"), ["--public-ip", address]);
    assert.equal(out.status, 1, address);
    assert.equal(out.stdout, "", `${address}: nothing after parse_args ran`);
    assert.equal(out.stderr, ipv6Words(address), address);
    assert.equal(out.calls, "", `${address}: ip was not run`);
  }
  // No word invites an IPv6 address any more.
  assert.doesNotMatch(source, /or its public IPv6 address/);
});

test("an empty --public-ip is refused while the options are read, so no empty address is recorded", () => {
  for (const ip of [routeLine("203.0.113.10"), routeLine("10.0.0.5"), noRoute]) {
    const out = run(ip, ["--public-ip", ""]);
    assert.equal(out.status, 1);
    assert.equal(out.stdout, "");
    assert.equal(out.stderr, emptyWords);
    assert.equal(out.calls, "", "ip was not run");
  }
  // Before, it was taken: behind NAT the end said "Public address:  (from
  // --public-ip)", and install-options got "public_ip=", which
  // sifruno-update's read_options refuses (a value of 1 to 253 characters).
  assert.match(updaterSource, /\[\[ "\$value" =~ \^\[A-Za-z0-9\._\+@:,-\]\{1,253\}\$ \]\]/);
});

test("a --public-ip that is not a public IPv4 address is refused, in IPv4 words", () => {
  for (const address of ["10.0.0.5", "127.0.0.1", "0.0.0.0", "203.0.113", "example.com", " "]) {
    const out = run(noRoute, ["--public-ip", address]);
    assert.equal(out.status, 1, address);
    assert.equal(out.stderr, notPublicWords(address), address);
    assert.equal(out.calls, "", address);
  }
});

test("a public IPv4 --public-ip is taken as it is", () => {
  for (const ip of [noRoute, routeLine("10.0.0.5"), null]) {
    const out = run(ip, ["--public-ip", "198.51.100.7"]);
    assert.equal(out.status, 0, out.stderr);
    assert.equal(value(out, "PUBLIC_IP"), "198.51.100.7");
    assert.equal(value(out, "PUBLIC_IP_FROM"), "option");
    assert.equal(value(out, "REFUSALS"), "0");
    assert.equal(out.stderr, "");
    assert.match(out.stdout, /Public address: 198\.51\.100\.7 \(from --public-ip\)/);
  }
});

test("the usage says --public-ip is this server's public IPv4 address and an IPv6 one is refused", () => {
  const c = caseDir(null);
  try {
    const out = spawnSync(bash, ["-c", 'source "$1"; usage', "usage", installer], { encoding: "utf8", env: { ...process.env, PATH: c.path, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1" } });
    assert.equal(out.status, 0, out.stderr);
    const text = out.stdout.replace(/\s+/g, " ");
    assert.match(text, /--public-ip ADDR this server's public IPv4 address\. DNS records the panel writes point at it/);
    assert.match(text, /Websites are served over IPv4 only, so an IPv6 address is refused\./);
    assert.match(text, /Without it the installer uses the address of the default route when that address is public, leaves it unset behind NAT, and stops when the server has no IPv4 address on its default route\./);
    assert.doesNotMatch(text, /public IP address\b/);
  } finally {
    c.remove();
  }
});

// ---- No `ip` --------------------------------------------------------------------

// Without iproute's `ip` the lookup cannot run. Before, the failed pipeline
// read as "no IPv4 address on its default route", which is not the cause.
const noIpRefusal = [
  "REFUSED: The ip command is not installed, so the installer cannot read this server's address, and --public-ip was not given.",
  "  Why: Sifruno serves websites over IPv4 only, and without --public-ip the installer reads the public IPv4 address from the default route with ip, from the iproute package.",
  "  What to do: Install it with dnf install iproute, then run this again, or run this again with --public-ip and this server's public IPv4 address, such as --public-ip 203.0.113.10.",
].join("\n");

test("no ip command and no --public-ip: refused, naming the missing command and the package, not the route", () => {
  const out = run(null);
  assert.equal(out.status, 0, `the lookup ended the run: status ${out.status}, stderr ${JSON.stringify(out.stderr)}`);
  assert.equal(value(out, "PUBLIC_IP"), "");
  assert.equal(value(out, "PUBLIC_IP_FROM"), "no-ip");
  assert.equal(value(out, "REFUSALS"), "1");
  assert.equal(out.stderr, `${noIpRefusal}\n`);
  assert.doesNotMatch(out.stderr, /no IPv4 address on its default route/, "not the wrong cause");
  // A dry run reaches the end note: it names the missing command.
  assert.match(out.stdout, /Public address: not read\. The ip command is not installed, so a real run stops at the refused check above\./);
  assert.doesNotMatch(out.stdout, /behind NAT|no IPv4 address/);
  // The check comes first, so the lookup never runs a missing command.
  assert.match(source, /\n  if ! command -v ip >\/dev\/null 2>&1; then\n    PUBLIC_IP_FROM=no-ip\n    return 0\n  fi\n  src="\$\(ip -4 /);
});

// ---- main: where a run stops -------------------------------------------------

const steps = (out) => out.marks.split("\n").filter((line) => line.startsWith("step_"));

test("main: a public IPv4 --public-ip, or a public route, goes on to the release check and every step", () => {
  for (const [ip, args] of [[noRoute, ["--public-ip", "203.0.113.10"]], [routeLine("203.0.113.10"), []]]) {
    const out = runMain(ip, { argv: [...args, "--no-firewall"] });
    assert.equal(out.status, 0, out.stderr);
    assert.match(out.marks, /^preflight\nverify_release\nstep_repositories\n/);
    assert.ok(steps(out).includes("step_units") && steps(out).includes("step_start"), out.marks);
    assert.match(out.stdout, /Sifruno is installed/);
  }
});

test("main behind NAT: no refusal, every step runs, and the end says what to do", () => {
  const out = runMain(routeLine("10.0.0.5"), { argv: ["--no-firewall"] });
  assert.equal(out.status, 0, out.stderr);
  assert.equal(out.stderr, "");
  assert.match(out.marks, /^preflight\nverify_release\nstep_repositories\n/);
  assert.ok(steps(out).includes("step_start"), out.marks);
  assert.match(out.stdout, /Public address: not set\. This server's own address is private \(behind NAT\?\)/);
});

test("main: an IPv6 or empty --public-ip, or no ip command, stops before the release check and every step", () => {
  for (const [ip, argv, stderr, marks] of [
    [routeLine("203.0.113.10"), ["--public-ip", "2001:db8::10"], ipv6Words("2001:db8::10"), ""],
    [routeLine("203.0.113.10"), ["--public-ip", ""], emptyWords, ""],
    [null, [], `${noIpRefusal}\n\ninstall.sh: 1 check(s) refused this server. Nothing was changed.\n`, "preflight\n"],
  ]) {
    const out = runMain(ip, { argv });
    assert.equal(out.status, 1, JSON.stringify(argv));
    assert.equal(out.stderr, stderr, JSON.stringify(argv));
    assert.equal(out.marks, marks, `${JSON.stringify(argv)}: nothing past ${marks || "parse_args"} ran`);
    assert.equal(out.calls, "", "ip was not run");
  }
});

// ---- An update from the panel ---------------------------------------------------

// sifruno-update's own read_options, cut from the file, reads a scratch
// install-options ($CASE/install-options, written from OPTIONS_TEXT) into
// INSTALL_OPTIONS, which it passes to get.sh after "--"; get.sh passes them
// to the release's install.sh unchanged (both held below).
const readOptions = /\nread_options\(\) \{\n[^]*?\n\}\n/.exec(updaterSource)?.[0];
assert.ok(readOptions, "sifruno-update has read_options");
function runUpdate(ip, options) {
  const lead = [
    'printf \'%s\' "$OPTIONS_TEXT" > "$CASE/install-options"',
    'OPTIONS="$CASE/install-options"',
    "INSTALL_OPTIONS=()",
    readOptions,
    "read_options",
    "printf 'update passes:'; printf ' %s' \"${INSTALL_OPTIONS[@]}\"; echo",
    // install.sh has a readonly INSTALL_OPTIONS of its own (the file's path).
    'UPDATE_ARGS=("${INSTALL_OPTIONS[@]}"); unset INSTALL_OPTIONS',
  ].join("\n");
  return runMain(ip, { lead, args: '"${UPDATE_ARGS[@]}"', env: { OPTIONS_TEXT: options } });
}

test("an update from the panel passes the recorded options to install.sh unchanged", () => {
  assert.match(updaterSource, /\n  read_options\n  \/usr\/bin\/bash "\$GET" --version "\$TAG" -- \$\{INSTALL_OPTIONS\[@\]\+"\$\{INSTALL_OPTIONS\[@\]\}"\}\n\}/);
  assert.match(updaterSource, /\n  exec >"\$LOG" 2>&1\n/, "what install.sh prints goes to update.log, whose last lines the panel shows");
  assert.match(getSource, /\(cd "\$1" && umask 022 && bash \.\/install\.sh \$\{PASS\[@\]\+"\$\{PASS\[@\]\}"\}\) \|\| rc=\$\?/);
  // main reads the options before anything else.
  assert.match(source, /\nmain\(\) \{\n  parse_args "\$@"\n/);
});

test("an update on a server installed with an IPv6 --public-ip stops before it changes anything, and says to record the IPv4 address once", () => {
  const out = runUpdate(routeLine("203.0.113.10"), "# Written by Sifruno's install.sh\npanel_host=panel.example.com\npublic_ip=2001:db8::10\nfirewall=no\n");
  assert.equal(out.status, 1);
  assert.equal(out.stdout, "update passes: --panel-host panel.example.com --public-ip 2001:db8::10 --no-firewall\n");
  assert.equal(out.stderr, ipv6Words("2001:db8::10"));
  assert.match(out.stderr, /Run the installer once from the command line, as root, with --public-ip and this server's public IPv4 address/);
  assert.equal(out.marks, "", "no preflight, no release check, no step");
  assert.equal(out.calls, "", "ip was not run");
});

test("an update on a server installed with an IPv4 --public-ip goes on as before", () => {
  const out = runUpdate(noRoute, "public_ip=203.0.113.10\nfirewall=no\n");
  assert.equal(out.status, 0, out.stderr);
  assert.equal(out.stderr, "");
  assert.match(out.marks, /^preflight\nverify_release\nstep_repositories\n/);
  assert.ok(steps(out).includes("step_units"), out.marks);
  assert.match(out.stdout, /Public address: 203\.0\.113\.10 \(from --public-ip\)/);
});
