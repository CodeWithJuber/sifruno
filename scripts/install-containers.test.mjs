// install.sh's --containers: Podman for a website's app in a container. Each
// case runs bash on the installer's own functions
// (SIFRUNO_INSTALL_FUNCTIONS_ONLY=1, so main does not run by itself).
// Nothing is installed; it runs as any user. A server installed without the
// option gets no Podman, and an update from the panel keeps what was chosen.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const installer = fileURLToPath(new URL("./install/install.sh", import.meta.url));
const updaterSource = readFileSync(fileURLToPath(new URL("./install/sifruno-update", import.meta.url)), "utf8");
const readOptions = /\nread_options\(\) \{\n[^]*?\n\}\n/.exec(updaterSource)?.[0];
assert.ok(readOptions, "sifruno-update has read_options");

function sh(script, ...args) {
  const result = spawnSync("bash", ["-c", `source "$INSTALLER"\n${script}`, "install-containers", ...args], {
    encoding: "utf8",
    env: { ...process.env, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1", INSTALLER: installer },
  });
  return { status: result.status, stdout: result.stdout, stderr: result.stderr };
}

// step_packages with stand-ins: rpm knows no package, dnf prints what it is asked for.
const packages = `rpm() { [ "$2" != openlitespeed ] || [ $# = 2 ] || return 0; return 1; }
dnf() { echo "dnf $*"; }; changed() { :; }
parse_args "$@"; set +e; step_packages`;

test("Podman comes with --containers only", () => {
  const without = sh(packages).stdout;
  assert.match(without, /dnf -y -q install openlitespeed /);
  assert.doesNotMatch(without, /podman/);
  assert.match(sh(packages, "--containers").stdout, /dnf -y -q install openlitespeed .*\bpodman\b/);
});

test("the broker offers apps in containers only with --containers", () => {
  const unit = 'broker_panel_names() { :; }; parse_args "$@"; broker_unit 990 lswrkr | grep ^ExecStart=';
  assert.doesNotMatch(sh(unit).stdout, /--containers/);
  assert.match(sh(unit, "--containers").stdout, /^ExecStart=.*hostbroker .* --web-user lswrkr --containers\n$/);
});

test("an update from the panel keeps the option", () => {
  assert.doesNotMatch(sh('parse_args "$@"; install_options_text').stdout, /containers/);
  const written = sh('parse_args "$@"; install_options_text', "--containers").stdout;
  assert.match(written, /\ncontainers=yes\n$/);
  const dir = mkdtempSync(join(tmpdir(), "sifruno-containers-"));
  try {
    const read = (text) => {
      writeFileSync(join(dir, "install-options"), text);
      return spawnSync("bash", ["-c", `OPTIONS=${dir}/install-options\nINSTALL_OPTIONS=()\n${readOptions}\nread_options\nprintf '%s\\n' "\${INSTALL_OPTIONS[@]}"`], { encoding: "utf8" });
    };
    assert.equal(read(written).stdout, "--containers\n");
    const other = read("containers=no\n");
    assert.equal(other.status, 1);
    assert.match(other.stdout, /only containers=yes is written/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("a kernel without user namespaces is refused before anything changes", () => {
  const check = (value, ...args) => sh(`cat() { echo ${value}; }; refuse() { echo "REFUSED $1"; }; parse_args "$@"; preflight_containers`, ...args).stdout;
  assert.match(check(0, "--containers"), /^REFUSED .*user\.max_user_namespaces is 0/);
  assert.match(check(15000, "--containers"), /on, with Podman/);
  assert.match(check(0), /off \(they need --containers\)/);
});

test("the plan and the way back say what --containers does", () => {
  assert.match(sh("usage").stdout, /--containers .*\n.*website/);
  assert.match(sh('parse_args "$@"; print_containers_rollback', "--containers").stdout, /Back to PHP/);
});
