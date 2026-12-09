import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { ArchiveRestore, DatabaseBackup, FileArchive, HardDrive, LoaderCircle, ShieldCheck, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { formatBytes } from "@/lib/format";
import { checkConfirmDomain, formatWhen, restoreEffect, runningLine, whatLabel } from "@/lib/site-backups-api";
import type { JobResult, RestoreWhat, SiteBackups as Backups, Snapshot } from "@/lib/site-backups-api";
import { nextStepFor, onlyYourHostCan, yourHost } from "@/lib/your-host";
import { TechnicalDetails } from "@/BackupParts";
import type { Problem } from "@/websites/state";
import { useShell } from "@/shell/context";
import { useSiteBackups, useSiteExport } from "@/websites/use-site-backups";
import { ExportDialog, ExportStatus } from "@/SiteExport";
import { BusyButton, linkButton, Outcome, ProblemAlert, StatusLight } from "./WebsitesPage";

// One website's Backups: back up now, test a restore and download as a
// cPanel backup in one row; the last backup, restore and restore test as
// status lights; then the backups, each with Restore behind a typed
// confirmation. Backup ids appear only under Technical details. A
// customer's login reads the backups and downloads the cPanel backup; where
// only an admin can act (storage, a backup now, a restore), the page says
// that its host can.

const panel = "rounded-lg border border-border bg-card";
const whats: RestoreWhat[] = ["files", "database", "both"];

function RestoreDialog({ data, snapshot, onClose, busy, problem, onRestore }: { data: Backups; snapshot?: Snapshot; onClose: () => void; busy: boolean; problem?: Problem; onRestore: (snapshot: Snapshot, what: RestoreWhat, typed: string) => void }) {
  const hasDatabase = Boolean(snapshot?.databases.length);
  const [what, setWhat] = useState<RestoreWhat>("both");
  const [typed, setTyped] = useState("");
  const [error, setError] = useState<string>();
  const inputRef = useRef<HTMLInputElement>(null);
  useEffect(() => { if (snapshot) { setWhat(snapshot.databases.length ? "both" : "files"); setTyped(""); setError(undefined); } }, [snapshot]);
  // The submit stays enabled: a wrong or empty domain shows its error at the
  // field, which takes focus.
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || !snapshot) return;
    const mismatch = checkConfirmDomain(data.domain, typed);
    if (mismatch) { setError(mismatch); inputRef.current?.focus(); return; }
    onRestore(snapshot, what, typed);
  };
  return <Dialog open={snapshot !== undefined} onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="restore-dialog">
      {snapshot && <form method="post" onSubmit={submit} className="grid gap-4" data-testid="restore-form">
        <DialogHeader>
          <DialogTitle className="leading-snug">Restore <bdi translate="no">{data.domain}</bdi></DialogTitle>
          <DialogDescription>From the backup of <span className="tabular-nums">{formatWhen(snapshot.time, data.timezone)}</span>.</DialogDescription>
        </DialogHeader>
        <FieldSet className="gap-3">
          <FieldLegend id="restore-what-legend" variant="label">What to restore</FieldLegend>
          <RadioGroup name="restore-what" aria-labelledby="restore-what-legend" value={what} disabled={busy}
            onValueChange={(value: unknown) => { if (whats.includes(value as RestoreWhat)) setWhat(value as RestoreWhat); }} className="flex flex-wrap gap-4">
            {whats.map((value) => {
              const disabled = value !== "files" && !hasDatabase;
              return <Label key={value} htmlFor={`restore-what-${value}`} className={`font-normal ${disabled ? "text-muted-foreground" : ""}`}>
                <RadioGroupItem value={value} id={`restore-what-${value}`} disabled={disabled} data-testid={`restore-what-${value}`} />{whatLabel[value]}
              </Label>;
            })}
          </RadioGroup>
        </FieldSet>
        <Alert variant="warning" data-testid="restore-effect">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle>This changes the live website</AlertTitle>
          <AlertDescription>{restoreEffect(what)}</AlertDescription>
        </Alert>
        <Field data-invalid={error ? true : undefined}>
          <FieldLabel htmlFor="restore-confirm">Type <span className="font-mono wrap-anywhere" translate="no">{data.domain}</span> to confirm</FieldLabel>
          <Input ref={inputRef} id="restore-confirm" name="confirm_domain" className="font-mono" type="text" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no" required
            aria-invalid={error ? true : undefined} aria-describedby={error ? "restore-confirm-error" : undefined}
            value={typed} onChange={(e) => { setTyped(e.target.value); if (error) setError(checkConfirmDomain(data.domain, e.target.value)); }}
            onBlur={() => { if (typed) setError(checkConfirmDomain(data.domain, typed)); }} data-testid="restore-confirm" />
          {error ? <FieldError id="restore-confirm-error"><span className="sr-only">Error: </span>{error}</FieldError> : <FieldDescription>Restore works once the domain matches.</FieldDescription>}
        </Field>
        {problem && <ProblemAlert problem={problem} testId="restore-problem" />}
        <TechnicalDetails>{`backup id: ${snapshot.id}\nfiles: ${snapshot.files}\ndatabases: ${snapshot.databases.join(", ") || "none"}`}</TechnicalDetails>
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy} data-testid="cancel-restore">Keep the website as it is</DialogClose>
          <BusyButton type="submit" variant="destructive" busy={busy} busyLabel="Starting the restore…" data-testid="confirm-restore">
            <ArchiveRestore aria-hidden="true" />Restore {whatLabel[what].toLowerCase()}
          </BusyButton>
        </DialogFooter>
      </form>}
    </DialogContent>
  </Dialog>;
}

// The outcome of the last job of a kind, as a status light with its time.
function JobLight({ label, result, timezone, testId }: { label: string; result: JobResult | null; timezone: string; testId: string }) {
  if (!result) return null;
  const ok = result.status === "succeeded";
  return <div className="flex flex-col gap-1" data-testid={testId} data-status={result.status}>
    <StatusLight fact={{ tone: ok ? "ok" : "problem", text: `${label} ${ok ? "finished" : "failed"}`, when: formatWhen(result.finished_at, timezone) }} />
    {!ok && result.message && <span className="ps-4 text-sm text-muted-foreground">{result.message}</span>}
  </div>;
}

export function SiteBackups({ accountId }: { accountId: string }) {
  const b = useSiteBackups(accountId);
  const { viewer } = useShell();
  // A customer's login sees its backups but takes, restores and tests none.
  const can = {
    backUp: viewer.can("POST /api/v1/websites/sites/{account_id}/backups"),
    drill: viewer.can("POST /api/v1/websites/sites/{account_id}/backups/drill"),
    restore: viewer.can("POST /api/v1/websites/sites/{account_id}/backups/restore"),
    setUpStorage: viewer.can("POST /api/v1/websites/backup-storage"),
    export: viewer.can("POST /api/v1/websites/sites/{account_id}/backups/export"),
  };
  const exp = useSiteExport(accountId);
  const [restoreFrom, setRestoreFrom] = useState<Snapshot>();
  const [exporting, setExporting] = useState(false);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const statusRef = useRef<HTMLDivElement>(null);
  const data = b.data;

  const domain = data?.domain;
  useEffect(() => {
    if (!domain) return;
    headingRef.current?.focus();
    document.title = `Backups · ${domain} · Sifruno`;
  }, [domain]);

  if (!data) return <div className="flex w-full flex-col gap-4" data-testid="site-backups">
    {b.problem
      ? <ProblemAlert problem={b.problem} onRetry={b.problem.status === 404 ? undefined : b.reload} testId="backups-problem" />
      : b.loading && <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true"><span className="sr-only">Loading the backups…</span><Skeleton className="h-8 w-1/2" /><Skeleton className="h-40 w-full" /></div>}
  </div>;

  const focusStatus = (ok: boolean) => { if (ok) window.requestAnimationFrame(() => statusRef.current?.focus()); };
  const drill = data.last_drill && data.last_drill.account_id === accountId ? data.last_drill : null;

  return <div className="flex w-full flex-col gap-4" data-testid="site-backups" data-account-id={accountId}>
    <h2 id="backups-heading" ref={headingRef} tabIndex={-1} className="sr-only outline-none">Backups</h2>
    {b.problem && <ProblemAlert problem={{ ...b.problem, next: `${b.problem.next} What is shown is from the last successful read.` }} onRetry={b.reload} testId="backups-problem" />}
    {!data.configured
      ? <Empty className={`${panel} border-dashed py-10`} data-testid="backups-not-configured">
        <EmptyHeader>
          <EmptyMedia variant="icon"><HardDrive aria-hidden="true" /></EmptyMedia>
          <EmptyTitle>Backup storage is not set up</EmptyTitle>
          <EmptyDescription data-testid="backups-not-configured-next">{can.setUpStorage ? "Choose where backups are kept; then every website is backed up each night." : `This website is not backed up until it is. ${onlyYourHostCan("set up backup storage")}`}</EmptyDescription>
        </EmptyHeader>
        {can.setUpStorage && <Link to="/server/backups" className={linkButton("default")} data-testid="go-backup-storage">Set up backup storage</Link>}
      </Empty>
      : <>
        {(can.backUp || can.drill || can.export) && <div className="flex flex-wrap gap-2">
          {can.backUp && <Button disabled={b.running} focusableWhenDisabled onClick={() => void b.backUpNow().then(focusStatus)} data-testid="back-up-now">
            {b.busy === "backup" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <DatabaseBackup aria-hidden="true" />}Back up now
          </Button>}
          {can.drill && <Button variant="outline" disabled={b.running || data.snapshots.length === 0} focusableWhenDisabled title={data.snapshots.length === 0 ? "Make a backup first" : undefined} onClick={() => void b.testRestore().then(focusStatus)} data-testid="drill-now">
            {b.busy === "drill" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <ShieldCheck aria-hidden="true" />}Test a restore
          </Button>}
          {can.export && exp.data && exp.data.state !== "running" && <Button variant="outline" onClick={() => { exp.reset(); setExporting(true); }} data-testid="export-open">
            <FileArchive aria-hidden="true" />Download as a cPanel backup
          </Button>}
        </div>}
        {!data.ready && <Alert variant="destructive">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle>Backups cannot run on this server</AlertTitle>
          <AlertDescription className="flex flex-col gap-2" data-testid="backups-not-ready">
            <span>The backup program is missing or is not the expected version. {can.backUp ? "Run the installer again on the server, then reload this page." : onlyYourHostCan("repair backups on this server")}</span>
            <TechnicalDetails>restic is missing or is not the expected version</TechnicalDetails>
          </AlertDescription>
        </Alert>}
        {b.failure && <ProblemAlert problem={b.failure.problem} testId="backup-action-problem" />}
        <section ref={statusRef} tabIndex={-1} className={`${panel} flex flex-col gap-3 p-4 outline-none md:p-5`} aria-labelledby="backup-status-heading" data-testid="backup-status">
          <h3 id="backup-status-heading">Latest backup activity</h3>
          {data.running
            ? <div className="flex items-center gap-2 text-sm text-foreground" data-testid="backup-running" data-kind={data.running.kind}>
              <LoaderCircle className="size-4 text-muted-foreground motion-safe:animate-spin" aria-hidden="true" />{runningLine(data.running, data.timezone)}
            </div>
            : b.notice && <Outcome text={b.notice} testId="backup-started" />}
          <JobLight label="Backup" result={data.last_backup} timezone={data.timezone} testId="last-backup" />
          <JobLight label={data.last_restore ? `Restore (${whatLabel[data.last_restore.what ?? "both"].toLowerCase()})` : "Restore"} result={data.last_restore} timezone={data.timezone} testId="last-restore" />
          {drill
            ? <div data-testid="last-drill"><StatusLight fact={{ tone: drill.passed ? "ok" : "problem", text: drill.passed ? "Restore test passed" : "Restore test failed", when: formatWhen(drill.checked_at, data.timezone) }} /></div>
            : <div className="text-sm text-muted-foreground" data-testid="last-drill">No restore test of this website yet</div>}
          {can.export && <ExportStatus exp={exp} accountId={accountId} timezone={data.timezone} />}
        </section>

        <section className={`${panel} flex flex-col gap-3 p-4 md:p-6`} aria-labelledby="backups-list-heading">
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            <h3 id="backups-list-heading">Backups</h3>
            <span className="text-sm text-muted-foreground tabular-nums" data-testid="snapshots-count">Every night at {data.nightly_at || "02:30"} ({data.timezone || "server time"}); keeps 7 daily, 4 weekly</span>
          </div>
          {/* A customer sees its backups but cannot use them itself: say who can. */}
          {viewer.restricted && !can.restore && <div className="text-sm text-foreground" data-testid="backups-host-only">{onlyYourHostCan("restore a backup or run one now")}</div>}
          {data.snapshots_error
            ? <ProblemAlert problem={{ what: "The backups could not be listed", why: data.snapshots_error, next: nextStepFor(viewer.restricted, "Check that the backup storage answers, then try again.", `Try again. If it keeps failing, contact ${yourHost}.`), technical: "", status: 0 }} onRetry={b.reload} testId="snapshots-error" />
            : data.snapshots.length === 0
              ? <div className="text-sm text-muted-foreground" data-testid="snapshots-empty">No backups yet. The first runs tonight{can.backUp ? ", or choose Back up now" : ""}.</div>
              : <Table aria-labelledby="backups-list-heading" data-testid="snapshots-table">
                <TableHeader>
                  <TableRow>
                    <TableHead scope="col">When</TableHead>
                    <TableHead scope="col" className="hidden text-end sm:table-cell">Size</TableHead>
                    <TableHead scope="col" className="hidden md:table-cell">Databases</TableHead>
                    {can.restore && <TableHead scope="col"><span className="sr-only">Restore</span></TableHead>}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {data.snapshots.map((snapshot, index) => {
                    const when = formatWhen(snapshot.time, data.timezone);
                    const databases = snapshot.databases.length ? <span translate="no">{snapshot.databases.join(", ")}</span> : <span className="text-muted-foreground">None</span>;
                    return <TableRow key={snapshot.id} data-testid="snapshot-row">
                      <TableCell className="whitespace-normal">
                        <div className="tabular-nums">{when}{index === 0 && <span className="ms-2 text-xs text-muted-foreground">newest</span>}</div>
                        <div className="mt-1 text-xs text-muted-foreground md:hidden"><span className="tabular-nums sm:hidden">{formatBytes(snapshot.bytes)} · </span>{databases}</div>
                      </TableCell>
                      <TableCell className="hidden text-end tabular-nums sm:table-cell">{formatBytes(snapshot.bytes)}</TableCell>
                      <TableCell className="hidden whitespace-normal md:table-cell">{databases}</TableCell>
                      {can.restore && <TableCell className="text-end">
                        <Button variant="outline" size="sm" disabled={b.running} focusableWhenDisabled onClick={() => { b.reset(); setRestoreFrom(snapshot); }} data-testid="restore-snapshot">
                          <ArchiveRestore aria-hidden="true" />Restore<span className="sr-only"> from the backup of {when}</span>
                        </Button>
                      </TableCell>}
                    </TableRow>;
                  })}
                </TableBody>
              </Table>}
        </section>
      </>}

    <RestoreDialog data={data} snapshot={restoreFrom} onClose={() => setRestoreFrom(undefined)} busy={b.busy === "restore"} problem={b.failed("restore")}
      onRestore={(snapshot, what, typed) => void b.restore(snapshot, what, typed).then((ok) => { if (ok) { setRestoreFrom(undefined); focusStatus(true); } })} />
    {can.export && <ExportDialog exp={exp} open={exporting} onOpenChange={setExporting} />}
    <div aria-live="polite" className="sr-only" data-testid="backups-announcer">{b.announcement}</div>
    <div aria-live="polite" className="sr-only" data-testid="export-announcer">{exp.announcement}</div>
  </div>;
}
