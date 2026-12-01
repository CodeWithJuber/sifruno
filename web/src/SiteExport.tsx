import { useEffect, useRef, useState } from "react";
import { cn } from "cn";
import { CircleAlert, CircleCheck, Download, FileArchive, LoaderCircle } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { exportDownloadURL, exportExpiryLine, exportHolds, exportLeaves, exportPollIntervalMs, exportProgressLine, formatBytes, getSiteExport, startExport } from "@/lib/site-backups-api";
import type { SiteExport as Export } from "@/lib/site-backups-api";
import { control, panel, ProblemAlert, problemFrom, TechnicalDetails } from "@/BackupParts";
import type { Problem } from "@/BackupParts";

// "Download as a cPanel backup": the website as cpmove-USER.tar.gz, the file
// another host's cPanel (or Sifruno's own "cPanel backup file" move) takes.
// The server makes it while the page shows how far it got, then the page
// offers it for download once. The page says what the file holds and what
// it leaves out before anything is made.

export function SiteExport({ accountId, timezone }: { accountId: string; timezone: string }) {
  const [data, setData] = useState<Export>();
  const [problem, setProblem] = useState<Problem>();
  const [actionProblem, setActionProblem] = useState<Problem>();
  const [attempt, setAttempt] = useState(0);
  const [includeKey, setIncludeKey] = useState(false);
  const [starting, setStarting] = useState(false);
  // The file whose download this page started: while the server still has
  // it, the page asks again; once it is gone, the page says it arrived.
  const [downloaded, setDownloaded] = useState<string>();
  const [spoken, setSpoken] = useState("");
  const statusRef = useRef<HTMLDivElement>(null);
  const wasRunning = useRef(false);

  useEffect(() => {
    let live = true;
    const controller = new AbortController();
    getSiteExport(accountId, { signal: controller.signal }).then(
      (value) => { if (live) { setData(value); setProblem(undefined); } },
      (error: unknown) => { if (live) setProblem(problemFrom(error, "The cPanel backup file's state could not be loaded.")); },
    );
    return () => { live = false; controller.abort(); };
  }, [accountId, attempt]);
  const reload = () => setAttempt((value) => value + 1);

  // While the file is being made, ask again every 3 seconds; after a
  // download, ask again so the page shows the file is gone.
  const waitingForDownload = Boolean(downloaded) && data?.state === "ready";
  useEffect(() => {
    if (data?.state !== "running" && !waitingForDownload) {
      if (wasRunning.current && data) {
        setSpoken(data.state === "ready" ? `The file ${data.name} is ready to download.` : data.state === "failed" ? "The file could not be made. The reason is shown." : "");
        if (data.state === "ready" || data.state === "failed") window.requestAnimationFrame(() => statusRef.current?.focus());
      }
      wasRunning.current = false;
      return;
    }
    wasRunning.current = data?.state === "running";
    const timer = window.setTimeout(reload, exportPollIntervalMs);
    return () => window.clearTimeout(timer);
  }, [data, waitingForDownload]);
  const arrived = downloaded !== undefined && data?.state === "none";
  useEffect(() => {
    if (arrived) setSpoken(`${downloaded} has been downloaded, and the server removed its copy.`);
  }, [arrived, downloaded]);

  if (!data) return <section className={`${panel} flex flex-col gap-4 p-5 md:p-6`} aria-labelledby="export-heading" data-testid="site-export">
    <h3 id="export-heading">Download as a cPanel backup</h3>
    {problem ? <ProblemAlert problem={problem} onRetry={reload} testId="export-problem" /> : <div aria-busy="true"><span className="sr-only">Loading</span><Skeleton className="h-16 w-full" /></div>}
  </section>;

  const running = data.state === "running";
  const start = async () => {
    if (running || starting) return;
    setStarting(true);
    setActionProblem(undefined);
    setDownloaded(undefined);
    try {
      setData(await startExport(accountId, includeKey && data.has_certificate));
      setSpoken("The file is being made.");
      window.requestAnimationFrame(() => statusRef.current?.focus());
    } catch (error) {
      setActionProblem(problemFrom(error, "The cPanel backup file was not started."));
    } finally {
      setStarting(false);
    }
  };
  const holds = exportHolds(data, data.state === "ready" ? data.certificate : includeKey);

  return <section className={`${panel} flex flex-col gap-4 p-5 md:p-6`} aria-labelledby="export-heading" aria-busy={running || undefined} data-testid="site-export" data-state={data.state}>
    <div className="flex flex-col gap-1">
      <h3 id="export-heading">Download as a cPanel backup</h3>
      <p className="text-sm">One file with the whole website, in the form cPanel restores and Sifruno's "Move a website here" takes. Use it to move the website to another host.</p>
    </div>
    <div className="grid gap-4 md:grid-cols-2">
      <div className="flex flex-col gap-1.5">
        <h4 className="text-sm font-medium">The file holds</h4>
        <ul className="list-disc ps-5 text-sm" data-testid="export-holds">{holds.map((line) => <li key={line}>{line}</li>)}</ul>
      </div>
      <div className="flex flex-col gap-1.5">
        <h4 className="text-sm font-medium">It does not hold</h4>
        <ul className="list-disc ps-5 text-sm text-muted-foreground" data-testid="export-leaves">{exportLeaves.map((line) => <li key={line}>{line}</li>)}</ul>
      </div>
    </div>
    {data.state !== "ready" && !running && <div className="flex flex-col gap-3">
      {data.has_certificate && <label className="flex min-h-9 items-start gap-2 text-sm pointer-coarse:min-h-11">
        <input type="checkbox" className="mt-0.5 size-4 accent-primary" checked={includeKey} disabled={starting} onChange={(event) => setIncludeKey(event.target.checked)} data-testid="export-include-key" />
        <span>Include the HTTPS certificate and its private key, so the new host can serve HTTPS at once. Anyone with the file can then use the key: keep the file private.</span>
      </label>}
      <div>
        <Button className={`${control} aria-disabled:opacity-60`} disabled={starting} focusableWhenDisabled onClick={() => void start()} data-testid="export-start">
          {starting ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <FileArchive aria-hidden="true" />}Download as a cPanel backup
        </Button>
      </div>
    </div>}
    {actionProblem && <ProblemAlert problem={actionProblem} testId="export-action-problem" />}
    <div ref={statusRef} tabIndex={-1} className="outline-none" data-testid="export-status">
      {arrived && <Alert role={undefined} className="text-start" data-testid="export-downloaded">
        <CircleCheck aria-hidden="true" />
        <AlertTitle>{downloaded} has been downloaded</AlertTitle>
        <AlertDescription className="text-start text-muted-foreground">All of it reached your browser, and the server removed its copy. Keep the file private: it holds the website's database users and their password hashes. To download it again, make it again.</AlertDescription>
      </Alert>}
      {running &&<Alert role={undefined} className="text-start" data-testid="export-running" data-step={data.step}>
        <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />
        <AlertTitle>Making the file</AlertTitle>
        <AlertDescription className="text-start text-muted-foreground">
          <span data-testid="export-progress">{exportProgressLine(data)}</span> This page checks again every 3 seconds. You can leave it; the file is made on the server.
        </AlertDescription>
      </Alert>}
      {data.state === "ready" && <Alert role={undefined} className="text-start" data-testid="export-ready">
        <FileArchive aria-hidden="true" />
        <AlertTitle>The file is ready</AlertTitle>
        <AlertDescription className="flex flex-col gap-3 text-start text-foreground">
          <span>{data.name}, {formatBytes(data.bytes)}{data.databases.length > 0 ? `, with ${data.databases.length === 1 ? "the database" : "the databases"} ${data.databases.join(", ")}` : ", with no database"}{data.certificate ? ", the certificate and its key" : ""}. {exportExpiryLine(data.expires_at, timezone)}</span>
          <a href={exportDownloadURL(accountId)} download={data.name} onClick={() => { setDownloaded(data.name); setSpoken("The download has started."); }} className={cn(buttonVariants({ variant: "default" }), `${control} w-fit text-primary-foreground!`)} data-testid="export-download">
            <Download aria-hidden="true" />Download {data.name}
          </a>
          {downloaded && <span className="text-sm text-muted-foreground" data-testid="export-downloading">The download has started. Once all of it has arrived, the file is removed from the server; to download it again, make it again.</span>}
        </AlertDescription>
      </Alert>}
      {data.state === "failed" && data.problem && <Alert variant="destructive" className="text-start" data-testid="export-failed">
        <CircleAlert aria-hidden="true" />
        <AlertTitle>The file could not be made</AlertTitle>
        <AlertDescription className="flex flex-col gap-3 text-start text-foreground">
          <span>{data.problem.message}</span>
          {(data.problem.step || data.problem.detail) && <TechnicalDetails>{[data.problem.step ? `step: ${data.problem.step}` : "", data.problem.detail ?? ""].filter(Boolean).join("\n")}</TechnicalDetails>}
        </AlertDescription>
      </Alert>}
    </div>
    <div aria-live="polite" className="sr-only" data-testid="export-announcer">{spoken}</div>
  </section>;
}
