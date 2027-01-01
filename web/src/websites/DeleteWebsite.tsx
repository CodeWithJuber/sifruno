import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent, RefObject } from "react";
import { Link } from "@tanstack/react-router";
import { CircleCheck, LoaderCircle, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { ProblemAlert } from "@/components/problem-alert";
import { listCustomers } from "@/lib/customers-api";
import {
  backupFailedProblem, backupOffer, backupProgress, deleteLists, deleteWaits, diskText, figureText, newestBackupText,
  offerNote, otherDomainsText, progressText, waitText,
} from "@/lib/delete-website";
import type { Figure } from "@/lib/delete-website";
import { getSiteBackups, pollIntervalMs, startBackup } from "@/lib/site-backups-api";
import type { RunningJob, SiteBackups } from "@/lib/site-backups-api";
import { getUsage } from "@/lib/site-tools-api";
import { loginsOfWebsite } from "@/lib/website-customers";
import type { WebsiteDetail } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { BusyButton } from "./busy-button";
import type { useSiteActions } from "./use-site-actions";
import { useChange, useRead } from "./state";

// The admin's "Delete website" dialog (the website's Settings page): what
// goes for good and what stays, the numbers the panel can read, and a last
// backup first. The words and rules are lib/delete-website.ts; this draws
// them and holds the reads, which start when the dialog opens. Every read
// and the backup need their own route (viewer.can); a customer never gets
// here, since the Settings page draws this only with the delete route.

type Actions = ReturnType<typeof useSiteActions>;

const figure = <T,>(read: { data?: T; problem?: unknown }, allowed: boolean): Figure<T> =>
  read.data !== undefined ? { state: "ready", value: read.data } : !allowed || read.problem ? { state: "failed" } : { state: "reading" };

// A backup started here, and the website's backups read again every few
// seconds while a job runs. fresh: a read made after the start arrived, so
// an older read is not taken for the job's end.
function useLastBackup(accountId: string, open: boolean, allowed: boolean) {
  const read = useRead<SiteBackups>(undefined, (signal) => getSiteBackups(accountId, { signal }), "The backups could not be loaded.", open && allowed);
  const change = useChange<"backup">();
  const [started, setStarted] = useState<RunningJob>();
  const [fresh, setFresh] = useState(true);
  const { reset } = change;
  // Each opening starts again; a job still running shows from the read.
  useEffect(() => { if (open) { setStarted(undefined); setFresh(true); reset(); } }, [open, reset]);
  useEffect(() => { setFresh(true); }, [read.data]);
  const progress = backupProgress(fresh ? read.data : undefined, started);
  const running = progress.kind === "running";
  useEffect(() => {
    if (!open || !running) return;
    const timer = window.setTimeout(read.retry, pollIntervalMs);
    return () => window.clearTimeout(timer);
  }, [open, running, read.data, read.problem, read.retry]);
  const start = () => void change.run("backup", "The backup did not start.", () => startBackup(accountId), (job) => {
    setStarted(job); setFresh(false); read.retry(); return "";
  });
  return { read, progress, start, starting: change.busy === "backup", startProblem: change.failed("backup"), started };
}

export function DeleteWebsite({ site, s, confirmRef }: { site: WebsiteDetail; s: Actions; confirmRef: RefObject<HTMLInputElement | null> }) {
  const { viewer } = useShell();
  const ids = useId();
  const open = s.confirming;
  const whole = !s.partly;
  const can = {
    usage: viewer.can("GET /api/v1/websites/sites/{account_id}/usage"),
    backups: viewer.can("GET /api/v1/websites/sites/{account_id}/backups"),
    backUp: viewer.can("POST /api/v1/websites/sites/{account_id}/backups"),
    customers: !viewer.restricted && viewer.can("GET /api/v1/session/customers"),
    storage: !viewer.restricted && viewer.can("GET /api/v1/websites/backup-storage"),
  };
  const id = site.account_id;
  const usage = useRead(undefined, (signal) => getUsage(id, { signal }), "The disk use could not be read.", open && whole && can.usage);
  const logins = useRead(undefined, (signal) => listCustomers({ signal }).then((list) => loginsOfWebsite(list.items, id)), "The customer logins could not be read.", open && whole && can.customers);
  const backup = useLastBackup(id, open && whole, can.backups);
  const backups = backup.read.data;

  const lists = deleteLists(site, { logins: logins.data, backups: backups?.configured, snapshots: backups && !backups.snapshots_error ? backups.snapshots.length : undefined });
  const offer = backupOffer(backups, Boolean(backup.read.problem), can.backups && can.backUp);
  const waits = whole && deleteWaits(backup.progress);
  const progress = progressText(backup.progress);
  const note = offerNote(offer);
  const failed = backup.progress.kind === "failed" ? backupFailedProblem(backup.progress.result) : undefined;
  const numbers: { label: string; value: string; testId: string }[] = [
    { label: "Other domains", value: otherDomainsText(site), testId: "delete-count-domains" },
    { label: "Disk use", value: figureText(figure(usage, can.usage), (u) => diskText(u.disk_used_bytes)), testId: "delete-count-disk" },
    { label: "Newest backup", value: figureText(figure(backup.read, can.backups), (b) => newestBackupText(b)), testId: "delete-newest-backup" },
  ];
  // Enter in the field submits too: while a job runs it does nothing.
  const submit = (event: FormEvent) => { if (waits) { event.preventDefault(); return; } s.removeSite(event); };
  const list = "flex list-disc flex-col gap-1 ps-5 marker:text-muted-foreground";
  const titleRef = useRef<HTMLHeadingElement>(null);

  // The whole dialog is longer than a phone's screen. Focus starts on its
  // title, so it opens at the top, with what is deleted in view, and a
  // screen reader starts there too. Focus in the field at the bottom would
  // scroll past the lists. The short dialog of a partly deleted website
  // keeps focus in the field.
  return <Dialog open={open} onOpenChange={s.setDialog}>
    <DialogContent className="sm:max-w-lg" showCloseButton={false} initialFocus={whole ? titleRef : confirmRef} data-testid="delete-website-dialog" data-waits={waits ? "true" : "false"}>
      <form className="contents" onSubmit={submit} noValidate>
        <DialogHeader>
          <DialogTitle ref={titleRef} tabIndex={-1} className="wrap-anywhere leading-snug outline-none" data-testid="delete-website-title">Delete <bdi translate="no">{site.domain}</bdi>?</DialogTitle>
          <DialogDescription className="text-start">
            {s.partly ? "This removes its database. It cannot be undone."
              : <>This removes the website and its hosting account <code className="wrap-anywhere">{site.username}</code> from this server. It cannot be undone.</>}
          </DialogDescription>
        </DialogHeader>

        {whole && <>
          <dl className="grid grid-cols-2 gap-x-4 gap-y-2 rounded-lg border border-border p-3" data-testid="delete-numbers">
            {numbers.map((n) => <div key={n.label} className="flex min-w-0 flex-col">
              <dt className="text-xs text-muted-foreground">{n.label}</dt>
              <dd className="font-medium tabular-nums wrap-anywhere" data-testid={n.testId}>{n.value}</dd>
            </div>)}
          </dl>

          <div className="grid gap-4 sm:grid-cols-2">
            <section aria-labelledby={`${ids}-gone`} className="flex min-w-0 flex-col gap-2" data-testid="delete-gone">
              <h3 id={`${ids}-gone`} className="text-sm font-medium">Deleted for good</h3>
              <ul className={`${list} wrap-anywhere`}>{lists.gone.map((line) => <li key={line}>{line}</li>)}</ul>
            </section>
            <section aria-labelledby={`${ids}-stays`} className="flex min-w-0 flex-col gap-2" data-testid="delete-stays">
              <h3 id={`${ids}-stays`} className="text-sm font-medium">Stays</h3>
              <ul className={`${list} wrap-anywhere`}>{lists.stays.map((line) => <li key={line}>{line}</li>)}</ul>
            </section>
          </div>

          <section aria-labelledby={`${ids}-backup`} className="flex min-w-0 flex-col gap-2 rounded-lg border border-border p-3" data-testid="delete-backup" data-offer={offer.kind} data-progress={backup.progress.kind}>
            <h3 id={`${ids}-backup`} className="text-sm font-medium">A last backup</h3>
            {offer.kind === "offer" && <>
              <div className="text-muted-foreground">Makes a backup of the website now, on your backup storage. Optional: you can delete without it.</div>
              <BusyButton type="button" variant="outline" className="w-fit" busy={backup.starting || (waits && backup.progress.kind === "running" && backup.progress.ours)} busyLabel="Backing up…"
                disabled={waits || s.busy === "delete"} onClick={backup.start} data-testid="delete-back-up-first">Back up first</BusyButton>
            </>}
            {offer.kind === "reading" && <div className="text-muted-foreground" data-testid="delete-backup-reading">Reading this website's backups…</div>}
            {note && <div className="text-foreground wrap-anywhere" data-testid="delete-backup-note">{note}
              {offer.kind === "not-set-up" && can.storage && <> <Link to="/server/backups" className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="delete-backup-storage-link">Set up backup storage</Link></>}
            </div>}
            <div role="status" className="empty:hidden" data-testid="delete-backup-progress">
              {progress && <span className="flex items-start gap-2">
                {backup.progress.kind === "running" ? <LoaderCircle className="size-4 shrink-0 translate-y-0.5 text-muted-foreground motion-safe:animate-spin" aria-hidden="true" />
                  : backup.progress.kind === "done" ? <CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />
                  : <TriangleAlert className="size-4 shrink-0 translate-y-0.5 text-warning" aria-hidden="true" />}
                <span className="wrap-anywhere">{progress}</span>
              </span>}
            </div>
            {waits && backup.started && backup.read.problem && <div className="text-muted-foreground" data-testid="delete-backup-recheck">The panel could not check the backup just now; it asks again in a few seconds.</div>}
            {backup.startProblem && <ProblemAlert problem={backup.startProblem} testId="delete-backup-problem" />}
            {failed && <ProblemAlert problem={failed} testId="delete-backup-problem" />}
          </section>

          {waits && <Alert variant="warning" data-testid="delete-waits" id={`${ids}-waits`}>
            <TriangleAlert aria-hidden="true" />
            <AlertDescription className="wrap-anywhere">{waitText}</AlertDescription>
          </Alert>}
        </>}

        <Field>
          <FieldLabel htmlFor={`${ids}-confirm`} className="flex-wrap gap-x-1">Type <span className="font-mono wrap-anywhere">{site.domain}</span> to confirm</FieldLabel>
          <Input id={`${ids}-confirm`} ref={confirmRef} type="text" inputMode="url" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} maxLength={253}
            aria-describedby={`${ids}-confirm-hint`} value={s.typed} readOnly={s.busy === "delete"} onChange={(event) => s.setTyped(event.target.value.trim().toLowerCase())} data-testid="confirm-domain" />
          <FieldDescription id={`${ids}-confirm-hint`}>Delete works once the domain matches.</FieldDescription>
        </Field>
        {s.failed("delete") && <ProblemAlert problem={s.failed("delete")!} testId="site-action-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={s.busy === "delete"} data-testid="cancel-delete">Keep the website</DialogClose>
          <BusyButton type="submit" variant="destructive" busy={s.busy === "delete"} busyLabel="Deleting…" disabled={!s.matches || waits}
            aria-describedby={waits ? `${ids}-waits` : undefined} data-testid="confirm-delete">Delete website</BusyButton>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}
