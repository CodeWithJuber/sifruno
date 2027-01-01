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

export const lockedFolderCommand = (user: string, folder: string): string => `install -d -m 700 -o ${user} ${folder}`;

// The clean-up's files on the storage server. The password stands beside
// the folder, so it is not inside what rclone opens, and two servers that
// back up to one storage server have one each. A name in /etc/cron.d holds
// no dot, or cron leaves it out on some systems.
export interface LockedCleanup { passwordFile: string; cronFile: string; passwordCommand: string; cron: string }
export function lockedCleanup(user: string, folder: string): LockedCleanup {
  const passwordFile = `${folder}.password`;
  return {
    passwordFile,
    cronFile: `/etc/cron.d/sifruno-${folder.slice(1).replace(/[^A-Za-z0-9]+/g, "-").replace(/^-|-$/g, "")}`,
    passwordCommand: `install -m 600 -o ${user} /dev/null ${passwordFile}`,
    cron: [
      `RESTIC_REPOSITORY=${folder}`,
      `RESTIC_PASSWORD_FILE=${passwordFile}`,
      `10 12 * * 0 ${user} /usr/bin/restic --no-cache unlock && /usr/bin/restic --no-cache forget --host sifruno --keep-within ${lockedKeepDays}d --prune`,
      "",
    ].join("\n"),
  };
}
