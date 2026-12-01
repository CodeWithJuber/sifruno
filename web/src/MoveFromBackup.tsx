import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useBlocker } from "@tanstack/react-router";
import { CircleCheck, FileArchive, Upload } from "lucide-react";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress, ProgressLabel, ProgressValue } from "@/components/ui/progress";
import { dateLabel } from "@/lib/api";
import { checkArchiveFile, sizeText } from "@/lib/migration-archive";
import { moveSteps } from "@/lib/move-page";
import { MoveStage, PhpChoiceField, ProblemBox, StopConfirm, focusFirst } from "@/MoveParts";
import { acts, useBackupMove } from "@/move-state";

// "Move a website here" from a cPanel backup file: the person uploads the
// file the old host's cPanel made, sees what it holds and what will not
// move, and starts the same move a cPanel server's hosting account gets.
// What is sent and kept lives in useBackupMove (move-state.ts).

const steps = moveSteps.archive;
const how = <p>In cPanel, open Backup, then Download a Full Account Backup. Only one hosting account per file, up to 32 GiB. Email and DNS stay where they are.</p>;

export function MoveFromBackup({ onBack }: { onBack: () => void }) {
  const move = useBackupMove();
  const { progress, source, busy, problem, ended, php } = move;
  const [file, setFile] = useState<File>();
  const [touched, setTouched] = useState(false);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { headingRef.current?.focus(); }, [source]);

  // Leaving the page stops an upload of up to 32 GiB, so it asks first:
  // inside the panel with a dialog, and on reload or close with the
  // browser's own question.
  const leave = useBlocker({ shouldBlockFn: () => move.uploading, enableBeforeUnload: () => move.uploading, withResolver: true });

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
    <Dialog open={leave.status === "blocked"} onOpenChange={(open) => { if (!open) leave.reset?.(); }}>
      <DialogContent showCloseButton={false} data-testid="move-backup-leave">
        <DialogHeader>
          <DialogTitle>Leave and stop the upload?</DialogTitle>
          <DialogDescription className="text-start">The backup file is still uploading. Leaving stops it; to move this website later, upload the file again.</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button type="button" variant="outline" autoFocus onClick={() => leave.reset?.()}>Keep uploading</Button>
          <Button type="button" variant="destructive" onClick={() => leave.proceed?.()}>Leave and stop</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    {!source && <MoveStage steps={steps} current={0} headingRef={headingRef} testId="move-backup-upload" how={how}
      title="Upload the cPanel backup file" lead="The full backup of one hosting account, up to 32 GiB.">
      <form noValidate onSubmit={upload} className="flex flex-col gap-6">
        <Field data-invalid={touched && Boolean(fileProblem)}>
          <FieldLabel htmlFor="move-backup-file">Backup file (.tar.gz)</FieldLabel>
          <FieldDescription id="move-backup-file-help">From cPanel › Backup › Download a Full Account Backup</FieldDescription>
          <Input id="move-backup-file" type="file" accept=".tar.gz,.tgz,.tar,application/gzip,application/x-tar" disabled={Boolean(busy)}
            onChange={(e) => { setFile(e.target.files?.[0]); move.clearProblem(); }}
            aria-invalid={touched && Boolean(fileProblem)} aria-describedby={touched && fileProblem ? "move-backup-file-help move-backup-file-error" : "move-backup-file-help"} data-testid="move-backup-file" />
          {touched && fileProblem && <FieldError id="move-backup-file-error">{fileProblem}</FieldError>}
        </Field>
        {progress && <div className="flex flex-col gap-2" data-testid="move-backup-progress">
          <Progress value={percent}>
            <ProgressLabel>Uploading the backup file</ProgressLabel>
            <ProgressValue />
          </Progress>
          <p className="text-sm tabular-nums">{sizeText(progress.sent)} of {sizeText(progress.total)} sent. Then the server reads the file.</p>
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
        <dt className="text-muted-foreground">Hosting account</dt><dd><code translate="no">{a.user}</code>, {sizeText(a.home_bytes)} of files</dd>
        <dt className="text-muted-foreground">Databases</dt><dd className="break-all">{a.databases.length ? a.databases.join(", ") : "None"}</dd>
        {source.php_plan && <><dt className="text-muted-foreground">PHP</dt><dd data-testid="move-backup-php">PHP {source.php_plan.php}{a.php_source && ` (${a.php_source} in the file)`}{!source.php_plan.php_installed && ", not on this server yet"}</dd></>}
        <dt className="text-muted-foreground">File kept until</dt><dd>{dateLabel(source.expires_at)}</dd>
      </dl>
      {source.php_plan && !source.php_plan.php_installed && <PhpChoiceField id="move-backup-php" plan={source.php_plan} choice={php} onChoice={move.setPhp} disabled={Boolean(busy)} />}
      {a.not_carried.length > 0 && <details className="text-sm" data-testid="move-backup-not-carried">
        <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">What will not move ({a.not_carried.length})</summary>
        <ul role="list" className="mt-3 flex flex-col gap-2">
          {a.not_carried.map((item, i) => <li key={i} className="flex gap-2"><FileArchive aria-hidden="true" className="size-4 shrink-0 translate-y-0.5 text-muted-foreground" /><span className="min-w-0 text-foreground">{item.text}{item.where && <span className="block text-xs break-all text-muted-foreground">{item.where}</span>}</span></li>)}
        </ul>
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
