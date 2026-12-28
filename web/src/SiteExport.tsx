import { useState } from "react";
import { CircleAlert, Download, FileArchive, LoaderCircle } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { formatBytes } from "@/lib/format";
import { exportDownloadURL, exportExpiryLine, exportFailure, exportHolds, exportLeaves, exportProgressLine } from "@/lib/site-backups-api";
import { serverWordsForCustomer } from "@/lib/your-host";
import { TechnicalDetails } from "@/BackupParts";
import type { useSiteExport } from "@/websites/use-site-backups";
import { BusyButton, Outcome } from "./WebsitesPage";

// "Download as a cPanel backup": the website as cpmove-USER.tar.gz, the file
// another host's cPanel (or Sifruno's own Move from a cPanel backup file)
// takes. Making it is a job on the server, so the dialog says what the file
// holds and starts it; the Backups tab then shows its progress and offers
// the file for one download.

type Export = ReturnType<typeof useSiteExport>;

export function ExportDialog({ exp, open, onOpenChange }: { exp: Export; open: boolean; onOpenChange: (open: boolean) => void }) {
  const [includeKey, setIncludeKey] = useState(false);
  const data = exp.data;
  const busy = exp.busy === "start";
  return <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
    <DialogContent className="sm:max-w-lg" data-testid="export-dialog">
      <DialogHeader>
        <DialogTitle>Download as a cPanel backup</DialogTitle>
        <DialogDescription>The server makes one file with the whole website, for cPanel or another Sifruno.</DialogDescription>
      </DialogHeader>
      {data && <details className="text-sm">
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">What the file holds</summary>
        <div className="mt-2 grid gap-3 sm:grid-cols-2">
          <ul className="list-disc ps-5" data-testid="export-holds">{exportHolds(data, includeKey).map((line) => <li key={line}>{line}</li>)}</ul>
          <ul className="list-disc ps-5 text-muted-foreground" data-testid="export-leaves">{exportLeaves.map((line) => <li key={line}>Not: {line}</li>)}</ul>
        </div>
      </details>}
      {data?.has_certificate && <label className="flex min-h-9 items-start gap-2 text-sm pointer-coarse:min-h-11">
        <Checkbox className="translate-y-0.5" checked={includeKey} disabled={busy} onCheckedChange={(checked) => setIncludeKey(checked)} data-testid="export-include-key" />
        <span>Include the certificate and its private key. Anyone with the file can then use the key.</span>
      </label>}
      {exp.failed("start") && <ProblemAlert problem={exp.failed("start")!} testId="export-action-problem" />}
      <DialogFooter>
        <DialogClose render={<Button type="button" variant="outline" />} disabled={busy}>Cancel</DialogClose>
        <BusyButton busy={busy} busyLabel="Starting…" onClick={() => void exp.start(includeKey).then((ok) => { if (ok) onOpenChange(false); })} data-testid="export-start"><FileArchive aria-hidden="true" />Make the file</BusyButton>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

// The file's progress, the file to download, or why it could not be made:
// the server's reason and its next step for that problem, for who is reading
// (restricted: a customer, or an admin viewing as one, reads its host where
// the server hands a step to whoever runs it), with the step and the
// server's own words under Technical details. Nothing shows when there is
// no file.
export function ExportStatus({ exp, accountId, timezone, restricted = false, hostName }: { exp: Export; accountId: string; timezone: string; restricted?: boolean; hostName?: string }) {
  const data = exp.data;
  const reader = (text: string) => restricted ? serverWordsForCustomer(text, hostName) : text;
  if (exp.problem) return <ProblemAlert problem={exp.problem} onRetry={exp.reload} testId="export-problem" />;
  if (!data) return null;
  const failed = data.state === "failed" && data.problem ? exportFailure(data.problem) : undefined;
  return <div className="flex flex-col gap-3 empty:hidden" data-testid="site-export" data-state={data.state} aria-busy={data.state === "running" || undefined}>
    {exp.arrived && <Outcome text={`${exp.downloaded} has been downloaded; the server removed its copy.`} testId="export-downloaded" />}
    {data.state === "running" && <div className="flex items-center gap-2 text-sm text-foreground" data-testid="export-running" data-step={data.step}>
      <LoaderCircle className="size-4 text-muted-foreground motion-safe:animate-spin" aria-hidden="true" />
      <span>Making the cPanel backup file: <span data-testid="export-progress">{exportProgressLine(data)}</span></span>
    </div>}
    {data.state === "ready" && <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm" data-testid="export-ready">
      <a href={exportDownloadURL(accountId)} download={data.name} onClick={() => exp.markDownloaded(data.name)} className={buttonVariants({ variant: "outline", size: "sm" })} data-testid="export-download">
        <Download aria-hidden="true" />Download <span translate="no">{data.name}</span>
      </a>
      <span className="text-muted-foreground tabular-nums">{formatBytes(data.bytes)}{data.certificate ? ", with the certificate and key" : ""}. {exportExpiryLine(data.expires_at, timezone)}</span>
    </div>}
    {failed && <Alert variant="destructive" data-testid="export-failed">
      <CircleAlert aria-hidden="true" />
      <AlertTitle>The cPanel backup file could not be made</AlertTitle>
      <AlertDescription className="flex flex-col gap-3">
        <p><span data-testid="export-failed-why">{reader(failed.why)}</span> <span className="font-medium">Next step:</span> <span data-testid="export-failed-next">{reader(failed.next)}</span></p>
        {failed.technical && <TechnicalDetails>{failed.technical}</TechnicalDetails>}
      </AlertDescription>
    </Alert>}
  </div>;
}
