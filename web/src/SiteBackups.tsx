import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { ArchiveRestore, Check, Copy, DatabaseBackup, ExternalLink, FileArchive, FolderOpen, HardDrive, LoaderCircle, Mail, MessageSquare, Phone, ShieldCheck, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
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
import { Textarea } from "@/components/ui/textarea";
import { contactView, hasWayToReach } from "@/lib/host-contact";
import { capNotice, copiedText, prepareRequest, utcTime } from "@/lib/restore-request";
import { formatBytes } from "@/lib/format";
import { backedUpFirst, checkConfirmDomain, emptyBackupLine, formatWhen, jobFailure, listFailure, restoreEffect, retention, runningLine, whatLabel } from "@/lib/site-backups-api";
import type { JobResult, RestoreWhat, SiteBackups as Backups, Snapshot } from "@/lib/site-backups-api";
import { hostLabel, nextStepFor, onlyYourHostCan, serverWordsForCustomer } from "@/lib/your-host";
import { TechnicalDetails } from "@/BackupParts";
import { BackupFilesDialog } from "@/SiteBackupFiles";
import type { Problem } from "@/websites/state";
import { useShell } from "@/shell/context";
import { useSiteBackups, useSiteExport } from "@/websites/use-site-backups";
import { ExportDialog, ExportStatus } from "@/SiteExport";
import { BusyButton, linkButton, Outcome, StatusLight } from "./WebsitesPage";

// One website's Backups: back up now, test a restore and download as a
// cPanel backup in one row; the last backup, restore and restore test as
// status lights; then the backups, each with Restore behind a typed
// confirmation. Backup ids appear only under Technical details. A
// customer's login reads and restores the backups (the website is backed up
// as it is first) and downloads the cPanel backup; where only an admin can
// act (storage, a backup now), the page says that its host can, by name when
// the admin set one. While the website is suspended its customer restores
// nothing, and each backup offers to write the request for one to its host
// (AskRestoreDialog).

const panel = "rounded-lg border border-border bg-card";
const whats: RestoreWhat[] = ["files", "database", "both"];

// first: the website is backed up as it is before the restore (a customer's).
function RestoreDialog({ data, snapshot, first, onClose, busy, problem, onRestore }: { data: Backups; snapshot?: Snapshot; first: boolean; onClose: () => void; busy: boolean; problem?: Problem; onRestore: (snapshot: Snapshot, what: RestoreWhat, typed: string) => void }) {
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
      {snapshot && <form method="post" noValidate onSubmit={submit} className="grid gap-4" data-testid="restore-form">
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
          <AlertDescription className="flex flex-col gap-2">
            <span>{restoreEffect(what)}</span>
            {first && <span data-testid="restore-first">{backedUpFirst}</span>}
          </AlertDescription>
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

// A customer's request to its host to restore one backup: the website, the
// backup's time and id, and the customer's own note, ready to send by email,
// to copy into a support page or chat, or to read out on the phone. For a
// suspended website, which its customer cannot restore itself. It sends
// nothing to the panel. The words and the link are lib/restore-request.ts; this is layout.
function AskRestoreDialog({ data, snapshot, login, onClose }: { data: Backups; snapshot?: Snapshot; login?: string; onClose: () => void }) {
  const ids = useId();
  const { hostContact } = useShell();
  const view = contactView(hostContact);
  const name = view.name;
  const [note, setNote] = useState("");
  const [copied, setCopied] = useState<"" | "done" | "failed">("");
  const [showWhole, setShowWhole] = useState(false);
  useEffect(() => { if (snapshot) { setNote(""); setCopied(""); setShowWhole(false); } }, [snapshot]);
  const when = snapshot ? formatWhen(snapshot.time, data.timezone) : "";
  const prepared = useMemo(() => snapshot
    ? prepareRequest({ domain: data.domain, when, time: snapshot.time, backupId: snapshot.id, note, login, hostName: name }, view.email?.href)
    : undefined, [data.domain, when, snapshot, note, login, name, view.email?.href]);
  const notice = prepared ? capNotice(prepared) : "";
  const who = name ? <bdi translate="no">{name}</bdi> : "your host";
  const label = name ? <><bdi translate="no">{name}</bdi> (your host)</> : "your host";
  const copy = async () => {
    if (!prepared) return;
    setCopied("");
    let ok = false;
    try { await navigator.clipboard.writeText(prepared.text); ok = true; } catch { ok = false; /* Clipboard access can be denied: the text is shown to copy by hand. */ }
    setCopied(ok ? "done" : "failed");
    if (!ok) setShowWhole(true);
  };
  const link = "h-auto min-h-9 max-w-full whitespace-normal text-start wrap-anywhere";
  return <Dialog open={snapshot !== undefined} onOpenChange={(open) => { if (!open) onClose(); }}>
    <DialogContent className="sm:max-w-lg" data-testid="ask-restore-dialog">
      {snapshot && prepared && <div className="grid min-w-0 gap-4">
        <DialogHeader>
          <DialogTitle className="pe-8 leading-snug wrap-anywhere">Ask {who} to restore this backup</DialogTitle>
          <DialogDescription data-testid="ask-restore-intro">
            This does not restore anything by itself. It writes a message for you to send to {label}. A restore replaces the website's current files and databases with the ones in the backup, so {name ? who : "your host"} may ask you to confirm first.
          </DialogDescription>
        </DialogHeader>
        <dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm" data-testid="ask-restore-summary">
          <dt className="text-muted-foreground">Website</dt><dd className="min-w-0 wrap-anywhere" translate="no" data-testid="ask-restore-domain">{data.domain}</dd>
          <dt className="text-muted-foreground">Backup</dt><dd className="min-w-0 tabular-nums" data-testid="ask-restore-when">{when}</dd>
        </dl>
        <Field>
          <FieldLabel htmlFor={`${ids}-note`}>What went wrong (optional)</FieldLabel>
          <Textarea id={`${ids}-note`} value={note} onChange={(e) => setNote(e.target.value)} rows={3} className="max-h-48" dir="auto"
            aria-describedby={[`${ids}-note-hint`, notice ? `${ids}-note-cut` : ""].filter(Boolean).join(" ")} data-testid="ask-restore-note" />
          <FieldDescription id={`${ids}-note-hint`}>For example: the shop page is blank since yesterday's update. It goes into the message.</FieldDescription>
          {notice && <p id={`${ids}-note-cut`} className="text-sm text-foreground" data-testid="ask-restore-cut">{notice}</p>}
        </Field>
        <details open={showWhole} onToggle={(e) => setShowWhole(e.currentTarget.open)} className="min-w-0 text-sm" data-testid="ask-restore-whole">
          <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">The whole request</summary>
          <div className="mt-2 max-h-56 overflow-y-auto rounded-lg border border-border bg-muted p-3 text-xs whitespace-pre-wrap wrap-anywhere text-foreground" dir="auto" data-testid="ask-restore-text">{prepared.text}</div>
        </details>
        <TechnicalDetails>{`backup id: ${snapshot.id}\nbackup time (UTC): ${utcTime(snapshot.time)}`}</TechnicalDetails>
        <section aria-labelledby={`${ids}-send`} className="flex min-w-0 flex-col gap-2" data-testid="ask-restore-send">
          <h3 id={`${ids}-send`} className="text-sm font-medium">Send it</h3>
          {!hasWayToReach(view) && <p className="text-sm text-foreground" data-testid="ask-restore-no-contact">
            {name ? <><bdi translate="no">{name}</bdi> has not put an email address, phone number or support page in the panel.</> : "The panel has no email address, phone number or support page for your host."}{" "}
            Copy the request and send it to {label}: the person or company that gave you this login.
          </p>}
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            {prepared.mail && <a href={prepared.mail.href} className={linkButton("default", link)} data-testid="ask-restore-email">
              <Mail aria-hidden="true" />Open in your email program</a>}
            <Button type="button" variant={prepared.mail ? "outline" : "default"} className={link} onClick={() => void copy()} data-testid="ask-restore-copy">
              {copied === "done" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}Copy the request
            </Button>
          </div>
          {(view.email || view.url || view.phone) && <ul role="list" className="flex min-w-0 flex-col gap-1 text-sm">
            {view.email && <li className="flex min-w-0 items-start gap-2 text-muted-foreground" data-testid="ask-restore-to"><Mail className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <span className="min-w-0 wrap-anywhere">To <bdi translate="no">{view.email.text}</bdi></span></li>}
            {view.url && <li className="flex min-w-0 items-start gap-2"><ExternalLink className="mt-0.5 size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" aria-hidden="true" />
              <a href={view.url.href} target="_blank" rel="noopener noreferrer" className="min-w-0 wrap-anywhere text-primary underline-offset-4 hover:underline" data-testid="ask-restore-url">
                Open the support page and paste the request<span className="sr-only"> (opens in a new tab)</span></a></li>}
            {view.phone && <li className="flex min-w-0 items-start gap-2"><Phone className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              <a href={view.phone.href} className="min-w-0 wrap-anywhere text-primary underline-offset-4 hover:underline" data-testid="ask-restore-phone">
                Call <bdi translate="no" dir="ltr" className="tabular-nums">{view.phone.text}</bdi></a></li>}
          </ul>}
          <p role="status" className={`min-h-5 text-sm ${copied === "failed" ? "text-destructive" : "text-muted-foreground"}`} data-testid="ask-restore-copied">{copied ? copiedText[copied] : ""}</p>
        </section>
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} data-testid="ask-restore-close">Close</DialogClose>
        </DialogFooter>
      </div>}
    </DialogContent>
  </Dialog>;
}

// The outcome of the last job of a kind, as a status light with its time.
// A finished restore says what came back and what is left to do.
// A failure says why in the server's plain words, then the next step for
// who is reading (restricted: a customer, or an admin viewing as one), with
// the step, the admin's step and the server's own words under Technical
// details.
function JobLight({ label, result, timezone, testId, restricted, hostName }: { label: string; result: JobResult | null; timezone: string; testId: string; restricted: boolean; hostName?: string }) {
  if (!result) return null;
  const ok = result.status === "succeeded";
  const failure = ok ? undefined : jobFailure(result, hostLabel(hostName));
  return <div className="flex flex-col gap-1" data-testid={testId} data-status={result.status}>
    <StatusLight fact={{ tone: ok ? "ok" : "problem", text: `${label} ${ok ? "finished" : "failed"}`, when: formatWhen(result.finished_at, timezone) }} />
    {ok && result.kind === "restore" && <p className="ps-4 text-sm text-muted-foreground" data-testid={`${testId}-message`}>{restricted ? serverWordsForCustomer(result.message, hostName) : result.message}</p>}
    {failure && <div className="flex flex-col gap-2 ps-4 text-sm" data-testid={`${testId}-problem`}>
      <p className="text-muted-foreground">
        {failure.why && <><span data-testid={`${testId}-why`}>{restricted ? serverWordsForCustomer(failure.why, hostName) : failure.why}</span>{" "}</>}
        <span className="font-medium text-foreground">Next step:</span> <span data-testid={`${testId}-next`}>{nextStepFor(restricted, failure.adminNext, failure.customerNext)}</span>
      </p>
      {failure.technical && <TechnicalDetails>{failure.technical}</TechnicalDetails>}
    </div>}
  </div>;
}

export function SiteBackups({ accountId }: { accountId: string }) {
  const b = useSiteBackups(accountId);
  const { viewer, hostContact } = useShell();
  const hostName = contactView(hostContact).name;
  // A customer's login sees its backups and restores them, but takes and
  // tests none. While the website is suspended it restores none either.
  const can = {
    backUp: viewer.can("POST /api/v1/websites/sites/{account_id}/backups"),
    drill: viewer.can("POST /api/v1/websites/sites/{account_id}/backups/drill"),
    restore: viewer.can("POST /api/v1/websites/sites/{account_id}/backups/restore"),
    setUpStorage: viewer.can("POST /api/v1/websites/backup-storage"),
    export: viewer.can("POST /api/v1/websites/sites/{account_id}/backups/export"),
  };
  const exp = useSiteExport(accountId);
  const [restoreFrom, setRestoreFrom] = useState<Snapshot>();
  const [browse, setBrowse] = useState<Snapshot>();
  // Who cannot restore asks its host to: the customer of a suspended
  // website, or an admin viewing as one.
  const mayRestore = can.restore && !(viewer.restricted && b.data?.suspended);
  const mayBrowse = mayRestore && viewer.can("GET /api/v1/websites/sites/{account_id}/backups/files") && viewer.can("POST /api/v1/websites/sites/{account_id}/backups/restore-file");
  const ask = viewer.restricted && !mayRestore;
  const [askFor, setAskFor] = useState<Snapshot>();
  const login = viewer.session?.view_as ?? viewer.session?.username;
  const [exporting, setExporting] = useState(false);
  const canStartExport = can.export && !exp.problem && exp.data && exp.data.state !== "running";
  // Keep a submitted dialog until the start settles. If a status check also
  // failed, show the start error beside the retry until status is known.
  const canShowExportDialog = can.export && (canStartExport || exp.busy === "start");
  useEffect(() => {
    if (!canShowExportDialog) setExporting(false);
    if (!exporting && !exp.problem && exp.failure) exp.reset();
  }, [canShowExportDialog, exporting, exp.problem, exp.failure, exp.reset]);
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
  // Why the backups could not be listed: the server's reason, the step for
  // who is reading, and the admin's step and internal names under Technical
  // details.
  const listed = listFailure(data);
  // The cPanel file comes from the live website, not off-server backup storage.
  const exportButton = canStartExport && <Button variant="outline" className="self-start" onClick={() => { exp.reset(); setExporting(true); }} data-testid="export-open">
    <FileArchive aria-hidden="true" />Download as a cPanel backup
  </Button>;
  const exportStatus = can.export && !exp.busy && <>
    {exp.problem && exp.failure && <ProblemAlert problem={exp.failure.problem} testId="export-action-problem" />}
    <ExportStatus exp={exp} accountId={accountId} timezone={data.timezone} restricted={viewer.restricted} hostName={hostName} />
  </>;

  return <div className="flex w-full flex-col gap-4" data-testid="site-backups" data-account-id={accountId}>
    <h2 id="backups-heading" ref={headingRef} tabIndex={-1} className="sr-only outline-none">Backups</h2>
    {b.problem && <ProblemAlert problem={{ ...b.problem, next: `${b.problem.next} What is shown is from the last successful read.` }} onRetry={b.reload} testId="backups-problem" />}
    {!data.configured && <>{exportButton}{exportStatus}</>}
    {!data.configured
      ? <Empty className={`${panel} border-dashed py-10`} data-testid="backups-not-configured">
        <EmptyHeader>
          <EmptyMedia variant="icon"><HardDrive aria-hidden="true" /></EmptyMedia>
          <EmptyTitle>Backup storage is not set up</EmptyTitle>
          <EmptyDescription data-testid="backups-not-configured-next">{can.setUpStorage ? "Choose where to keep nightly backups." : `Nightly backups are off. ${onlyYourHostCan("set up backup storage", hostName)}`}</EmptyDescription>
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
          {exportButton}
        </div>}
        {!data.ready && <Alert variant="destructive">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle>Backups cannot run on this server</AlertTitle>
          <AlertDescription className="flex flex-col gap-2" data-testid="backups-not-ready">
            <span>The backup program is missing or is not the expected version. {can.backUp ? "Run the installer again on the server, then reload this page." : onlyYourHostCan("repair backups on this server", hostName)}</span>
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
          <JobLight label="Backup" result={data.last_backup} timezone={data.timezone} testId="last-backup" restricted={viewer.restricted} hostName={hostName} />
          <JobLight label={data.last_restore ? `Restore (${whatLabel[data.last_restore.what ?? "both"].toLowerCase()})` : "Restore"} result={data.last_restore} timezone={data.timezone} testId="last-restore" restricted={viewer.restricted} hostName={hostName} />
          {drill
            ? <div data-testid="last-drill"><StatusLight fact={{ tone: drill.passed ? "ok" : "problem", text: drill.passed ? "Restore test passed" : "Restore test failed", when: formatWhen(drill.checked_at, data.timezone) }} /></div>
            : <div className="text-sm text-muted-foreground" data-testid="last-drill">No restore test of this website yet</div>}
          {exportStatus}
        </section>

        <section className={`${panel} flex flex-col gap-3 p-4 md:p-6`} aria-labelledby="backups-list-heading">
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            <h3 id="backups-list-heading">Backups</h3>
            <span className="text-sm text-muted-foreground tabular-nums" data-testid="snapshots-count">
              {data.ready && data.snapshots.length > 0 && data.last_backup?.status !== "failed" && data.nightly_at && `Server schedule: nightly at ${data.nightly_at} (${data.timezone || "server time"}). `}
              Kept: {retention}
            </span>
          </div>
          {/* A customer restores any of these unless the website is suspended, and runs no backup by itself: say what is open to it and who can do the rest. */}
          {viewer.restricted && !can.backUp && <div className="text-sm text-foreground wrap-anywhere" data-testid="backups-host-only">
            {mayRestore ? `You can restore any of these: all of it, or one file or folder. ${onlyYourHostCan("run a backup now", hostName)}` : `This website is suspended. ${onlyYourHostCan("restore a backup or run one now", hostName)}`}
          </div>}
          {data.snapshots_error
            ? <ProblemAlert problem={{ what: "The backups could not be listed", why: viewer.restricted ? serverWordsForCustomer(listed.why, hostName) : listed.why, next: nextStepFor(viewer.restricted, listed.adminNext, `Try again. If it keeps failing, contact ${hostLabel(hostName)}.`), technical: listed.technical, status: 0 }} onRetry={b.reload} testId="snapshots-error" />
            : data.snapshots.length === 0
              ? <div className="text-sm text-muted-foreground" data-testid="snapshots-empty">{emptyBackupLine(data, can.backUp, hostLabel(hostName))}</div>
              : <Table aria-labelledby="backups-list-heading" data-testid="snapshots-table">
                <TableHeader>
                  <TableRow>
                    <TableHead scope="col">When</TableHead>
                    <TableHead scope="col" className="hidden text-end sm:table-cell">Size</TableHead>
                    <TableHead scope="col" className="hidden md:table-cell">Databases</TableHead>
                    {mayRestore && <TableHead scope="col"><span className="sr-only">Restore</span></TableHead>}
                    {ask && <TableHead scope="col"><span className="sr-only">Ask for a restore</span></TableHead>}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {data.snapshots.map((snapshot, index) => {
                    const when = formatWhen(snapshot.time, data.timezone);
                    const databases = snapshot.databases.length ? <span translate="no">{snapshot.databases.join(", ")}</span> : <span className="text-muted-foreground">None</span>;
                    return <TableRow key={snapshot.id} data-testid="snapshot-row">
                      <TableCell className="whitespace-normal">
                        <div className="tabular-nums">{when}{index === 0 && <span className="ms-2 text-xs text-muted-foreground">newest</span>}
                          {snapshot.id === data.last_restore?.before && <span className="ms-2 text-xs text-muted-foreground" data-testid="before-restore">before the last restore</span>}</div>
                        <div className="mt-1 text-xs text-muted-foreground md:hidden"><span className="tabular-nums sm:hidden">{formatBytes(snapshot.bytes)} · </span>{databases}</div>
                      </TableCell>
                      <TableCell className="hidden text-end tabular-nums sm:table-cell">{formatBytes(snapshot.bytes)}</TableCell>
                      <TableCell className="hidden whitespace-normal md:table-cell">{databases}</TableCell>
                      {mayRestore && <TableCell className="text-end"><div className="flex flex-wrap justify-end gap-2">
                        {mayBrowse && <Button variant="outline" size="sm" onClick={() => { b.reset(); setBrowse(snapshot); }} data-testid="browse-snapshot">
                          <FolderOpen aria-hidden="true" />Browse files<span className="sr-only"> in the backup of {when}</span>
                        </Button>}
                        <Button variant="outline" size="sm" disabled={b.running} focusableWhenDisabled onClick={() => { b.reset(); setRestoreFrom(snapshot); }} data-testid="restore-snapshot">
                          <ArchiveRestore aria-hidden="true" />Restore<span className="sr-only"> from the backup of {when}</span>
                        </Button>
                      </div></TableCell>}
                      {ask && <TableCell className="text-end whitespace-normal">
                        <Button variant="outline" size="sm" className="relative h-auto min-h-8 max-w-56 whitespace-normal text-start wrap-anywhere sm:max-w-72" onClick={() => setAskFor(snapshot)} data-testid="ask-restore">
                          <MessageSquare aria-hidden="true" /><span>Ask {hostName ? <bdi translate="no">{hostName}</bdi> : "your host"} to restore this<span className="sr-only"> (the backup of {when})</span></span>
                        </Button>
                      </TableCell>}
                    </TableRow>;
                  })}
                </TableBody>
              </Table>}
        </section>
      </>}

    <RestoreDialog data={data} snapshot={restoreFrom} first={viewer.restricted} onClose={() => setRestoreFrom(undefined)} busy={b.busy === "restore"} problem={b.failed("restore")}
      onRestore={(snapshot, what, typed) => void b.restore(snapshot, what, typed, viewer.restricted).then((ok) => { if (ok) { setRestoreFrom(undefined); focusStatus(true); } })} />
    {mayBrowse && <BackupFilesDialog accountId={accountId} data={data} snapshot={browse} onClose={() => setBrowse(undefined)} busy={b.busy === "restoreFile"} problem={b.failed("restoreFile")}
      onRestore={(snapshot, path, copyAs) => void b.restoreFile(snapshot, path, copyAs).then((ok) => { if (ok) { setBrowse(undefined); focusStatus(true); } })} />}
    {ask && <AskRestoreDialog data={data} snapshot={askFor} login={login} onClose={() => setAskFor(undefined)} />}
    {canShowExportDialog && <ExportDialog exp={exp} open={exporting} onOpenChange={setExporting} />}
    <div aria-live="polite" className="sr-only" data-testid="backups-announcer">{b.announcement}</div>
    <div aria-live="polite" className="sr-only" data-testid="export-announcer">{can.export && !exp.problem && exp.announcement}</div>
  </div>;
}
