// install.sh's --waf: the web application firewall's module, rule set and
// base file. Each case runs bash on the installer's own functions
// (SIFRUNO_INSTALL_FUNCTIONS_ONLY=1, so main does not run by itself), with
// stand-ins for what would change this machine or reach the network. A
// server installed without the option gets none of it, and an update from
// the panel keeps what was chosen.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { cleanBash } from "./clean-bash.mjs";

const installer = fileURLToPath(new URL("./install/install.sh", import.meta.url));
const source = readFileSync(installer, "utf8");
const base = readFileSync(fileURLToPath(new URL("./install/waf/sifruno-waf.conf", import.meta.url)), "utf8");
const updaterSource = readFileSync(fileURLToPath(new URL("./install/sifruno-update", import.meta.url)), "utf8");
const readOptions = /\nread_options\(\) \{\n[^]*?\n\}\n/.exec(updaterSource)?.[0];
assert.ok(readOptions, "sifruno-update has read_options");
const pin = (name) => new RegExp(`^readonly ${name}=(\\S+)$`, "m").exec(source)?.[1];

function sh(script, ...args) {
  const result = cleanBash(["-c", `source "$INSTALLER"\n${script}`, "install-waf", ...args], {
    encoding: "utf8",
    env: { SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1", INSTALLER: installer },
  });
  return { status: result.status, stdout: result.stdout, stderr: result.stderr };
}

test("the module comes with --waf only", () => {
  const packages = `rpm() { [ "$2" != openlitespeed ] || [ $# = 2 ] || return 0; return 1; }
dnf() { echo "dnf $*"; }; changed() { :; }
parse_args "$@"; set +e; step_packages`;
  assert.doesNotMatch(sh(packages).stdout, /ols-modsecurity/);
  assert.match(sh(packages, "--waf").stdout, /dnf -y -q install openlitespeed .*\bols-modsecurity\b/);
});

test("the broker offers the firewall only with --waf, and an update keeps it", () => {
  const unit = 'broker_panel_names() { :; }; parse_args "$@"; broker_unit 990 lswrkr | grep ^ExecStart=';
  assert.doesNotMatch(sh(unit).stdout, /--waf/);
  assert.match(sh(unit, "--waf").stdout, /^ExecStart=.*hostbroker .* --web-user lswrkr --waf\n$/);
  assert.doesNotMatch(sh('parse_args "$@"; install_options_text').stdout, /waf/);
  const written = sh('parse_args "$@"; install_options_text', "--waf").stdout;
  assert.match(written, /\nwaf=yes\n$/);
  const dir = mkdtempSync(join(tmpdir(), "sifruno-waf-"));
  try {
    const read = (text) => {
      writeFileSync(join(dir, "install-options"), text);
      return cleanBash(["-c", `OPTIONS=${dir}/install-options\nINSTALL_OPTIONS=()\n${readOptions}\nread_options\nprintf '%s\\n' "\${INSTALL_OPTIONS[@]}"`], { encoding: "utf8" });
    };
    assert.equal(read(written).stdout, "--waf\n");
    const other = read("waf=no\n");
    assert.equal(other.status, 1);
    assert.match(other.stdout, /only waf=yes is written/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the base file names the folders of the pinned versions", () => {
  const crs = pin("WAF_CRS_VERSION"), wp = pin("WAF_WP_VERSION");
  assert.match(crs, /^\d+\.\d+\.\d+$/);
  assert.match(pin("WAF_CRS_SHA256"), /^[0-9a-f]{64}$/);
  assert.match(pin("WAF_WP_SHA256"), /^[0-9a-f]{64}$/);
  const includes = [...base.matchAll(/^Include (\S+)$/gm)].map((m) => m[1]);
  assert.deepEqual(includes, [
    `/etc/sifruno/waf/coreruleset-${crs}/crs-setup.conf`,
    `/etc/sifruno/waf/wordpress-rule-exclusions-plugin-${wp}/plugins/wordpress-rule-exclusions-config.conf`,
    `/etc/sifruno/waf/wordpress-rule-exclusions-plugin-${wp}/plugins/wordpress-rule-exclusions-before.conf`,
    `/etc/sifruno/waf/coreruleset-${crs}/rules/*.conf`,
  ]);
  // The downloads come from the rule set's own project on GitHub only.
  const urls = [...source.matchAll(/"(https:\/\/[^"]*coreruleset[^"]*)"/g)].map((m) => m[1]);
  assert.ok(urls.length === 2 && urls.every((u) => u.startsWith("https://github.com/coreruleset/")), urls.join(" "));
});

// step_waf in a scratch tree: the fixed paths move under it, curl hands out
// archives made here, and nothing reaches the network or this machine's /etc.
function scratch(t, { crsSum, tamper } = {}) {
  const root = mkdtempSync(join(tmpdir(), "sifruno-waf-step-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const make = (top, files) => {
    const dir = join(root, "src", top);
    for (const [name, text] of Object.entries(files)) { mkdirSync(join(dir, name, ".."), { recursive: true }); writeFileSync(join(dir, name), text); }
    const archive = join(root, `${top}.tar.gz`);
    execFileSync("tar", ["-czf", archive, "-C", join(root, "src"), top]);
    return { archive, sum: createHash("sha256").update(readFileSync(archive)).digest("hex") };
  };
  const crsVersion = pin("WAF_CRS_VERSION"), wpVersion = pin("WAF_WP_VERSION");
  const crs = make(tamper ? "something-else" : `coreruleset-${crsVersion}`, { "crs-setup.conf.example": "# setup\n", "rules/REQUEST-942-APPLICATION-ATTACK-SQLI.conf": "# rules\n" });
  const wp = make(`wordpress-rule-exclusions-plugin-${wpVersion}`, { "plugins/wordpress-rule-exclusions-config.conf": "# config\n", "plugins/wordpress-rule-exclusions-before.conf": "# before\n" });
  mkdirSync(join(root, "lsws/modules"), { recursive: true });
  writeFileSync(join(root, "lsws/modules/mod_security.so"), "module");
  const moved = source
    .replace(/^readonly WAF_MODULE=.*$/m, `readonly WAF_MODULE=${root}/lsws/modules/mod_security.so`)
    .replace(/^readonly WAF_DIR=.*$/m, `readonly WAF_DIR=${root}/etc/waf`)
    .replace(/^readonly WAF_LOG_DIR=.*$/m, `readonly WAF_LOG_DIR=${root}/log/sifruno-waf`)
    .replace(/^readonly WAF_LOGROTATE=.*$/m, `readonly WAF_LOGROTATE=${root}/logrotate.d/sifruno-waf`)
    .replace(/^readonly WAF_CRS_SHA256=.*$/m, `readonly WAF_CRS_SHA256=${crsSum ?? crs.sum}`)
    .replace(/^readonly WAF_WP_SHA256=.*$/m, `readonly WAF_WP_SHA256=${wp.sum}`)
    .replace(/^HERE=.*$/m, `HERE=${fileURLToPath(new URL("./install", import.meta.url))}`);
  writeFileSync(join(root, "install.sh"), moved);
  mkdirSync(join(root, "logrotate.d"));
  mkdirSync(join(root, "etc"));
  const me = `${process.getuid()}:${process.getgid()}`;
  const run = () => cleanBash(["-c", `source "${root}/install.sh"
curl() { local out; while [ $# -gt 0 ]; do case "$1" in -o) out="$2"; shift 2 ;; *) url="$1"; shift ;; esac; done
  case "$url" in *coreruleset/coreruleset/*) cp "${crs.archive}" "$out" ;; *wordpress-rule-exclusions-plugin/*) cp "${wp.archive}" "$out" ;; *) return 22 ;; esac; echo "curl $url" >&2; }
install() { command install "\${@/#-o/-o}" 2>/dev/null || command install $(printf '%s\\n' "$@" | grep -v -e '^-o$' -e '^-g$' -e '^root$'); }
stat() { command stat "$@" | sed "s/^[^ ]*:[^ ]* /root:root /"; }
restorecon() { :; }
id() { echo 0; }
step_waf; printf 'CHANGES\\n'; printf '%s\\n' "\${CHANGES[@]}"`], { encoding: "utf8", env: { SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1", ME: me } });
  return { root, run };
}

test("step_waf puts the pinned rule set, its WordPress exclusions and the base file in place, once", (t) => {
  const { root, run } = scratch(t);
  const first = run();
  assert.equal(first.status, 0, first.stderr + first.stdout);
  const crs = join(root, "etc/waf", `coreruleset-${pin("WAF_CRS_VERSION")}`), wp = join(root, "etc/waf", `wordpress-rule-exclusions-plugin-${pin("WAF_WP_VERSION")}`);
  assert.equal(readFileSync(join(crs, "crs-setup.conf"), "utf8"), "# setup\n");
  assert.ok(existsSync(join(crs, "rules/REQUEST-942-APPLICATION-ATTACK-SQLI.conf")));
  assert.ok(existsSync(join(wp, "plugins/wordpress-rule-exclusions-before.conf")));
  assert.equal(readFileSync(join(root, "etc/waf/sifruno-waf.conf"), "utf8"), base);
  assert.equal(statSync(join(crs, "rules/REQUEST-942-APPLICATION-ATTACK-SQLI.conf")).mode & 0o777, 0o644);
  assert.equal(statSync(join(root, "log/sifruno-waf")).mode & 0o777, 0o700);
  assert.match(readFileSync(join(root, "logrotate.d/sifruno-waf"), "utf8"), /\/log\/sifruno-waf\/audit\.log \{[\s\S]*copytruncate/);
  assert.match(first.stdout, /Core Rule Set .* installed[\s\S]*WordPress exclusions .* installed[\s\S]*base file .* written/);
  assert.equal((first.stderr.match(/^curl /gm) ?? []).length, 2);
  // A second run downloads nothing and changes nothing.
  const again = run();
  assert.equal(again.status, 0, again.stderr);
  assert.doesNotMatch(again.stderr, /^curl /m);
  assert.match(again.stdout, /CHANGES\n\n?$/);
});

test("a download that does not match its pin, or holds another folder, is refused and installs nothing", (t) => {
  const wrong = scratch(t, { crsSum: "0".repeat(64) });
  const out = wrong.run();
  assert.notEqual(out.status, 0);
  assert.match(out.stderr + out.stdout, /does not match its pinned sha256/);
  assert.ok(!existsSync(join(wrong.root, "etc/waf", `coreruleset-${pin("WAF_CRS_VERSION")}`)));
  const other = scratch(t, { tamper: true });
  const odd = other.run();
  assert.notEqual(odd.status, 0);
  assert.match(odd.stderr + odd.stdout, /does not hold the folder the installer expects/);
});

test("the release carries the base file, and install.sh wants it", () => {
  const build = readFileSync(fileURLToPath(new URL("./install/build-release.sh", import.meta.url)), "utf8");
  assert.match(build, /cp -- "\$HERE\/waf\/sifruno-waf\.conf" "\$root\/waf\/"/);
  assert.match(build, /find bin ui phpmyadmin email webmail waf install\.sh /);
  assert.match(source, /for name in [^;]* waf\/sifruno-waf\.conf [^;]*; do/);
});

test("the plan and the way back say what --waf does", () => {
  assert.match(sh("usage").stdout, /--waf .*\n.*ModSecurity[\s\S]*stays off until an admin turns it on/);
  assert.match(sh('parse_args "$@"; preflight_waf').stdout, /not installed \(it needs --waf\)/);
  assert.match(sh('parse_args "$@"; preflight_waf', "--waf").stdout, /off until an admin turns it on/);
  assert.match(sh('parse_args "$@"; print_waf_rollback', "--waf").stdout, /turn it off on the panel's Security page[\s\S]*dnf remove ols-modsecurity/);
});
