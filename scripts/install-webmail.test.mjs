// Webmail (Roundcube) as install.sh puts it on a server that has email. As
// in install-email.test.mjs, each case runs bash on the installer's own
// functions, with its paths in a temporary folder and stand-ins for the
// programs that need root or a server. A tiny archive stands in for
// Roundcube's, so nothing is downloaded. Webmail's PHP has its own tests in
// install-webmail-php.test.mjs.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const at = (path) => fileURLToPath(new URL(path, import.meta.url));
const own = at("./install/webmail");
const source = readFileSync(at("./install/install.sh"), "utf8");
const docs = readFileSync(at("../docs/installation.md"), "utf8");
const write = (file, text, mode = 0o644) => {
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, text);
  chmodSync(file, mode);
};

const dirs = [];
process.on("exit", () => dirs.forEach((dir) => rmSync(dir, { recursive: true, force: true })));
function temp() {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-webmail-"));
  dirs.push(dir);
  return dir;
}

// The installer with its functions only; text: a changed copy of it.
function sh(script, { args = [], dir = temp(), text = source } = {}) {
  write(join(dir, "install.sh"), text);
  const { status, stdout, stderr } = spawnSync("bash", ["-c", `source "$CASE/install.sh"\n${script}`, "install-webmail", ...args], {
    encoding: "utf8", env: { ...process.env, SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1", CASE: dir },
  });
  return { status, stdout, stderr };
}
const email = ["--panel-host", "panel.example.com,203.0.113.10", "--acme-email", "me@acme.io", "--email", "--mail-host", "mail.example.com"];
const panelsName = ["--panel-host", "panel.example.com,mail.example.com", "--email", "--mail-host", "mail.example.com"];

test("webmail comes with email, unless the mail server's name is also the panel's", () => {
  const show = 'parse_args "$@"; if webmail_on; then echo on; else echo off; fi; panel_unit 990 | grep "^ExecStart="; broker_unit 991 lswrkr | grep "^ExecStart="';
  const on = sh(show, { args: email }).stdout.split("\n");
  assert.equal(on[0], "on");
  assert.match(on[1], / --mail-host mail\.example\.com --webmail$/);
  assert.match(on[2], / --panel-host \S*mail\.example\.com --webmail-host mail\.example\.com$/);
  for (const args of [[], ["--panel-host", "panel.example.com"], panelsName, ["--panel-host", "MAIL.example.com", ...email.slice(4)]]) {
    const off = sh(show, { args }).stdout;
    assert.match(off, /^off\n/, args.join(" "));
    assert.doesNotMatch(off, /webmail/);
  }
  assert.equal(sh("parse_args --email --mail-host mail.example.com; webmail_on && echo on").stdout, "on\n", "a panel without a name of its own");
});

test("when it is off the run says what, why and what to do, and goes on", () => {
  const out = sh('parse_args "$@"; preflight_webmail; print_webmail_rollback', { args: panelsName });
  assert.equal(out.status, 0, out.stderr);
  assert.equal(out.stderr, "", "it is no warning");
  assert.match(out.stdout, /^Webmail: not installed, because the mail server's name mail\.example\.com is also the panel's .* give the mail server a name of its own, such as --mail-host mail\.example\.com\.$/m);
  assert.match(out.stdout, /^ 12\. Webmail: not installed/m);
});

test("the step runs after the mail server's and the ACME folder's and before the broker, only when webmail is on", () => {
  assert.equal((source.match(/^ +step "[^\n]*" step_webmail$/gm) ?? []).length, 1);
  // Webmail's vhost serves the ACME folder, and OpenLiteSpeed's config test
  // refuses a path that is not there: on a new server it must come first.
  const order = ["step_stalwart_start", "step_acme", "step_webmail", "step_units", "step_start"].map((name) => source.search(new RegExp(`^ +step "[^\\n]*" ${name}$`, "m")));
  assert.ok(order.every((place, i) => place > 0 && (i === 0 || place > order[i - 1])), order.join(" "));
  assert.match(source, /\n  if webmail_on; then\n    step "[^\n]*" step_webmail\n/);
});

test("the release's webmail folder is exactly the list install.sh checks and copies", () => {
  const files = readdirSync(own, { recursive: true, withFileTypes: true }).filter((f) => f.isFile()).map((f) => join(f.parentPath, f.name).slice(own.length + 1));
  assert.deepEqual(sh('printf "%s\\n" "${WEBMAIL_OWN_FILES[@]}"').stdout.trim().split("\n").sort(), files.sort());
  assert.match(source, /"\$\{WEBMAIL_OWN_FILES\[@\]\/#\/webmail\/\}"; do\n +\[ -f "\$HERE\/\$name" \] \|\| die/);
  const build = readFileSync(at("./install/build-release.sh"), "utf8");
  assert.match(build, /cp -R -- "\$HERE\/webmail\/\." "\$root\/webmail\/"/);
  assert.match(build, /find "\$root\/ui"[^\n]* "\$root\/webmail" [^\n]*chmod 0644/);
  for (const name of ["WEBMAIL_TARBALL_SHA256", "WEBMAIL_TREE_SHA256"]) assert.match(source, new RegExp(`^readonly ${name}=[0-9a-f]{64}$`, "m"));
});

test("a version is newer by its numbers, not by its letters", () => {
  const newer = (a, b) => sh('if version_newer "$1" "$2"; then echo yes; else echo no; fi', { args: [a, b] }).stdout.trim();
  for (const [a, b, answer] of [["1.7.8", "1.7.7", "yes"], ["1.10.0", "1.7.7", "yes"], ["1.7.7", "1.7.7", "no"], ["1.7.7", "1.10.0", "no"], ["", "1.7.7", "no"]]) assert.equal(newer(a, b), answer, `${a} ${b}`);
});

// ---- files and database: a server in a folder

const sums = (dir, script) => spawnSync("bash", ["-c", script], { cwd: dir, encoding: "utf8" }).stdout.trim();

// A folder with the installer, a small "Roundcube 1.7.7" to download, and a
// php that keeps its database's schema in a file. fail: its upgrade fails.
function server() {
  const dir = temp();
  const tree = join(dir, "roundcubemail-1.7.7");
  const put = (name, text) => write(join(tree, name), text);
  put("program/include/iniset.php", "<?php\ndefine('RCMAIL_VERSION', '1.7.7');\n");
  put("public_html/index.php", "<?php\n");
  put("public_html/static.php", "<?php\n");
  put("SQL/sqlite.initial.sql", "\n");
  put("SQL/sqlite/2022100100.sql", "\n");
  put("SQL/sqlite/2025092300.sql", "\n");
  put("config/defaults.inc.php", "<?php\n");
  for (const name of ["archive", "filesystem_attachments", "jqueryui", "markasjunk", "zipdownload"]) put(`plugins/${name}/${name}.php`, "<?php\n");
  const kept = sums(tree, "find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum | cut -d' ' -f1");
  put("installer/index.php", "<?php\n");
  put("public_html/installer.php", "<?php\n");
  put("plugins/password/password.php", "<?php\n");
  sums(dir, "tar -czf roundcube.tar.gz roundcubemail-1.7.7");
  cpSync(own, join(dir, "webmail"), { recursive: true });
  write(join(dir, "php"), `#!/bin/bash
# php FILE COMMAND, for sifruno/database.php: the schema is all there is.
db="${dir}/state/db/roundcube.db"
[ "$1" != -m ] || { printf '%s\\n' Core ctype dom fileinfo filter iconv intl json mbstring openssl PDO pdo_sqlite session; exit; }
echo "$2 $([ -e "${dir}/etc/paused" ] && echo paused) $(dirname "$(dirname "$1")" | sed 's,.*/,,')" >> "${dir}/php.log"
case "$2" in
  make) [ -e "$db" ] || { echo 2025092300 > "$db"; echo "database made"; } ;;
  schema) cat "$db" ;;
  upgrade)
    [ "$(cat "$db")" = 2025092300 ] && exit
    [ ! -e "${dir}/fail" ] || { echo "webmail: the change failed" >&2; exit 1; }
    echo "database changed from schema $(cat "$db") to 2025092300; the old one is kept"; echo 2025092300 > "$db" ;;
esac
`, 0o755);
  let text = source.replace(/^HERE=.*$/m, `HERE='${dir}'`);
  const set = {
    PREFIX: `${dir}/prefix`, WEBMAIL_STATE: `${dir}/state`, WEBMAIL_ETC: `${dir}/etc`, WEBMAIL_PHP: `${dir}/php`,
    WEBMAIL_TARBALL_SHA256: sums(dir, "sha256sum roundcube.tar.gz | cut -d' ' -f1"), WEBMAIL_TREE_SHA256: kept,
  };
  for (const [name, value] of Object.entries(set)) {
    const line = new RegExp(`^readonly ${name}=.*$`, "m");
    assert.match(text, line);
    text = text.replace(line, `readonly ${name}='${value}'`);
  }
  // Root owns the files on a server; here it is whoever runs the test.
  text = text.replaceAll("! -user root", `! -user ${process.getuid()}`);
  mkdirSync(join(dir, "prefix"));
  for (const folder of ["db", "tmp", "logs", "backups"]) mkdirSync(join(dir, "state", folder), { recursive: true });
  const run = (extra = "") => sh([
    "webmail_user() { :; }; webmail_openlitespeed() { :; }; webmail_timer() { :; }; relabel() { :; }; chown() { :; }; sleep() { :; }",
    'ensure_dir() { echo "$*" >> "$CASE/folders.log"; [ -d "$4" ] || mkdir -m "$3" -- "$4"; }',
    'install() { local take=(); while [ $# -gt 0 ]; do case "$1" in -o|-g) shift 2 ;; *) take+=("$1"); shift ;; esac; done; command install "${take[@]}"; }',
    // Owners are not the test's; modes are.
    'stat() { if [ "$1 $2" = "-c %U:%G %a" ]; then case "$3" in */etc/*) echo "root:sifwebmail $(command stat -c %a "$3")" ;; *) echo "root:root $(command stat -c %a "$3")" ;; esac; else command stat "$@"; fi; }',
    'setpriv() { echo "$*" >> "$CASE/setpriv.log"; while [ "$1" != env ]; do shift; done; "$@"; }',
    'curl() { echo "$*" >> "$CASE/curl.log"; while [ "$1" != -o ]; do shift; done; cp "$CASE/roundcube.tar.gz" "$2"; }',
    extra, 'parse_args "$@"; step_webmail; printf "changed: %s\\n" ${CHANGES[@]+"${CHANGES[@]}"}',
  ].join("\n"), { args: email, dir, text });
  const webmail = join(dir, "prefix/webmail");
  const version = (is) => {
    const file = join(webmail, "program/include/iniset.php");
    if (is) writeFileSync(file, readFileSync(file, "utf8").replace(/'RCMAIL_VERSION', '[^']*'/, `'RCMAIL_VERSION', '${is}'`));
    return /'RCMAIL_VERSION', '([^']*)'/.exec(readFileSync(file, "utf8"))[1];
  };
  const schema = (is) => {
    if (is) writeFileSync(join(dir, "state/db/roundcube.db"), `${is}\n`);
    return readFileSync(join(dir, "state/db/roundcube.db"), "utf8").trim();
  };
  const log = () => { const text = existsSync(join(dir, "php.log")) ? readFileSync(join(dir, "php.log"), "utf8") : ""; rmSync(join(dir, "php.log"), { force: true }); return text; };
  // Nothing of an unfinished change may stay.
  const clean = () => assert.deepEqual([...readdirSync(join(dir, "prefix")), existsSync(join(dir, "etc/paused"))], ["webmail", false]);
  return { dir, run, webmail, version, schema, log, clean };
}
const changedLines = (out) => out.stdout.split("\n").filter((line) => line.startsWith("changed: ") && line !== "changed: ");

test("a first run installs the pinned files without Roundcube's own installer, and a second changes nothing", () => {
  const s = server();
  const first = s.run();
  assert.equal(first.status, 0, first.stderr);
  assert.match(readFileSync(join(s.dir, "curl.log"), "utf8"), /https:\/\/github\.com\/roundcube\/roundcubemail\/releases\/download\/1\.7\.7\/roundcubemail-1\.7\.7-complete\.tar\.gz/);
  assert.deepEqual(["installer", "public_html/installer.php", "plugins/password"].filter((name) => existsSync(join(s.webmail, name))), []);
  for (const [name, target] of [["config.inc.php", "config/config.inc.php"], ["forget.php", "sifruno/forget.php"], ["database.php", "sifruno/database.php"],
    ["sifruno_signin/sifruno_signin.php", "plugins/sifruno_signin/sifruno_signin.php"], ["sifruno_signin/attempts.php", "plugins/sifruno_signin/attempts.php"],
    ["sifruno_signin/localization/en_US.inc", "plugins/sifruno_signin/localization/en_US.inc"]]) {
    assert.equal(readFileSync(join(s.webmail, target), "utf8"), readFileSync(join(own, name), "utf8"), target);
    assert.equal(statSync(join(s.webmail, target)).mode & 0o777, 0o644, target);
  }
  const key = join(s.dir, "etc/des_key");
  assert.match(readFileSync(key, "utf8"), /^[0-9a-f]{64}$/);
  assert.equal(statSync(key).mode & 0o777, 0o640);
  assert.equal(readFileSync(join(s.dir, "etc/mail_host"), "utf8"), "mail.example.com\n");
  assert.ok(changedLines(first).includes("changed: webmail: database made"));
  s.clean();
  const before = readFileSync(key, "utf8");
  const second = s.run();
  assert.equal(second.status, 0, second.stderr);
  assert.deepEqual(changedLines(second), []);
  assert.equal(readFileSync(key, "utf8"), before, "a new secret would sign everybody out");
  assert.equal(readFileSync(join(s.dir, "curl.log"), "utf8").trim().split("\n").length, 1, "nothing to download");
});

test("webmail's PHP programs run as its own user with nothing more, and only that user reads its data", () => {
  const s = server();
  assert.equal(s.run().status, 0);
  s.schema("2022100100");
  assert.equal(s.run().status, 0);
  const runs = readFileSync(join(s.dir, "setpriv.log"), "utf8").trim().split("\n");
  for (const line of runs) assert.ok(line.startsWith(`--reuid=sifwebmail --regid=sifwebmail --clear-groups --no-new-privs env -i PATH=/usr/bin:/bin ${s.dir}/php ${s.dir}/prefix/webmail`), line);
  assert.equal(s.log().trim().split("\n").length, runs.length, "none runs any other way");
  const folders = new Set(readFileSync(join(s.dir, "folders.log"), "utf8").trim().split("\n"));
  assert.deepEqual([...folders].sort(), [`root root 0755 ${s.dir}/prefix`, `root root 0755 ${s.dir}/state`, `root sifwebmail 0750 ${s.dir}/etc`,
    ...["backups", "db", "logs", "tmp"].map((name) => `sifwebmail sifwebmail 0700 ${s.dir}/state/${name}`)].sort());
});

test("a changed, added or writable file brings the pinned files back; Sifruno's own ones need no download", () => {
  const s = server();
  s.run();
  const downloads = () => readFileSync(join(s.dir, "curl.log"), "utf8").trim().split("\n").length;
  writeFileSync(join(s.webmail, "sifruno/forget.php"), "<?php\n");
  assert.deepEqual(changedLines(s.run()), [`changed: Sifruno's files for webmail written in ${s.webmail}`]);
  assert.equal(downloads(), 1);
  let n = 1;
  for (const harm of [
    () => writeFileSync(join(s.webmail, "public_html/index.php"), "<?php // x\n"),
    () => writeFileSync(join(s.webmail, "public_html/more.php"), "<?php\n"),
    () => chmodSync(join(s.webmail, "plugins"), 0o775),
    () => rmSync(join(s.webmail, "SQL/sqlite.initial.sql")),
  ]) {
    harm();
    const out = s.run();
    assert.equal(out.status, 0, out.stderr);
    assert.equal(downloads(), ++n);
    assert.ok(!existsSync(join(s.webmail, "public_html/more.php")));
    assert.equal(readFileSync(join(s.webmail, "public_html/index.php"), "utf8"), "<?php\n");
    s.clean();
    assert.deepEqual(changedLines(s.run()), []);
  }
});

test("a download that is not the pinned one changes nothing", () => {
  const s = server();
  for (const [extra, words] of [
    ['curl() { while [ "$1" != -o ]; do shift; done; echo other > "$2"; }', /does not match its pinned sha256/],
    ["curl() { return 22; }", /could not be downloaded/],
  ]) {
    const out = s.run(extra);
    assert.equal(out.status, 1);
    assert.match(out.stderr, words);
    assert.match(out.stderr, /Nothing of webmail was changed/);
    assert.deepEqual(readdirSync(join(s.dir, "prefix")), []);
    assert.ok(!existsSync(join(s.dir, "state/db/roundcube.db")));
  }
});

test("an update closes webmail while the database changes, with the new files, and opens it again", () => {
  const s = server();
  s.run();
  s.version("1.6.9");
  s.schema("2022100100");
  s.log();
  const out = s.run();
  assert.equal(out.status, 0, out.stderr);
  assert.deepEqual([s.version(), s.schema()], ["1.7.7", "2025092300"]);
  assert.equal(s.log().split("\n").slice(0, 2).join(";"), "make paused webmail.new;upgrade paused webmail.new");
  assert.match(out.stdout, /changed: webmail: database changed from schema 2022100100 to 2025092300/);
  s.clean();
});

test("a database that cannot be changed leaves the old files, the old database and webmail open", () => {
  const s = server();
  s.run();
  s.version("1.6.9");
  s.schema("2022100100");
  writeFileSync(join(s.dir, "fail"), "");
  const out = s.run();
  assert.equal(out.status, 1);
  assert.match(out.stderr, /webmail: the change failed/);
  assert.match(out.stderr, /Webmail's files and its database are as they were before this run/);
  assert.deepEqual([s.version(), s.schema()], ["1.6.9", "2022100100"]);
  s.clean();
  rmSync(join(s.dir, "fail"));
  assert.equal(s.run().status, 0);
  assert.deepEqual([s.version(), s.schema()], ["1.7.7", "2025092300"]);
});

test("an older database that was put back is changed too, with webmail closed", () => {
  const s = server();
  s.run();
  s.schema("2022100100");
  s.log();
  assert.equal(s.run().status, 0);
  assert.equal(s.schema(), "2025092300");
  assert.match(s.log(), /^upgrade paused webmail$/m);
  s.clean();
});

test("after going back to an older Sifruno release the newer Roundcube stays with its database", () => {
  const s = server();
  s.run();
  s.version("1.8.0");
  s.schema("2027010100");
  s.log();
  const out = s.run();
  assert.equal(out.status, 0, out.stderr);
  assert.deepEqual([s.version(), s.schema(), s.log()], ["1.8.0", "2027010100", ""]);
  assert.deepEqual(changedLines(out), []);
  assert.match(out.stdout, /webmail stays Roundcube 1\.8\.0 with its database/);
});

test("a file of Sifruno's that cannot be written stops the run before webmail is changed", () => {
  const s = server();
  s.run();
  s.version("1.6.9");
  const out = s.run('mv() { case "$*" in *en_US.inc*) return 1 ;; esac; command mv "$@"; }');
  assert.equal(out.status, 1);
  assert.match(out.stderr, /en_US\.inc could not be written/);
  assert.equal(s.version(), "1.6.9");
  assert.ok(!existsSync(join(s.dir, "etc/paused")));
  assert.equal(s.run().status, 0);
  assert.equal(s.version(), "1.7.7");
  s.clean();
});

test("a PHP without an extension webmail needs is named before anything changes", () => {
  const s = server();
  write(join(s.dir, "php"), readFileSync(join(s.dir, "php"), "utf8").replace("PDO pdo_sqlite", "PDO").replace("intl ", ""), 0o755);
  const out = s.run();
  assert.equal(out.status, 1);
  assert.match(out.stderr, /The PHP for webmail lacks: intl and pdo_sqlite\./);
  assert.ok(!existsSync(join(s.dir, "etc")));
});

test("the old files that a cut-off run left are removed", () => {
  const s = server();
  s.run();
  write(join(s.dir, "prefix/webmail.old/public_html/index.php"), "<?php\n");
  const out = s.run();
  assert.equal(out.status, 0, out.stderr);
  assert.deepEqual(changedLines(out), []);
  s.clean();
});

// ---- the web server and the timer

test("a run that was cut off before the web server took the vhost is finished by the next one", () => {
  const dir = temp();
  const conf = join(dir, "conf/httpd_config.conf");
  const mine = join(dir, "conf/sifruno-webmail.conf");
  const include = `include ${mine}`;
  write(conf, "serverName x\n");
  mkdirSync(join(dir, "conf/vhosts"));
  mkdirSync(join(dir, "logs"));
  const text = source.replace(/^readonly LSWS=.*$/m, `readonly LSWS='${dir}'`);
  // The config test names an error in this vhost once the file "bad" exists.
  const run = (extra = "") => {
    rmSync(join(dir, "calls.log"), { force: true });
    const out = sh([
      "relabel() { :; }; chown() { :; }", 'ensure_dir() { mkdir -p -- "$4"; }',
      'install() { local take=(); while [ $# -gt 0 ]; do case "$1" in -o|-g) shift 2 ;; *) take+=("$1"); shift ;; esac; done; command install "${take[@]}"; }',
      `ols_test_errors() { echo test >> "$CASE/calls.log"; echo "an error of another vhost"; if [ -e "$CASE/bad" ] && grep -qxF '${include}' '${conf}'; then echo "an error of webmail"; fi; }`,
      'systemctl() { [ "$1" = is-active ] || echo "$*" >> "$CASE/calls.log"; }',
      extra, 'parse_args "$@"; webmail_openlitespeed; printf "changed: %s\\n" ${CHANGES[@]+"${CHANGES[@]}"}',
    ].join("\n"), { args: email, dir, text });
    return { ...out, calls: existsSync(join(dir, "calls.log")) ? readFileSync(join(dir, "calls.log"), "utf8").trim().split("\n") : [] };
  };
  const files = () => readdirSync(join(dir, "conf")).filter((name) => !name.includes(".bak-")).sort();
  const right = ["httpd_config.conf", "sifruno-webmail.conf", "vhosts"];
  const cut = 'ols_test_errors() { if [ -e "$CASE/tested" ]; then rm "$CASE/tested"; exit 9; fi; : > "$CASE/tested"; }';

  assert.equal(run(cut).status, 9);
  assert.ok(readFileSync(conf, "utf8").includes(include), "the files are there, untested");
  const second = run();
  assert.equal(second.status, 0, second.stderr);
  assert.deepEqual(second.calls, ["test", "test", "reload lsws"]);
  assert.equal(changedLines(second).length, 1);
  assert.deepEqual([files(), readFileSync(conf, "utf8")], [right, `serverName x\n${include}\n`]);
  const third = run();
  assert.deepEqual([third.status, third.calls, changedLines(third)], [0, [], []]);

  // The same when the web server does not accept it.
  rmSync(mine);
  assert.equal(run(cut).status, 9);
  write(join(dir, "bad"), "");
  const refused = run();
  assert.equal(refused.status, 1);
  assert.match(refused.stderr, /openlitespeed -t: ?an error of webmail/);
  assert.doesNotMatch(refused.stderr, /another vhost/);
  assert.equal(readFileSync(conf, "utf8"), "serverName x\n");
  assert.ok(!existsSync(`${mine}.untested`));
});

test("the vhost runs index.php and static.php only, over https, as webmail's user", () => {
  const server = sh('parse_args "$@"; webmail_ols_server', { args: email }).stdout;
  assert.match(server, /^virtualhost sifruno_webmail \{$/m);
  assert.doesNotMatch(server, /^listener/m, "the broker maps the name");
  assert.match(server, /^ +user +sifwebmail$/m);
  const vhost = sh('parse_args "$@"; webmail_ols_vhost', { args: email }).stdout;
  for (const line of [
    /^docRoot +\/usr\/local\/lib\/sifruno\/webmail\/public_html\/$/m, /^ +extUser +sifwebmail$/m, /^ +path +\/usr\/local\/lsws\/lsphp83\/bin\/lsphp$/m,
    /^ +keyFile +\/etc\/stalwart\/tls\/mail\.pem$/m, /^ +certFile +\/etc\/stalwart\/tls\/mail\.pem$/m, /^ +certChain +1$/m,
    /^php_admin_value open_basedir "\/usr\/local\/lib\/sifruno\/webmail\/:\/var\/lib\/sifruno-webmail\/:\/etc\/sifruno\/webmail\/"$/m,
    /^php_admin_flag allow_url_fopen off$/m, /^php_admin_flag display_errors off$/m,
    /^context \/\.well-known\/acme-challenge\/ \{\n +location +\/var\/lib\/sifruno-acme\/$/m,
    /^Header set X-Content-Type-Options nosniff$/m, /^Header set Referrer-Policy same-origin$/m, /^Header set X-Robots-Tag noindex$/m,
  ]) assert.match(vhost, line);
  assert.match(vhost, /^accesslog [^\n]+\{\n +useServer +2\n\}$/m, "no access log: a search is in the query string");
  const policy = /^Header add Content-Security-Policy "([^"]*)"$/m.exec(vhost)[1];
  assert.doesNotMatch(policy, /,/, "OpenLiteSpeed splits a header there");
  for (const part of ["frame-ancestors 'self'", "object-src 'none'", "base-uri 'self'", "form-action 'self'"]) assert.ok(policy.includes(part), part);

  // The rules in the order the web server reads them.
  const rules = /<<<END_rules\n([^]*?)\n  END_rules/.exec(vhost)[1].split("\n");
  const patterns = rules.map((rule) => /^RewriteRule (\S+) (\S+) \[(\S+)\]$/.exec(rule));
  assert.equal(patterns.filter(Boolean).length, 5);
  const decide = (path, https) => {
    for (let i = 0; i < rules.length; i++) {
      if (rules[i] === "RewriteCond %{HTTPS} !on") { if (https) i++; continue; }
      const [, pattern, to, flags] = patterns[i];
      const hit = new RegExp(pattern).exec(path);
      if (hit) return flags.startsWith("F") ? 403 : flags.startsWith("R") ? to.replace("$1", hit[1]) : 200;
    }
    return 200;
  };
  for (const [path, code] of [["/", 200], ["/index.php", 200], ["/static.php/skins/elastic/ui.min.js", 200], ["/.well-known/acme-challenge/abc", 200],
    ["/static.php", 403], ["/index.php/x", 403], ["/index.php.bak", 403], ["/installer.php", 403], ["/config/config.inc.php", 403], ["/sifruno/forget.php", 403],
    ["/.htaccess", 403], ["/static.php/.git/config", 403], ["/.well-known/x", 403], ["/api", 403]]) assert.equal(decide(path, true), code, path);
  assert.equal(decide("/.well-known/acme-challenge/abc", false), 200, "a certificate is asked for over plain http");
  assert.equal(decide("/index.php", false), "https://mail.example.com/index.php");
});

test("the daily unit runs as webmail's user, reaches no network and writes only webmail's state", () => {
  const unit = sh("webmail_clean_service").stdout.split("\n");
  for (const line of ["User=sifwebmail", "Group=sifwebmail", "NoNewPrivileges=yes", "CapabilityBoundingSet=", "ProtectSystem=strict", "ReadWritePaths=/var/lib/sifruno-webmail",
    "ProtectHome=yes", "PrivateNetwork=yes", "ConditionPathExists=!/etc/sifruno/webmail/paused"]) assert.ok(unit.includes(line), line);
  assert.deepEqual(unit.filter((line) => line.startsWith("ExecStart=")).map((line) => line.replace("ExecStart=/usr/local/lsws/lsphp83/bin/php /usr/local/lib/sifruno/webmail/", "")),
    ["sifruno/database.php daily", "bin/gc.sh", "bin/cleandb.sh 7"], "the copy is made first");
  assert.match(sh("webmail_clean_timer").stdout, /^OnCalendar=\*-\*-\* 03:40:00$/m);
});

test("the summary and the way back name webmail's address, its copies and what stays", () => {
  const out = sh('parse_args "$@"; print_email; print_webmail_rollback', { args: email }).stdout;
  assert.match(out, /^Webmail: https:\/\/mail\.example\.com\/$/m);
  const back = out.slice(out.indexOf(" 12. Webmail"));
  for (const text of [back, /\n8\. Webmail[^]*?\n   ```\n/.exec(docs)[0]]) {
    assert.match(text, /include \/usr\/local\/lsws\/conf\/sifruno-webmail\.conf/);
    assert.match(text, /systemctl disable --now sifruno-webmail-clean\.timer/);
    assert.match(text, /\/usr\/local\/lib\/sifruno\/webmail/);
    assert.doesNotMatch(text, /\brm\b[^\n]*(\/etc\/sifruno\/?( |$)|\/var\/lib)/m, "address books stay");
  }
});
