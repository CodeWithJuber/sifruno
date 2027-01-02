// install.sh's step_start: the order in which a run that changed files stops
// and starts the panel and the account broker. bash runs the installer's own
// function with stand-ins for systemctl, curl and the clock; nothing on this
// machine is started or stopped, and it runs as any user.
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { cleanBash } from "./clean-bash.mjs";

const source = readFileSync(new URL("./install/install.sh", import.meta.url), "utf8");

// run starts step_start with the units that are ACTIVE, and answers what it
// asked systemctl to do. FAILS is a command that systemctl refuses.
function run({ active, needed, fails = "", socket = true }) {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-restart-"));
  try {
    const line = /^readonly BROKER_SOCKET=.*$/m;
    assert.match(source, line);
    const copy = join(dir, "install.sh"), log = join(dir, "log"), sock = join(dir, "broker.sock");
    writeFileSync(copy, source.replace(line, `readonly BROKER_SOCKET='${sock}'`));
    writeFileSync(log, "");
    const script = `
      . "$1"
      declare -A up=(); for u in $ACTIVE; do up[$u]=1; done
      systemctl() {
        case "$1" in
          is-enabled) return 0 ;;
          is-failed) return 0 ;;
          is-active) [ -n "\${up[$3]:-}" ]; return ;;
          show) echo 990; return ;; # asks for the process, and changes nothing
        esac
        echo "$*" >>"$LOG"
        [ "$*" != "$FAILS" ] || return 1
        case "$1" in stop) unset "up[$2]" ;; start | restart) up[\${*: -1}]=1 ;; esac
      }
      curl() { [ -n "\${up[$PANEL_UNIT]:-}" ]; }
      journalctl() { :; }; id() { echo 990; }; sleep() { :; }
      broker_state_fresh() { return 1; }
      RESTART_NEEDED="$NEEDED"
      step_start`;
    const server = socket ? `python3 -c 'import socket,sys; socket.socket(socket.AF_UNIX).bind(sys.argv[1])' '${sock}'; ` : "";
    const out = cleanBash(["-c", server + script, "test", copy], { encoding: "utf8", env: { SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1", ACTIVE: active, NEEDED: needed, FAILS: fails, LOG: log } });
    return { status: out.status, asked: readFileSync(log, "utf8").trim().split("\n").filter(Boolean), stderr: out.stderr };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}
const panel = "sifruno.service", broker = "sifruno-broker.service";
const both = `${broker} ${panel}`;

test("new files: the panel stops, which finishes a website being made, before the broker restarts", () => {
  const out = run({ active: both, needed: "yes" });
  assert.equal(out.status, 0, out.stderr);
  assert.deepEqual(out.asked, [`stop ${panel}`, `reset-failed ${broker}`, `restart ${broker}`, `reset-failed ${panel}`, `start ${panel}`]);
});

test("nothing changed: neither is touched", () => {
  const out = run({ active: both, needed: "no" });
  assert.equal(out.status, 0, out.stderr);
  assert.deepEqual(out.asked.filter((call) => !call.startsWith("reset-failed ")), []);
});

test("a first install starts the broker, then the panel", () => {
  const out = run({ active: "", needed: "yes" });
  assert.equal(out.status, 0, out.stderr);
  assert.deepEqual(out.asked, [`reset-failed ${broker}`, `start ${broker}`, `reset-failed ${panel}`, `start ${panel}`]);
});

test("a broker that does not come back leaves the panel running, to say so", () => {
  for (const [name, broken] of [["its restart fails", { fails: `restart ${broker}` }], ["its socket does not appear", { socket: false }]]) {
    const out = run({ active: both, needed: "yes", ...broken });
    assert.notEqual(out.status, 0, name);
    assert.deepEqual(out.asked, [`stop ${panel}`, `reset-failed ${broker}`, `restart ${broker}`, `start --no-block ${panel}`], name);
    assert.match(out.stderr, /broker/, name);
  }
});

test("the panel's unit gives a stop longer than the panel waits for a website", () => {
  const unit = /^panel_unit\(\) \{[^]*?^\}$/m.exec(source)[0];
  const main = readFileSync(new URL("../cmd/sifruno/main.go", import.meta.url), "utf8");
  const wait = Number(/^const settleWait = (\d+) \* time\.Second$/m.exec(main)[1]);
  assert.ok(Number(/^TimeoutStopSec=(\d+)$/m.exec(unit)[1]) >= wait + 10);
});
