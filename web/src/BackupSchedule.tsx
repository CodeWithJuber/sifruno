import { useCallback, useEffect, useRef, useState } from "react";
import { CircleCheck, LoaderCircle } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { dateLabel } from "@/lib/api";
import { SiteApiError } from "@/lib/sites-api";
import type { OperatorSession, Site } from "@/lib/sites-api";
import { backupIntervals, backupScheduleError, getBackupSchedule, putBackupSchedule, stoppedBackupRecovery } from "@/lib/backupSchedule";
import type { BackupInterval, BackupScheduleEnvelope, BackupScheduleInput } from "@/lib/backupSchedule";

type Props = {
  site: Site; session: OperatorSession; active: boolean; fresh: boolean; busy: boolean; archives: number;
  onAction: (label: string, action: (isLive: () => boolean) => Promise<void>) => Promise<void>;
  onUnauthorized: (failure: unknown) => void;
  onDirtyChange: (dirty: boolean) => void;
};
const intervalLabel = { hourly: "Hourly", daily: "Daily", weekly: "Weekly" };
const everyLabel = { hourly: "Every hour", daily: "Every day", weekly: "Every week" };
const statusLabel = { never: "No scheduled run yet", completed: "Completed", failed: "Failed", interrupted: "Interrupted" };
const runError = { "": "", archive_capacity: "The last run made no ZIP backup: the limit of 8 was reached. Remove an old one, then save the schedule again.", backup_failed: "The last run did not finish its ZIP backup. Press Refresh, then check the newest backup above.", interrupted: "The last run was interrupted. Press Refresh, then save the schedule again." };

// An error on the Backups page as the panel shows it: what happened (the
// action that failed), why (the message the page already had), what to do
// next, and the error's code and status under "Technical details". The API
// client's messages stay as they are; the next step follows from the status.
// The Backups page uses these too.
export function siteNextStep(status: number, code: string): string {
  if (status === 401) return "Sign in again.";
  if (status === 403) return "Reload the page, sign in again, then try again.";
  if (status === 404) return "Press Refresh and choose the website again.";
  if (status === 409) return "Press Refresh, look at it again, then try again.";
  if (status === 413) return "Choose a smaller static site ZIP.";
  if (status === 422) return "Check the values and the static-file limits, then try again.";
  if (status === 429) return "Wait a minute before signing in again.";
  if (status === 503) return "Press Refresh. If it keeps failing, check this server's panel log.";
  if (status === 0 && code === "invalid_response") return "Press Refresh. If it happens again, the panel and the server may be different versions.";
  if (status === 0) return "Check that Sifruno is running and this computer is online, then press Refresh.";
  return "Press Refresh and try again.";
}
export function siteProblem(message: string, what: string, failure?: unknown, next?: string): Problem {
  if (failure instanceof SiteApiError) return { what, why: message, next: next ?? siteNextStep(failure.status, failure.code), technical: `${failure.code}${failure.status ? ` · status ${failure.status}` : ""}`, status: failure.status };
  return { what, why: message, next: next ?? "Press Refresh and try again.", technical: failure === undefined ? "Checked in this browser; nothing was sent to the server." : "The page could not read the failure.", status: 0 };
}

export default function BackupSchedule({ site, session, active, fresh: siteFresh, busy: parentBusy, archives, onAction, onUnauthorized, onDirtyChange }: Props) {
  const [records, setRecords] = useState<BackupScheduleEnvelope>();
  const [interval, setInterval] = useState<BackupInterval>("daily");
  const [enabled, setEnabled] = useState(false);
  const [fresh, setFresh] = useState(false);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  // The form opens on a press, and stays open while it holds a change.
  const [editing, setEditing] = useState(false);
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [confirmation, setConfirmation] = useState<BackupScheduleInput>();
  const edited = useRef(false);
  const mounted = useRef(false);
  const readEpoch = useRef(0);
  const submitting = useRef(false);
  const dialog = useRef<HTMLDialogElement>(null);
  const latest = useRef({ siteId: site.id, active, session });
  latest.current = { siteId: site.id, active, session };
  // Each error message the schedule shows, with what failed and the codes
  // behind it; say() files one and hands the message back for setError.
  const problems = useRef(new Map<string, Problem>());
  const say = useCallback((message: string, what: string, failure?: unknown) => { problems.current.set(message, siteProblem(message, what, failure)); return message; }, []);
  const authenticated = session.authenticated;
  const csrf = session.authenticated ? session.csrf_token : undefined;
  const draftSession = useRef(csrf);
  const schedule = records?.schedule;
  const recovery = stoppedBackupRecovery(schedule);
  const changed = recovery || (schedule ? interval !== schedule.interval || enabled !== schedule.enabled : true);
  const canSave = active && authenticated && siteFresh && fresh && Boolean(records) && changed && !parentBusy && !loading && !saving && (!schedule?.pending || recovery) && site.state !== "recovery_required" && (!enabled || records?.runner_enabled === true);
  const draftDirty = edited.current && (schedule ? interval !== schedule.interval || enabled !== schedule.enabled : interval !== "daily" || enabled);
  useEffect(() => { onDirtyChange(draftDirty); }, [draftDirty, onDirtyChange]);

  useEffect(() => { mounted.current = true; return () => { mounted.current = false; ++readEpoch.current; }; }, []);
  useEffect(() => {
    const generation = ++readEpoch.current;
    setFresh(false); if (!submitting.current) setConfirmation(undefined);
    if (draftSession.current !== csrf) { draftSession.current = csrf; edited.current = false; setRecords(undefined); setInterval("daily"); setEnabled(false); setError(undefined); setNotice(undefined); }
    if (!authenticated) {
      setRecords(undefined); setInterval("daily"); setEnabled(false); setError(undefined); setNotice(undefined); setLoading(false); edited.current = false;
      return;
    }
    if (!active) { setLoading(false); return; }
    if (!siteFresh || parentBusy) { setLoading(false); return; }
    const isLive = () => mounted.current && latest.current.active && generation === readEpoch.current;
    setLoading(true);
    void (async () => {
      try {
        const value = await getBackupSchedule(site.id);
        if (!isLive()) return;
        setRecords(value); setFresh(true); setError(undefined);
        if (!edited.current) { setInterval(value.schedule?.interval ?? "daily"); setEnabled(value.schedule?.enabled ?? false); }
      } catch (failure) {
        if (!isLive()) return;
        setError(say(backupScheduleError(failure), "The backup schedule could not be loaded.", failure));
        if (failure instanceof SiteApiError && failure.status === 401) onUnauthorized(failure);
      } finally { if (isLive()) setLoading(false); }
    })();
    return () => { if (generation === readEpoch.current) ++readEpoch.current; };
  }, [active, authenticated, csrf, site.id, site.revision, siteFresh, parentBusy, onUnauthorized, say]);
  useEffect(() => {
    if (confirmation && active && authenticated && dialog.current && !dialog.current.open) { dialog.current.showModal(); dialog.current.querySelector<HTMLButtonElement>("button")?.focus(); }
    else if ((!confirmation || !active || !authenticated) && dialog.current?.open) dialog.current.close();
  }, [confirmation, active, authenticated]);

  function review(event: React.FormEvent) {
    event.preventDefault();
    if (!canSave || submitting.current) return;
    setConfirmation({ expected_revision: site.revision, expected_schedule_revision: schedule?.revision ?? 0, interval, enabled });
  }
  async function confirmSave() {
    if (!confirmation || !canSave || !csrf || submitting.current || confirmation.expected_revision !== site.revision || confirmation.expected_schedule_revision !== (schedule?.revision ?? 0) || confirmation.interval !== interval || confirmation.enabled !== enabled) return;
    const target = confirmation, targetId = site.id, token = csrf;
    submitting.current = true; setSaving(true); setError(undefined); setNotice(undefined);
    await onAction("Saving backup schedule", async (parentLive) => {
      const isLive = () => parentLive() && mounted.current && latest.current.active && latest.current.siteId === targetId && latest.current.session.authenticated && latest.current.session.csrf_token === token;
      try {
        const value = await putBackupSchedule(targetId, target, token);
        if (!isLive()) return;
        edited.current = false; setEditing(false); setRecords(value); setInterval(target.interval); setEnabled(target.enabled); setFresh(true); setConfirmation(undefined);
        setNotice(target.enabled ? "Backup schedule saved and enabled." : "Backup schedule saved and paused.");
      } catch (failure) {
        if (isLive()) { setFresh(false); setConfirmation(undefined); setError(say(backupScheduleError(failure), "The backup schedule was not saved.", failure)); }
        throw failure;
      }
    });
    submitting.current = false;
    if (mounted.current) setSaving(false);
  }

  if (!active || !authenticated) return null;
  const status = (text: string) => <div className="text-sm text-foreground" role="status">{text}</div>;
  // A stopped run has to be looked at, so its form is not folded away.
  const open = Boolean(records) && (editing || draftDirty || recovery);
  const summary = !records ? (loading ? "Reading the schedule…" : error ? "The schedule could not be read. Press Refresh to try again." : "Waiting for the website.") : <>
    {schedule?.enabled ? <>{everyLabel[schedule.interval]} · next <time dateTime={schedule.next_run_at}>{dateLabel(schedule.next_run_at)}</time></> : "Off"}
    {schedule?.last_run_at && <> · last run <time dateTime={schedule.last_run_at}>{dateLabel(schedule.last_run_at)}</time>{schedule.last_status !== "completed" && ` (${statusLabel[schedule.last_status].toLowerCase()})`}</>}
    {recovery ? " · needs a look" : schedule?.pending && " · running now"}
  </>;
  const cancel = () => { edited.current = false; setEditing(false); setInterval(schedule?.interval ?? "daily"); setEnabled(schedule?.enabled ?? false); setConfirmation(undefined); setError(undefined); setNotice(undefined); };
  // The dialog stands outside the rows, which draw a line before each child.
  return <><SettingRows labelledBy="backup-schedule-heading" testId="backup-schedule" data-fresh={fresh}>
    <SettingRow title="Scheduled backups" headingId="backup-schedule-heading" level={2} state={summary}
      below={<>
        {error && <ProblemAlert problem={problems.current.get(error) ?? { what: "The backup schedule did not update.", why: error, next: "Press Refresh and try again.", technical: "", status: 0 }} testId="backup-schedule-problem" />}
        {notice && <Alert variant="success" role="status"><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{notice}</AlertTitle></Alert>}
        {records && <>
          {schedule?.last_error && status(runError[schedule.last_error])}
          {recovery ? status("The last scheduled run was interrupted. Save to start again; the server first checks what that run left.") : schedule?.pending && status("A backup is running now. Press Refresh when it has finished to change the schedule.")}
          {archives >= records.max_archives && schedule?.enabled && status(`There are ${archives} of ${records.max_archives} backups. Remove one so the next run can make its backup.`)}
          {!fresh && !loading && !parentBusy && status("Press Refresh before you change the schedule. Your change is kept.")}
        </>}
        {records && open && <form className="flex max-w-sm flex-col items-start gap-3" onSubmit={review} aria-labelledby="backup-schedule-heading">
          <div className="flex w-full flex-col gap-2"><label htmlFor="backup-schedule-interval" className="text-sm font-medium text-foreground">How often</label><NativeSelect id="backup-schedule-interval" className="w-full" value={interval} disabled={parentBusy || saving || loading || !fresh} onChange={(event) => { edited.current = true; setInterval(event.target.value as BackupInterval); setConfirmation(undefined); setNotice(undefined); }}>
            {backupIntervals.map((value) => <NativeSelectOption key={value} value={value}>{intervalLabel[value]}</NativeSelectOption>)}
          </NativeSelect></div>
          <label className="flex min-h-9 items-center gap-2 text-sm text-foreground pointer-coarse:min-h-11"><Checkbox checked={enabled} disabled={parentBusy || saving || loading || !fresh || (!enabled && !records.runner_enabled)} onCheckedChange={(checked) => { edited.current = true; setEnabled(checked); setConfirmation(undefined); setNotice(undefined); }} />Make backups on this schedule</label>
          {!records.runner_enabled && status("This server does not run scheduled backups, so a schedule can only be saved as off.")}
          <div className="text-xs text-muted-foreground">Up to 8 backups and 128 MB a website, the ones you make yourself included. Old ones are not deleted for you. Only the website's files are saved.</div>
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="outline" disabled={!canSave} data-testid="backup-schedule-review">{recovery ? "Review the interrupted run" : "Save schedule…"}</Button>
            {!recovery && <Button type="button" variant="ghost" disabled={parentBusy || saving || loading} onClick={cancel}>Cancel</Button>}
          </div>
        </form>}
      </>}>
      {records && !open && <Button variant="outline" size="sm" disabled={parentBusy || saving || loading || !fresh} onClick={() => setEditing(true)}>Change<span className="sr-only"> scheduled backups</span></Button>}
    </SettingRow>
  </SettingRows>
    <dialog ref={dialog} className="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[min(32rem,calc(100vw-2rem))] overflow-auto overscroll-contain rounded-lg border border-border bg-popover p-6 text-popover-foreground shadow-lg backdrop:overflow-hidden backdrop:overscroll-contain backdrop:bg-black/30" data-testid="backup-schedule-confirm" aria-labelledby="backup-schedule-title" aria-describedby="backup-schedule-description" onCancel={(event) => { if (saving) event.preventDefault(); else setConfirmation(undefined); }}>{confirmation && <div className="flex flex-col gap-3">
      <h2 id="backup-schedule-title">{confirmation.enabled ? "Save and enable backup schedule?" : schedule?.enabled ? "Pause backup schedule?" : "Save the paused schedule?"}</h2>
      <div id="backup-schedule-description" className="text-sm text-foreground wrap-anywhere">{confirmation.enabled ? <>Save a <strong className="font-semibold">{confirmation.interval}</strong> schedule for <strong className="font-semibold">{site.name}</strong>. The server makes a ZIP backup of its saved files on this schedule.</> : <>Save a paused <strong className="font-semibold">{confirmation.interval}</strong> schedule for <strong className="font-semibold">{site.name}</strong>. Its ZIP backups are kept.</>}</div>
      {recovery && <div className="text-sm text-muted-foreground">The server checks what the interrupted run left before it saves; nothing is deleted.</div>}
      <Disclosure label="Technical details" technical>Website revision {confirmation.expected_revision}{"\n"}{confirmation.expected_schedule_revision ? `Schedule revision ${confirmation.expected_schedule_revision}` : "New schedule"}</Disclosure>
      <div className="mt-2 flex flex-wrap justify-end gap-2"><Button type="button" variant="ghost" disabled={saving} onClick={() => setConfirmation(undefined)}>Cancel</Button><Button type="button" disabled={!canSave} onClick={() => void confirmSave()} data-testid="backup-schedule-save">{saving && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}Save schedule</Button></div>
    </div>}</dialog>
  </>;
}
