// install.sh's --protect-signins: firewalld and fail2ban, the SSH ports
// opened before firewalld starts, and the broker's --protect-signins. Each
// case runs bash on the installer's own functions
// (SIFRUNO_INSTALL_FUNCTIONS_ONLY=1, so main does not run by itself), with
// the programs it runs replaced by shell functions that log their
// arguments. Nothing is installed or started; it runs as any user.
import assert from "node:assert/strict";
import { chmodSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { cleanBash } from "./clean-bash.mjs";

const installer = fileURLToPath(new URL("./install/install.sh", import.meta.url));
const updater = readFileSync(fileURLToPath(new URL("./install/sifruno-update", import.meta.url)), "utf8");

function sh(script, args = [], path = installer) {
  const result = cleanBash(["-c", `source "$INSTALLER"\n${script}`, "install-protect", ...args], {
    encoding: "utf8",
    env: { SIFRUNO_INSTALL_FUNCTIONS_ONLY: "1", INSTALLER: path },
  });
  return { status: result.status, stdout: result.stdout, stderr: result.stderr };
}

// step_firewall first checks that firewalld's client is an executable file
// at its fixed path, which a machine running these tests need not have. This
// copy of the installer names an executable stand-in in a temporary folder
// instead, and a shell function of that name hands the call to the
// /usr/bin/firewall-cmd stand-in below.
const firewallDir = mkdtempSync(join(tmpdir(), "install-protect-"));
const firewallCmd = join(firewallDir, "firewall-cmd");
writeFileSync(firewallCmd, "#!/bin/sh\nexit 97\n");
chmodSync(firewallCmd, 0o755);
const firewallInstaller = join(firewallDir, "install.sh");
const installerText = readFileSync(installer, "utf8");
assert.ok(installerText.includes("readonly FIREWALL_CMD=/usr/bin/firewall-cmd\n"));
writeFileSync(firewallInstaller, installerText.replace("readonly FIREWALL_CMD=/usr/bin/firewall-cmd\n", `readonly FIREWALL_CMD=${firewallCmd}\n`));
function shFirewall(script) {
  return sh(`${firewallCmd}() { /usr/bin/firewall-cmd "$@"; }\n${script}`, [], firewallInstaller);
}

// Stand-ins, which log their calls on stderr (the installer sends the
// programs' output to /dev/null): rpm finds nothing installed, sshd -T
// prints the ports in $SSHD_PORTS, ss shows no running sshd, firewalld's
// clients log and answer.
const stubs = `
log_call() { echo "CALL $*" >&2; }
rpm() { return 1; }
dnf() { log_call dnf "$@"; }
/usr/sbin/sshd() { [ -n "$SSHD_PORTS\${SSHD_LISTEN:-}" ] || return 1; for p in $SSHD_PORTS; do echo "port $p"; done; for l in \${SSHD_LISTEN:-}; do echo "listenaddress $l"; done; echo "permitrootlogin no"; }
/usr/bin/firewall-offline-cmd() { case "$1" in --get-default-zone) echo "\${DEFAULT_SAVED-public}" ;; --list-all-zones) printf '%b\n' "\${ZONES_SAVED:-public (default)\\n  interfaces: eth0\\n  services: ssh}" ;; *) log_call offline "$@" ;; esac; }
/usr/bin/firewall-cmd() { local last="\${*: -1}" zone; zone="\${*#*--zone=}"; zone="\${zone%% *}"; case "$*" in --get-default-zone) echo public ;; --reload) log_call firewall-cmd --reload; RELOADED=yes ;; *--query-*) [ -z "\${RELOADED:-}" ] || return 0 ;;& --list-all-zones) printf '%b\n' "\${ZONES_RUNNING:-public (default, active)\\n  interfaces: eth0\\n  services: ssh}" ;; *--query-*) case " \${SHUT:-} " in *" $zone "*) return 1 ;; esac; case " $OPEN " in *" \${last##*=} "*) return 0 ;; *) return 1 ;; esac ;; *) log_call firewall-cmd "$@" ;; esac; }
systemctl() { case "$*" in "is-active --quiet firewalld") [ "$RUNNING" = yes ] ;; "is-active --quiet fail2ban") [ -n "\${F2B:-}" ] ;; "try-restart fail2ban.service") log_call systemctl "$@"; [ "\${F2B:-}" != fails ] ;; "enable --now firewalld.service") log_call systemctl "$@"; [ -z "\${START_FAILS:-}" ] || return 1; [ -n "\${STUCK:-}" ] && RUNNING=yes; return 0 ;; *) log_call systemctl "$@" ;; esac; }
/usr/sbin/ss() { :; }
`;

test("--protect-signins is refused with --no-firewall, and is off by default", () => {
  assert.equal(sh('parse_args "$@"; echo "$PROTECT_SIGNINS"').stdout, "no\n");
  assert.equal(sh('parse_args "$@"; echo "$PROTECT_SIGNINS"', ["--protect-signins"]).stdout, "yes\n");
  const both = sh('parse_args "$@"', ["--protect-signins", "--no-firewall"]);
  assert.equal(both.status, 1);
  assert.match(both.stderr, /--protect-signins and --no-firewall were both given\.\n  Why: .*firewalld.*\n  What to do: Leave out one of them/);
});

test("the broker is told that the panel is public, by name, by IP address and without a certificate", () => {
  const unit = (args) => sh('parse_args "$@"; broker_unit 990 nobody | grep ^ExecStart=', args).stdout;
  for (const host of ["panel.acme.io", "203.0.113.10"]) assert.match(unit(["--panel-host", host]), / --web-user nobody --panel-public\n$/, host);
  assert.match(unit(["--panel-host", "panel.acme.io", "--acme-email", "me@acme.io"]), / --panel-host panel\.acme\.io --panel-public\n$/);
  assert.doesNotMatch(unit(["--email", "--mail-host", "mail.acme.io"]), /panel-public/, "the mail server's name alone does not make the panel public");
});

test("the broker gets --protect-signins only when it was given, and an update never passes it", () => {
  const unit = (args) => sh('parse_args "$@"; broker_unit 990 nobody | grep ^ExecStart=', args).stdout;
  assert.match(unit(["--protect-signins"]), / --protect-signins\n$/);
  assert.doesNotMatch(unit([]), /protect-signins/);
  assert.doesNotMatch(sh('parse_args "$@"; install_options_text', ["--protect-signins"]).stdout, /protect/);
  assert.doesNotMatch(updater, /protect/, "sifruno-update has no way to pass it");
});

test("the SSH ports come from sshd -T, and none refuses the option", () => {
  assert.equal(sh(`${stubs}\nSSHD_PORTS="2222 22 2222" ssh_ports`).stdout, "22\n2222\n");
  // "ListenAddress 0.0.0.0:2222": sshd -T still prints "port 22", and the
  // port sshd listens on is in the listenaddress lines.
  assert.equal(sh(`${stubs}\nSSHD_PORTS=22 SSHD_LISTEN="0.0.0.0:2222 [::]:2222 [2001:db8::1]:2200" ssh_ports`).stdout, "22\n2200\n2222\n");
  assert.equal(sh(`${stubs}\nSSHD_LISTEN="0.0.0.0:99999 [::]:x" SSHD_PORTS=2022 ssh_ports`).stdout, "2022\n");
  // The running sshd's ports too (a -p in /etc/sysconfig/sshd), but only
  // root's /usr/sbin/sshd: pid 900 is a program named sshd in a website.
  const ss = `
/usr/sbin/ss() { printf '%s\\n' 'LISTEN 0 128 0.0.0.0:2200 0.0.0.0:* users:(("sshd",pid=812,fd=3))' 'LISTEN 0 128 [::]:22 [::]:* users:(("sshd",pid=812,fd=4))' 'LISTEN 0 128 0.0.0.0:8080 0.0.0.0:* users:(("sshd",pid=900,fd=3))' 'LISTEN 0 128 0.0.0.0:3306 0.0.0.0:* users:(("mariadbd",pid=70,fd=20))'; }
readlink() { case "$1" in /proc/812/exe) echo /usr/sbin/sshd ;; /proc/900/exe) echo /home/site1/sshd ;; esac; }
stat() { echo 0; }
`;
  assert.equal(sh(`${stubs}${ss}\nSSHD_PORTS=22 ssh_ports`).stdout, "22\n2200\n");
  const none = sh(`${stubs}\nid() { echo 0; }\nSSHD_PORTS="" PROTECT_SIGNINS=yes preflight_protect_signins; echo "refusals=$REFUSALS"`);
  assert.match(none.stderr, /REFUSED: --protect-signins: the installer could not read which ports SSH listens on\./);
  assert.match(none.stdout, /refusals=1/);
  const ok = sh(`${stubs}\nid() { echo 0; }\nSSHD_PORTS="22 2222" PROTECT_SIGNINS=yes preflight_protect_signins; echo "refusals=$REFUSALS"`);
  assert.match(ok.stdout, /SSH on TCP 22 and 2222/);
  assert.match(ok.stdout, /refusals=0/);
});

test("with firewalld off, every port and SSH's are opened before firewalld starts", () => {
  const out = sh(`${stubs}\nSSHD_PORTS=2222 RUNNING=no OPEN="2222/tcp" PANEL_HOST=panel.example.com; step_protect_signins; printf '%s\\n' "\${CHANGES[@]}"`);
  assert.equal(out.status, 0, out.stderr);
  const calls = out.stderr.split("\n").filter((line) => line.startsWith("CALL "));
  assert.deepEqual(calls, [
    "CALL dnf -y -q install firewalld fail2ban-server fail2ban-firewalld",
    "CALL offline --zone=public --add-service=http",
    "CALL offline --zone=public --add-service=https",
    "CALL offline --zone=public --add-port=8443/tcp",
    "CALL offline --zone=public --add-port=2222/tcp",
    "CALL systemctl enable --now firewalld.service",
  ]);
  assert.match(out.stdout, /firewalld: http, https and 8443\/tcp and SSH's TCP 2222 opened in zone public, then firewalld enabled and started/);
});

// Two zones: eth0 in the default zone, a source in internal, and trusted
// with nothing bound; the offline client names no zone active.
const twoZones = "public (default)\\n  interfaces: eth0\\n  sources: \\n  services: ssh\\ninternal\\n  interfaces: \\n  sources: 10.0.0.0/8\\n  services: ssh\\ntrusted\\n  interfaces: \\n  sources: \\n  services: ";

test("with firewalld off, every zone in use is opened and checked", () => {
  const out = sh(`${stubs}\nZONES_SAVED="${twoZones}" ZONES_RUNNING="${twoZones.replace("public (default)", "public (default, active)").replace("internal", "internal (active)")}" SSHD_PORTS=2222 RUNNING=no OPEN="2222/tcp"; step_protect_signins; printf '%s\\n' "\${CHANGES[@]}"`);
  assert.equal(out.status, 0, out.stderr);
  const calls = out.stderr.split("\n").filter((line) => line.startsWith("CALL offline"));
  assert.deepEqual(calls, [
    "CALL offline --zone=internal --add-service=http", "CALL offline --zone=internal --add-service=https", "CALL offline --zone=internal --add-port=2222/tcp",
    "CALL offline --zone=public --add-service=http", "CALL offline --zone=public --add-service=https", "CALL offline --zone=public --add-port=2222/tcp",
  ]);
  assert.match(out.stdout, /opened in zone internal and public, then firewalld enabled and started/);
  // NetworkManager put eth1 in zone work, which shuts SSH out: stopped again.
  const work = sh(`${stubs}\nZONES_SAVED="${twoZones}" ZONES_RUNNING="${twoZones}\\nwork (active)\\n  interfaces: eth1\\n  services: " SHUT=work SSHD_PORTS=2222 RUNNING=no OPEN="2222/tcp"; step_protect_signins`);
  assert.equal(work.status, 1);
  assert.match(work.stderr, /CALL systemctl disable --now firewalld.service/);
  assert.match(work.stderr, /firewalld started without letting SSH in on port 2222 in zone work, so the installer stopped it again\./);
  // No default zone in the listing: nothing is opened or started.
  const none = sh(`${stubs}\nZONES_SAVED="internal\\n  services: ssh" SSHD_PORTS=2222 RUNNING=no OPEN="2222/tcp"; step_protect_signins`);
  assert.equal(none.status, 1);
  assert.doesNotMatch(none.stderr, /CALL (offline|systemctl)/);
  assert.match(none.stderr, /did not list its zones/);
});

test("firewalld 1.3 on AlmaLinux 9.9, never started: the zone --get-default-zone names is opened", () => {
  // Its offline client marks no zone in the list, and no interface is bound yet.
  const unmarked = "block\\n  interfaces: \\n  sources: \\n  services: \\npublic\\n  interfaces: \\n  sources: \\n  services: cockpit dhcpv6-client ssh\\ntrusted\\n  interfaces: \\n  sources: \\n  services: ";
  const out = sh(`${stubs}\nZONES_SAVED="${unmarked}" SSHD_PORTS=22 RUNNING=no OPEN="22/tcp"; step_protect_signins; printf '%s\\n' "\${CHANGES[@]}"`);
  assert.equal(out.status, 0, out.stderr);
  const calls = out.stderr.split("\n").filter((line) => line.startsWith("CALL offline"));
  assert.deepEqual(calls, ["CALL offline --zone=public --add-service=http", "CALL offline --zone=public --add-service=https", "CALL offline --zone=public --add-port=22/tcp"]);
  assert.match(out.stdout, /opened in zone public, then firewalld enabled and started/);
  // A default zone that is not in the list, or one not named: nothing is opened or started.
  for (const name of ["home", ""]) {
    const refused = sh(`${stubs}\nZONES_SAVED="${unmarked}" DEFAULT_SAVED="${name}" SSHD_PORTS=22 RUNNING=no OPEN="22/tcp"; step_protect_signins`);
    assert.equal(refused.status, 1, name);
    assert.doesNotMatch(refused.stderr, /CALL (offline|systemctl)/);
    assert.match(refused.stderr, /did not list its zones\.\n  Why: .*--get-default-zone failed, or the default zone is not in the list/);
  }
});

test("a firewalld that starts without letting SSH in is stopped again", () => {
  const out = sh(`${stubs}\nSSHD_PORTS=2222 RUNNING=no OPEN=""; step_protect_signins`);
  assert.equal(out.status, 1);
  assert.match(out.stderr, /CALL systemctl disable --now firewalld.service/);
  assert.match(out.stderr, /firewalld started without letting SSH in on port 2222 in zone public, so the installer stopped it again\./);
});

test("a firewalld that will not stop again is not reported as stopped", () => {
  const out = sh(`${stubs}\nSSHD_PORTS=2222 RUNNING=no STUCK=yes OPEN=""; step_protect_signins`);
  assert.equal(out.status, 1);
  assert.match(out.stderr, /CALL systemctl disable --now firewalld.service/);
  assert.doesNotMatch(out.stderr, /stopped it again/);
  assert.match(out.stderr, /firewalld started without letting SSH in on port 2222 in zone public, and the installer could not stop it again: firewalld may still be running and shutting SSH out\.\n  Why: .*\n  What to do: Keep this SSH session open and run systemctl disable --now firewalld.service/);
  // systemctl could not start it: stopped again, and said so.
  const start = sh(`${stubs}\nSSHD_PORTS=2222 RUNNING=no START_FAILS=yes OPEN="2222/tcp"; step_protect_signins`);
  assert.equal(start.status, 1);
  assert.match(start.stderr, /firewalld did not start, so the installer stopped it again\./);
});

// firewall-cmd --reload drops fail2ban's blocks (runtime rich rules): when
// step_firewall reloads, a running fail2ban restarts, which blocks again
// what its database holds.
test("a firewalld reload is followed by a restart of a running fail2ban", () => {
  const out = shFirewall(`${stubs}\nRUNNING=yes OPEN="" F2B=yes; step_firewall`);
  assert.equal(out.status, 0, out.stderr);
  assert.match(out.stderr, /CALL firewall-cmd --reload\n(.*\n)*CALL systemctl try-restart fail2ban.service/);
  const off = shFirewall(`${stubs}\nRUNNING=yes OPEN=""; step_firewall`);
  assert.equal(off.status, 0, off.stderr);
  assert.doesNotMatch(off.stderr, /try-restart/);
  const fails = shFirewall(`${stubs}\nRUNNING=yes OPEN="" F2B=fails; step_firewall`);
  assert.equal(fails.status, 0, fails.stderr);
  assert.match(fails.stderr + fails.stdout, /fail2ban did not restart after firewalld reloaded/);
  // Nothing missing: no reload, no restart.
  const none = shFirewall(`${stubs}\nRUNNING=yes RELOADED=yes F2B=yes; step_firewall`);
  assert.doesNotMatch(none.stderr, /--reload|try-restart/);
});

test("with firewalld on, only SSH's missing ports are added, saved and running", () => {
  const out = sh(`${stubs}\nSSHD_PORTS="22 2222" RUNNING=yes OPEN="22/tcp"; step_protect_signins`);
  assert.equal(out.status, 0, out.stderr);
  const calls = out.stderr.split("\n").filter((line) => line.startsWith("CALL "));
  assert.deepEqual(calls, [
    "CALL dnf -y -q install firewalld fail2ban-server fail2ban-firewalld",
    "CALL firewall-cmd --permanent --zone=public --add-port=2222/tcp",
    "CALL firewall-cmd --zone=public --add-port=2222/tcp",
  ]);
  // In every zone in use, with the panel's port.
  const two = sh(`${stubs}\nZONES_RUNNING="${twoZones.replace("public (default)", "public (default, active)")}" SSHD_PORTS=22 RUNNING=yes OPEN="22/tcp" PANEL_HOST=panel.example.com; step_protect_signins`);
  assert.equal(two.status, 0, two.stderr);
  assert.deepEqual(two.stderr.split("\n").filter((line) => line.startsWith("CALL firewall-cmd --permanent")), [
    "CALL firewall-cmd --permanent --zone=internal --add-port=8443/tcp", "CALL firewall-cmd --permanent --zone=public --add-port=8443/tcp",
  ]);
});
