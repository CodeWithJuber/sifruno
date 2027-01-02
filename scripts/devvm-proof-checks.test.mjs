// A dev VM proof's check must not be able to pass on nothing.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const read = (name) => readFileSync(fileURLToPath(new URL(`devvm/proofs/${name}`, import.meta.url)), "utf8");
const guest = read("panelctl-websites.guest.sh");

test("the panelctl proof's absent check fails when it cannot look", () => {
  const absent = guest.match(/^absent\(\) .*$/m)?.[0];
  assert.ok(absent, "the absent function");
  const dir = mkdtempSync(join(tmpdir(), "sifruno-proof-"));
  const passes = (...files) => spawnSync("bash", ["-c", `${absent}\nabsent "$@"`, "bash", ...files]).status === 0;
  try {
    const [word, clean, leaked, empty, gone] = ["word", "clean", "leaked", "empty", "gone"].map((name) => join(dir, name));
    writeFileSync(word, "secret-word\n");
    writeFileSync(clean, "nothing here\n");
    writeFileSync(leaked, "a secret-word here\n");
    writeFileSync(empty, "");
    assert.equal(passes(word, clean), true);
    assert.equal(passes(word, leaked), false);
    assert.equal(passes(word, clean, gone), false);
    assert.equal(passes(empty, clean), false);
    assert.equal(passes(gone, clean), false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the terminal proof's search fails on a place that is empty, gone or holds the word", () => {
  const script = read("terminal.guest.sh");
  const [absent, holds] = ["absent", "holds"].map((name) => script.match(new RegExp(`^${name}\\(\\) .*$`, "m"))?.[0]);
  assert.ok(absent && holds, "the two functions");
  const dir = mkdtempSync(join(tmpdir(), "sifruno-proof-"));
  const passes = (words, ...places) => spawnSync("bash", ["-c", `${absent}\n${holds}\nholds "\${@:2}" && absent "$@"`, "bash", words, ...places]).status === 0;
  try {
    const [words, clean, leaked, empty, gone] = ["words", "clean", "leaked", "empty", "gone"].map((name) => join(dir, name));
    writeFileSync(words, "typed-word\ndHlwZWQtd29yZA==\n");
    for (const place of [clean, leaked, empty]) mkdirSync(join(place, "below"), { recursive: true });
    writeFileSync(join(clean, "below", "log"), "nothing here\n");
    writeFileSync(join(leaked, "below", "log"), Buffer.concat([Buffer.from([0, 255, 10]), Buffer.from('{"data":"dHlwZWQtd29yZA=="}')]));
    assert.equal(passes(words, clean), true);
    assert.equal(passes(words, leaked), false);
    assert.equal(passes(words, clean, leaked), false);
    assert.equal(passes(words, empty), false);
    assert.equal(passes(words, clean, gone), false);
    assert.equal(passes(gone, clean), false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the terminal proof's killed broker counts only when it left something", () => {
  const found = read("terminal.qa.mjs").match(/^const leftByKilled = (.*);$/m)?.[1];
  assert.ok(found, "the leftByKilled function");
  const left = new Function(`return ${found}`)();
  const says = (without) => `before: scopes 1 sleep 2\nwithout a broker: ${without}\nwith the next: scopes 0 sleep 0\n`;
  assert.equal(left(says("scopes 1 sleep 2")), true);
  assert.equal(left(says("scopes 1 sleep 1")), true);
  assert.equal(left(says("scopes 0 sleep 0")), false);
  assert.equal(left(says("scopes 1 sleep 0")), false);
  assert.equal(left("before: scopes 1 sleep 2\nwith the next: scopes 0 sleep 0\n"), false);
});

test("the terminal, services, folder-guard, security-waf, own-certificate, security-malware, security-advice and status-page proofs end in the guest what a failed run left there", () => {
  const script = readFileSync(fileURLToPath(new URL("devvm/proof.sh", import.meta.url)), "utf8");
  const branch = script.match(/^ {2}customer-login \| .*\| terminal \| container \| folder-guard \| security-malware\)\n[\s\S]*?^ {4};;$/m)?.[0] ?? "";
  // The lines that set the way out, as the script has them, in their order.
  const lines = branch.split("\n").filter((line) => /^ *(finish=|script=|tunnel_\w+=""|trap |if \[ "\$proof" = terminal \] \|\| \[ "\$proof" = services \] \|\| \[ "\$proof" = folder-guard \] \|\| \[ "\$proof" = security-waf \](?: \|\| \[ "\$proof" = [\w-]+ \])*; then finish=)/.test(line) && !/git-deploy/.test(line));
  assert.ok(lines.some((line) => /^ *trap .* EXIT$/.test(line)), "the EXIT trap");
  const dir = mkdtempSync(join(tmpdir(), "sifruno-proof-"));
  // Ends as a failed command does, with a vm.sh that writes down its call.
  const asked = (proof) => {
    const calls = join(dir, `${proof}-calls`), stage = join(dir, `${proof}-stage`);
    mkdirSync(stage);
    // A tunnel that a restart of the VM has ended must not stop the clean-up.
    writeFileSync(join(stage, "tunnels"), "999999999\n");
    writeFileSync(join(dir, "vm.sh"), `#!/bin/sh\necho "$*" >> "$CALLS"\n`, { mode: 0o755 });
    writeFileSync(calls, "");
    const run = spawnSync("bash", ["-c", `set -euo pipefail\n${lines.join("\n")}\nfalse`], { env: { ...process.env, HERE: dir, CALLS: calls, proof, stage }, encoding: "utf8" });
    assert.equal(run.status, 1, run.stderr);
    assert.equal(existsSync(stage), false, "the run's own folder is gone");
    return readFileSync(calls, "utf8");
  };
  try {
    assert.equal(asked("terminal"), "ssh /opt/sifruno-proof/terminal.guest.sh finish\n");
    assert.equal(asked("services"), "ssh /opt/sifruno-proof/services.guest.sh finish\n");
    assert.equal(asked("folder-guard"), "ssh /opt/sifruno-proof/folder-guard.guest.sh finish\n");
    assert.equal(asked("security-waf"), "ssh /opt/sifruno-proof/security-waf.guest.sh finish\n");
    assert.equal(asked("own-certificate"), "ssh /opt/sifruno-proof/own-certificate.guest.sh finish\n");
    assert.equal(asked("security-malware"), "ssh /opt/sifruno-proof/security-malware.guest.sh finish\n");
    assert.equal(asked("security-advice"), "ssh /opt/sifruno-proof/security-advice.guest.sh finish\n");
    assert.equal(asked("status-page"), "ssh /opt/sifruno-proof/status-page.guest.sh finish\n");
    assert.equal(asked("customer-login"), "");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the automatic AI help proof's search fails on no words and on a place that is empty, gone or holds one", () => {
  const absent = read("aihelp-auto.guest.sh").match(/^absent\(\) .*$/m)?.[0];
  assert.ok(absent, "the absent function");
  const dir = mkdtempSync(join(tmpdir(), "sifruno-proof-"));
  const passes = (...args) => spawnSync("bash", ["-c", `${absent}\nabsent "$@"`, "bash", ...args]).status === 0;
  try {
    const [words, none, clean, leaked, empty, gone] = ["words", "none", "clean", "leaked", "empty", "gone"].map((name) => join(dir, name));
    writeFileSync(words, "planted-word\nother-word\n");
    writeFileSync(none, "");
    for (const place of [clean, leaked, empty]) mkdirSync(place);
    writeFileSync(join(clean, "log"), "nothing here\n");
    writeFileSync(join(leaked, "log"), "a planted-word here\n");
    assert.equal(passes(words, clean), true);
    assert.equal(passes(words, join(clean, "log")), true);
    assert.equal(passes(words, leaked), false);
    assert.equal(passes(words, clean, leaked), false);
    assert.equal(passes(words, empty), false);
    assert.equal(passes(words, clean, gone), false);
    assert.equal(passes(none, clean), false);
    assert.equal(passes(gone, clean), false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the automatic AI help proof deletes the websites it made, and says so when it could not", () => {
  const script = read("aihelp-auto.guest.sh");
  const functions = [/^account\(\) \{[\s\S]*?"\$1"; \}$/m, /^remove\(\) \{\n[\s\S]*?^\}$/m].map((form) => script.match(form)?.[0]);
  assert.ok(functions.every(Boolean), "the account and remove functions");
  const dir = mkdtempSync(join(tmpdir(), "sifruno-proof-"));
  // drive stands in for the broker: LIST is what it lists, SAYS its refusal.
  const run = ({ list, says = "", made = "" }) => {
    writeFileSync(join(dir, "calls"), "");
    if (made) writeFileSync(join(dir, "website-a"), made); else rmSync(join(dir, "website-a"), { force: true });
    const said = spawnSync("bash", ["-uc", `fails=0
pass() { echo "PASS  $1"; }
fail() { echo "FAIL  $1"; fails=$((fails + 1)); }
check() { local what="$1"; shift; if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi; }
sleep() { :; }
drive() { if [ "$1" = list ]; then [ -n "$LIST" ] && printf %s "$LIST"; return; fi; echo "$*" >>"$work/calls"; [ -z "$SAYS" ] || { echo "$SAYS" >&2; return 1; }; }
${functions.join("\n")}
remove shop.proof.test
exit "$fails"`], { env: { ...process.env, work: dir, TRASH: join(dir, "trash"), LIST: list, SAYS: says }, encoding: "utf8" });
    return { status: said.status, out: said.stdout, err: said.stderr, calls: readFileSync(join(dir, "calls"), "utf8") };
  };
  const site = (domain, id) => ({ domain, id, username: `no-such-user-${id}`, revision: 7 });
  const both = JSON.stringify([site("other.example", "one"), site("shop.proof.test", "two")]);
  try {
    const done = run({ list: both, made: "no-such-user-two two shop.proof.test\n" });
    assert.deepEqual([done.status, done.calls, done.err], [0, "delete --id two --revision 7 --reason AI help proof done\n", ""]);
    assert.equal(done.out.match(/^PASS /gm).length, 3);
    const refused = run({ list: both, says: "rejected" });
    assert.equal(refused.status, 1);
    assert.match(refused.out, /^FAIL .*shop\.proof\.test: rejected$/m);
    // Made, and not there to be deleted; and a broker that does not answer.
    for (const without of [{ list: "[]", made: "u two shop.proof.test\n" }, { list: "" }]) {
      const { status, calls, out } = run(without);
      assert.deepEqual([status, calls], [1, ""], out);
    }
    // Never made, when the run stopped before that: said, and not passed.
    const never = run({ list: "[]" });
    assert.deepEqual([never.status, never.calls, never.out], [0, "", "  the website shop.proof.test was not made\n"]);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the automatic AI help proof removes only a folder that a proof made, by its full name", () => {
  const folder = read("aihelp-auto.guest.sh").match(/^panel_folder\(\) .*$/m)?.[0];
  assert.ok(folder, "the panel_folder function");
  const passes = (path) => spawnSync("bash", ["-c", `${folder}\npanel_folder "$1"`, "bash", path]).status === 0;
  assert.equal(passes("/var/lib/sifpanel/customers-20261227T101112Z"), true);
  for (const path of ["", "/", "/var/lib/sifpanel", "/var/lib/sifpanel/", "/var/lib/sifpanel/customers-*", "/var/lib/sifpanel/customers-20261227T101112Z/..", "/var/lib/sifpanel/customers-20261227T101112Z /", "/var/lib/sifpanel/state"]) assert.equal(passes(path), false, path);
  // Both ways out give it: the last step, and the trap of a run that stopped.
  const branch = readFileSync(fileURLToPath(new URL("devvm/proof.sh", import.meta.url)), "utf8").match(/^ {2}aihelp-auto\)\n[\s\S]*?^ {4};;$/m)?.[0] ?? "";
  assert.match(branch, /^ {4}guest="\/var\/lib\/sifpanel\/customers-\$stamp"$/m);
  assert.match(branch, /^ {4}trap .*aihelp-auto\.guest\.sh finish \$work \$guest".* EXIT$/m);
  assert.match(branch, /^ {6}"\$stage\/guest" finish "\$guest" \|\| touch "\$stage\/failed"$/m);
});

test("the webhooks proof checks signatures, and looks and cleans up as the one it is made after", () => {
  const script = read("webhooks.guest.sh"), other = read("aihelp-auto.guest.sh");
  for (const form of [/^absent\(\) .*$/m, /^panel_folder\(\) .*$/m]) assert.equal(script.match(form)?.[0], other.match(form)?.[0]);
  const branch = readFileSync(fileURLToPath(new URL("devvm/proof.sh", import.meta.url)), "utf8").match(/^ {2}webhooks\)\n[\s\S]*?^ {4};;$/m)?.[0] ?? "";
  assert.match(branch, /^ {4}guest="\/var\/lib\/sifpanel\/customers-\$stamp"$/m);
  assert.match(branch, /^ {4}trap .*webhooks\.guest\.sh finish \$work \$guest".* EXIT$/m);
  assert.match(branch, /^ {6}"\$stage\/guest" finish "\$guest" \|\| touch "\$stage\/failed"$/m);
  // The receiver's own check, on the specification's vector: which of the
  // secrets it knows signed a message.
  const receiver = script.match(/<<'PY'\n([\s\S]*?)\n\n\nclass Handler/)?.[1];
  assert.ok(receiver, "the receiver's signature check");
  const vector = readFileSync(fileURLToPath(new URL("../internal/webhooks/webhooks_test.go", import.meta.url)), "utf8");
  const [secret, id, signature] = [/"(whsec_[^"]+)"/, /"(msg_p5[^"]+)"/, /"(v1,g0hM9[^"]+)"/].map((form) => vector.match(form)[1]);
  const dir = mkdtempSync(join(tmpdir(), "sifruno-proof-"));
  const signers = (secrets, signature, body = '{"test": 2432232314}') => {
    writeFileSync(join(dir, "secrets"), secrets.map((one) => `${one}\n`).join(""));
    const headers = { "webhook-id": id, "webhook-timestamp": "1614265330", "webhook-signature": signature };
    const run = spawnSync("python3", ["-c", `${receiver}\nprint(json.dumps(signed_with(json.loads(sys.argv[1]), sys.argv[2].encode())))`, JSON.stringify(headers), body], { cwd: dir, encoding: "utf8" });
    assert.equal(run.status, 0, run.stderr);
    return JSON.parse(run.stdout);
  };
  const another = `whsec_${Buffer.alloc(24).toString("base64")}`;
  try {
    assert.deepEqual(signers([secret], signature), [[0], 1]);
    assert.deepEqual(signers([another, secret], `v1,AAAA ${signature}`), [[1], 2]);
    assert.deepEqual(signers([another], signature), [[], 1]);
    assert.deepEqual(signers([secret], signature, "{}"), [[], 1]);
    assert.deepEqual(signers([secret], ""), [[], 1]);
    assert.deepEqual(signers([], signature), [[], 1]);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the mail-auto proof counts no letters as none only when the mailbox was read", () => {
  const script = read("mail-auto.guest.sh");
  const [got, within, none] = ["got", "within", "none"].map((name) => script.match(new RegExp(`^${name}\\(\\) \\{[\\s\\S]*?^\\}`, "m"))?.[0]);
  assert.ok(got && within && none, "the three functions");
  const letter = (folder, subject) => JSON.stringify({ folder, subject });
  const run = (said, call) => spawnSync("bash", ["-c", `SETTLE=0; dir=/nowhere
sleep() { :; }; at() { echo "$1"; }; pass() { echo PASS; }; fail() { echo FAIL; }
client() { printf '%s' "$SAID"; }
${got}\n${within}\n${none}\n${call}`], { env: { ...process.env, SAID: said } });
  const answer = (said, call) => run(said, call).stdout.toString().trim();
  const two = `${letter("INBOX", "Away 1: a")}\n${letter("Junk Mail", "Away 1: a")}\n${letter("INBOX", "Away 2: b")}\nend\n`;
  assert.equal(answer(two, 'got anna INBOX "Away 1:"'), "1");
  assert.equal(answer("no messages\n", 'got anna INBOX "Away 1:"'), "?");
  assert.equal(answer("end\n", 'none x anna 1'), "PASS");
  assert.equal(answer(two, 'none x anna 1'), "FAIL");
  assert.equal(answer("", 'none x anna 1'), "FAIL");
  assert.equal(run(two, 'within anna INBOX "Away 2:" 1').status, 0);
  assert.notEqual(run(two, 'within anna INBOX "Away" 1').status, 0);
  assert.notEqual(run("", 'within anna INBOX "Away 2:" 1').status, 0);
});
