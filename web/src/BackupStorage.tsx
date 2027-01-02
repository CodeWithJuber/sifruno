import { useCallback, useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { ArchiveRestore, CircleAlert, CircleCheck, KeyRound, LoaderCircle, ShieldCheck, TriangleAlert } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { StatusLight } from "@/components/ui/status-light";
import { backupStatus, checkParts, failedHeading, firstNightlyNote, neverParts, oldParts } from "@/lib/backup-status";
import type { BackupStatus, FailedBackup, NamedLine } from "@/lib/backup-status";
import { formatDateTime, formatNumber } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { nightlyInstant } from "@/lib/people";
import { canClosePassword, confirmBackupPasswordSaved, formFromTarget, getBackupStorage, getSiteBackups, openBackupStorage, passwordFrom, pollIntervalMs, retention, saveBackupStorage, showBackupPassword, startDrill, checkTarget, checkBackupPassword } from "@/lib/site-backups-api";
import type { BackupStorage as Storage, DrillRecord, TargetField, TargetForm } from "@/lib/site-backups-api";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { CopyButton, panel, problemFrom, PruneSummary, TechnicalDetails } from "@/BackupParts";
import { LockedKeepRow, LockedKeyLines, StorageLockRow } from "@/BackupLock";
import { ProblemAlert } from "@/components/problem-alert";
import { OldWebsites } from "@/OldWebsites";
import { ServerCopy } from "@/ServerCopy";
import type { Problem } from "@/BackupParts";
import { resultTechnical } from "@/lib/site-backups-api";
import { useShell } from "@/shell/context";

// The server's Backups page. State first: how the websites' last backups
// stand, and each website whose last one failed, named, with why, the next
// step and its Backups page. Then one row each for where backups go, when,
// how long they are kept, the restore test and the server's own settings
// (ServerCopy.tsx); getting a lost server back (OldWebsites.tsx) and how
// backups work open on a press. Setting or changing the storage is a dialog
// with the kind of storage and the server's key as its first steps. On
// storage this server can only add to, two rows more say whether that was
// found to be so and how old backups go there (BackupLock.tsx). The password arrives in the
// answer to a save, and can be shown again, until the admin confirms it is
// saved: the dialog stays until the server has recorded that, and the page
// keeps the password only while it is open. The same dialog opens storage
// that already holds a lost server's backups, with the password saved for
// it.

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
  const [openedOld, setOpenedOld] = useState(false);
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
    if (result.opened) setOpenedOld(true);
    const done = result.opened ? `The backups in ${result.path} are open. This server's own backups go there too from now on.` : result.initialized ? `Saved. Backups go to ${result.path}.` : `Saved. The backups already in ${result.path} open with this server's password.`;
    // Storage found not locked is never saved, so what is left is not known.
    const lock = result.storage.lock;
    setNotice(!lock ? done : lock.state === "locked" ? `${done} This server cannot delete there: it tried, and was refused.` : `${done} Whether this server can delete there is not known yet: see below.`);
    if (result.password) setPassword(result.password);
  };
  const passwordSaved = (confirmed: Storage) => {
    setStorage(confirmed); setRevealProblem(undefined);
    setNotice("The backup password is marked as saved. The panel does not show it again.");
  };
  return { storage, problem, loading, reload, notice, openedOld, password, revealing, revealProblem, reveal, saved, passwordSaved, forgetPassword: () => setPassword(undefined), setStorage };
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
  return { sites, chosen, choose: setPicked, running, problem, dismiss: () => setProblem(undefined), spoken, start };
}

// ---- Pieces -----------------------------------------------------------------

// The last restore test: the result and when (the light shows the date when
// it was not today), then which website and how many files were compared;
// the server's words and ids under Technical details.
function RestoreReceipt({ drill }: { drill: DrillRecord | null }) {
  if (!drill) return <div data-testid="last-drill">None yet. One runs each week.</div>;
  const technical = resultTechnical(drill);
  return <div className="flex flex-col gap-1" data-testid="last-drill" data-passed={String(drill.passed)}>
    <StatusLight tone={drill.passed ? "success" : "danger"} label={drill.passed ? "Passed" : "Failed"} at={drill.checked_at} />
    <div><bdi translate="no" className="wrap-anywhere">{drill.domain || "A website"}</bdi> · {formatNumber(drill.files)} files compared</div>
    {!drill.passed && <div className="text-foreground">{drill.message}</div>}
    {technical && <TechnicalDetails>{drill.passed ? `${drill.message}\n` : ""}{technical}</TechnicalDetails>}
  </div>;
}

// Each website whose last backup failed, under the state line: when and what
// ran it, why in plain words, the next step, Technical details, and its
// Backups page, where it can be backed up again. Absent when none failed.
function FailedBackups({ items }: { items: FailedBackup[] }) {
  if (items.length === 0) return null;
  return <section className="min-w-0 border-t border-border" aria-labelledby="failed-backups-heading" data-testid="failed-backups">
    <h2 id="failed-backups-heading" className="sr-only">{failedHeading(items.length)}</h2>
    <ul role="list" className="divide-y divide-border">
      {items.map((item) => <li key={item.accountId} className="flex flex-wrap items-start gap-x-4 gap-y-3 px-4 py-4 md:px-6" data-testid="failed-backup" data-account-id={item.accountId}>
        <div className="flex min-w-0 flex-1 basis-72 flex-col gap-1 text-sm">
          <h3 className="font-medium wrap-anywhere text-foreground"><span className="sr-only">Problem: </span><bdi translate="no">{item.domain}</bdi></h3>
          <div className="text-muted-foreground" data-testid="failed-backup-when">{item.when}</div>
          <div className="text-foreground" data-testid="failed-backup-why">{item.why}</div>
          <div className="text-foreground" data-testid="failed-backup-next"><span className="font-medium">Next step:</span> {item.next}</div>
          {item.technical && <TechnicalDetails>{item.technical}</TechnicalDetails>}
        </div>
        <Link to="/websites/sites/$accountId/backups" params={{ accountId: item.accountId }} className={buttonVariants({ variant: "outline", size: "sm" })} data-testid="failed-backup-open">
          Open its Backups page<span className="sr-only">: {item.domain}</span>
        </Link>
      </li>)}
    </ul>
  </section>;
}

// A line of named websites, each a link to the tab where the line's step is
// taken: its Backups page, where it can be backed up, or its Settings page,
// which says what a check needs; past three, how many more (they are in the
// Websites list).
function NamedWebsites({ line, className, testId }: { line: NamedLine; className: string; testId: string }) {
  const linkClass = "text-primary underline underline-offset-4 hover:decoration-2";
  return <span className={`${className} wrap-anywhere`} data-testid={testId}>
    {line.lead}
    {line.names.map((name, i) => <span key={name.accountId}>
      {i > 0 && ", "}
      {line.tab === "settings"
        ? <Link to="/websites/sites/$accountId/settings" params={{ accountId: name.accountId }} className={linkClass} data-testid={`${testId}-link`}><bdi translate="no">{name.domain}</bdi><span className="sr-only">, Settings page</span></Link>
        : <Link to="/websites/sites/$accountId/backups" params={{ accountId: name.accountId }} className={linkClass} data-testid={`${testId}-link`}><bdi translate="no">{name.domain}</bdi><span className="sr-only">, Backups page</span></Link>}
      {name.note}
    </span>)}
    {line.more}{line.tail}
  </span>;
}

// The page's state line: how the websites' last backups stand, and the
// websites not backed up for over two days or not yet, named, each a link
// to its Backups page; then those waiting for a check, each a link to its
// Settings page. Until a nightly backup has finished with backup storage
// set up, when the next one starts (nightlyAt, as the When row says it).
function LastBackupsFact({ status, nightlyAt }: { status: BackupStatus; nightlyAt: string }) {
  return <div className="flex min-w-0 flex-col gap-2 p-4 text-sm md:px-6" data-testid="last-backups" data-tone={status.tone}>
    <StatusLight tone={status.tone} label={status.line} className="text-base font-medium" />
    {status.noNightlyYet && status.waiting > 0 && <span className="text-muted-foreground" data-testid="last-backups-first-nightly">{firstNightlyNote(nightlyAt)}</span>}
    {status.old.length > 0 && <NamedWebsites line={oldParts(status.old)} className="text-foreground" testId="last-backups-old" />}
    {status.never.length > 0 && <NamedWebsites line={neverParts(status.never)} className="text-foreground" testId="last-backups-never" />}
    {status.check.length > 0 && <NamedWebsites line={checkParts(status.check)} className="text-foreground" testId="last-backups-check" />}
  </div>;
}

function FieldProblem({ id, message }: { id: string; message?: string }) {
  if (!message) return null;
  return <FieldError id={id}><span className="sr-only">Error: </span>{message}</FieldError>;
}

const order: TargetField[] = ["host", "port", "user", "path", "known_hosts"];

// The two kinds of storage, and what each means for whoever breaks in.
const storageKinds = [
  { value: "sftp", title: "Ordinary storage (SFTP)", about: "This server adds backups and removes old ones. Whoever breaks into this server can delete them all." },
  { value: "locked", title: "Storage this server can only add to", about: "This server cannot delete backups there, and neither can whoever breaks into it. The storage server needs rclone, a folder that holds only the backups, and its own clean-up." },
] as const;

// Setting or changing the storage: its kind, the server's key (it must be
// on the storage server before the check can sign in), then where to sign
// in. For storage this server can only add to, the key's line holds the
// folder, so where comes before the key.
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
  const addOnly = values.append_only === true;
  const [errors, setErrors] = useState<Partial<Record<TargetField, string>>>({});
  const touched = useRef(new Set<TargetField>());
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const fields = useRef<Partial<Record<TargetField, HTMLInputElement | HTMLTextAreaElement | null>>>({});

  const check = (field: TargetField, value: string, form = values) => checkTarget(field, field === "known_hosts" ? value : value.trim(), form);
  const set = (field: TargetField, value: string) => {
    touched.current.add(field);
    onDirty();
    setValues((current) => ({ ...current, [field]: value }));
    if (errors[field]) setErrors((current) => ({ ...current, [field]: check(field, value) }));
  };
  // The two kinds ask for other folders and users: what was wrong is read
  // again, and what was left is too.
  const choose = (append_only: boolean) => {
    onDirty();
    const next = { ...values, append_only };
    setValues(next);
    setErrors((current) => Object.fromEntries(order.filter((field) => current[field] || (touched.current.has(field) && values[field])).map((field) => [field, check(field, next[field], next)])));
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
      <DialogDescription className="text-start">{opening ? "The server a lost server backed up to, and the password you saved then." : "Another server you can reach over SSH, not this one."}</DialogDescription>
    </DialogHeader>
    <FieldSet className="gap-3">
      <FieldLegend id="backup-kind-legend" variant="label">Kind of storage</FieldLegend>
      <RadioGroup name="kind" aria-labelledby="backup-kind-legend" value={addOnly ? "locked" : "sftp"} onValueChange={(value) => choose(value === "locked")} data-testid="backup-kind">
        {storageKinds.map((kind) => <Field key={kind.value} orientation="horizontal">
          <RadioGroupItem value={kind.value} id={`backup-kind-${kind.value}`} aria-describedby={`backup-kind-${kind.value}-about`} />
          <FieldContent>
            <FieldLabel htmlFor={`backup-kind-${kind.value}`}>{kind.title}</FieldLabel>
            <FieldDescription id={`backup-kind-${kind.value}-about`} className="text-start">{kind.about}</FieldDescription>
          </FieldContent>
        </Field>)}
      </RadioGroup>
    </FieldSet>
    {!addOnly && <section className="flex flex-col gap-2" aria-labelledby="backup-key-heading">
      <h3 id="backup-key-heading" className="flex items-center gap-2 text-sm font-medium"><KeyRound className="size-4" aria-hidden="true" />1. Add this key on the storage server</h3>
      <pre dir="ltr" translate="no" className="max-w-full overflow-x-auto rounded-lg border border-border bg-muted p-3 font-mono text-xs whitespace-pre-wrap break-all text-foreground" data-testid="backup-public-key"><code id="backup-public-key">{storage.public_key}</code></pre>
      <div className="flex flex-wrap items-center gap-2"><CopyButton text={storage.public_key} label="Copy key" testId="copy-public-key" /></div>
      <Disclosure label="Where the key goes">
        <div className="wrap-anywhere">In the backup user's <code translate="no">~/.ssh/authorized_keys</code>. On another Sifruno server: <code translate="no">/etc/sifruno/ssh/authorized_keys/USER</code>.</div>
      </Disclosure>
    </section>}
    <FieldGroup className="gap-4">
      <h3 className="text-sm font-medium">{addOnly ? "1" : "2"}. {opening ? "Where the old backups are" : "Where backups go"}</h3>
        <Field data-invalid={errors.host ? true : undefined}>
          <FieldLabel htmlFor="backup-target-host">Storage server</FieldLabel>
          <Input {...bind("host")} {...identifier} type="text" inputMode="url" enterKeyHint="next" placeholder="backup.example.com…" value={values.host} onChange={(e) => set("host", e.target.value)} />
          <FieldDescription id="backup-target-host-hint" className="sr-only">A DNS name or IP address.</FieldDescription>
          <FieldProblem id="backup-target-host-error" message={errors.host} />
        </Field>
        <Field data-invalid={errors.port ? true : undefined}>
          <FieldLabel htmlFor="backup-target-port">SSH port</FieldLabel>
          <Input {...bind("port")} {...identifier} type="text" inputMode="numeric" enterKeyHint="next" className="max-w-28" value={values.port} onChange={(e) => set("port", e.target.value)} />
          <FieldDescription id="backup-target-port-hint" className="sr-only">Usually 22.</FieldDescription>
          <FieldProblem id="backup-target-port-error" message={errors.port} />
        </Field>
        <Field data-invalid={errors.user ? true : undefined}>
          <FieldLabel htmlFor="backup-target-user">User</FieldLabel>
          <Input {...bind("user")} {...identifier} type="text" enterKeyHint="next" value={values.user} onChange={(e) => set("user", e.target.value)} />
          <FieldDescription id="backup-target-user-hint" className="sr-only">The user the backups sign in as.</FieldDescription>
          <FieldProblem id="backup-target-user-error" message={errors.user} />
        </Field>
        <Field data-invalid={errors.path ? true : undefined}>
          <FieldLabel htmlFor="backup-target-path">Folder</FieldLabel>
          <Input {...bind("path")} {...identifier} className="font-mono" type="text" enterKeyHint="next" placeholder="/srv/backups/this-server…" value={values.path} onChange={(e) => set("path", e.target.value)} />
          <FieldDescription id="backup-target-path-hint" className={addOnly ? "text-start" : "sr-only"}>{opening ? "The folder the old server kept its backups in." : "An empty folder, or the one this server's backups are in."}{addOnly && " It must hold only the backups: not the user's home, and no folder above it."}</FieldDescription>
          <FieldProblem id="backup-target-path-error" message={errors.path} />
        </Field>
      <Field data-invalid={errors.known_hosts ? true : undefined}>
        <FieldLabel htmlFor="backup-target-known_hosts">Host key</FieldLabel>
        <FieldDescription id="backup-target-known_hosts-hint" className="text-start">Paste what <code className="text-foreground wrap-anywhere" translate="no">{keyscan}</code> prints on a computer you trust.</FieldDescription>
        <Textarea {...bind("known_hosts")} {...identifier} rows={3} maxLength={3500} dir="ltr" className="font-mono text-xs"
          value={values.known_hosts} onChange={(e) => set("known_hosts", e.target.value)} />
        <FieldProblem id="backup-target-known_hosts-error" message={errors.known_hosts} />
      </Field>
    </FieldGroup>
    {addOnly && <section className="flex min-w-0 flex-col gap-3" aria-labelledby="backup-lock-heading">
      <h3 id="backup-lock-heading" className="flex items-center gap-2 text-sm font-medium"><KeyRound className="size-4" aria-hidden="true" />2. Let this server's key add, and nothing else</h3>
      <LockedKeyLines publicKey={storage.public_key} user={values.user.trim()} folder={values.path.trim()} />
      <div className="text-sm text-foreground">The panel then tries to delete a small file of its own there. It saves this storage only if that is not allowed. This page then has the lines for the clean-up.</div>
    </section>}
    {opening && <FieldGroup className="gap-4">
      <Field data-invalid={passwordError ? true : undefined}>
        <FieldLabel htmlFor="backup-open-password">3. The saved backup password</FieldLabel>
        <Input ref={passwordRef} id="backup-open-password" {...identifier} type="password" translate="no" dir="ltr" className="font-mono" required enterKeyHint="done" value={password}
          aria-invalid={passwordError ? true : undefined} aria-describedby={passwordError ? "backup-open-password-hint backup-open-password-error" : "backup-open-password-hint"}
          onChange={(e) => { onDirty(); setPassword(e.target.value); if (passwordError) setPasswordError(checkBackupPassword(e.target.value.trim())); }} data-testid="backup-open-password" />
        <FieldDescription id="backup-open-password-hint" className="text-start">The one the lost server's Backups page asked you to save.</FieldDescription>
        <FieldProblem id="backup-open-password-error" message={passwordError} />
      </Field>
      {replacing && <Field data-invalid={replaceError ? true : undefined}>
        <label className="flex items-start gap-2 text-sm">
          <Checkbox id="backup-open-replace" className="translate-y-0.5" checked={replace} onCheckedChange={(checked) => { onDirty(); setReplace(checked); if (checked) setReplaceError(undefined); }} aria-describedby={replaceError ? "backup-open-replace-error" : undefined} data-testid="backup-open-replace" />
          <span className="min-w-0 wrap-anywhere">Use it in place of <code translate="no">{storage.target?.host}:{storage.target?.path}</code>. The backups there stay, and only their own password opens them.</span>
        </label>
        <FieldProblem id="backup-open-replace-error" message={replaceError} />
      </Field>}
    </FieldGroup>}
    {!opening && !storage.password_saved && <div className="text-sm text-foreground">You get a backup password to keep. Without it, no other server can open the backups.</div>}
    {problem && <ProblemAlert problem={problem} testId="backup-target-problem" />}
    <span className="text-sm text-muted-foreground empty:-mt-4" role="status">{busy ? addOnly ? "Checking the storage, and that this server cannot delete there… This can take 4 minutes." : "Checking the storage… This can take 3 minutes." : ""}</span>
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
        <DialogDescription className="text-start">Without it, the backups cannot be opened on another server.</DialogDescription>
      </DialogHeader>
      <div className="flex flex-col gap-2">
        <Label htmlFor="backup-password-value">Backup password</Label>
        <Input id="backup-password-value" readOnly value={password} dir="ltr" translate="no" className="bg-muted font-mono" onFocus={(e) => e.currentTarget.select()} data-testid="backup-password" autoComplete="off" spellCheck={false} />
        <span><CopyButton text={password} label="Copy password" testId="copy-password" /></span>
      </div>
      <Alert variant="warning">
        <TriangleAlert aria-hidden="true" />
        <AlertDescription>Keep it in a password manager, not on this server. With it and the folder, anyone can read the backups.</AlertDescription>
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
  const [testOpen, setTestOpen] = useState(false);
  const testShown = testOpen || test.running || Boolean(test.problem);
  useLeaveGuard(formOpen && formDirty, "Leave this page? What you typed about the backup storage is not saved.");
  const noticeRef = useRef<HTMLDivElement>(null);
  const openForm = (old: boolean) => { setOpening(old); setFormDirty(false); setFormRound((value) => value + 1); setFormOpen(true); };

  if (!storage) return <div className="flex w-full flex-col gap-4" data-testid="backup-storage">
    {problem
      ? <ProblemAlert problem={problem} onRetry={model.reload} retrying={model.loading} testId="backup-storage-problem" />
      : loading && <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true"><span className="sr-only">Loading the backup storage settings…</span><Skeleton className="h-8 w-1/2" /><Skeleton className="h-24 w-full" /></div>}
  </div>;

  const target = storage.target;
  const last = backupStatus(storage, new Date());
  const nightly = nightlyInstant(storage.nightly_at, storage.timezone);
  const nightlyAt = nightly ? `${formatDateTime(new Date(nightly), "time")}, your time` : `${storage.nightly_at}, ${storage.timezone || "server time"}`;
  const nightlyText = `Every night at ${nightlyAt}`;
  return <div className="flex w-full flex-col gap-4" data-testid="backup-storage" data-configured={String(storage.configured)}>
    {problem && <ProblemAlert problem={{ ...problem, next: `${problem.next} The settings below are from the last successful read.` }} onRetry={model.reload} retrying={model.loading} testId="backup-storage-problem" />}
    {!storage.ready && <Alert variant="destructive" data-testid="restic-not-ready">
      <CircleAlert aria-hidden="true" />
      <AlertTitle>No backup can run on this server yet</AlertTitle>
      <AlertDescription className="flex flex-col gap-1">
        <div>The backup program is missing, or is not the version the panel needs.</div>
        <div><span className="font-medium">Next step:</span> Run the installer again, then reload this page.</div>
        <TechnicalDetails>restic is missing or is not the expected version; the installer installs restic 0.20.0</TechnicalDetails>
      </AlertDescription>
    </Alert>}
    {notice && <Alert variant="success" role="status" data-testid="backup-storage-notice" ref={noticeRef} tabIndex={-1}>
      <CircleCheck aria-hidden="true" />
      <AlertTitle className="wrap-anywhere">{notice}</AlertTitle>
    </Alert>}
    {last?.unread && <ProblemAlert problem={{ ...last.unread, status: 0 }} onRetry={model.reload} retrying={model.loading} testId="last-backups-problem" />}
    {storage.configured && !storage.password_saved && !password && <Alert variant="warning" data-testid="password-not-saved">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>Save the backup password</AlertTitle>
      <AlertDescription className="flex flex-col items-start gap-2">
        <div>Keep it away from this server. Without it, no other server can open the backups.</div>
        <Button type="button" variant="outline" disabled={model.revealing} focusableWhenDisabled onClick={() => void model.reveal()} data-testid="show-password">
          {model.revealing ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <KeyRound aria-hidden="true" data-icon="inline-start" />}{model.revealing ? "Getting the password…" : "Show the password"}
        </Button>
      </AlertDescription>
    </Alert>}
    {model.revealProblem && <ProblemAlert problem={model.revealProblem} onRetry={model.reveal} retrying={model.revealing} testId="show-password-problem" />}

    <section className={`${panel} min-w-0 overflow-hidden`} aria-label="How backups stand">
      {!storage.configured
        ? <div className="flex flex-col items-start gap-3 p-4 md:px-6">
          <div className="flex flex-col gap-1">
            <h2 className="text-base font-medium"><StatusLight tone="danger" label="Nothing is backed up" className="text-base" /></h2>
            <div className="text-sm text-muted-foreground">You need another server that this one can reach over SSH.</div>
          </div>
          <Button onClick={() => openForm(false)} disabled={!storage.ready} data-testid="set-up-storage">Set up backup storage</Button>
        </div>
        : last ? <LastBackupsFact status={last} nightlyAt={nightlyAt} />
          : <div className="p-4 md:px-6"><StatusLight tone="neutral" label="Backup storage is set up" className="text-base font-medium" /></div>}
      {last && <FailedBackups items={last.failed} />}
    </section>

    {storage.configured && <SettingRows label="Backup settings" testId="backup-facts">
      <SettingRow level={2} title="Where backups go" state={<span data-testid="backup-target">{target && <code translate="no">{target.user}@{target.host}:{target.port}{target.path}</code>}</span>}>
        <Button variant="outline" size="sm" onClick={() => openForm(false)} data-testid="change-storage">Change<span className="sr-only"> where backups go</span></Button>
      </SettingRow>
      {target?.append_only && storage.lock && <StorageLockRow storage={storage} lock={storage.lock} target={target} onStorage={model.setStorage} />}
      <SettingRow level={2} title="When" state={<span data-testid="backup-schedule">{nightlyText}</span>} />
      {target?.append_only
        ? <LockedKeepRow lock={storage.lock} target={target} timezone={storage.timezone} />
        : <SettingRow level={2} title="How long they are kept" state={<><div>{retention[0].toUpperCase()}{retention.slice(1)}</div><PruneSummary prune={storage.last_prune} timezone={storage.timezone} /></>} />}
      <SettingRow level={2} title="Restore test" testId="restore-test" state={<RestoreReceipt drill={storage.last_drill} />}
        below={testShown && <div className="flex flex-col gap-2">
          <Label htmlFor="restore-test-site">Website to test</Label>
          <div className="flex flex-col gap-2 sm:flex-row">
            <NativeSelect id="restore-test-site" className="w-full min-w-0 sm:max-w-sm" value={test.chosen} disabled={test.running || test.sites.length === 0} onChange={(event) => test.choose(event.target.value)} data-testid="restore-test-site">
              {test.sites.map((site) => <NativeSelectOption key={site.account_id} value={site.account_id}>{site.domain}</NativeSelectOption>)}
            </NativeSelect>
            <Button type="button" disabled={test.running || !test.chosen} onClick={() => void test.start()} data-testid="restore-test-start">
              {test.running ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <ShieldCheck aria-hidden="true" data-icon="inline-start" />}{test.running ? "Testing…" : "Test now"}
            </Button>
          </div>
          <div className="text-sm text-muted-foreground">The live website is not touched.</div>
          {test.problem && <ProblemAlert problem={test.problem} testId="restore-test-problem" />}
        </div>}>
        <Button type="button" variant="outline" size="sm" aria-expanded={testShown} disabled={test.running} focusableWhenDisabled onClick={() => { if (testShown) test.dismiss(); setTestOpen(!testShown); }} data-testid="restore-test-open">Test a restore…</Button>
        <span role="status" className="sr-only">{test.spoken}</span>
      </SettingRow>
      <ServerCopy storage={storage} onStorage={model.setStorage} />
    </SettingRows>}

    <OldWebsites configured={storage.configured} round={formRound} open={model.openedOld} openButton={<Button type="button" variant="outline" disabled={!storage.ready} onClick={() => openForm(true)} data-testid="open-old-backups"><ArchiveRestore aria-hidden="true" data-icon="inline-start" />Open old backups</Button>} />

    <Disclosure label="How backups work" testId="backup-how">
      <div>Each night the server's own settings, then each website's files and databases, are copied to the backup storage, encrypted.</div>
      <div>Each week one website's newest backup is restored into a private folder and checked. {target?.append_only ? "This server removes no old backups: the storage server does." : "Old backups are then removed."}</div>
      {target && !target.append_only && <div>Whoever breaks into this server can delete the backups too. To stop that, choose Change and the storage this server can only add to.</div>}
    </Disclosure>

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
