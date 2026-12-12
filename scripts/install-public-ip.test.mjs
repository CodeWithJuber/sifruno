// install.sh's public address: find_public_ip, which reads the default
// route's IPv4 source address when --public-ip was not given, and the
// preflight check after it (preflight_public_ip). Each case runs bash on the
// installer's own functions (SIFRUNO_INSTALL_FUNCTIONS_ONLY=1, so main does
// not run), under the installer's own set -euo pipefail, with a stand-in
// `ip` first on PATH: one that fails as on a server with no IPv4 default
// route, one that prints nothing, and one that gives a source address.
// Nothing is installed and no real route is read.
//
// Websites are served over IPv4 only (OpenLiteSpeed's listeners are "*",
// internal/hostaccounts/web.go; the Compat tier's Apache listens on one IPv4
// address), so a server with no IPv4 address on its default route cannot
// serve a website: the installer stops before it changes anything and says
// what to do. Behind NAT the address on the server is private, websites are
// still served, and the install goes on as before.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const installer = fileURLToPath(new URL("./install/install.sh", import.meta.url));
const source = readFileSync(installer, "utf8");

// What `ip -4 -o route get 1.1.1.1` prints on a server whose public address
// is on its own interface, and behind NAT.
const routeLine = (src) => `printf '%s\\n' '1.1.1.1 via 203.0.113.1 dev eth0 src ${src} uid 0 \\    cache '`;
const noRoute = "echo 'RTNETLINK answers: Network is unreachable' >&2; exit 2";

// run IP ARGS: the installer's functions with `ip` doing IP, parse_args
// given ARGS. Prints the variables after the lookup, the refusals after the
// check, and the end of the run's note about the address.
function run(ip, args = []) {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-public-ip-"));
  try {
    const calls = join(dir, "ip-calls");
    writeFileSync(join(dir, "ip"), `#!/bin/sh\nprintf '%s\\n' "$*" >> '${calls}'\n${ip}\n`);
    chmodSync(join(dir, "ip"), 0o755);
    const script = [
      'source "$1"; shift',
      'parse_args "$@"',
      "find_public_ip",
      "printf 'PUBLIC_IP=%s\\nPUBLIC_IP_FROM=%s\\n' \"$PUBLIC_IP\" \"$PUBLIC_IP_FROM\"",
      "preflight_public_ip",
      "printf 'REFUSALS=%s\\n' \"$REFUSALS\"",
      "print_public_ip",
    ].join("\n");
    const result = spawnSync("bash", ["-c", script, "install-public-ip", installer, ...args], {
      encoding: "utf8",
      env: { ...process.env, PATH: `${dir}:${process.env.PATH}`, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1" },
    });
    return { status: result.status, stdout: result.stdout, stderr: result.stderr, calls: existsSync(calls) ? readFileSync(calls, "utf8") : "" };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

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
