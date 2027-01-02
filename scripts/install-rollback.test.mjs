import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { createServer } from "node:net";
import { dirname, join } from "node:path";
import test from "node:test";
import { cleanBash } from "./clean-bash.mjs";

// Use the Linux tools the installer requires. Rewrite only the scratch copies:
// no environment variable can redirect a root install or restore.
const linux = process.platform === "linux" ? test : test.skip;
const bin = "/usr/local/lib/sifruno/bin";
const ui = "/usr/local/lib/sifruno/ui/index.html";
const panel = "/var/lib/sifpanel/state/sites.db";
const broker = "/var/lib/sifruno-broker/hostaccounts.db";
const options = "/etc/sifruno/install-options";
const units = ["/etc/systemd/system/sifruno.service", "/etc/systemd/system/sifruno-broker.service"];
const read = path => readFileSync(path, "utf8");
const mode = path => statSync(path).mode & 0o777;

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), "sifruno-rollback-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const store = root + "/var/lib/sifruno-rollback";
  const socket = createServer().listen(root + "/control.sock");
  t.after(() => socket.close());
  const write = (path, data, permissions = 0o600) => {
    mkdirSync(dirname(root + path), { recursive: true });
    writeFileSync(root + path, data);
    chmodSync(root + path, permissions);
  };
  const version = tag => `#!/bin/bash\necho "Sifruno ${tag}"\n`;
  // Notes how it was called; /state-answer makes it answer as told.
  const hostbroker = `#!/bin/bash
echo "hostbroker $1 $2 $3 $4" >> "${root}/calls"
if [[ -e "${root}/state-answer" ]]; then
  read -r status words < "${root}/state-answer"
  echo "$words"
  exit "$status"
fi
if [[ $1 == --rebind-state ]]; then : > "$2/rebound"; fi
`;
  const install = tag => {
    write(`${bin}/sifruno`, version(tag), 0o755);
    write(`${bin}/hostbroker`, hostbroker, 0o755);
    for (const file of [ui, panel, broker, options, ...units]) write(file, tag, file === ui ? 0o644 : 0o600);
  };
  const scratch = name => read(new URL(`install/${name}`, import.meta.url))
    .replaceAll("/run/sifruno-broker/control.sock", root + "/control.sock")
    .replaceAll("/home/.sifruno-quarantine", root + "/home/.sifruno-quarantine")
    .replaceAll(/\/(var\/lib|usr\/local\/lib)\/sif|\/etc\/(systemd\/system|sifruno)/g, path => root + path)
    .replaceAll(/\/usr\/(bin|sbin)\/(systemctl|curl|restorecon|selinuxenabled|df|du|cp|sleep)\b/g, (_, dir, tool) => `${root}/${tool}`)
    .replaceAll("timeout --kill-after=5 60 ", "timeout --kill-after=5 1 ")
    .replaceAll("$EUID", "0").replaceAll("0:0:700", `${process.getuid()}:${process.getgid()}:700`);
  write("/install.sh", scratch("install.sh"));
  write("/bin/sifruno-rollback", scratch("sifruno-rollback"), 0o755);
  write("/bin/sifruno", version("v2.0.0"), 0o755);
  const tool = (name, body) => write(`/${name}`, `#!/bin/bash\n${body}\n`, 0o755);
  tool("systemctl", `echo "$*" >> "${root}/calls"
case "$1" in
  show) echo inactive ;;
  is-active) [[ ! -e "${root}/off-$3" ]] || exit 3 ;;
  is-failed) [[ -e "${root}/failed-$3" ]] ;;
  stop) shift; for unit in "$@"; do : > "${root}/off-$unit"; done ;;
  start|daemon-reload)
    if [[ -e "${root}/fail-$*" ]]; then
      mv "${root}/fail-$*" "${root}/injected"
      exit 1
    fi
    if [[ $1 == start ]]; then
      shift
      for unit in "$@"; do rm -f -- "${root}/off-$unit"; done
    fi ;;
esac`);
  tool("sleep", `echo "sleep $*" >> "${root}/calls"`);
  tool("curl", `echo "$*" >> "${root}/calls"`);
  tool("selinuxenabled", "exit 0");
  tool("restorecon", `echo "restorecon $*" >> "${root}/calls"`);
  tool("df", 'exec /usr/bin/df "$@"');
  tool("du", 'exec /usr/bin/du "$@"');
  tool("cp", 'exec /usr/bin/cp "$@"');
  function run(args, success = true) {
    const result = cleanBash(args, { bash: "/bin/bash", cwd: root, encoding: "utf8", timeout: 15000 });
    const text = result.stdout + result.stderr;
    assert.ifError(result.error);
    assert.equal(result.status === 0, success, text);
    return text;
  }
  const keep = (dry = "no", ok = true) => run(["-c", `SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 source ./install.sh
DRY_RUN=${dry}
keep_previous_release`], ok);
  // An update from v1.0.0 to v2.0.0 that ends with the given commands after the
  // new programs are in place.
  const update = (end, { start = "yes", before = "" } = {}) => {
    write("/new-release.sh", `cp "${root}/bin/sifruno" "${root}${bin}/sifruno"
for file in ${[ui, options, ...units].map(path => `"${root}${path}"`).join(" ")}; do printf v2.0.0 > "$file"; done`);
    const result = cleanBash(["-c", `SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 source ./install.sh
systemctl() { "${root}/systemctl" "$@"; }
runs_installed() { :; }
DRY_RUN=no START=${start}
${before}
keep_previous_release
go_back_when_it_fails
source ./new-release.sh
${end}`], { bash: "/bin/bash", cwd: root, encoding: "utf8", timeout: 20000 });
    assert.ifError(result.error);
    return { status: result.status, text: result.stdout + result.stderr };
  };
  const rollback = (args = [], ok = true) => run(["bin/sifruno-rollback", ...args], ok);
  const names = () => existsSync(store) ? readdirSync(store).sort() : [];
  return { root, store, install, write, tool, keep, update, rollback, names };
}

linux("fresh install and dry run leave no snapshot or service changes", t => {
  const { root, store, install, keep } = fixture(t);
  keep();
  install("v1.0.0");
  assert.ok(keep("yes").includes(store));
  assert.ok(!existsSync(store) && !existsSync(root + "/calls"));
});

linux("retry a first install interrupted before layout or during unit creation, but protect existing data", t => {
  const { root, store, install, keep, write, names } = fixture(t);
  install("v1.0.0");
  for (const file of [options, ...units, panel, broker, ui]) rmSync(root + file);
  for (const file of [panel, broker]) rmSync(dirname(root + file), { recursive: true });
  keep();
  for (const file of [panel, broker]) mkdirSync(dirname(root + file));
  write(units[1], "broker");
  keep();
  assert.ok(!existsSync(store) && !existsSync(root + "/calls"));
  write(broker, "records");
  assert.match(keep("no", false), /Cannot copy/);
  assert.deepEqual(names(), []);
  install("v1.0.0");
  rmSync(root + options);
  for (const file of [panel, broker]) rmSync(root + file);
  keep();
  assert.equal(names().length, 1);
});

linux("an unexecutable downloaded binary does not block the snapshot", t => {
  const { root, store, install, keep, names } = fixture(t);
  install("v1.0.0");
  chmodSync(root + "/bin/sifruno", 0o644);
  keep();
  assert.match(read(join(store, names()[0], "manifest")), /target=unknown/);
});

linux("recover after the installer moved ui aside, preserving the interrupted release separately", t => {
  const { root, store, install, keep, rollback, names } = fixture(t);
  install("v1.0.0");
  keep();
  const [name] = names();
  install("v2.0.0");
  rmSync(dirname(root + ui), { recursive: true });
  assert.match(keep("no", false), /Cannot copy/);
  assert.match(rollback([name]), /partial-/);
  assert.equal(read(root + ui), "v1.0.0");
  const partial = names().find(entry => entry.startsWith("partial-"));
  assert.ok(partial);
  assert.equal(read(join(store, partial, "state/sites.db")), "v2.0.0");
  assert.match(read(join(store, partial, "bin/sifruno")), /v2\.0\.0/);
  assert.ok(!rollback().includes(partial));
  rollback([partial], false);
});

linux("keep three private releases and restore the oldest even when undo needs its slot", t => {
  const { root, store, install, keep, rollback, names, write } = fixture(t);
  for (let i = 0; i < 4; i++) {
    install(`v1.0.${i}`);
    keep();
  }
  assert.equal(names().length, 3);
  const [name] = names();
  assert.equal(mode(store), 0o700);
  assert.equal(mode(join(store, name)), 0o700);
  const manifest = read(join(store, name, "manifest"));
  for (const value of ["v1.0.1", "v2.0.0", "sifruno-broker", "sifpanel"]) assert.ok(manifest.includes(value), manifest);
  assert.ok(rollback().includes(name));
  const calls = () => read(root + "/calls");
  const before = calls();
  assert.match(rollback(["--dry-run", name]), /state/);
  assert.match(rollback(["--dry-run", name]), /asks that release's Panel helper whether it can read this server's records, and may refuse/);
  assert.equal(calls(), before);
  write(`${bin}/new-only`, "new");
  const output = rollback([name]);
  t.diagnostic(output + calls().slice(before.length));
  for (const file of [ui, options, ...units]) assert.equal(read(root + file), "v1.0.1");
  assert.equal(read(root + panel), "v1.0.3");
  assert.equal(read(root + broker), "v1.0.3");
  assert.equal(mode(root + ui), 0o644);
  assert.equal(mode(root + bin + "/sifruno"), 0o755);
  assert.ok(!existsSync(root + bin + "/new-only"));
  assert.ok(existsSync(root + bin + "/sifruno-rollback"));
  assert.match(calls().slice(before.length), /stop .*sifruno\.service.*restorecon.*daemon-reload.*start .*sifruno-broker.*is-active.*127\.0\.0\.1:8080/s);
  assert.equal(names().length, 3);
  install("v3.0.0");
  rollback(["--restore-state", names().at(-1)]);
  for (const file of [panel, broker, ui]) {
    assert.equal(read(root + file), "v1.0.3");
    assert.equal(mode(root + file), file === ui ? 0o644 : 0o600);
  }
});

linux("space refusal precedes stop; failed copy resumes services without publishing", t => {
  const { root, install, keep, tool, names } = fixture(t);
  install("v1.0.0");
  tool("df", "echo Avail; echo 0");
  assert.match(keep("no", false), /space/i);
  assert.ok(!existsSync(root + "/calls"));
  tool("df", 'exec /usr/bin/df "$@"');
  tool("cp", 'if [[ "$*" == *sifpanel* ]]; then exit 1; fi\nexec /usr/bin/cp "$@"');
  assert.match(keep("no", false), /copy/i);
  assert.deepEqual(names(), []);
  assert.match(read(root + "/calls"), /stop .*start /s);
  assert.equal(read(root + ui), "v1.0.0");
});

linux("a file of the running panel that goes while the room is measured does not end the update", t => {
  const { root, install, keep, tool, names } = fixture(t);
  install("v1.0.0");
  // As du answers then: its total all the same, and an error.
  tool("du", `/usr/bin/du "$@"\necho "du: cannot access '/var/lib/sifpanel/state/.jobs.json.tmp': No such file or directory" >&2\nexit 1`);
  keep();
  assert.equal(names().length, 1);
  tool("df", "echo Avail; echo 1048577");
  assert.match(keep("no", false), /Not enough free space/, "its total counts");
});

linux("refuse unknown names, an active update and a non-root caller", t => {
  const { root, install, keep, tool, rollback, names, write } = fixture(t);
  install("v1.0.0");
  keep();
  rollback(["../"], false);
  rollback(["unknown"], false);
  for (const state of ["active", "activating", "deactivating", "unknown"]) {
    tool("systemctl", `echo ${state}`);
    assert.match(rollback(names(), false), /update/);
  }
  assert.equal(names().length, 1);
  const path = "/bin/sifruno-rollback";
  write(path, read(root + path).replace("0 -ne 0", "1 -ne 0"));
  assert.match(rollback([], false), /root/);
});

linux("a release from before malware scanning is refused while the quarantine folder is in /home, before anything stops", t => {
  const { root, store, install, keep, rollback, names, write } = fixture(t);
  install("v1.0.0");
  keep();
  const [name] = names();
  install("v2.0.0");
  rollback([name]);
  assert.equal(read(root + ui), "v1.0.0", "no quarantine folder: it goes back as before");
  install("v2.0.0");
  keep();
  const kept = names().at(-1);
  // The kept release's broker does not know the quarantine folder.
  mkdirSync(root + "/home/.sifruno-quarantine", { recursive: true });
  const stopped = read(root + "/calls");
  const refused = rollback(["--dry-run", kept], false) + rollback([kept], false);
  assert.match(refused, /cannot start on this server, so nothing changed/);
  assert.match(refused, /Move that folder out of \/home/);
  assert.equal(read(root + "/calls"), stopped, "nothing was stopped or changed");
  assert.equal(read(root + ui), "v2.0.0");
  // A kept release whose broker knows it goes back.
  const keptBroker = join(store, kept, "bin", "hostbroker");
  writeFileSync(keptBroker, read(keptBroker) + "# .sifruno-quarantine\n");
  rollback([kept]);
  assert.equal(read(root + ui), "v2.0.0");
});

linux("a staging failure puts the current programs back and resumes services", t => {
  const { root, install, keep, rollback, names, tool } = fixture(t);
  install("v1.0.0");
  keep();
  install("v2.0.0");
  tool("cp", 'if [[ "$*" == *sifruno-rollback/*/ui\\ * ]]; then exit 1; fi\nexec /usr/bin/cp "$@"');
  assert.match(rollback(names(), false), /Recovery copy/);
  assert.match(read(root + bin + "/sifruno"), /v2\.0\.0/);
  assert.equal(read(root + ui), "v2.0.0");
  assert.match(read(root + "/calls"), /start sifruno-broker\.service sifruno\.service\n$/);
  assert.equal(names().length, 2);
});

for (const failure of ["restorecon", "daemon-reload", "start sifruno-broker.service"]) {
  linux(`reverse swapped files on ${failure} failure and resume only the previously active broker`, t => {
    const { root, install, keep, rollback, names, tool, write } = fixture(t);
    install("v1.0.0");
    keep();
    install("v2.0.0");
    write("/off-sifruno.service", "");
    write("/calls", "");
    if (failure === "restorecon") {
      tool("restorecon", `echo "label $2" >> "${root}/calls"
if [[ "$2" == */ui ]]; then
  cat "${root + ui}" > "${root}/injected"
  exit 1
fi`);
    } else {
      write(`/fail-${failure}`, "injected");
    }
    assert.match(rollback(["--restore-state", ...names()], false), /Recovery copy/);
    assert.ok(existsSync(root + "/injected"));
    if (failure === "restorecon") assert.equal(read(root + "/injected"), "v1.0.0");
    for (const file of [ui, panel, broker, options, ...units]) assert.equal(read(root + file), "v2.0.0");
    assert.match(read(root + bin + "/sifruno"), /v2\.0\.0/);
    const calls = read(root + "/calls");
    assert.match(calls, /start sifruno-broker\.service\n$/);
    assert.doesNotMatch(calls, /start .*sifruno\.service/);
    if (failure !== "restorecon") assert.equal(calls.match(/daemon-reload/g).length, 2);
  });
}

linux("a failed restore leaves two inactive services stopped", t => {
  const { root, install, keep, rollback, names, write, tool } = fixture(t);
  install("v1.0.0");
  keep();
  write("/calls", "");
  for (const unit of units) write(`/off-${unit.split("/").at(-1)}`, "");
  tool("restorecon", "exit 1");
  rollback(names(), false);
  assert.doesNotMatch(read(root + "/calls"), /^start /m);
});

linux("a release without install options restores their absence; its undo restores the file", t => {
  const { root, install, keep, rollback, names } = fixture(t);
  install("v1.0.0");
  rmSync(root + options);
  keep();
  install("v2.0.0");
  rollback(names());
  assert.ok(!existsSync(root + options));
  rollback([names().at(-1)]);
  assert.equal(read(root + options), "v2.0.0");
});

linux("a panel timeout exhausts the retry budget without reversing files after broker start", t => {
  const { root, install, keep, rollback, names, tool } = fixture(t);
  install("v1.0.0");
  keep();
  install("v2.0.0");
  tool("curl", "exit 1");
  const output = rollback(names(), false);
  assert.match(output, /Rollback failed.*journalctl.*Recovery copy/);
  assert.ok(output.includes(names().at(-1)));
  assert.doesNotMatch(output, /Both services are active/);
  assert.equal(read(root + ui), "v1.0.0");
  assert.equal(read(root + "/calls").match(/^sleep 2$/gm).length, 90);
});

linux("a failed panel unit ends the health wait immediately", t => {
  const { root, install, keep, rollback, names, tool, write } = fixture(t);
  install("v1.0.0");
  keep();
  write("/off-sifruno.service", "");
  write("/failed-sifruno.service", "");
  tool("curl", "exit 1");
  rollback(names(), false);
  assert.match(read(root + "/calls"), /is-failed --quiet sifruno\.service/);
  assert.doesNotMatch(read(root + "/calls"), /^sleep /m);
  assert.ok(existsSync(root + "/off-sifruno.service"));
  assert.ok(!existsSync(root + "/off-sifruno-broker.service"));
});

// The helper's process is another one each time somebody asks, until the given
// number of answers. The release named steady stays up.
const restarting = (root, write, until, steady = "") => {
  const file = `${root}/systemctl`;
  write("/systemctl", read(file).replace("  show) echo inactive ;;", `  show)
    if [[ "$*" != *MainPID*broker* ]]; then echo inactive; exit; fi
    if [[ $(< "${root}${options}") == "${steady}" ]]; then echo 7; exit; fi
    echo x >> "${root}/asked"; n=$(wc -l < "${root}/asked")
    (( n > ${until} )) && n=${until}
    echo "$n" ;;`), 0o755);
};

linux("a helper that answers and then ends is not a release that works", t => {
  const { root, install, keep, rollback, names, write } = fixture(t);
  install("v1.0.0");
  keep();
  restarting(root, write, 100000);
  const output = rollback(names(), false);
  assert.match(output, /Rollback failed/);
  assert.doesNotMatch(output, /Both services are active/);
});

linux("a helper that ends once and then stays up is one", t => {
  const { root, install, keep, rollback, names, write } = fixture(t);
  install("v1.0.0");
  keep();
  restarting(root, write, 3);
  assert.match(rollback(names()), /Both services are active/);
  assert.equal(read(root + "/calls").match(/^sleep 2$/gm).length, 1);
});

for (const [what, until, works] of [["keeps ending", 100000, false], ["ends once", 3, true]]) {
  linux(`an update whose new helper ${what} after its first answer ${works ? "is kept" : "goes back"}`, t => {
    const { root, install, update, write } = fixture(t);
    install("v1.0.0");
    restarting(root, write, until, "v1.0.0");
    const { status, text } = update(`sleep() { "${root}/sleep" "$@"; }
journalctl() { echo "the helper's last words"; }
both_stay_up
echo "it works"
update_works`);
    if (works) {
      assert.equal(status, 0, text);
      assert.match(text, /it works/);
      assert.equal(read(root + options), "v2.0.0");
    } else {
      assert.notEqual(status, 0, text);
      assert.match(text, /The account broker does not stay up/);
      assert.match(text, /the helper's last words/);
      assert.match(text, /Going back to/);
      assert.match(text, /this server is back on/);
      assert.equal(read(root + options), "v1.0.0");
    }
  });
}

linux("a slow panel can recover during the health wait", t => {
  const { root, install, keep, rollback, names, tool } = fixture(t);
  install("v1.0.0");
  keep();
  tool("curl", `[[ $(grep -c '^sleep 2$' "${root}/calls") == 2 ]]`);
  assert.match(rollback(names()), /Both services are active/);
  assert.equal(read(root + "/calls").match(/^sleep 2$/gm).length, 2);
});

// The broker says where that is (mailFileRoot in internal/hostaccounts/mailfile.go).
linux("what was unpacked of a cPanel backup file is in no kept release, and going back leaves it", t => {
  const { root, store, install, keep, rollback, names, write } = fixture(t);
  install("v1.0.0");
  const [, where] = read(new URL("../internal/hostaccounts/mailfile.go", import.meta.url)).match(/const mailFileRoot = "(\/var\/lib\/[^"]+)"/);
  const folder = join(where, "d".repeat(32));
  write(`${folder}/shadow`, "info:synthetic-hash:20812::::::\n");
  write(`${folder}/mail/info/cur/1.a:2,S`, "Subject: synthetic\n");
  keep();
  install("v2.0.0");
  const [name] = names();
  rollback(["--restore-state", name]);
  assert.equal(read(root + broker), "v1.0.0");
  assert.equal(names().length, 2);
  const kept = readdirSync(store, { recursive: true }).map(String);
  assert.ok(kept.some(path => path.endsWith("hostaccounts.db")) && !kept.some(path => /(^|\/)(shadow|cur)(\/|$)/.test(path)), kept.join("\n"));
  assert.match(read(`${root}${folder}/shadow`), /synthetic-hash/);
});

linux("records are restored only when they fit the accounts, and made ready before the swap", t => {
  const { root, install, keep, rollback, names, write } = fixture(t);
  install("v1.0.0");
  keep();
  const [name] = names();
  install("v2.0.0");
  write("/calls", "");
  const kept = `${root}/var/lib/sifruno-rollback/${name}/sifruno-broker`;
  assert.match(rollback(["--dry-run", "--restore-state", name]), /WARNING/);
  assert.equal(read(root + "/calls"), `hostbroker --check-state ${kept} --homes /home\n`);

  // Accounts that do not match: refused before anything stops.
  write("/state-answer", "3 shop: made after these records were saved");
  write("/calls", "");
  const refused = rollback(["--restore-state", name], false);
  assert.match(refused, /^shop: made after/m);
  assert.match(refused, /What to do: Go back without --restore-state/);
  assert.doesNotMatch(read(root + "/calls"), /stop/);
  assert.deepEqual(names(), [name]);

  // Neither release knows the check: refused too, and going back without
  // the records still works.
  write("/state-answer", "2 Invalid native broker configuration");
  assert.match(rollback(["--restore-state", name], false), /Neither this release nor the kept one/);
  assert.equal(read(root + broker), "v2.0.0");

  rmSync(root + "/state-answer");
  write("/calls", "");
  rollback(["--restore-state", name]);
  assert.match(read(root + "/calls"), /stop [^]*hostbroker --rebind-state \S+\/\.rollback\.\w+\/new --homes \/home\n[^]*start sifruno-broker/);
  assert.equal(read(root + broker), "v1.0.0");
  assert.ok(existsSync(dirname(root + broker) + "/rebound"), "the copy made ready is the one in place");
  assert.ok(!existsSync(kept + "/rebound"), "the kept copy is unchanged");
});

linux("going back with the current records is refused before anything changes when that release cannot read them", t => {
  const { root, store, install, keep, rollback, names, write } = fixture(t);
  const previews = "/var/lib/sifpanel/state/git-previews/previews.json";
  const list = list => JSON.stringify({ version: 1, websites: { s: { previews: list } } }, null, 2);
  install("v1.0.0");
  keep();
  const [name] = names();
  install("v2.0.0");
  const unchanged = () => {
    for (const file of [ui, panel, broker, options, ...units]) assert.equal(read(root + file), "v2.0.0");
    assert.deepEqual(names(), [name], "a refusal leaves no extra copy");
    assert.match(read(root + "/calls"), /stop [^]*start sifruno-broker\.service sifruno\.service\n$/);
    assert.ok(!existsSync(root + "/off-sifruno.service") && !existsSync(root + "/off-sifruno-broker.service"));
  };

  // The kept release's own checker reads the copy that was just made.
  write("/state-answer", "1 The saved broker state could not be read or changed");
  write("/calls", "");
  const refused = rollback([name], false);
  assert.match(refused, /cannot read this server's records, so nothing changed/);
  assert.match(refused, /What to do: Turn previews of pull requests off on every website, wait until they are gone, and retry/);
  assert.match(read(root + "/calls"), new RegExp(`hostbroker --check-state ${store}/[0-9-]+/sifruno-broker --homes /home\n`));
  unchanged();

  // A release from before the check: refused only while previews are listed.
  write("/state-answer", "2 Invalid native broker configuration");
  write(previews, list([{ number: 7, username: "pv01234567" }]));
  write("/calls", "");
  assert.match(rollback([name], false), /Turn previews of pull requests off/);
  unchanged();

  write(previews, list([]));
  rollback([name]);
  assert.equal(read(root + ui), "v1.0.0");
  assert.equal(read(root + broker), "v2.0.0");
});

for (const [what, body] of [["hangs", "exec /usr/bin/sleep 20"], ["crashes", "kill -SEGV $$"]]) {
  linux(`a kept helper that ${what} at the check stops going back while there are previews`, t => {
    const { root, install, keep, rollback, names, write } = fixture(t);
    const previews = "/var/lib/sifpanel/state/git-previews/previews.json";
    install("v1.0.0");
    keep();
    const [name] = names();
    install("v2.0.0");
    write(`/var/lib/sifruno-rollback/${name}/bin/hostbroker`, `#!/bin/bash\n${body}\n`, 0o755);
    write(previews, JSON.stringify({ version: 1, websites: { s: { previews: [{ number: 7, username: "pv01234567" }] } } }, null, 2));
    write("/calls", "");
    assert.match(rollback([name], false), /cannot read this server's records, so nothing changed/);
    for (const file of [ui, panel, broker, options, ...units]) assert.equal(read(root + file), "v2.0.0");
    assert.deepEqual(names(), [name], "a refusal leaves no extra copy");
    assert.match(read(root + "/calls"), /stop [^]*start sifruno-broker\.service sifruno\.service\n$/);

    rmSync(root + previews);
    rollback([name]);
    assert.equal(read(root + ui), "v1.0.0");
  });
}

linux("an unfinished account change does not stop going back", t => {
  const { root, install, keep, rollback, names, write } = fixture(t);
  install("v1.0.0");
  keep();
  install("v2.0.0");
  write("/state-answer", "3 shop: a change was not finished");
  rollback([names()[0]]);
  assert.equal(read(root + ui), "v1.0.0");
  assert.equal(read(root + broker), "v2.0.0");
});

linux("records that stop fitting after the check leave everything as it was", t => {
  const { root, install, keep, rollback, names, write } = fixture(t);
  install("v1.0.0");
  keep();
  install("v2.0.0");
  // An account made between the check and the stop.
  const path = `/var/lib/sifruno-rollback/${names()[0]}/bin/hostbroker`;
  write(path, `#!/bin/bash\n[[ $1 == --check-state ]] && exit 0\necho "shop: made after"\nexit 3\n`, 0o755);
  write("/calls", "");
  assert.match(rollback(["--restore-state", names()[0]], false), /shop: made after[^]*Recovery copy/);
  for (const file of [ui, panel, broker, options, ...units]) assert.equal(read(root + file), "v2.0.0");
  assert.match(read(root + "/calls"), /start sifruno-broker\.service sifruno\.service\n$/);
});

linux("a failed start says to go back with the records it replaced", t => {
  const { install, keep, rollback, names, write, tool } = fixture(t);
  install("v1.0.0");
  keep();
  install("v2.0.0");
  write("/failed-sifruno.service", "");
  tool("curl", "exit 7");
  const [name] = names();
  const output = rollback(["--restore-state", name], false);
  assert.match(output, /Retry with --restore-state [0-9-]+ to go back\./);
});

linux("an older rollback command is not put back, so undoing a state restore works", t => {
  const { root, install, keep, rollback, names, write } = fixture(t);
  const command = "/usr/local/lib/sifruno/bin/sifruno-rollback";
  install("v1.0.0");
  write(command, "#!/bin/bash\nexit 9\n", 0o755);
  keep();
  install("v2.0.0");
  rollback(["--restore-state", names()[0]]);
  assert.equal(read(root + broker), "v1.0.0");
  assert.equal(read(root + command), read(root + "/bin/sifruno-rollback"));
  // One that can is put back as it was kept.
  write(command, "#!/bin/bash\n# knows --rebind-state\n", 0o755);
  keep();
  const kept = names().at(-1);
  write(command, read(root + "/bin/sifruno-rollback"), 0o755);
  rollback([kept]);
  assert.equal(read(root + command), "#!/bin/bash\n# knows --rebind-state\n");
});

linux("an update that fails goes back to the release from before it, by itself", t => {
  const { root, install, update, names } = fixture(t);
  install("v1.0.0");
  const out = update('die "The broker did not start." "Its log is below." "Read it."');
  assert.equal(out.status, 20, out.text);
  assert.match(out.text, /Going back to Sifruno v1\.0\.0[^]*Both services are active/);
  assert.match(out.text, /The broker did not start\.[^]*this server is back on Sifruno v1\.0\.0/);
  for (const file of [ui, options, ...units, panel, broker]) assert.equal(read(root + file), "v1.0.0", file);
  assert.match(read(`${root}${bin}/sifruno`), /v1\.0\.0/);
  // systemd would refuse the start after the failed ones of the new release.
  assert.match(read(root + "/calls"), /daemon-reload\nreset-failed sifruno-broker\.service sifruno\.service\nstart sifruno-broker\.service\n/);
  // The release that failed can be downloaded again: no copy of it stays.
  assert.equal(names().length, 1);
});

linux("any error after the new programs are in place goes back, not only a refusal the installer words", t => {
  const { root, install, update } = fixture(t);
  install("v1.0.0");
  const out = update("false");
  assert.equal(out.status, 20, out.text);
  assert.equal(read(root + ui), "v1.0.0");
});

linux("an update that works, and one without a start, leave the new release", t => {
  for (const [end, options, status] of [["update_works; false", {}, 1], ["false", { start: "no" }, 1]]) {
    const { root, install, update } = fixture(t);
    install("v1.0.0");
    const out = update(end, options);
    assert.equal(out.status, status, out.text);
    assert.equal(read(root + ui), "v2.0.0");
    assert.doesNotMatch(out.text, /Going back/);
  }
});

linux("a release that did not run before the update is not put back", t => {
  const { root, install, update } = fixture(t);
  install("v1.0.0");
  const out = update("false", { before: `: > "${root}/off-sifruno-broker.service"` });
  assert.equal(out.status, 1, out.text);
  assert.equal(read(root + ui), "v2.0.0");
});

linux("an update that somebody stops is left to be run again, and says how to go back", t => {
  const { root, install, update, names } = fixture(t);
  install("v1.0.0");
  const out = update("kill -TERM $$; sleep 1");
  assert.equal(out.status, 143, out.text);
  assert.ok(out.text.includes(`sifruno-rollback ${names()[0]}`), out.text);
  assert.equal(read(root + ui), "v2.0.0");
});

linux("when going back fails too, the run keeps its own exit status and says both", t => {
  const { root, install, update } = fixture(t);
  install("v1.0.0");
  const out = update("exit 3", { before: `printf '1 damaged\\n' > "${root}/state-answer"` });
  assert.equal(out.status, 3, out.text);
  assert.match(out.text, /damaged[^]*The update failed, and so did going back to Sifruno v1\.0\.0[^]*--restore-state/);
  assert.equal(read(root + ui), "v2.0.0");
  // 20 says that it went back.
  assert.equal(update("exit 20").status, 1);
});

linux("after a run that was stopped half way the files on disk are not taken for a release that works", t => {
  const { root, install, update, names } = fixture(t);
  install("v1.0.0");
  assert.equal(update("kill -TERM $$; sleep 1").status, 143);
  const first = names()[0];
  for (let i = 0; i < 4; i++) {
    const out = update("false", { before: "runs_installed() { return 1; }" });
    assert.equal(out.status, 1, out.text);
    assert.doesNotMatch(out.text, /Going back/);
  }
  // The only copy that ran here outlives the later ones.
  assert.equal(names().length, 3);
  assert.ok(names().includes(first));
  assert.match(read(`${root}/var/lib/sifruno-rollback/${first}/manifest`), /^worked=yes$/m);
});

linux("a service counts as running the installed release only when its process is that program", t => {
  const { root, install } = fixture(t);
  install("v1.0.0");
  const out = cleanBash(["-c", `SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 source ./install.sh
systemctl() { echo "$main"; }
cp /usr/bin/sleep "$BIN_DIR/hostbroker"
"$BIN_DIR/hostbroker" 20 & main=$!
/usr/bin/sleep 0.2
runs_installed unit hostbroker && echo same
install -m 0755 /usr/bin/true "$BIN_DIR/hostbroker"
runs_installed unit hostbroker || echo replaced
kill "$main"; main=0
runs_installed unit hostbroker || echo stopped`], { bash: "/bin/bash", cwd: root, encoding: "utf8", timeout: 15000 });
  assert.equal(out.stdout, "same\nreplaced\nstopped\n", out.stderr);
});

linux("the release put back is left to go on starting when it only is slow", t => {
  const { root, install, update, tool } = fixture(t);
  install("v1.0.0");
  // The new release's services are down when the way back begins, and the panel does not answer in time.
  tool("curl", "exit 7");
  const out = update(`"${root}/systemctl" stop sifruno-broker.service sifruno.service; exit 3`);
  assert.equal(out.status, 3, out.text);
  assert.equal(read(root + ui), "v1.0.0");
  const calls = read(root + "/calls").trim().split("\n").filter(line => /^(start|stop) /.test(line));
  assert.deepEqual(calls.slice(-2), ["start sifruno-broker.service", "start sifruno.service"]);
  assert.doesNotMatch(out.text, /Retry with/);
});

linux("without room for the programs the installer refuses before it replaces one", t => {
  const { root, install } = fixture(t);
  install("v1.0.0");
  const out = cleanBash(["-c", `SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 source ./install.sh
mkdir -p ui; df() { printf 'Filesystem\\n/dev/x 1 1 40 1%% /\\n'; }
KEPT_WORKED=yes START=yes
step_programs`], { bash: "/bin/bash", cwd: root, encoding: "utf8", timeout: 15000 });
  assert.equal(out.status, 1);
  assert.match(out.stderr, /Only 40 MiB are free[^]*Nothing was replaced/);
  assert.doesNotMatch(out.stdout + out.stderr, /Going back/);
});
