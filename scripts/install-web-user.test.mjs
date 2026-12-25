// install.sh's --web-user for the broker: the user OpenLiteSpeed's workers
// run as, the only one that gets read access to the websites' files.
// OpenLiteSpeed 1.9.6 (2026-12-11) runs its workers as a separate account,
// `workerUser lswrkr`, in the config a new install gets, and keeps `user
// nobody` for the rest; an updated server keeps its config without the
// line. Granting `user` there made every website answer 403. Each case runs
// bash on the installer's own functions (SIFRUNO_INSTALL_FUNCTIONS_ONLY=1,
// so main does not run by itself) in a copy whose OpenLiteSpeed folder is
// the case's own. Nothing is installed; it runs as any user.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const source = readFileSync(fileURLToPath(new URL("./install/install.sh", import.meta.url)), "utf8");

function sh(config, script) {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-web-user-"));
  try {
    const copy = join(dir, "install.sh");
    const placed = source.replace("readonly LSWS=/usr/local/lsws\n", `readonly LSWS=${dir}/lsws\n`);
    assert.notEqual(placed, source, "the installer names OpenLiteSpeed's folder once, at its top");
    writeFileSync(copy, placed);
    mkdirSync(join(dir, "lsws", "conf"), { recursive: true });
    if (config !== null) writeFileSync(join(dir, "lsws", "conf", "httpd_config.conf"), config);
    const result = spawnSync("bash", ["-c", `source "$1"\n${script}`, "web-user", copy], {
      encoding: "utf8",
      env: { ...process.env, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1" },
    });
    return { status: result.status, stdout: result.stdout, stderr: result.stderr };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

// The start of the config each release writes on a new install
// (dist/conf/httpd_config.conf.in), as far as users go, with a vhost's own
// `user` after it.
const vhost = "virtualhost a {\n  user  siteuser\n  group  siteuser\n}\n";
const before196 = `#\n# PLAIN TEXT CONFIGURATION FILE\n#\nserverName\nuser                             nobody\ngroup                            nobody\npriority                         0\n${vhost}`;
const from196 = `workerVault         0\n# Workers run as workerUser, a dedicated account the installer creates.\nworkerUser          lswrkr\n\n${before196}`;

const users = 'echo "$(ols_worker) $(ols_user)"';

test("the broker is given the user the workers run as", () => {
  assert.equal(sh(from196, users).stdout, "lswrkr nobody\n");
  assert.equal(sh(before196, users).stdout, "nobody nobody\n", "a config from before 1.9.6");
  // The package comments the line out where the account is missing.
  assert.equal(sh(from196.replace("workerUser ", "#workerUser "), users).stdout, "nobody nobody\n", "the line commented out");
  assert.equal(sh(from196.replace("lswrkr", ""), users).stdout, "nobody nobody\n", "the line without a name");
  assert.equal(sh(null, users).stdout, "nobody nobody\n", "no config yet");
});

test("the broker's unit names that user, and a name that is no user stops the install", () => {
  const write = [
    'id() { [ "$1" = -u ] && { echo 990; return; }; [ "$1" != missing ]; }',
    'write_unit() { printf "%s\\n" "$2"; }',
    "panel_unit() { :; }",
    "write_install_options() { :; }",
    "UNITS_WRITTEN=no",
    "step_units",
  ].join("\n");
  const unit = sh(from196, write);
  assert.equal(unit.status, 0, unit.stderr);
  assert.match(unit.stdout, /^ExecStart=.*\/hostbroker .* --web-user lswrkr$/m);
  const gone = sh(from196.replace("lswrkr", "missing"), write);
  assert.notEqual(gone.status, 0);
  assert.doesNotMatch(gone.stdout, /ExecStart/);
  assert.match(gone.stderr, /workers run as 'missing'/);
  assert.match(gone.stderr, /'workerUser' and 'user' lines/);
});
