import type { LockState } from "./site-backups-api";

// Backup storage this server can only add to: the lines for the storage
// server, built from what the form or the saved storage holds, and the
// state of the last check in words. The state itself comes from the server,
// which asks the storage to delete and listens for the refusal; nothing
// here decides it.

// The clean-up keeps this many days. Storage that only takes new backups
// must be cleaned up by time alone: with a rule such as "keep the last 7",
// someone who broke into this server could add 7 empty backups and have the
// storage server delete the good ones (restic's documentation, "Security
// considerations in append-only mode"). lockedOverdue in
// internal/hostaccounts/backup_lock.go follows this number.
export const lockedKeepDays = 60;

export const lockWords: Record<LockState, { tone: "success" | "danger" | "warning"; label: string }> = {
  locked: { tone: "success", label: "Locked" },
  not_locked: { tone: "danger", label: "Not locked" },
  unknown: { tone: "warning", label: "Not known" },
};

// The one line for authorized_keys. restrict takes away the shell's
// terminal and every forwarding; command= starts rclone for this key
// whatever it asks for. The folder holds only letters, digits and . _ - /
// (checkPath), so it needs no quotes.
export const lockedKeyLine = (publicKey: string, folder: string): string =>
  `restrict,command="/usr/bin/rclone serve restic --stdio --append-only ${folder}" ${publicKey}`;

// The user and the folder, as root. rclone lets the key add a file under any
// name in the folder, so the user's home, whose files are read at a sign-in,
// lies elsewhere, and it is root's: the backup user cannot write there either.
// A user and a folder for each server keep one server out of another's.
const lockedHome = (user: string): string => `/home/${user}`;
export const lockedKeysFile = (user: string): string => `${lockedHome(user)}/.ssh/authorized_keys`;
export const lockedSetUpCommands = (user: string, folder: string): string => [
  `useradd --no-create-home --home-dir ${lockedHome(user)} --user-group --shell /bin/bash ${user}`,
  `install -d -m 750 -o root -g ${user} ${lockedHome(user)} ${lockedHome(user)}/.ssh`,
  `install -d -m 700 -o ${user} ${folder}`,
].join("\n");

// The clean-up's files on the storage server. The password stands under
// /etc, where no folder for the backups may be (checkAddOnlyFolder), so no
// server that adds backups there can read it. The backup user reads it and
// cannot change it. A name in /etc/cron.d holds no dot, or cron leaves it out
// on some systems.
export interface LockedCleanup { passwordFile: string; cronFile: string; passwordCommand: string; cron: string }
export function lockedCleanup(user: string, folder: string): LockedCleanup {
  const name = `${user}${folder}`.replace(/[^A-Za-z0-9]+/g, "-").replace(/^-|-$/g, "");
  const passwordFile = `/etc/sifruno-backup-storage/${name}.password`;
  return {
    passwordFile,
    cronFile: `/etc/cron.d/sifruno-${name}`,
    passwordCommand: `install -d -m 755 /etc/sifruno-backup-storage\ninstall -m 640 -o root -g ${user} /dev/null ${passwordFile}`,
    cron: [
      `RESTIC_REPOSITORY=${folder}`,
      `RESTIC_PASSWORD_FILE=${passwordFile}`,
      `10 12 * * 0 ${user} /usr/bin/restic --no-cache unlock && /usr/bin/restic --no-cache forget --host sifruno --keep-within ${lockedKeepDays}d --prune`,
      "",
    ].join("\n"),
  };
}
