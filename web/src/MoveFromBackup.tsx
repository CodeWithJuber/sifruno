import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { CircleCheck, Upload } from "lucide-react";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress, ProgressLabel, ProgressValue } from "@/components/ui/progress";
import { dateLabel } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { archivePanels, checkArchiveFile } from "@/lib/migration-archive";
import { groupNotes, moveSteps, notePart } from "@/lib/move-page";
import { PlanChoice } from "@/websites/PlanChoice";
import { MoveStage, NoteGroups, PhpChoiceField, ProblemBox, StopConfirm, focusFirst } from "@/MoveParts";
import { acts, useBackupMove } from "@/move-state";

// "Move a website here" from a backup file: the person uploads the file the
// old host's cPanel, DirectAdmin or CyberPanel made, sees what it holds and
// what will not move, and starts the same move a cPanel server's hosting
// account gets.
// What is sent and kept lives in useBackupMove (move-state.ts).

const steps = moveSteps.archive;
const how = <p>In cPanel, open Backup, then Download a Full Account Backup. In DirectAdmin, make a user backup (user.ADMIN.NAME.tar.zst or .tar.gz). In CyberPanel, make a website backup (backup-DOMAIN-DATE.tar.gz). One hosting account or website per file, up to 32 GiB. Email and DNS stay where they are.</p>;

export function MoveFromBackup({ onBack }: { onBack: () => void }) {
  const move = useBackupMove();
  const { progress, source, busy, problem, ended, php, plan } = move;
  const [file, setFile] = useState<File>();
  const [touched, setTouched] = useState(false);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { headingRef.current?.focus(); }, [source]);

  // Leaving the page stops an upload of up to 32 GiB, so it asks first:
  // inside the panel and on reload or close.
  useLeaveGuard(move.uploading, "The backup file is still uploading. Leaving stops the upload, and you would upload the file again.");

  const fileProblem = checkArchiveFile(file);
  const upload = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (fileProblem || !file) { focusFirst("move-backup-file"); return; }
    void move.upload(file).then((taken) => { if (taken) { setFile(undefined); setTouched(false); } });
  };
  const percent = progress && progress.total > 0 ? Math.min(100, Math.round((progress.sent / progress.total) * 100)) : 0;
  const a = source?.archive;
  return <div className="flex flex-col gap-4" data-testid="move-backup" data-stage={source ? "check" : "upload"}>
    {ended && <Alert variant="success" role="status"><CircleCheck aria-hidden="true" /><AlertTitle>{ended}</AlertTitle></Alert>}

    {!source && <MoveStage steps={steps} current={0} headingRef={headingRef} testId="move-backup-upload" how={how}
      title="Upload the backup file" lead="A cPanel full backup or a DirectAdmin user backup of one hosting account, or a CyberPanel backup of one website, up to 32 GiB.">
      <form noValidate onSubmit={upload} className="flex flex-col gap-6">
        <Field data-invalid={touched && Boolean(fileProblem)}>
          <FieldLabel htmlFor="move-backup-file">Backup file (.tar.gz or .tar.zst)</FieldLabel>
          <FieldDescription id="move-backup-file-help">cPanel: Backup, then Download a Full Account Backup. DirectAdmin: a user backup of the account. CyberPanel: a backup of the website.</FieldDescription>
          <Input id="move-backup-file" type="file" accept=".tar.gz,.tgz,.tar,.tar.zst,application/gzip,application/x-tar" disabled={Boolean(busy)}
            onChange={(e) => { setFile(e.target.files?.[0]); move.clearProblem(); }}
            aria-invalid={touched && Boolean(fileProblem)} aria-describedby={touched && fileProblem ? "move-backup-file-help move-backup-file-error" : "move-backup-file-help"} data-testid="move-backup-file" />
          {touched && fileProblem && <FieldError id="move-backup-file-error">{fileProblem}</FieldError>}
        </Field>
        {progress && <div className="flex flex-col gap-2" data-testid="move-backup-progress">
          <Progress value={percent}>
            <ProgressLabel>Uploading the backup file</ProgressLabel>
            <ProgressValue />
          </Progress>
          <p className="text-sm tabular-nums">{formatBytes(progress.sent)} of {formatBytes(progress.total)} sent. Then the server reads the file.</p>
        </div>}
        {problem && <ProblemBox problem={problem} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={Boolean(busy)} data-testid="move-backup-send"><Upload aria-hidden="true" data-icon="inline-start" />{busy ? "Uploading…" : "Upload"}</Button>
          {busy ? <Button type="button" variant="outline" onClick={move.stopUpload}>Stop the upload</Button>
            : <Button type="button" variant="ghost" onClick={onBack}>Back</Button>}
        </div>
      </form>
    </MoveStage>}

    {source && a && <MoveStage steps={steps} current={1} headingRef={headingRef} testId="move-backup-check" how={how}
      title="Check what the backup file holds" lead="Nothing is made here until you press Move this website.">
      <dl className="grid grid-cols-1 gap-x-6 gap-y-2 text-sm sm:grid-cols-[max-content_minmax(0,1fr)]">
        <dt className="text-muted-foreground">Website</dt><dd className="font-medium break-all text-foreground" data-testid="move-backup-domain"><bdi translate="no">{a.domain}</bdi></dd>
        {a.www && <><dt className="text-muted-foreground">Also answers</dt><dd className="break-words" data-testid="move-backup-www"><bdi translate="no">www.{a.domain}</bdi></dd></>}
        <dt className="text-muted-foreground">Backup file</dt><dd data-testid="move-backup-panel">From {archivePanels[a.panel]}</dd>
        <dt className="text-muted-foreground">Hosting account</dt><dd><code translate="no">{a.user}</code>, {formatBytes(a.home_bytes)} of files</dd>
        <dt className="text-muted-foreground">Databases</dt><dd className="break-all">{a.databases.length ? a.databases.join(", ") : "None"}</dd>
        {source.php_plan && <><dt className="text-muted-foreground">PHP</dt><dd data-testid="move-backup-php">PHP {source.php_plan.php}{a.php_source ? a.php_source !== `PHP ${source.php_plan.php}` && ` (${a.php_source} in the file)` : " (the file names no version)"}{!source.php_plan.php_installed && ", not on this server yet"}</dd></>}
        <dt className="text-muted-foreground">File kept until</dt><dd>{dateLabel(source.expires_at)}</dd>
      </dl>
      <PlanChoice id="move-backup-plan" value={plan} onChange={move.setPlan} disabled={Boolean(busy)} none="The website gets the server’s usual limits and the disk its files need." />
      {source.php_plan && !source.php_plan.php_installed && <PhpChoiceField id="move-backup-php" plan={source.php_plan} choice={php} onChoice={move.setPhp} disabled={Boolean(busy)} />}
      {a.not_carried.length > 0 && <details className="text-sm" data-testid="move-backup-not-carried">
        <summary className="w-fit cursor-pointer py-1 text-muted-foreground hover:text-foreground">What will not move, or moves differently ({a.not_carried.length})</summary>
        {/* By part, databases open: a database left behind is the one to see first. */}
        <div className="mt-2"><NoteGroups groups={groupNotes(a.not_carried, (item) => notePart(item.text, item.part))}
          render={(item) => <>{item.text}{item.where && <span className="block text-xs break-all text-muted-foreground">{item.where}</span>}</>} /></div>
      </details>}
      {problem && <ProblemBox problem={problem} />}
      <div className="flex flex-wrap gap-2">
        <Button type="button" onClick={move.start} disabled={Boolean(busy)} data-testid="move-backup-start">{busy === acts.start.doing ? "Starting…" : "Move this website"}</Button>
        <StopConfirm label="Stop and delete the file" title="Stop this move?" what={`The uploaded backup file of ${a.domain} is deleted from this server, and nothing is moved. To move this website later, upload the file again.`} busy={Boolean(busy)} onStop={move.discard} testId="move-backup-discard" />
      </div>
    </MoveStage>}
    <div role="status" className="sr-only">{busy}</div>
  </div>;
}
