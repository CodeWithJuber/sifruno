import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link, useLocation } from "@tanstack/react-router";
import { ArchiveRestore, Check, Copy, DatabaseBackup, ExternalLink, FileArchive, LoaderCircle, Mail, MessageSquare, Phone, TriangleAlert } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { Textarea } from "@/components/ui/textarea";
import { contactView, hasWayToReach } from "@/lib/host-contact";
import { capNotice, copiedText, prepareRequest, utcTime } from "@/lib/restore-request";
import { formatBytes } from "@/lib/format";
import { websiteBackupState } from "@/lib/backup-status";
import { backupAnchor, beforeCopy, shortBackup } from "@/lib/put-live";
import { backedUpFirst, checkConfirmDomain, emptyBackupLine, formatWhen, jobFailure, listFailure, restoreEffect, retention, runningLine, whatLabel } from "@/lib/site-backups-api";
import type { JobResult, RestoreWhat, SiteBackups as Backups, Snapshot } from "@/lib/site-backups-api";
import { hostLabel, nextStepFor, onlyYourHostCan, serverWordsForCustomer } from "@/lib/your-host";
import { TechnicalDetails } from "@/BackupParts";
import { BackupFilesDialog } from "@/SiteBackupFiles";
import { usePlanToolsOff } from "@/websites/plan-tools";
import type { Problem } from "@/websites/state";
import { useShell } from "@/shell/context";
import { useSiteBackups, useSiteExport } from "@/websites/use-site-backups";
import { ExportDialog, ExportStatus } from "@/SiteExport";
import { ActionMenu, BusyButton, linkButton, Outcome } from "./WebsitesPage";
import type { MenuAction } from "./WebsitesPage";

// One website's Backups: how things stand in one line, with "Back up now"
// and a copy to download beside it; then the backups by date, each with
// Restore behind a typed confirmation, and the rarer ways in its menu. Backup
// ids appear only under Technical details. A customer's login reads and
// restores the backups (the website is backed up as it is first) and
// downloads a copy; where only an admin can act (storage, a backup now), the
// page says that its host can, by name when the admin set one. While the
// website is suspended its customer restores nothing, and each backup offers
// to write the request for one to its host (AskRestoreDialog).

const panel = "rounded-lg border border-border bg-card";
const whats: RestoreWhat[] = ["files", "database", "both"];

// first: the website is backed up as it is before the restore (a customer's).
function RestoreDialog({ data, snapshot, only, first, onClose, busy, problem, onRestore }: { data: Backups; snapshot?: Snapshot; only?: RestoreWhat; first: boolean; onClose: () => void; busy: boolean; problem?: Problem; onRestore: (snapshot: Snapshot, what: RestoreWhat, typed: string) => void }) {
  const hasDatabase = Boolean(snapshot?.databases.length);
  const [what, setWhat] = useState<RestoreWhat>("both");
  const [typed, setTyped] = useState("");
  const [error, setError] = useState<string>();
  const inputRef = useRef<HTMLInputElement>(null);
  useEffect(() => { if (snapshot) { setWhat(only ?? (snapshot.databases.length ? "both" : "files")); setTyped(""); setError(undefined); } }, [snapshot, only]);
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
          {error && <FieldError id="restore-confirm-error"><span className="sr-only">Error: </span>{error}</FieldError>}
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
            This writes a message for you to send to {label}. It restores nothing by itself. A restore replaces the website's files and databases, so you may be asked to confirm.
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
          <FieldDescription id={`${ids}-note-hint`}>For example: the shop page is blank since yesterday's update.</FieldDescription>
          {notice && <p id={`${ids}-note-cut`} className="text-sm text-foreground" data-testid="ask-restore-cut">{notice}</p>}
        </Field>
        <Disclosure label="The whole request" open={showWhole} onToggle={setShowWhole} testId="ask-restore-whole" bodyClassName="ps-0">
          <div className="max-h-56 overflow-y-auto rounded-lg border border-border bg-muted p-3 text-xs whitespace-pre-wrap wrap-anywhere text-foreground" dir="auto" data-testid="ask-restore-text">{prepared.text}</div>
        </Disclosure>
        <TechnicalDetails>{`backup id: ${snapshot.id}\nbackup time (UTC): ${utcTime(snapshot.time)}\ndatabases: ${snapshot.databases.join(", ") || "none"}`}</TechnicalDetails>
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

// Why a job failed, in the server's plain words, then the next step for who
// is reading (restricted: a customer, or an admin viewing as one), with the
// step, the admin's step and the server's own words under Technical details.
function JobProblem({ result, testId, restricted, hostName }: { result: JobResult; testId: string; restricted: boolean; hostName?: string }) {
  const failure = jobFailure(result, hostLabel(hostName), !usePlanToolsOff().includes("files"));
  return <div className="flex flex-col gap-2 text-sm" data-testid={`${testId}-problem`}>
    <p className="text-muted-foreground">
      {failure.why && <><span data-testid={`${testId}-why`}>{restricted ? serverWordsForCustomer(failure.why, hostName) : failure.why}</span>{" "}</>}
      <span className="font-medium text-foreground">Next step:</span> <span data-testid={`${testId}-next`}>{nextStepFor(restricted, failure.adminNext, failure.customerNext)}</span>
    </p>
    {failure.technical && <TechnicalDetails>{failure.technical}</TechnicalDetails>}
  </div>;
}

// The last restore: when, and what came back and is left to do, or why not.
function LastRestore({ result, timezone, restricted, hostName }: { result: JobResult; timezone: string; restricted: boolean; hostName?: string }) {
  const ok = result.status === "succeeded";
  return <div className="flex flex-col gap-1" data-testid="last-restore" data-status={result.status}>
    <StatusLight tone={ok ? "success" : "danger"} label={`Restore (${whatLabel[result.what ?? "both"].toLowerCase()}) ${ok ? "finished" : "failed"} ${formatWhen(result.finished_at, timezone)}`} />
    <div className="ps-4">
      {ok ? <p className="text-sm text-muted-foreground" data-testid="last-restore-message">{restricted ? serverWordsForCustomer(result.message, hostName) : result.message}</p>
        : <JobProblem result={result} testId="last-restore" restricted={restricted} hostName={hostName} />}
    </div>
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
  const [restoreFrom, setRestoreFrom] = useState<{ snapshot: Snapshot; only?: RestoreWhat }>();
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
  const statusRef = useRef<HTMLDivElement>(null);
  const data = b.data;
  // A test copy that was put live leads back to the backup made before it.
  const hash = useLocation({ select: (location) => location.hash });
  const arrivedAt = useRef("");
  const arrive = (node: HTMLLIElement | null) => {
    if (!node || arrivedAt.current === hash) return;
    arrivedAt.current = hash;
    node.focus();
  };

  const domain = data?.domain;
  useEffect(() => {
    if (!domain) return;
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
  // The copy to download comes from the live website, not from backup storage.
  const exportButton = canStartExport && <Button variant="outline" onClick={() => { exp.reset(); setExporting(true); }} data-testid="export-open">
    <FileArchive aria-hidden="true" />Download a copy
  </Button>;
  const exportStatus = can.export && !exp.busy && <>
    {exp.problem && exp.failure && <ProblemAlert problem={exp.failure.problem} testId="export-action-problem" />}
    <ExportStatus exp={exp} accountId={accountId} timezone={data.timezone} restricted={viewer.restricted} hostName={hostName} />
  </>;
  const state = websiteBackupState(data, new Date());
  const nightly = data.ready && data.snapshots.length > 0 && data.last_backup?.status !== "failed" && data.nightly_at;
  // A kind is worth saying only when it is not the website's usual one.
  const someDatabase = data.snapshots.some((snapshot) => snapshot.databases.length > 0);
  // The rarer ways back from one backup, behind its "…".
  const more = (snapshot: Snapshot): MenuAction[] => [
    ...(mayBrowse ? [{ label: "Get one file or folder…", testId: "browse-snapshot", onClick: () => { b.reset(); setBrowse(snapshot); } }] : []),
    ...(snapshot.databases.length ? [{ label: "Restore only the database…", testId: "restore-database", disabled: b.running, onClick: () => { b.reset(); setRestoreFrom({ snapshot, only: "database" }); } }] : []),
  ];

  return <div className="flex w-full flex-col gap-4" data-testid="site-backups" data-account-id={accountId}>
    {b.problem && <ProblemAlert problem={{ ...b.problem, next: `${b.problem.next} What is shown is from the last successful read.` }} onRetry={b.reload} testId="backups-problem" />}
    {!data.configured
      ? <section className={`${panel} flex flex-col gap-3 p-4 md:p-6`} data-testid="backups-not-configured">
        <div className="flex flex-col gap-1">
          <h2 className="text-base font-medium"><StatusLight tone="danger" label="Backup storage is not set up" className="text-base" /></h2>
          <div className="text-sm text-muted-foreground" data-testid="backups-not-configured-next">{can.setUpStorage ? "This website is not backed up." : `Nightly backups are off. ${onlyYourHostCan("set up backup storage", hostName)}`}</div>
        </div>
        <div className="flex flex-wrap gap-2">
          {can.setUpStorage && <Link to="/server/backups" className={linkButton("default")} data-testid="go-backup-storage">Set up backup storage</Link>}
          {exportButton}
        </div>
        {exportStatus}
      </section>
      : <>
        {!data.ready && <Alert variant="destructive">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle>Backups cannot run on this server</AlertTitle>
          <AlertDescription className="flex flex-col gap-2" data-testid="backups-not-ready">
            <span>The backup program is missing or is not the expected version. {can.backUp ? "Run the installer again on the server, then reload this page." : onlyYourHostCan("repair backups on this server", hostName)}</span>
            <TechnicalDetails>restic is missing or is not the expected version</TechnicalDetails>
          </AlertDescription>
        </Alert>}
        {b.failure && <ProblemAlert problem={b.failure.problem} testId="backup-action-problem" />}
        <section ref={statusRef} tabIndex={-1} className={`${panel} flex flex-col gap-4 p-4 outline-none md:p-6`} aria-labelledby="backup-status-heading" data-testid="backup-status">
          <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
            <div className="flex min-w-0 grow basis-72 flex-col gap-1">
              <h2 id="backup-status-heading" data-testid={data.last_backup ? "last-backup" : undefined} data-status={data.last_backup?.status}>
                <StatusLight tone={state.tone} label={state.line} className="text-base font-medium" />
              </h2>
              <div className="text-sm text-muted-foreground tabular-nums" data-testid="snapshots-count">
                {nightly && `Backed up nightly at ${data.nightly_at} (${data.timezone || "server time"}). `}Kept: {retention}.
              </div>
            </div>
            {/* wrap-reverse: where the two do not fit a line, "Back up now" is the upper one. */}
            {(can.backUp || canStartExport) && <div className="flex flex-wrap-reverse gap-2">
              {exportButton}
              {can.backUp && <Button disabled={b.running} focusableWhenDisabled onClick={() => void b.backUpNow().then(focusStatus)} data-testid="back-up-now">
                {b.busy === "backup" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <DatabaseBackup aria-hidden="true" />}Back up now
              </Button>}
            </div>}
          </div>
          {data.running
            ? <div className="flex items-center gap-2 text-sm text-foreground" data-testid="backup-running" data-kind={data.running.kind}>
              <LoaderCircle className="size-4 text-muted-foreground motion-safe:animate-spin" aria-hidden="true" />{runningLine(data.running, data.timezone)}
            </div>
            : b.notice && <Outcome text={b.notice} testId="backup-started" />}
          {data.last_backup?.status === "failed" && <JobProblem result={data.last_backup} testId="last-backup" restricted={viewer.restricted} hostName={hostName} />}
          {data.last_restore && <LastRestore result={data.last_restore} timezone={data.timezone} restricted={viewer.restricted} hostName={hostName} />}
          {(drill || can.drill) && <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span data-testid="last-drill">{drill
              ? <StatusLight tone={drill.passed ? "success" : "danger"} label={`Restore test ${drill.passed ? "passed" : "failed"} ${formatWhen(drill.checked_at, data.timezone)}`} />
              : <span className="text-sm text-muted-foreground">No restore test yet</span>}</span>
            {can.drill && <Button variant="link" className="h-auto p-0 pointer-coarse:min-h-11" disabled={b.running || data.snapshots.length === 0} focusableWhenDisabled title={data.snapshots.length === 0 ? "Make a backup first" : undefined} onClick={() => void b.testRestore().then(focusStatus)} data-testid="drill-now">
              {b.busy === "drill" && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}Test a restore
            </Button>}
          </div>}
          {exportStatus}
        </section>

        <section className={`${panel} flex flex-col gap-2 p-4 md:px-6`} aria-labelledby="backups-list-heading">
          <h2 id="backups-list-heading" className="text-base">Kept backups</h2>
          {/* A customer restores any of these unless the website is suspended, and runs no backup by itself: say what is open to it and who can do the rest. */}
          {viewer.restricted && !can.backUp && <div className="text-sm text-muted-foreground wrap-anywhere" data-testid="backups-host-only">
            {mayRestore ? onlyYourHostCan("run a backup now", hostName) : `This website is suspended. ${onlyYourHostCan("restore a backup or run one now", hostName)}`}
          </div>}
          {data.snapshots_error
            ? <ProblemAlert problem={{ what: "The backups could not be listed", why: viewer.restricted ? serverWordsForCustomer(listed.why, hostName) : listed.why, next: nextStepFor(viewer.restricted, listed.adminNext, `Try again. If it keeps failing, contact ${hostLabel(hostName)}.`), technical: listed.technical, status: 0 }} onRetry={b.reload} testId="snapshots-error" />
            : data.snapshots.length === 0
              ? <div className="text-sm text-muted-foreground" data-testid="snapshots-empty">{emptyBackupLine(data, can.backUp, hostLabel(hostName))}</div>
              : <ul role="list" aria-labelledby="backups-list-heading" className="divide-y divide-border" data-testid="snapshots-table">
                {data.snapshots.map((snapshot) => {
                  const when = formatWhen(snapshot.time, data.timezone);
                  const actions = more(snapshot);
                  const asked = hash === backupAnchor(snapshot.id);
                  return <li key={snapshot.id} {...(asked ? { id: hash, tabIndex: -1, ref: arrive } : {})} className={`flex scroll-mt-20 flex-wrap items-center justify-between gap-x-4 gap-y-2 py-2 ${asked ? "-mx-2 rounded-md bg-muted px-2 outline-none focus-visible:ring-2 focus-visible:ring-ring" : ""}`} data-testid="snapshot-row" data-asked={asked || undefined}>
                    <div className="flex min-w-0 flex-1 flex-col gap-x-4 text-sm sm:flex-row sm:flex-wrap sm:items-baseline">
                      <span className="text-foreground tabular-nums sm:min-w-44">{when}</span>
                      <span className="text-muted-foreground tabular-nums">{formatBytes(snapshot.bytes)}</span>
                      {someDatabase && !snapshot.databases.length && <span className="text-muted-foreground">No database</span>}
                      {snapshot.id === data.last_restore?.before && <span className="text-muted-foreground" data-testid="before-restore">Made before the last restore</span>}
                      {asked && <span className="text-foreground" data-testid="before-copy">{beforeCopy} <span className="font-mono text-xs text-muted-foreground" translate="no">{shortBackup(snapshot.id)}</span></span>}
                    </div>
                    {mayRestore && <div className="ms-auto flex items-center gap-1">
                      <Button variant="outline" size="sm" disabled={b.running} focusableWhenDisabled onClick={() => { b.reset(); setRestoreFrom({ snapshot }); }} data-testid="restore-snapshot">
                        Restore…<span className="sr-only"> from the backup of {when}</span>
                      </Button>
                      {actions.length > 0 && <ActionMenu label={`More for the backup of ${when}`} testId="backup-menu" actions={actions} />}
                    </div>}
                    {ask && <Button variant="outline" size="sm" className="relative ms-auto h-auto min-h-8 max-w-full whitespace-normal text-start wrap-anywhere" onClick={() => setAskFor(snapshot)} data-testid="ask-restore">
                      <MessageSquare aria-hidden="true" /><span>Ask {hostName ? <bdi translate="no">{hostName}</bdi> : "your host"} to restore this<span className="sr-only"> (the backup of {when})</span></span>
                    </Button>}
                  </li>;
                })}
              </ul>}
        </section>
      </>}

    <RestoreDialog data={data} snapshot={restoreFrom?.snapshot} only={restoreFrom?.only} first={viewer.restricted} onClose={() => setRestoreFrom(undefined)} busy={b.busy === "restore"} problem={b.failed("restore")}
      onRestore={(snapshot, what, typed) => void b.restore(snapshot, what, typed, viewer.restricted).then((ok) => { if (ok) { setRestoreFrom(undefined); focusStatus(true); } })} />
    {mayBrowse && <BackupFilesDialog accountId={accountId} data={data} snapshot={browse} onClose={() => setBrowse(undefined)} busy={b.busy === "restoreFile"} problem={b.failed("restoreFile")}
      onRestore={(snapshot, path, copyAs) => void b.restoreFile(snapshot, path, copyAs).then((ok) => { if (ok) { setBrowse(undefined); focusStatus(true); } })} />}
    {ask && <AskRestoreDialog data={data} snapshot={askFor} login={login} onClose={() => setAskFor(undefined)} />}
    {canShowExportDialog && <ExportDialog exp={exp} open={exporting} onOpenChange={setExporting} />}
    <div aria-live="polite" className="sr-only" data-testid="backups-announcer">{b.announcement}</div>
    <div aria-live="polite" className="sr-only" data-testid="export-announcer">{can.export && !exp.problem && exp.announcement}</div>
  </div>;
}
