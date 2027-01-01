import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";
import { cleanBash } from "./clean-bash.mjs";

// The command with every fixed path moved into a scratch folder, and the
// tools that would touch this machine replaced; no variable can redirect the
// real one.
const linux = process.platform === "linux" ? test : test.skip;
const bin = "/usr/local/lib/sifruno/bin";
const ui = "/usr/local/lib/sifruno/ui/index.html";
const units = ["/etc/systemd/system/sifruno.service", "/etc/systemd/system/sifruno-broker.service"];
const kept = ["/etc/sifruno/install-options", "/etc/sifruno/tls/shop/cert.pem", "/var/lib/sifpanel/state/sites.db", "/var/lib/sifruno-broker/hostaccounts.db"];
const source = readFileSync(new URL("install/sifruno-uninstall", import.meta.url), "utf8");

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), "sifruno-uninstall-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const write = (path, data, permissions = 0o600) => {
    mkdirSync(dirname(root + path), { recursive: true });
    writeFileSync(root + path, data);
    chmodSync(root + path, permissions);
  };
  const tool = (name, body) => write(`/${name}`, `#!/bin/bash\n${body}\n`, 0o755);
  const scratch = source
    .replaceAll(/\/(var\/lib|usr\/local\/lib)\/sif|\/etc\/(systemd\/system|sifruno|stalwart|logrotate\.d|fail2ban)|\/sys\/fs\/cgroup|\/var\/log\/sifruno-waf|\/usr\/local\/lsws/g, path => root + path)
    .replaceAll(/\/usr\/bin\/(systemctl|mysql|openssl|sleep)\b/g, (_, name) => `${root}/${name}`)
    .replaceAll("$EUID", "0").replaceAll("0:0:700", `${process.getuid()}:${process.getgid()}:700`);
  write(`${bin}/sifruno-uninstall`, scratch, 0o755);
  write(`${bin}/sifruno`, '#!/bin/bash\necho "Sifruno v1.0.0"\n', 0o755);
  for (const file of [ui, ...units, ...kept]) write(file, "kept");
  write(kept[0], "# a note\npanel_host=panel.example.com\nfirewall=no\ndns=yes\ndns_ns1=ns1.example.com\n");
  write("/sys/fs/cgroup/broker/cgroup.procs", "10\n");
  // One file per state: work, off-UNIT, on-UNIT, busy-after-stop, fail-COMMAND.
  tool("systemctl", `echo "$*" >> "${root}/calls"
if [[ -e "${root}/fail-$1" ]]; then echo "injected" >&2; exit 1; fi
case "$1" in
  is-active) case "$3" in sifruno*) [[ ! -e "${root}/off-$3" ]] ;; *) [[ -e "${root}/on-$3" ]] ;; esac ;;
  list-units) case "$*" in
      *sifruno-app-\\[*) if [[ -e "${root}/apps" ]]; then cat "${root}/apps"; fi ;;
      *) if [[ -e "${root}/work" ]]; then cat "${root}/work"; fi ;;
    esac ;;
  show) echo /broker ;;
  stop) : > "${root}/off-$2"
    if [[ -e "${root}/busy-after-stop" ]]; then printf '10\\n11\\n' > "${root}/sys/fs/cgroup/broker/cgroup.procs"; fi ;;
  start) rm -f -- "${root}/off-$2" ;;
  disable) : > "${root}/off-$3" ;;
esac`);
  tool("mysql", `echo "mysql $*" >> "${root}/calls"
if [[ "$*" == *SELECT* ]]; then echo "DROP USER 'SifrunoPMA_0'@'localhost';"; else cat >> "${root}/sql"; fi`);
  tool("openssl", 'echo "notAfter=Mar  4 10:00:00 2027 GMT"');
  tool("sleep", `echo sleep >> "${root}/calls"`);
  function run(args = [], ok = true) {
    const result = cleanBash([join(root, bin, "sifruno-uninstall"), ...args], { bash: "/bin/bash", cwd: root, encoding: "utf8", timeout: 15000 });
    assert.ifError(result.error);
    const text = result.stdout + result.stderr;
    assert.equal(result.status === 0, ok, text);
    return text;
  }
  const calls = () => existsSync(`${root}/calls`) ? readFileSync(`${root}/calls`, "utf8") : "";
  const whole = () => [bin + "/sifruno", ui, ...units, ...kept].every(path => existsSync(root + path));
  return { root, write, tool, run, calls, whole };
}

linux("without --yes it says what goes, goes on, stops and stays, and changes nothing", t => {
  const { root, write, run, calls, whole } = fixture(t);
  write("/on-stalwart.service", "");
  write("/apps", "sifruno-app-3001.service loaded active running An app\n");
  const text = run();
  assert.doesNotMatch(text, /webmail/);
  write("/usr/local/lib/sifruno/webmail/index.php", "");
  assert.match(run(), /^  webmail$/m);
  for (const part of ["Sifruno v1.0.0", "mail server", ".htaccess", "always use https", "sifruno-app-3001.service", "2027-03-04", "Nothing was changed", "--yes"]) assert.ok(text.includes(part), `${part}\n${text}`);
  assert.doesNotMatch(text, /PowerDNS/);
  assert.ok(whole());
  assert.doesNotMatch(calls(), /^(stop|disable|daemon-reload|mysql)/m);
  assert.ok(!existsSync(`${root}/var/lib/sifruno-rollback`));
});

linux("--yes removes the services and programs, and keeps every record", t => {
  const { root, run, calls } = fixture(t);
  const text = run(["--yes"]);
  for (const path of [...units, dirname(ui), bin]) assert.ok(!existsSync(root + path), path);
  for (const path of kept) assert.ok(existsSync(root + path), path);
  assert.match(calls(), /^stop sifruno\.service$.*^disable --now sifruno\.service$.*^disable --now sifruno-broker\.service$.*^daemon-reload$/ms);
  assert.match(readFileSync(`${root}/sql`, "utf8"), /^DROP USER 'SifrunoPMA_0'@'localhost';$/m);
  assert.match(text, /is off this server/);
});

linux("the firewall's rules and log go when no website's config reads them, and the module stays", t => {
  const files = ["/etc/sifruno/waf/sifruno-waf.conf", "/var/log/sifruno-waf/audit.log", "/etc/logrotate.d/sifruno-waf"];
  const module = "/usr/local/lsws/modules/mod_security.so";
  const server = (on) => {
    const it = fixture(t);
    for (const file of files) it.write(file, "waf");
    it.write(module, "module");
    it.write("/usr/local/lsws/conf/sifruno.conf", on ? `module mod_security {\nmodsecurity_rules_file ${it.root}/etc/sifruno/waf/sifruno-waf.conf\n}\n` : "# no firewall\n");
    return it;
  };
  // On: the web server's config reads its rules, so they stay and it goes on.
  const on = server(true);
  assert.match(on.run(), /Goes on without the panel:[\s\S]*web application firewall, with its rules[\s\S]*Turn it off on the Security page/);
  on.run(["--yes"]);
  for (const file of [...files, module]) assert.ok(existsSync(on.root + file), file);
  // Off: the rules, the log and its rotation go; the module stays.
  const off = server(false);
  assert.match(off.run(), /^Goes:[\s\S]*web application firewall's rules[\s\S]*the ModSecurity module stays[\s\S]*^Goes on without/m);
  off.run(["--yes"]);
  for (const file of files) assert.ok(!existsSync(off.root + file), file);
  assert.ok(!existsSync(`${off.root}/etc/sifruno/waf`) && existsSync(off.root + module) && existsSync(off.root + kept[0]));
  // A server without it hears nothing of it.
  assert.doesNotMatch(fixture(t).run(), /web application firewall/);
});

linux("sign-in blocking's jails go, fail2ban reloads without them, and fail2ban and firewalld stay", t => {
  const { root, write, run, calls } = fixture(t);
  const jails = "/etc/fail2ban/jail.d/sifruno-signins.local", filter = "/etc/fail2ban/filter.d/sifruno-panel.conf", theirs = "/etc/fail2ban/jail.d/00-firewalld.conf";
  for (const path of [jails, filter, theirs]) write(path, "[x]\n", 0o644);
  write("/on-fail2ban.service", "");
  const plan = run();
  assert.match(plan, /^  sign-in blocking: Sifruno's fail2ban jails .*sifruno-signins\.local.*sifruno-panel\.conf/m);
  assert.match(plan, /^  fail2ban and firewalld where they are installed, running as they are/m);
  assert.ok(existsSync(root + jails));
  run(["--yes"]);
  assert.ok(!existsSync(root + jails) && !existsSync(root + filter));
  assert.ok(existsSync(root + theirs), "fail2ban's own files stay");
  assert.match(calls(), /^daemon-reload$.*^reload fail2ban\.service$/ms);
  assert.doesNotMatch(calls(), /(stop|disable).*(fail2ban|firewalld)/);
});

linux("without sign-in blocking, fail2ban is not touched", t => {
  const { run, calls } = fixture(t);
  assert.doesNotMatch(run(), /sign-in blocking/);
  run(["--yes"]);
  assert.doesNotMatch(calls(), /fail2ban/);
});

linux("it gives the last installation's options, and no text that could be a command", t => {
  const { root, write, run } = fixture(t);
  const command = /sudo bash -s -- --panel-host panel\.example\.com --no-firewall --dns --dns-ns1 ns1\.example\.com$/m;
  const text = run();
  assert.match(text, command);
  assert.match(text, /with the same options:$/m);
  // One it cannot tell, or a file that is gone: it says so.
  write(kept[0], `${readFileSync(root + kept[0], "utf8")}odd=$(id)\n`);
  const odd = run();
  assert.match(odd, command);
  assert.match(odd, /not every option/);
  assert.doesNotMatch(odd, /\$\(id\)/);
  rmSync(root + kept[0]);
  assert.match(run(), /not every option/);
});

linux("work that runs stops it before anything is changed", t => {
  const { root, write, run, calls, whole } = fixture(t);
  write("/work", "sifruno-mailcopy-1.service loaded active running Sifruno mail copy\n");
  assert.match(run(["--yes"], false), /still working[\s\S]*sifruno-mailcopy-1\.service/);
  rmSync(`${root}/work`);
  write("/sys/fs/cgroup/broker/cgroup.procs", "10\n11\n");
  assert.match(run(["--yes"], false), /backup, a restore/);
  assert.equal(calls().match(/^sleep$/gm).length, 24);
  rmSync(`${root}/sys/fs/cgroup/broker/cgroup.procs`);
  assert.match(run(["--yes"], false), /did not say/);
  write("/fail-list-units", "");
  assert.match(run(["--yes"], false), /did not say/);
  rmSync(`${root}/fail-list-units`);
  // Between two of a restore's programs the panel helper is alone in its group.
  write("/sys/fs/cgroup/broker/cgroup.procs", "10\n");
  const [, restores] = readFileSync(new URL("../internal/hostaccounts/backup.go", import.meta.url), "utf8").match(/restoreRoot = "(\/var\/lib\/[^"]+)"/);
  write(`${restores}/op/files/index.php`, "");
  assert.match(run(["--yes"], false), /a restore or a copy/);
  assert.ok(whole());
  assert.doesNotMatch(calls(), /^(stop|disable)/m);
});

linux("work that began while the panel stopped: the panel runs again", t => {
  const { write, run, calls, whole } = fixture(t);
  write("/busy-after-stop", "");
  assert.match(run(["--yes"], false), /still working/);
  assert.ok(whole());
  assert.match(calls(), /^start sifruno\.service$/m);
  assert.doesNotMatch(calls(), /^disable/m);
});

linux("a panel that does not stop is started again", t => {
  const { write, run, calls, whole } = fixture(t);
  write("/fail-stop", "");
  run(["--yes"], false);
  assert.ok(whole());
  assert.match(calls(), /^start sifruno\.service$/m);
});

linux("a move that only the panel helper can end stops it", t => {
  const { write, run, calls, whole } = fixture(t);
  assert.match(readFileSync(new URL("../internal/hostaccounts/migrate_linux.go", import.meta.url), "utf8"), /stateDir \+ "\/migrate"/);
  write(`/var/lib/sifruno-broker/migrate/${"d".repeat(32)}/key`, "synthetic");
  assert.match(run(["--yes"], false), /not finished[\s\S]*Finish or stop each move/);
  assert.ok(whole());
  assert.doesNotMatch(calls(), /^(stop|disable)/m);
});

linux("a copy to download, being made or waiting, stops it", t => {
  const { root, write, run, whole } = fixture(t);
  assert.match(readFileSync(new URL("../internal/hostaccounts/export_linux.go", import.meta.url), "utf8"), /stateDir \+ "\/export"/);
  write(`/var/lib/sifruno-broker/export/${"d".repeat(32)}/site.tar.gz.part`, "synthetic");
  assert.match(run(["--yes"], false), /being made, or waits to be downloaded/);
  assert.ok(whole());
  rmSync(`${root}/var/lib/sifruno-broker/export/${"d".repeat(32)}`, { recursive: true });
  run(["--yes"]);
});

linux("with a panel helper that does not run it says how to clear what is left", t => {
  for (const [folder, more] of [["sifruno-restore", /delete what is in that folder yourself\.$/m], ["sifruno-broker/migrate", /authorized_keys on the old server/], ["sifruno-mailfile", /systemctl start/], ["sifruno-broker/export", /systemctl start/]]) {
    const { write, run, whole } = fixture(t);
    write("/off-sifruno-broker.service", "");
    write(`/var/lib/${folder}/left/file`, "synthetic");
    const text = run(["--yes"], false);
    assert.match(text, /does not run, and only it can end that work/, folder);
    assert.match(text, more, folder);
    assert.ok(whole());
  }
});

linux("a move that began while the panel stopped: the panel runs again", t => {
  const { root, tool, run, calls, whole } = fixture(t);
  const real = readFileSync(`${root}/systemctl`, "utf8").replace(/^#!.*\n/, "");
  tool("systemctl", `if [[ $1 == stop ]]; then mkdir -p "${root}/var/lib/sifruno-broker/migrate/new"; fi\n${real}`);
  assert.match(run(["--yes"], false), /not finished/);
  assert.ok(whole());
  assert.match(calls(), /^start sifruno\.service$/m);
});

// The broker says where that is (mailFileRoot in internal/hostaccounts/mailfile.go).
linux("mail out of a backup file that only the panel deletes stops it", t => {
  const { write, run, calls, whole } = fixture(t);
  const [, where] = readFileSync(new URL("../internal/hostaccounts/mailfile.go", import.meta.url), "utf8").match(/const mailFileRoot = "(\/var\/lib\/[^"]+)"/);
  write(`${where}/${"d".repeat(32)}/shadow`, "synthetic");
  assert.match(run(["--yes"], false), /Disconnect/);
  assert.ok(whole());
  assert.doesNotMatch(calls(), /^(stop|disable)/m);
});

linux("a run that stopped halfway says so and can be run again", t => {
  const { root, write, run } = fixture(t);
  write("/fail-daemon-reload", "");
  assert.match(run(["--yes"], false), /stopped before the end/);
  assert.ok(existsSync(root + bin + "/sifruno-uninstall"));
  // Or the installer goes on from here: it keeps no copy of what is half gone.
  const [keeps] = readFileSync(new URL("install/install.sh", import.meta.url), "utf8").match(/^keep_previous_release\(\) \{[\s\S]*?^\}$/m);
  const installer = cleanBash(["-c", `set -eu\n${keeps}\nBIN_DIR="${root}${bin}" UNIT_DIR="${root}/etc/systemd/system"\nkeep_previous_release`], { bash: "/bin/bash", encoding: "utf8", timeout: 15000 });
  assert.equal(installer.status, 0, installer.stdout + installer.stderr);
  rmSync(`${root}/fail-daemon-reload`);
  run(["--yes"]);
  assert.ok(!existsSync(root + bin) && !existsSync(root + dirname(ui)));
  for (const path of kept) assert.ok(existsSync(root + path), path);
});

linux("a MariaDB that is down is named and does not stop it", t => {
  const { root, tool, run } = fixture(t);
  tool("mysql", 'echo "Can\'t connect" >&2; exit 1');
  assert.match(run(["--yes"]), /Note: MariaDB did not delete/);
  assert.ok(!existsSync(root + bin));
});

linux("an installer that runs, another option and another user are refused", t => {
  const { root, write, run, whole } = fixture(t);
  assert.match(run(["--force"], false), /Usage/);
  const store = `${root}/var/lib/sifruno-rollback`;
  mkdirSync(store, { mode: 0o755 });
  chmodSync(store, 0o755);
  assert.match(run(["--yes"], false), /private folder/);
  chmodSync(store, 0o700);
  const held = cleanBash(["-c", `exec 8<"${store}"; flock -n 8; "${root}${bin}/sifruno-uninstall" --yes`], { bash: "/bin/bash", encoding: "utf8", timeout: 15000 });
  assert.match(held.stdout + held.stderr, /installer, an update or sifruno-rollback is running/);
  assert.notEqual(held.status, 0);
  write(`${bin}/sifruno-uninstall`, readFileSync(root + bin + "/sifruno-uninstall", "utf8").replace("0 -eq 0", "1 -eq 0"), 0o755);
  assert.match(run([], false), /Run it as root/);
  assert.ok(whole());
});

test("the installer and the release carry the command", () => {
  const read = name => readFileSync(new URL(`install/${name}`, import.meta.url), "utf8");
  assert.match(read("install.sh"), /^readonly PROGRAMS=\(.*\bsifruno-uninstall\b/m);
  assert.match(read("build-release.sh"), /cp -- .*\$HERE\/sifruno-uninstall"/);
});
