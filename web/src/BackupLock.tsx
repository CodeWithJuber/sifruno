import { useState } from "react";
import type { ReactNode } from "react";
import { LoaderCircle, TriangleAlert } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRow } from "@/components/setting-row";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { StatusLight } from "@/components/ui/status-light";
import { formatDateTime, formatNumber } from "@/lib/format";
import { lockedCleanup, lockedKeepDays, lockedKeyLine, lockedKeysFile, lockedSetUpCommands, lockWords } from "@/lib/locked-storage";
import { checkAddOnlyFolder, checkPath, checkStorageLock, checkUser, formatBytes } from "@/lib/site-backups-api";
import type { BackupStorage, BackupTarget, StorageLock, StorageStored } from "@/lib/site-backups-api";
import { CopyButton, problemFrom, TechnicalDetails } from "@/BackupParts";
import type { Problem } from "@/BackupParts";

// Backup storage this server can only add to, on the server's Backups page:
// the lines for the storage server, what the last check found, and how old
// backups go there. What the check found is the server's answer; this page
// says it and never works it out itself.

// Lines to copy to the storage server, whole, line ends and all.
function Lines({ text, label, testId }: { text: string; label: string; testId: string }) {
  return <div className="flex min-w-0 flex-col items-start gap-2">
    <pre tabIndex={0} dir="ltr" translate="no" className="m-0 w-full max-w-full overflow-x-auto rounded-lg border border-border bg-muted p-3 text-start font-mono text-xs whitespace-pre-wrap text-foreground wrap-anywhere" data-testid={testId}><code>{text}</code></pre>
    <CopyButton text={text} label={label} testId={`${testId}-copy`} />
  </div>;
}

const Code = ({ children }: { children: ReactNode }) => <code className="text-foreground wrap-anywhere" translate="no">{children}</code>;

// The storage server's side: the user, the folder, and the key's line. They
// need the user and the folder, so they wait for both, and for a folder that
// can hold backups alone.
export function LockedKeyLines({ publicKey, user, folder }: { publicKey: string; user: string; folder: string }) {
  if (checkUser(user) || checkPath(folder)) return <div className="text-sm text-muted-foreground" data-testid="locked-lines-wait">Fill in the user and the folder to get the lines for the storage server.</div>;
  if (user === "root" || checkAddOnlyFolder(user, folder)) return <div className="text-sm text-muted-foreground" data-testid="locked-lines-wait">Choose a user that is not root and a folder that holds only the backups, such as <Code>/srv/backups/this-server</Code>, to get the lines for the storage server.</div>;
  return <div className="flex min-w-0 flex-col gap-3 text-sm" data-testid="locked-lines">
    <div>On the storage server, install rclone with the system's package manager. Then, as root, make a user and a folder for this server's backups alone:</div>
    <Lines text={lockedSetUpCommands(user, folder)} label="Copy commands" testId="locked-set-up" />
    <div className="text-muted-foreground">The user's home belongs to root and is not in the folder, so nothing this server adds can reach it. Each server that backs up there needs a user and a folder of its own. Leave out the first line if you made this user with these lines before.</div>
    <div className="wrap-anywhere">As root, put this one line in <Code>{lockedKeysFile(user)}</Code>, and take away any other line with this key:</div>
    <Lines text={lockedKeyLine(publicKey, folder)} label="Copy line" testId="locked-key-line" />
    <div className="text-muted-foreground">With this line the key only starts rclone, which takes new backups and refuses to delete or change one. It opens no shell and no SFTP.</div>
    <Disclosure label="If the storage server runs Sifruno too">
      <div>Its own SSH settings come first, so this line is not enough there. The installation guide, under "Backups this server cannot delete", has what to add.</div>
    </Disclosure>
  </div>;
}

// What the last check found, and Check now. Not locked and Not known each
// have their own look and words; neither passes for the other, or for
// Locked.
export function StorageLockRow({ storage, lock, target, onStorage }: { storage: BackupStorage; lock: StorageLock; target: BackupTarget; onStorage: (storage: BackupStorage) => void }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const [spoken, setSpoken] = useState("");
  const words = lockWords[lock.state];
  const check = async () => {
    if (busy) return;
    setBusy(true); setProblem(undefined); setSpoken("");
    try {
      const next = await checkStorageLock();
      onStorage(next);
      if (next.lock) setSpoken(`The check has ended: ${lockWords[next.lock.state].label}.`);
    } catch (error) { setProblem(problemFrom(error, "The storage was not checked.")); }
    finally { setBusy(false); }
  };
  return <SettingRow level={2} title="Locked against this server" testId="storage-lock" data-state={lock.state}
    state={<div className="flex flex-col gap-1">
      <StatusLight tone={words.tone} label={words.label} at={lock.checked_at ?? undefined} />
      <div className={lock.state === "locked" ? undefined : "text-foreground"} data-testid="storage-lock-message">{lock.message}</div>
      {lock.state === "unknown" && lock.not_locked_at && <div className="text-foreground" data-testid="storage-lock-was-open">Found not locked {formatDateTime(lock.not_locked_at, "datetime", storage.timezone)}. That stands until a check finds it locked.</div>}
      {lock.state !== "locked" && lock.locked_at && <div>Last found locked {formatDateTime(lock.locked_at, "datetime", storage.timezone)}.</div>}
      {lock.technical && <TechnicalDetails>{lock.technical}</TechnicalDetails>}
    </div>}
    below={<div className="flex flex-col gap-3 empty:hidden">
      {problem && <ProblemAlert problem={problem} testId="storage-lock-problem" />}
      <Disclosure label="The lines for the storage server" open={lock.state === "not_locked" ? true : undefined} bodyClassName="max-w-none ps-0 text-foreground" testId="storage-lock-lines">
        <LockedKeyLines publicKey={storage.public_key} user={target.user} folder={target.path} />
      </Disclosure>
    </div>}>
    <Button type="button" variant="outline" size="sm" disabled={busy || !storage.ready} focusableWhenDisabled onClick={() => void check()} data-testid="storage-lock-check">
      {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Checking…" : <>Check now<span className="sr-only">: is it locked?</span></>}
    </Button>
    <span role="status" className="sr-only">{spoken}</span>
  </SettingRow>;
}

const backups = (n: number) => n === 1 ? "1 backup" : `${formatNumber(n)} backups`;

function storedLine(stored: StorageStored, timezone: string): string {
  if (stored.backups === 0) return `No backups there yet. Read ${formatDateTime(stored.at, "datetime", timezone)}.`;
  const oldest = stored.oldest ? `, the oldest from ${formatDateTime(stored.oldest, "date", timezone)}` : "";
  return `${backups(stored.backups)}${oldest}, ${formatBytes(stored.bytes)} in all. Read ${formatDateTime(stored.at, "datetime", timezone)}.`;
}

// How long backups are kept, where this server can remove none: what the
// storage holds, that it grows, and the clean-up for the storage server.
export function LockedKeepRow({ lock, target, timezone }: { lock: StorageLock | undefined; target: BackupTarget; timezone: string }) {
  const stored = lock?.stored ?? null;
  const cleanup = lockedCleanup(target.user, target.path);
  return <SettingRow level={2} title="How long they are kept" testId="locked-keep"
    state={<div className="flex flex-col gap-1">
      <div className="text-foreground">Until the storage server removes them. This server removes none there, so the storage grows until a clean-up runs on it.</div>
      <div data-testid="locked-stored">{stored ? storedLine(stored, timezone) : "How much is there has not been read yet. Each check reads it."}</div>
    </div>}
    below={<div className="flex flex-col gap-3">
      {stored !== null && stored.overdue > 0 && <Alert variant="warning" data-testid="locked-overdue">
        <TriangleAlert aria-hidden="true" />
        <AlertTitle>Old backups are not being removed</AlertTitle>
        <AlertDescription className="flex flex-col gap-1">
          <div>{stored.overdue === 1 ? "1 backup is" : `${formatNumber(stored.overdue)} backups are`} over a week past {lockedKeepDays} days. The clean-up on the storage server has not run, or it keeps backups longer.</div>
          <div><span className="font-medium">Next step:</span> Check the clean-up there. If you keep them longer on purpose, you need do nothing.</div>
        </AlertDescription>
      </Alert>}
      <Disclosure label="Clean up on the storage server" bodyClassName="max-w-none ps-0 text-foreground" testId="locked-cleanup">
        <div className="flex min-w-0 flex-col gap-3">
          <div>On the storage server, install restic with the system's package manager. Then make a file for the backup password, as root, and write the password you saved into it:</div>
          <Lines text={cleanup.passwordCommand} label="Copy commands" testId="locked-cleanup-password" />
          <div className="wrap-anywhere">Save these lines as <Code>{cleanup.cronFile}</Code>:</div>
          <Lines text={cleanup.cron} label="Copy lines" testId="locked-cleanup-cron" />
          <div>Every Sunday at 12:10 this removes each website's backups that are over {lockedKeepDays} days older than its newest one.</div>
          <div className="text-muted-foreground">Keep by days only, never by number. With a rule such as "the last 7", someone who breaks into this server could add 7 empty backups, and the clean-up would delete the good ones. With {lockedKeepDays} days, you have that long to notice.</div>
          <div className="text-muted-foreground">The storage server can then read the backups, because it has their password.</div>
        </div>
      </Disclosure>
    </div>} />;
}
