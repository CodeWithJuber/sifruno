import { useEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { ArchiveRestore, CircleCheck, LoaderCircle, RefreshCw, Search, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { formatWhen, getOldWebsites, oldRestoreBody, oldRestoreEffect, sameWebsite, startOldRestore } from "@/lib/site-backups-api";
import type { OldWebsite, OldWebsites as Listing, OldWebsiteTarget } from "@/lib/site-backups-api";
import { problemFrom, TechnicalDetails } from "@/BackupParts";
import type { Problem } from "@/BackupParts";

// Websites in the backup storage that are not on this server: a lost
// server's, after its storage was opened here, or one deleted here. An
// admin makes the website again, then restores its old backup into it. The
// storage is asked only when the admin asks: it can take a minute.

const linkClass = "text-primary underline underline-offset-4 hover:decoration-2";

// The address on the backup, or for one made before addresses were written
// on them the hosting account's user name.
function OldName({ old }: { old: OldWebsite }) {
  return old.domain ? <bdi translate="no">{old.domain}</bdi> : <>Website of the account <bdi translate="no">{old.username}</bdi></>;
}

function RestoreOldDialog({ old, websites, onClose, onStarted }: { old: OldWebsite; websites: OldWebsiteTarget[]; onClose: () => void; onStarted: (target: OldWebsiteTarget) => void }) {
  const same = sameWebsite(old, websites);
  const [open, setOpen] = useState(true);
  const [snapshotId, setSnapshotId] = useState(old.snapshots[0].id);
  const [targetId, setTargetId] = useState(same?.account_id ?? "");
  const [typed, setTyped] = useState("");
  const [error, setError] = useState<{ field: "target" | "confirm"; problem: string }>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const targetRef = useRef<HTMLSelectElement>(null), confirmRef = useRef<HTMLInputElement>(null);
  const snapshot = old.snapshots.find((item) => item.id === snapshotId) ?? old.snapshots[0];
  const target = websites.find((site) => site.account_id === targetId);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const checked = oldRestoreBody(old, snapshot, target, typed);
    if ("problem" in checked) {
      setError(checked);
      (checked.field === "target" ? targetRef : confirmRef).current?.focus();
      return;
    }
    setBusy(true); setProblem(undefined); setError(undefined);
    try { await startOldRestore(old, snapshot, target, typed); if (target) onStarted(target); setOpen(false); }
    catch (failure) { setProblem(problemFrom(failure, "The restore did not start.")); }
    finally { setBusy(false); }
  };
  const targetError = error?.field === "target" ? error.problem : undefined, confirmError = error?.field === "confirm" ? error.problem : undefined;
  return <Dialog open={open} disablePointerDismissal onOpenChange={(next) => { if (!next && !busy) setOpen(false); }} onOpenChangeComplete={(next) => { if (!next) onClose(); }}>
    <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="old-restore-dialog">
      <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" data-testid="old-restore-form">
        <DialogHeader>
          <DialogTitle className="leading-snug wrap-anywhere">Restore <OldName old={old} /></DialogTitle>
          <DialogDescription className="text-start">From a backup of a website that is not on this server.</DialogDescription>
        </DialogHeader>
        <Field>
          <FieldLabel htmlFor="old-restore-backup">Backup</FieldLabel>
          <NativeSelect id="old-restore-backup" className="w-full" value={snapshot.id} disabled={busy} onChange={(e) => setSnapshotId(e.target.value)} data-testid="old-restore-backup">
            {old.snapshots.map((item) => <NativeSelectOption key={item.id} value={item.id}>{formatWhen(item.time)}</NativeSelectOption>)}
          </NativeSelect>
        </Field>
        <Field data-invalid={targetError ? true : undefined}>
          <FieldLabel htmlFor="old-restore-target">Into the website here</FieldLabel>
          <NativeSelect ref={targetRef} id="old-restore-target" className="w-full" value={targetId} disabled={busy} aria-invalid={targetError ? true : undefined} aria-describedby={targetError ? "old-restore-target-hint old-restore-target-error" : "old-restore-target-hint"}
            onChange={(e) => { setTargetId(e.target.value); setTyped(""); setError(undefined); }} data-testid="old-restore-target">
            <NativeSelectOption value="">Choose a website…</NativeSelectOption>
            {websites.map((site) => <NativeSelectOption key={site.account_id} value={site.account_id}>{site.domain}</NativeSelectOption>)}
          </NativeSelect>
          <FieldDescription id="old-restore-target-hint" className="text-start">{same ? "The website with the same address is chosen." : <>If it is not here yet, <Link to="/websites/new" className={linkClass}>make it again</Link> first with the same address, then come back.</>}</FieldDescription>
          {targetError && <FieldError id="old-restore-target-error"><span className="sr-only">Error: </span>{targetError}</FieldError>}
        </Field>
        <Alert variant="warning" data-testid="old-restore-effect">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle>This changes the live website</AlertTitle>
          <AlertDescription className="wrap-anywhere">{oldRestoreEffect(old, snapshot, target)}</AlertDescription>
        </Alert>
        {target && <Field data-invalid={confirmError ? true : undefined}>
          <FieldLabel htmlFor="old-restore-confirm">Type {target.domain} to confirm</FieldLabel>
          <Input ref={confirmRef} id="old-restore-confirm" name="confirm_domain" className="font-mono" type="text" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no" required
            aria-invalid={confirmError ? true : undefined} aria-describedby={confirmError ? "old-restore-confirm-error" : undefined}
            value={typed} onChange={(e) => { setTyped(e.target.value); if (confirmError) setError(undefined); }} data-testid="old-restore-confirm" />
          {confirmError && <FieldError id="old-restore-confirm-error"><span className="sr-only">Error: </span>{confirmError}</FieldError>}
        </Field>}
        {problem && <ProblemAlert problem={problem} testId="old-restore-problem" />}
        <TechnicalDetails>{`backup id: ${snapshot.id}\nold hosting account: ${old.username} (${old.account_id})\nfiles: ${snapshot.files}\ndatabases: ${snapshot.databases.join(", ") || "none"}`}</TechnicalDetails>
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy} data-testid="old-restore-cancel">Cancel</DialogClose>
          <Button type="submit" variant="destructive" disabled={busy} focusableWhenDisabled data-testid="old-restore-start">
            {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <ArchiveRestore aria-hidden="true" data-icon="inline-start" />}{busy ? "Starting the restore…" : "Restore"}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

// round changes when the storage dialog opens: a list read before then may
// be of other storage, so it goes.
export function OldWebsites({ configured, round, open, openButton }: { configured: boolean; round: number; open: boolean; openButton: ReactNode }) {
  const [listing, setListing] = useState<Listing>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const [chosen, setChosen] = useState<OldWebsite>();
  const [started, setStarted] = useState<OldWebsiteTarget>();
  const request = useRef<AbortController | undefined>(undefined);
  useEffect(() => { request.current?.abort(); setListing(undefined); setProblem(undefined); setBusy(false); }, [round]);
  useEffect(() => () => request.current?.abort(), []);
  const find = async () => {
    if (busy) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy(true); setStarted(undefined);
    try { const found = await getOldWebsites({ signal: controller.signal }); if (!controller.signal.aborted) { setListing(found); setProblem(undefined); } }
    catch (error) { if (!controller.signal.aborted) setProblem(problemFrom(error, "The old websites could not be listed.")); }
    finally { if (!controller.signal.aborted) setBusy(false); }
  };
  const items = listing?.old_websites ?? [];
  // open: once old backups were opened here, the next step is in this fold.
  return <section data-testid="old-websites">
    <Disclosure label="Bring back a deleted website or a lost server" open={open} bodyClassName="max-w-none gap-3">
    <div className="max-w-prose">A website deleted here: make it again, then restore its backup into it. A lost server: first open its backups with the password you saved, then do the same for each of its websites.</div>
    <div className="flex flex-wrap gap-2">
      {openButton}
      {configured && <Button type="button" variant="outline" disabled={busy} focusableWhenDisabled onClick={() => void find()} data-testid="find-old-websites">
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : listing ? <RefreshCw aria-hidden="true" data-icon="inline-start" /> : <Search aria-hidden="true" data-icon="inline-start" />}{busy ? "Looking in the storage…" : listing ? "Look again" : "Find old websites"}
      </Button>}
    </div>
    <span role="status" className={listing && items.length === 0 ? "text-sm text-foreground" : "sr-only"} data-testid="old-websites-status">
      {busy ? "Looking in the backup storage. This can take a minute." : listing ? items.length === 0 ? "The backup storage holds no backup of a website that is not on this server." : `${items.length === 1 ? "1 old website" : `${items.length} old websites`} found.` : ""}
    </span>
    {problem && <ProblemAlert problem={problem} onRetry={find} retrying={busy} testId="old-websites-problem" />}
    {started && <Alert variant="success" role="status" data-testid="old-restore-started">
      <CircleCheck aria-hidden="true" />
      <AlertTitle className="wrap-anywhere">The restore into {started.domain} has started</AlertTitle>
      <AlertDescription><span><Link to="/websites/sites/$accountId/backups" params={{ accountId: started.account_id }} className={linkClass}>Its Backups page</Link> says when it has finished, and what is left to do.</span></AlertDescription>
    </Alert>}
    {items.length > 0 && <ul role="list" className="rounded-lg border border-border bg-card">
      {items.map((old) => <li key={old.account_id} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-border px-4 py-3 last:border-b-0" data-testid="old-website" data-account-id={old.account_id}>
        <div className="flex min-w-0 flex-1 basis-60 flex-col gap-1 text-sm">
          <h3 className="font-medium wrap-anywhere text-foreground"><OldName old={old} /></h3>
          <div className="text-muted-foreground">{old.snapshots.length === 1 ? "1 backup" : `${old.snapshots.length} backups, the newest`} from {formatWhen(old.snapshots[0].time)}</div>
        </div>
        <button type="button" className={buttonVariants({ variant: "outline", size: "sm" })} onClick={() => setChosen(old)} data-testid="restore-old-website">Restore<span className="sr-only"> <OldName old={old} /></span></button>
      </li>)}
    </ul>}
    </Disclosure>
    {chosen && listing && <RestoreOldDialog key={chosen.account_id} old={chosen} websites={listing.websites} onClose={() => setChosen(undefined)} onStarted={setStarted} />}
  </section>;
}
