// The lines for storage this server can only add to; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const locked = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(read("./locked-storage.ts"), { mode: "transform" })).toString("base64")}`);

test("the key's line starts rclone for this key alone and lets it only add", () => {
  const line = locked.lockedKeyLine("ssh-ed25519 AAAA sifruno-backup", "/srv/backups/web1");
  assert.equal(line, 'restrict,command="/usr/bin/rclone serve restic --stdio --append-only /srv/backups/web1" ssh-ed25519 AAAA sifruno-backup');
  assert.doesNotMatch(line, /\n/);
});

test("the user's home belongs to root and lies outside the backups' folder", () => {
  const lines = locked.lockedSetUpCommands("sifbackup", "/srv/backups/web1").split("\n");
  assert.deepEqual(lines, [
    "useradd --no-create-home --home-dir /home/sifbackup --user-group --shell /bin/bash sifbackup",
    "install -d -m 750 -o root -g sifbackup /home/sifbackup /home/sifbackup/.ssh",
    "install -d -m 700 -o sifbackup /srv/backups/web1",
  ]);
  assert.equal(locked.lockedKeysFile("sifbackup"), "/home/sifbackup/.ssh/authorized_keys");
});

test("the clean-up keeps by days alone and runs as the storage's user", () => {
  const { cron, cronFile, passwordFile, passwordCommand } = locked.lockedCleanup("sifbackup", "/srv/backups/web-1.example");
  // Under /etc, where no folder this server adds to may be: another
  // server's folder on the same storage can never hold it.
  assert.equal(passwordFile, "/etc/sifruno-backup-storage/sifbackup-srv-backups-web-1-example.password");
  assert.equal(passwordCommand, `install -d -m 755 /etc/sifruno-backup-storage\ninstall -m 640 -o root -g sifbackup /dev/null ${passwordFile}`);
  // cron leaves out a file with a dot in its name.
  assert.match(cronFile, /^\/etc\/cron\.d\/[A-Za-z0-9-]+$/);
  assert.equal(cronFile, "/etc/cron.d/sifruno-sifbackup-srv-backups-web-1-example");
  const lines = cron.split("\n");
  assert.deepEqual(lines.slice(0, 2), ["RESTIC_REPOSITORY=/srv/backups/web-1.example", `RESTIC_PASSWORD_FILE=${passwordFile}`]);
  assert.match(lines[2], /^10 12 \* \* 0 sifbackup \/usr\/bin\/restic --no-cache unlock && \/usr\/bin\/restic --no-cache forget --host sifruno --keep-within 60d --prune$/);
  assert.equal(cron.endsWith("\n"), true, "cron reads a last line only when it ends");
  // A rule that counts lets an attacker's own backups push out the good ones.
  assert.doesNotMatch(cron, /--keep-(last|hourly|daily|weekly|monthly|yearly)|%|--retry-lock/);
});

test("the server counts a backup as left over by the same number of days", () => {
  const go = read("../../../internal/hostaccounts/backup_lock.go");
  const days = Number(/lockedOverdue = (\d+) \* 24 \* time\.Hour/.exec(go)?.[1]);
  assert.ok(days > locked.lockedKeepDays + 7 && days <= locked.lockedKeepDays + 10, `${days}`);
  // And the backups carry the host the clean-up asks for.
  assert.match(read("../../../internal/hostaccounts/backup.go"), /backupHost\s+= "sifruno"/);
});

test("the three answers have three looks and three words", () => {
  const words = Object.values(locked.lockWords);
  assert.equal(new Set(words.map((w) => w.tone)).size, 3);
  assert.deepEqual(words.map((w) => w.label), ["Locked", "Not locked", "Not known"]);
});

test("the installation guide has the same lines", () => {
  const guide = read("../../../docs/installation.md");
  const folder = "/srv/backups/this-server", { cron, cronFile, passwordCommand } = locked.lockedCleanup("sifbackup", folder);
  for (const text of [locked.lockedKeyLine("ssh-ed25519 THE-KEY-THE-PAGE-SHOWS", folder), locked.lockedKeysFile("sifbackup"), ...locked.lockedSetUpCommands("sifbackup", folder).split("\n"), ...passwordCommand.split("\n"), cronFile, cron]) assert.ok(guide.includes(text), text);
});
