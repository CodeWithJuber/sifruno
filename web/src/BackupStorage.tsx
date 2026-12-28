import { useCallback, useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { ArchiveRestore, CircleAlert, CircleCheck, HardDrive, KeyRound, LoaderCircle, Pencil, ShieldCheck, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { StatusLight } from "@/components/ui/status-light";
import { backupStatus, checkParts, failedHeading, firstNightlyNote, neverParts, oldParts } from "@/lib/backup-status";
import type { BackupStatus, FailedBackup, NamedLine } from "@/lib/backup-status";
import { formatDateTime, formatNumber } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { nightlyInstant } from "@/lib/people";
import { canClosePassword, confirmBackupPasswordSaved, formFromTarget, getBackupStorage, getSiteBackups, openBackupStorage, passwordFrom, pollIntervalMs, retention, saveBackupStorage, showBackupPassword, startDrill, targetChecks, checkBackupPassword } from "@/lib/site-backups-api";
import type { BackupStorage as Storage, DrillRecord, TargetField, TargetForm } from "@/lib/site-backups-api";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { CopyButton, panel, problemFrom, PruneSummary, TechnicalDetails } from "@/BackupParts";
import { ProblemAlert } from "@/components/problem-alert";
import { OldWebsites } from "@/OldWebsites";
import { ServerCopy } from "@/ServerCopy";
import type { Problem } from "@/BackupParts";
import { resultTechnical } from "@/lib/site-backups-api";
import { useShell } from "@/shell/context";

// backup storage: where every website's backups go, shown as state first:
// each website whose last backup failed, named, with when, why, the next
// step and its Backups tab (absent when none failed); the storage, the
// nightly time in the reader's own clock, the websites' last backups in one
// line, whether the password is saved, and the last restore test as a
// receipt, with "Test a restore now" beside it. Setting or changing the
// storage is a dialog with the server's key as its first step. The password arrives in the answer to
// a save, and can be shown again, until the admin confirms it is saved: the
// dialog stays until the server has recorded that, and the page keeps the
// password only while it is open. The same dialog opens storage that already
// holds a lost server's backups, with the password saved for it; its
// websites are then restored from the section under the storage
// (OldWebsites.tsx). The copies of the server's own settings have a section
// of their own (ServerCopy.tsx).

interface Saved { initialized: boolean; opened?: boolean; path: string; password?: string; storage: Storage }

// ---- Behaviour --------------------------------------------------------------

// The page's state and verbs: the storage settings and their loading, the
// password while it is shown, and the notice after a change.
function useBackupStorage() {
  const { revision, setPageResource } = useShell();
  const [storage, setStorage] = useState<Storage>();
  const [problem, setProblem] = useState<Problem>();
  const [loading, setLoading] = useState(true);
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [attempt, setAttempt] = useState(0);
  const [notice, setNotice] = useState("");
  const [password, setPassword] = useState<string>();
  const [revealing, setRevealing] = useState(false);
  const [revealProblem, setRevealProblem] = useState<Problem>();

  useEffect(() => {
    let live = true;
    const controller = new AbortController();
    setLoading(true);
    getBackupStorage({ signal: controller.signal }).then(
      (value) => { if (live) { setStorage(value); setProblem(undefined); setLoadedAt(new Date()); setLoading(false); } },
      (error: unknown) => { if (live) { setProblem(problemFrom(error, "The backup storage settings could not be loaded.")); setLoading(false); } },
    );
    return () => { live = false; controller.abort(); };
  }, [revision, attempt]);
  useEffect(() => {
    setPageResource("backup-storage", { data: storage, loading, error: problem?.what, loadedAt });
  }, [storage, loading, problem, loadedAt, setPageResource]);

  const reload = useCallback(() => setAttempt((value) => value + 1), []);
  const reveal = async () => {
    if (revealing) return;
    setRevealing(true);
    try { setPassword(await showBackupPassword()); setRevealProblem(undefined); }
    catch (error) { setRevealProblem(problemFrom(error, "The backup password could not be shown.")); }
    finally { setRevealing(false); }
  };
  const saved = (result: Saved) => {
    setStorage(result.storage);
    setNotice(result.opened ? `The backups in ${result.path} are open. This server's own backups go there too from now on.` : result.initialized ? `Saved. Backups go to ${result.path}.` : `Saved. The backups already in ${result.path} open with this server's password.`);
    if (result.password) setPassword(result.password);
  };
  const passwordSaved = (confirmed: Storage) => {
    setStorage(confirmed); setRevealProblem(undefined);
    setNotice("The backup password is marked as saved. The panel does not show it again.");
  };
  return { storage, problem, loading, reload, notice, password, revealing, revealProblem, reveal, saved, passwordSaved, forgetPassword: () => setPassword(undefined), setStorage };
}

// A restore test started from this page: which website, whether one runs,
// and its problem. The result is the server's last restore test, which the
// page reads again when the run ends.
function useRestoreTest(onFinished: () => void, preferred: string | undefined) {
  const [sites, setSites] = useState<Website[]>([]);
  const [picked, setPicked] = useState("");
  const [running, setRunning] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const [spoken, setSpoken] = useState("");
  useEffect(() => {
    let live = true;
    listWebsites().then((next) => { if (live) setSites(next); }, () => { if (live) setSites([]); });
    return () => { live = false; };
  }, []);
  // Until the admin picks one: the website tested last, which is the
  // likeliest to have a backup, else the first.
  const chosen = picked || (sites.some((site) => site.account_id === preferred) ? preferred ?? "" : sites[0]?.account_id ?? "");
  // While a test runs, ask every few seconds whether it has ended.
  useEffect(() => {
    if (!running || !chosen) return;
    let live = true;
    const timer = window.setInterval(() => {
      getSiteBackups(chosen).then((site) => {
        if (!live || site.running) return;
        setRunning(false); setSpoken("The restore test has finished."); onFinished();
      }, () => { /* A missed reading is asked again on the next tick. */ });
    }, pollIntervalMs);
    return () => { live = false; window.clearInterval(timer); };
  }, [running, chosen, onFinished]);
  const start = async () => {
    if (running || !chosen) return;
    setProblem(undefined); setSpoken("");
    try { await startDrill(chosen); setRunning(true); setSpoken("The restore test has started."); }
    catch (error) { setProblem(problemFrom(error, "The restore test did not start.")); }
  };
  return { sites, chosen, choose: setPicked, running, problem, spoken, start };
}

// ---- Pieces -----------------------------------------------------------------

// The last restore test as a receipt: the result and when (the light shows
// the date when it was not today), then which website and how many files
// were compared; the server's words and ids under Technical details. It is
// the page's one rich element.
function RestoreReceipt({ drill, configured }: { drill: DrillRecord | null; configured: boolean }) {
  if (!drill) return <div className="flex flex-col gap-1" data-testid="last-drill">
    <StatusLight tone="neutral" label="No restore test yet" className="font-medium" />
    <div className="text-sm text-muted-foreground">{configured ? "Test one website now, or wait for the weekly test." : "Set up backup storage first."}</div>
  </div>;
  const technical = resultTechnical(drill);
  return <div className="flex flex-col gap-3" data-testid="last-drill" data-passed={String(drill.passed)}>
    <div className="flex min-w-0 flex-col gap-1">
      <StatusLight tone={drill.passed ? "success" : "danger"} label={drill.passed ? "Passed" : "Failed"} at={drill.checked_at} className="font-medium" />
      <div className="text-sm text-muted-foreground"><bdi translate="no" className="wrap-anywhere">{drill.domain || "A website"}</bdi> · {formatNumber(drill.files)} files compared</div>
    </div>
    {!drill.passed && <div className="text-sm text-foreground">{drill.message}</div>}
    {technical && <TechnicalDetails>{drill.passed ? `${drill.message}\n` : ""}{technical}</TechnicalDetails>}
  </div>;
}

// Each website whose last backup failed, first on the page: when and what
// ran it, why in plain words, the next step, Technical details, and its
// Backups tab, where it can be backed up again. Absent when none failed.
function FailedBackups({ items }: { items: FailedBackup[] }) {
  if (items.length === 0) return null;
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="failed-backups-heading" data-testid="failed-backups">
    <h2 id="failed-backups-heading" className="flex items-center gap-2 px-4 pt-4 pb-3 md:px-6"><CircleAlert className="size-5 shrink-0 text-destructive" aria-hidden="true" />{failedHeading(items.length)}</h2>
    <ul role="list" className="border-t border-border">
      {items.map((item) => <li key={item.accountId} className="flex flex-wrap items-start gap-x-4 gap-y-3 border-t border-border px-4 py-4 first:border-t-0 md:px-6" data-testid="failed-backup" data-account-id={item.accountId}>
        <div className="flex min-w-0 flex-1 basis-72 flex-col gap-1 text-sm">
          <h3 className="font-medium wrap-anywhere text-foreground"><span className="sr-only">Problem: </span><bdi translate="no">{item.domain}</bdi></h3>
          <div className="text-muted-foreground" data-testid="failed-backup-when">{item.when}</div>
          <div className="text-foreground" data-testid="failed-backup-why">{item.why}</div>
          <div className="text-foreground" data-testid="failed-backup-next"><span className="font-medium">Next step:</span> {item.next}</div>
          {item.technical && <div className="pt-1"><TechnicalDetails>{item.technical}</TechnicalDetails></div>}
        </div>
        <Link to="/websites/sites/$accountId/backups" params={{ accountId: item.accountId }} className={buttonVariants({ variant: "outline", size: "sm" })} data-testid="failed-backup-open">
          Open its Backups tab<span className="sr-only">: {item.domain}</span>
        </Link>
      </li>)}
    </ul>
  </section>;
}

// A line of named websites, each a link to the tab where the line's step is
// taken: its Backups tab, where it can be backed up, or its Settings tab,
// which says what a check needs; past three, how many more (they are in the
// Websites list).
function NamedWebsites({ line, className, testId }: { line: NamedLine; className: string; testId: string }) {
  const linkClass = "text-primary underline underline-offset-4 hover:decoration-2";
  return <span className={`${className} wrap-anywhere`} data-testid={testId}>
    {line.lead}
    {line.names.map((name, i) => <span key={name.accountId}>
      {i > 0 && ", "}
      {line.tab === "settings"
        ? <Link to="/websites/sites/$accountId/settings" params={{ accountId: name.accountId }} className={linkClass} data-testid={`${testId}-link`}><bdi translate="no">{name.domain}</bdi><span className="sr-only">, Settings tab</span></Link>
        : <Link to="/websites/sites/$accountId/backups" params={{ accountId: name.accountId }} className={linkClass} data-testid={`${testId}-link`}><bdi translate="no">{name.domain}</bdi><span className="sr-only">, Backups tab</span></Link>}
      {name.note}
    </span>)}
    {line.more}{line.tail}
  </span>;
}

// The websites' last backups in one line of the storage's facts, and the
// websites not backed up for over two days or not yet, named, each a link
// to its Backups tab; then those waiting for a check, each a link to its
// Settings tab. Until a nightly backup has finished with backup storage
// set up, when the next one starts (nightlyAt, as the Schedule says it).
function LastBackupsFact({ status, nightlyAt }: { status: BackupStatus; nightlyAt: string }) {
  return <><dt className="text-muted-foreground">Last backups</dt>
    <dd className="flex min-w-0 flex-col gap-1" data-testid="last-backups" data-tone={status.tone}>
      <StatusLight tone={status.tone} label={status.line} />
      {status.noNightlyYet && status.waiting > 0 && <span className="text-muted-foreground" data-testid="last-backups-first-nightly">{firstNightlyNote(nightlyAt)}</span>}
      {status.old.length > 0 && <NamedWebsites line={oldParts(status.old)} className="text-foreground" testId="last-backups-old" />}
      {status.never.length > 0 && <NamedWebsites line={neverParts(status.never)} className="text-foreground" testId="last-backups-never" />}
      {status.check.length > 0 && <NamedWebsites line={checkParts(status.check)} className="text-foreground" testId="last-backups-check" />}
    </dd></>;
}

function FieldProblem({ id, message }: { id: string; message?: string }) {
  if (!message) return null;
  return <FieldError id={id}><span className="sr-only">Error: </span>{message}</FieldError>;
}

const order: TargetField[] = ["host", "port", "user", "path", "known_hosts"];

// Setting or changing the storage: the server's key first (it must be on
// the storage server before the check can sign in), then where to sign in.
// Checks run when a field is left and on save; focus goes to the first
// problem. The form keeps its values while the dialog is open.
//
// opening: storage that already holds backups, such as a lost server's. It
// asks for the password saved for them too, starts empty, and when this
// server has storage of its own, for a yes to leaving that one.
function StorageForm({ storage, opening = false, onSaved, onCancel, onDirty }: { storage: Storage; opening?: boolean; onSaved: (saved: Saved) => void; onCancel: () => void; onDirty: () => void }) {
  const [values, setValues] = useState<TargetForm>(() => formFromTarget(opening ? null : storage.target));
  const [password, setPassword] = useState("");
  const [passwordError, setPasswordError] = useState<string>();
  const [replace, setReplace] = useState(false);
  const [replaceError, setReplaceError] = useState<string>();
  const passwordRef = useRef<HTMLInputElement>(null);
  const replacing = opening && storage.configured;
  const [errors, setErrors] = useState<Partial<Record<TargetField, string>>>({});
  const touched = useRef(new Set<TargetField>());
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const fields = useRef<Partial<Record<TargetField, HTMLInputElement | HTMLTextAreaElement | null>>>({});

  const check = (field: TargetField, value: string) => targetChecks[field](field === "known_hosts" ? value : value.trim());
  const set = (field: TargetField, value: string) => {
    touched.current.add(field);
    onDirty();
    setValues((current) => ({ ...current, [field]: value }));
    if (errors[field]) setErrors((current) => ({ ...current, [field]: check(field, value) }));
  };
  const leave = (field: TargetField) => {
    if (touched.current.has(field)) setErrors((current) => ({ ...current, [field]: check(field, values[field]) }));
  };
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const found: Partial<Record<TargetField, string>> = {};
    for (const field of order) found[field] = check(field, values[field]);
    setErrors(found);
    const badPassword = opening ? checkBackupPassword(password.trim()) : undefined;
    const notReplacing = replacing && !replace ? "Tick this to go on, or cancel to keep the storage as it is." : undefined;
    setPasswordError(badPassword); setReplaceError(notReplacing);
    const first = order.find((field) => found[field]);
    if (first) { fields.current[first]?.focus(); return; }
    if (badPassword) { passwordRef.current?.focus(); return; }
    if (notReplacing) { document.getElementById("backup-open-replace")?.focus(); return; }
    setBusy(true); setProblem(undefined);
    try {
      if (opening) {
        const opened = await openBackupStorage(values, password, replacing && replace);
        onSaved({ initialized: false, opened: true, path: opened.target?.path ?? values.path.trim(), storage: opened });
        return;
      }
      const saved = await saveBackupStorage(values);
      onSaved({ initialized: saved.initialized, path: saved.target?.path ?? values.path.trim(), password: passwordFrom(saved), storage: saved });
    } catch (error) {
      setProblem(problemFrom(error, opening ? "The old backups were not opened." : "The backup storage was not saved."));
      setBusy(false);
    }
  };
  const bind = (field: TargetField) => {
    const id = `backup-target-${field}`;
    const describedBy = [`${id}-hint`, errors[field] ? `${id}-error` : ""].filter(Boolean).join(" ");
    return {
      id, name: field, required: true, translate: "no" as const, "aria-invalid": errors[field] ? true : undefined, "aria-describedby": describedBy,
      onBlur: () => leave(field),
      ref: (el: HTMLInputElement | HTMLTextAreaElement | null) => { fields.current[field] = el; },
    };
  };
  const identifier = { autoComplete: "off", autoCapitalize: "none", autoCorrect: "off", spellCheck: false } as const;
  const keyscan = `ssh-keyscan -p ${values.port.trim() || "22"} ${values.host.trim() || "HOST"}`;

  return <form method="post" noValidate aria-labelledby="backup-target-heading" onSubmit={(event) => void submit(event)} className="grid gap-4" data-testid="backup-target-form">
    <DialogHeader>
      <DialogTitle id="backup-target-heading">{opening ? "Open old backups" : storage.configured ? "Change backup storage" : "Set up backup storage"}</DialogTitle>
      <DialogDescription className="text-start">{opening ? "The storage where a lost server kept its backups, and the backup password you saved then." : "An SSH server other than this one, so the backups outlive it."}</DialogDescription>
    </DialogHeader>
    <section className="flex flex-col gap-2" aria-labelledby="backup-key-heading">
      <h3 id="backup-key-heading" className="flex items-center gap-2 text-sm font-medium"><KeyRound className="size-4" aria-hidden="true" />1. Add this key on the storage server</h3>
      <pre dir="ltr" translate="no" className="max-w-full overflow-x-auto rounded-lg border border-border bg-muted p-3 font-mono text-xs whitespace-pre-wrap break-all text-foreground" data-testid="backup-public-key"><code id="backup-public-key">{storage.public_key}</code></pre>
      <div className="flex flex-wrap items-center gap-2"><CopyButton text={storage.public_key} label="Copy key" testId="copy-public-key" /></div>
      <details className="text-sm">
        <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">Where the key goes</summary>
        <div className="mt-2 text-muted-foreground">In the backup user's <code translate="no">~/.ssh/authorized_keys</code>, or in <code translate="no">/etc/sifruno/ssh/authorized_keys/USER</code> on another Sifruno server.</div>
      </details>
    </section>
    <FieldGroup className="gap-4">
      <h3 className="text-sm font-medium">{opening ? "2. Where the old backups are" : "2. Where the backups go"}</h3>
      <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_7rem]">
        <Field data-invalid={errors.host ? true : undefined}>
          <FieldLabel htmlFor="backup-target-host">Storage server</FieldLabel>
          <Input {...bind("host")} {...identifier} type="text" inputMode="url" enterKeyHint="next" placeholder="backup.example.com…" value={values.host} onChange={(e) => set("host", e.target.value)} />
          <FieldDescription id="backup-target-host-hint" className="sr-only">A DNS name or IP address.</FieldDescription>
          <FieldProblem id="backup-target-host-error" message={errors.host} />
        </Field>
        <Field data-invalid={errors.port ? true : undefined}>
          <FieldLabel htmlFor="backup-target-port">SSH port</FieldLabel>
          <Input {...bind("port")} {...identifier} type="text" inputMode="numeric" enterKeyHint="next" value={values.port} onChange={(e) => set("port", e.target.value)} />
          <FieldDescription id="backup-target-port-hint" className="sr-only">Usually 22.</FieldDescription>
          <FieldProblem id="backup-target-port-error" message={errors.port} />
        </Field>
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field data-invalid={errors.user ? true : undefined}>
          <FieldLabel htmlFor="backup-target-user">User</FieldLabel>
          <Input {...bind("user")} {...identifier} type="text" enterKeyHint="next" value={values.user} onChange={(e) => set("user", e.target.value)} />
          <FieldDescription id="backup-target-user-hint" className="sr-only">The user the backups sign in as.</FieldDescription>
          <FieldProblem id="backup-target-user-error" message={errors.user} />
        </Field>
        <Field data-invalid={errors.path ? true : undefined}>
          <FieldLabel htmlFor="backup-target-path">Folder</FieldLabel>
          <Input {...bind("path")} {...identifier} className="font-mono" type="text" enterKeyHint="next" placeholder="/srv/backups/this-server…" value={values.path} onChange={(e) => set("path", e.target.value)} />
          <FieldDescription id="backup-target-path-hint" className="sr-only">{opening ? "The folder the old server kept its backups in." : "An empty folder, or the one this server's backups are in."}</FieldDescription>
          <FieldProblem id="backup-target-path-error" message={errors.path} />
        </Field>
      </div>
      <Field data-invalid={errors.known_hosts ? true : undefined}>
        <FieldLabel htmlFor="backup-target-known_hosts">Host key</FieldLabel>
        <FieldDescription id="backup-target-known_hosts-hint" className="text-start">Paste what <code className="text-foreground" translate="no">{keyscan}</code> prints on a trusted machine.</FieldDescription>
        <Textarea {...bind("known_hosts")} {...identifier} rows={3} maxLength={3500} dir="ltr" className="font-mono text-xs"
          value={values.known_hosts} onChange={(e) => set("known_hosts", e.target.value)} />
        <FieldProblem id="backup-target-known_hosts-error" message={errors.known_hosts} />
      </Field>
    </FieldGroup>
    {opening && <FieldGroup className="gap-4">
      <h3 className="text-sm font-medium">3. The backup password</h3>
      <Field data-invalid={passwordError ? true : undefined}>
        <FieldLabel htmlFor="backup-open-password">Saved backup password</FieldLabel>
        <Input ref={passwordRef} id="backup-open-password" {...identifier} type="password" translate="no" dir="ltr" className="font-mono" required enterKeyHint="done" value={password}
          aria-invalid={passwordError ? true : undefined} aria-describedby={passwordError ? "backup-open-password-hint backup-open-password-error" : "backup-open-password-hint"}
          onChange={(e) => { onDirty(); setPassword(e.target.value); if (passwordError) setPasswordError(checkBackupPassword(e.target.value.trim())); }} data-testid="backup-open-password" />
        <FieldDescription id="backup-open-password-hint" className="text-start">The one the old server's Backups page asked you to save. The panel checks it before it changes anything.</FieldDescription>
        <FieldProblem id="backup-open-password-error" message={passwordError} />
      </Field>
      {replacing && <Field data-invalid={replaceError ? true : undefined}>
        <label className="flex items-start gap-2 text-sm">
          <Checkbox id="backup-open-replace" className="translate-y-0.5" checked={replace} onCheckedChange={(checked) => { onDirty(); setReplace(checked); if (checked) setReplaceError(undefined); }} aria-describedby={replaceError ? "backup-open-replace-error" : undefined} data-testid="backup-open-replace" />
          <span className="min-w-0 wrap-anywhere">Use it in place of <code translate="no">{storage.target?.host}:{storage.target?.path}</code>. The backups there stay, and only its own saved password opens them.</span>
        </label>
        <FieldProblem id="backup-open-replace-error" message={replaceError} />
      </Field>}
    </FieldGroup>}
    {problem && <ProblemAlert problem={problem} testId="backup-target-problem" />}
    <span className="text-sm text-muted-foreground" role="status">{busy ? "Signing in to the storage server and opening the folder… This can take 3 minutes." : ""}</span>
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      <Button type="submit" disabled={busy} data-testid="save-backup-target">
        {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Checking…" : opening ? "Check and open" : "Save and check"}
      </Button>
    </DialogFooter>
  </form>;
}

// It closes only after the admin says the password is saved and the server
// has recorded that: not by a click outside, and not by Esc before that.
// Esc once the box is ticked confirms, as the button does.
function PasswordDialog({ password, onConfirmed, onClosed }: { password: string; onConfirmed: (storage: Storage) => void; onClosed: () => void }) {
  const [saved, setSaved] = useState(false);
  const [open, setOpen] = useState(true);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const confirm = async () => {
    if (busy || !canClosePassword(saved)) return;
    setBusy(true); setProblem(undefined);
    try { onConfirmed(await confirmBackupPasswordSaved()); setOpen(false); }
    catch (error) { setProblem(problemFrom(error, "The backup password was not marked as saved.")); }
    finally { setBusy(false); }
  };
  return <Dialog open={open} disablePointerDismissal onOpenChange={(next) => { if (!next) void confirm(); }} onOpenChangeComplete={(next) => { if (!next) onClosed(); }}>
    <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="password-dialog" initialFocus={() => document.getElementById("backup-password-value") ?? true}>
      <DialogHeader>
        <DialogTitle className="leading-snug">Save the backup password</DialogTitle>
        <DialogDescription className="text-start">Without it, the backups cannot be restored on another server.</DialogDescription>
      </DialogHeader>
      <div className="flex flex-col gap-2">
        <Label htmlFor="backup-password-value">Backup password</Label>
        <Input id="backup-password-value" readOnly value={password} dir="ltr" translate="no" className="bg-muted font-mono" onFocus={(e) => e.currentTarget.select()} data-testid="backup-password" autoComplete="off" spellCheck={false} />
        <span><CopyButton text={password} label="Copy password" testId="copy-password" /></span>
      </div>
      <Alert variant="warning">
        <TriangleAlert aria-hidden="true" />
        <AlertDescription>Keep it in a password manager, away from this server. With it and the folder, anyone can read the backups.</AlertDescription>
      </Alert>
      <label className="flex items-start gap-2 text-sm">
        <Checkbox className="translate-y-0.5" checked={saved} onCheckedChange={(checked) => setSaved(checked)} data-testid="password-saved" />
        <span>The password is saved somewhere safe</span>
      </label>
      {problem && <ProblemAlert problem={problem} testId="password-confirm-problem" />}
      <DialogFooter>
        <Button type="button" disabled={!saved || busy} focusableWhenDisabled aria-describedby="backup-password-close-note" onClick={() => void confirm()} data-testid="close-password">
          {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Saving…" : "Done"}
        </Button>
        <span id="backup-password-close-note" className="sr-only">Available once the box above is ticked. The panel then stops showing the password.</span>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

// ---- The screen -------------------------------------------------------------

export function BackupStorage() {
  const model = useBackupStorage();
  const { storage, problem, loading, notice, password } = model;
  const test = useRestoreTest(model.reload, storage?.last_drill?.account_id);
  const [formOpen, setFormOpen] = useState(false);
  const [opening, setOpening] = useState(false);
  const [formDirty, setFormDirty] = useState(false);
  const [formRound, setFormRound] = useState(0);
  useLeaveGuard(formOpen && formDirty, "Leave this page? What you typed about the backup storage is not saved.");
  const noticeRef = useRef<HTMLDivElement>(null);
  const openForm = (old: boolean) => { setOpening(old); setFormDirty(false); setFormRound((value) => value + 1); setFormOpen(true); };

  if (!storage) return <div className="flex w-full max-w-5xl flex-col gap-4" data-testid="backup-storage">
    {problem
      ? <ProblemAlert problem={problem} onRetry={model.reload} retrying={model.loading} testId="backup-storage-problem" />
      : loading && <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true"><span className="sr-only">Loading the backup storage settings…</span><Skeleton className="h-8 w-1/2" /><Skeleton className="h-24 w-full" /></div>}
  </div>;

  const target = storage.target;
  const last = backupStatus(storage, new Date());
  const nightly = nightlyInstant(storage.nightly_at, storage.timezone);
  const nightlyAt = nightly ? `${formatDateTime(new Date(nightly), "time")}, your time` : `${storage.nightly_at}, ${storage.timezone || "server time"}`;
  const nightlyText = `Every night at ${nightlyAt}`;
  return <div className="flex w-full max-w-5xl flex-col gap-4" data-testid="backup-storage" data-configured={String(storage.configured)}>
    {problem && <ProblemAlert problem={{ ...problem, next: `${problem.next} The settings below are from the last successful read.` }} onRetry={model.reload} retrying={model.loading} testId="backup-storage-problem" />}
    {!storage.ready && <Alert variant="destructive" data-testid="restic-not-ready">
      <CircleAlert aria-hidden="true" />
      <AlertTitle>No backup can run on this server yet</AlertTitle>
      <AlertDescription className="flex flex-col gap-1">
        <div>The backup program is missing, or is not the version the panel needs.</div>
        <div><span className="font-medium">Next step:</span> Run the installer again; it installs the version the panel needs. Then reload this page.</div>
        <TechnicalDetails>restic is missing or is not the expected version; the installer installs restic 0.20.0</TechnicalDetails>
      </AlertDescription>
    </Alert>}
    {notice && <Alert variant="success" role="status" data-testid="backup-storage-notice" ref={noticeRef} tabIndex={-1}>
      <CircleCheck aria-hidden="true" />
      <AlertTitle className="wrap-anywhere">{notice}</AlertTitle>
    </Alert>}
    {last?.unread && <ProblemAlert problem={{ ...last.unread, status: 0 }} onRetry={model.reload} retrying={model.loading} testId="last-backups-problem" />}
    {last && <FailedBackups items={last.failed} />}
    <div className="grid items-start gap-4 lg:grid-cols-2">
      <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby="backup-storage-heading">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 id="backup-storage-heading" className="flex items-center gap-2"><HardDrive className="size-5 text-muted-foreground" aria-hidden="true" />Storage</h2>
          {storage.configured
            ? <Button variant="outline" onClick={() => openForm(false)} data-testid="change-storage"><Pencil aria-hidden="true" data-icon="inline-start" />Change</Button>
            : <Button onClick={() => openForm(false)} disabled={!storage.ready} data-testid="set-up-storage">Set up backup storage</Button>}
        </div>
        <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm" data-testid="backup-facts">
          <dt className="text-muted-foreground">Goes to</dt>
          <dd className="wrap-anywhere text-foreground" data-testid="backup-target">{target ? <code translate="no">{target.user}@{target.host}:{target.port}{target.path}</code> : <span className="text-muted-foreground">Not set up yet</span>}</dd>
          {storage.configured && <><dt className="text-muted-foreground">Schedule</dt>
            <dd className="text-foreground" data-testid="backup-schedule">{nightlyText}</dd>
            <dt className="text-muted-foreground">Kept</dt>
            <dd className="text-foreground">{retention}</dd></>}
          {last && <LastBackupsFact status={last} nightlyAt={nightlyAt} />}
          {storage.configured && <><dt className="text-muted-foreground">Password</dt>
            <dd className="text-foreground">{storage.password_saved ? <Badge variant="success"><ShieldCheck aria-hidden="true" data-icon="inline-start" />Saved</Badge> : <Badge variant="warning">Not saved yet</Badge>}</dd></>}
        </dl>
        {storage.configured && !storage.password_saved && !password && <div className="flex flex-col items-start gap-2" data-testid="password-not-saved">
          <div className="text-sm text-foreground">Save the password away from this server. Without it, no other server can restore the backups.</div>
          <Button type="button" variant="outline" disabled={model.revealing} focusableWhenDisabled onClick={() => void model.reveal()} data-testid="show-password">
            {model.revealing ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <KeyRound aria-hidden="true" data-icon="inline-start" />}{model.revealing ? "Getting the password…" : "Show the password"}
          </Button>
        </div>}
        {model.revealProblem && <ProblemAlert problem={model.revealProblem} onRetry={model.reveal} retrying={model.revealing} testId="show-password-problem" />}
        {storage.configured && <PruneSummary prune={storage.last_prune} timezone={storage.timezone} />}
      </section>

      <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby="restore-test-heading" data-testid="restore-test">
        <h2 id="restore-test-heading">Last restore test</h2>
        <RestoreReceipt drill={storage.last_drill} configured={storage.configured} />
        {storage.configured && <div className="flex flex-col gap-2 border-t border-border pt-4">
          <Label htmlFor="restore-test-site">Test a restore of</Label>
          <div className="flex flex-col gap-2 sm:flex-row">
            <NativeSelect id="restore-test-site" className="w-full min-w-0 sm:flex-1" value={test.chosen} disabled={test.running || test.sites.length === 0} onChange={(event) => test.choose(event.target.value)} data-testid="restore-test-site">
              {test.sites.map((site) => <NativeSelectOption key={site.account_id} value={site.account_id}>{site.domain}</NativeSelectOption>)}
            </NativeSelect>
            <Button type="button" disabled={test.running || !test.chosen} onClick={() => void test.start()} data-testid="restore-test-start">
              {test.running ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <ShieldCheck aria-hidden="true" data-icon="inline-start" />}{test.running ? "Testing…" : "Test a restore now"}
            </Button>
          </div>
          <div className="text-xs text-muted-foreground">Restores the newest backup into a private folder. The live website is not touched.</div>
          <span role="status" className="sr-only">{test.spoken}</span>
          {test.problem && <ProblemAlert problem={test.problem} testId="restore-test-problem" />}
        </div>}
      </section>
    </div>

    <ServerCopy storage={storage} onStorage={model.setStorage} />

    <OldWebsites configured={storage.configured} round={formRound} openButton={<Button type="button" variant="outline" disabled={!storage.ready} onClick={() => openForm(true)} data-testid="open-old-backups"><ArchiveRestore aria-hidden="true" data-icon="inline-start" />Open old backups</Button>} />

    <details className={`${panel} p-4 text-sm md:px-6`} data-testid="backup-how">
      <summary className="w-fit cursor-pointer font-medium text-foreground">How backups work</summary>
      <div className="mt-3 flex flex-col gap-2 text-muted-foreground">
        <div>Every night the panel copies its own settings, then each website's files and databases, to the backup storage, encrypted with a password only this server holds.</div>
        <div>The storage must be another server you can reach over SSH, such as a storage box or a second Sifruno server, so the backups survive if this one fails.</div>
        <div>Each week the panel restores one website's newest backup into a private folder and compares it with its file list. Older backups are then removed; what stays is {retention}.</div>
      </div>
    </details>

    <Dialog open={formOpen} disablePointerDismissal onOpenChange={(next) => { if (!next) setFormOpen(false); }}>
      <DialogContent showCloseButton={false} className="sm:max-w-xl" data-testid="backup-storage-dialog">
        <StorageForm key={formRound} storage={storage} opening={opening} onCancel={() => setFormOpen(false)} onDirty={() => setFormDirty(true)} onSaved={(result) => {
          setFormOpen(false); setFormDirty(false);
          model.saved(result);
          if (!result.password) window.requestAnimationFrame(() => noticeRef.current?.focus());
        }} />
      </DialogContent>
    </Dialog>
    {password && <PasswordDialog password={password} onConfirmed={model.passwordSaved} onClosed={() => { model.forgetPassword(); window.requestAnimationFrame(() => noticeRef.current?.focus()); }} />}
  </div>;
}
