import { useCallback, useEffect, useRef, useState } from "react";
import { CircleArrowUp, CircleCheck, ExternalLink, Info, LoaderCircle, RefreshCw, RotateCw, TriangleAlert } from "lucide-react";
import { CommandLine } from "@/components/command-line";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Progress, ProgressLabel, ProgressValue } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime, formatRelative } from "@/lib/format";
import { alreadyRunning, followed, followProblem, getUpdates, helperCommands, helperPatienceMs, helperProblem, helperSilent, installedSentence, keepRun, pollIntervalMs, problemFrom, releaseView, restartPatienceMs, runView, startHelper, startUpdate, updateDocs, updateLogPath, UpdatesApiError, watching } from "@/lib/updates-api";
import type { Problem, UpdatesReport } from "@/lib/updates-api";
import { useShell } from "@/shell/context";

// Updates: which Sifruno this server runs, the latest release published on
// GitHub, and Update now. The server starts the update in a service of its
// own, which outlives the panel: the installer restarts the panel on the
// way, so while an update runs the page keeps asking, says when the panel
// does not answer, and says how it went once the panel is back. It also
// keeps asking while the Panel helper cannot say whether one runs, and
// offers Update now when it can. Admins only; the server refuses customers
// and API tokens.

const panel = "rounded-lg border border-border bg-card";

const rollbackWords = "To go back, restore a saved release as root on the server, once the update has stopped. The panel's current records stay; websites and databases are not restored.";
const rollbackLink = <a href="https://github.com/CodeWithJuber/sifruno/blob/main/docs/installation.md#go-back-to-the-previous-release" target="_blank" rel="noopener noreferrer" className="text-primary underline underline-offset-4">
  Go back to the previous release<ExternalLink className="mx-1 inline size-3.5 rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> (opens GitHub in a new tab)</span>
</a>;
const recoveryGuide = <div className="text-sm text-muted-foreground">{rollbackWords} {rollbackLink}</div>;

// ---- Behaviour --------------------------------------------------------------

function useUpdates() {
  const { revision, setPageResource } = useShell();
  const [report, setReport] = useState<UpdatesReport>();
  const [problem, setProblem] = useState<Problem>();
  const [loading, setLoading] = useState(true);
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [checking, setChecking] = useState(false);
  const [starting, setStarting] = useState(false);
  const [startProblem, setStartProblem] = useState<Problem>();
  // This page saw the update run, so it announces how it ended.
  const [watched, setWatched] = useState(false);
  // While the page waits: since when the panel, or its helper, has not answered.
  const [silentSince, setSilentSince] = useState<number>();
  const [announcement, setAnnouncement] = useState("");
  // Start the Panel helper: pressed, on its way since, or why it was refused.
  const [askingHelper, setAskingHelper] = useState(false);
  const [helperSince, setHelperSince] = useState<Date>();
  const [helperRefused, setHelperRefused] = useState<Problem>();
  // Since when the page follows an update the server said was already
  // running (409 on Update now), until an answer shows it.
  const [followSince, setFollowSince] = useState<Date>();
  // The version this page was loaded from; a panel back on another one
  // serves a newer page.
  const loadedVersion = useRef<string>(undefined);

  const took = useCallback((value: UpdatesReport) => {
    loadedVersion.current ??= value.installed.version;
    setReport((before) => keepRun(before, value)); setProblem(undefined); setLoadedAt(new Date());
    // An update that runs answers any earlier "did not start".
    if (value.run?.state === "running") setStartProblem(undefined);
    setSilentSince((since) => helperSilent(value) ? since ?? Date.now() : undefined);
    if (!helperSilent(value)) { setHelperSince(undefined); setHelperRefused(undefined); }
  }, []);

  useEffect(() => {
    let live = true;
    const controller = new AbortController();
    setLoading(true);
    getUpdates({ signal: controller.signal }).then(
      (value) => { if (live) { took(value); setLoading(false); } },
      (error: unknown) => { if (live) { setProblem(problemFrom(error, "The update information could not be loaded")); setLoading(false); } },
    );
    return () => { live = false; controller.abort(); };
  }, [revision, took]);

  useEffect(() => {
    setPageResource("updates", { data: report, loading, error: problem?.what, loadedAt });
  }, [report, loading, problem, loadedAt, setPageResource]);

  // While an update runs, or the helper cannot say, ask every few seconds. No
  // answer means the panel is restarting; a page that waited too long says so
  // and stops asking.
  const following = followSince !== undefined && !followed(report, followSince);
  useEffect(() => { if (followSince && followed(report, followSince)) setFollowSince(undefined); }, [report, followSince]);
  const waiting = watching(report) || following;
  const followGaveUp = following && followSince !== undefined && Date.now() - followSince.getTime() > restartPatienceMs;
  const gaveUp = followGaveUp || (silentSince !== undefined && Date.now() - silentSince > (report?.run?.state === "running" ? restartPatienceMs : helperPatienceMs));
  useEffect(() => {
    if (!waiting || gaveUp) return;
    let live = true;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      getUpdates({ signal: controller.signal }).then(
        (value) => { if (live) took(value); },
        (error: unknown) => {
          if (!live) return;
          const status = error instanceof UpdatesApiError ? error.status : 0;
          if (status === 0 || status === 502 || status === 503 || status === 504) {
            setSilentSince((since) => since ?? Date.now());
            setLoadedAt(new Date());
          } else {
            setProblem(problemFrom(error, "The update information could not be loaded"));
          }
        },
      );
    }, pollIntervalMs);
    return () => { live = false; window.clearTimeout(timer); controller.abort(); };
  }, [waiting, gaveUp, report, loadedAt, took]);

  // Say the turns aloud: started, restarting, done.
  const run = report?.run;
  useEffect(() => {
    if (!watched || !run) return;
    if (run.state === "running") setAnnouncement(silentSince === undefined ? `Updating to Sifruno ${run.tag}.` : "The panel is restarting.");
    else if (run.state === "succeeded") setAnnouncement(`Sifruno ${run.tag} is installed.`);
    else setAnnouncement(`The update to Sifruno ${run.tag} did not finish.`);
  }, [watched, run, silentSince]);

  const check = useCallback(async () => {
    setChecking(true);
    try { took(await getUpdates({ refresh: true })); } catch (error) { setProblem(problemFrom(error, "The update information could not be loaded")); } finally { setChecking(false); }
  }, [took]);

  const start = useCallback(async (tag: string, replaceDevelopmentBuild = false) => {
    setStarting(true); setStartProblem(undefined);
    try {
      const value = await startUpdate(tag, { replaceDevelopmentBuild });
      setWatched(true);
      took(value);
      return true;
    } catch (error) {
      if (alreadyRunning(error)) {
        // An earlier press, another tab or the command line started one: follow it.
        setWatched(true); setFollowSince(new Date());
        getUpdates().then(took, () => undefined);
        return true;
      }
      setStartProblem(problemFrom(error, "The update did not start"));
      return false;
    } finally { setStarting(false); }
  }, [took]);

  // The panel stops after it answers, so the page waits for it afresh.
  const startStopped = useCallback(async () => {
    setAskingHelper(true); setHelperRefused(undefined);
    try {
      await startHelper();
      setHelperSince(new Date()); setSilentSince(Date.now()); setLoadedAt(new Date());
      setAnnouncement("The panel restarts, and starts the Panel helper.");
    } catch (error) {
      setHelperRefused(problemFrom(error, "The Panel helper was not started"));
    } finally { setAskingHelper(false); }
  }, []);

  const reload = useCallback(() => { setProblem(undefined); setSilentSince(undefined); setFollowSince((since) => since && new Date()); void check(); }, [check]);
  const panelChanged = report !== undefined && loadedVersion.current !== undefined && report.installed.version !== loadedVersion.current;
  return { report, problem, loading, checking, starting, startProblem, watched, silentSince, gaveUp, following, followSince, followGaveUp, announcement, panelChanged, check, start, reload, askingHelper, helperSince, helperRefused, startStopped };
}

// ---- Page -------------------------------------------------------------------

export function Updates() {
  const model = useUpdates();
  const { report, problem } = model;
  // Which question the dialog asks: Update now, or install a release over a development build.
  const [confirming, setConfirming] = useState<"update" | "replace" | null>(null);
  const cancelUpdate = useRef<HTMLButtonElement>(null);
  const wayOn = problem?.status === 401 ? { onReload: () => window.location.reload(), retryLabel: "Sign in again" } : { onRetry: model.check, retrying: model.checking };
  if (!report) return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="updates">
    {problem ? <ProblemAlert problem={problem} {...wayOn} testId="updates-problem" />
      : <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true"><span className="sr-only">Loading the update information…</span><Skeleton className="h-8 w-2/3" /><Skeleton className="h-20 w-full" /></div>}
  </div>;

  const release = releaseView(report);
  const run = runView(report, new Date(), model.watched);
  const latest = report.latest;
  const running = run.kind === "running";
  // No update on the page, and the helper cannot say whether one runs: Update
  // now waits for it. A page that gave up offers it again, as the way out when
  // only the record of the last update cannot be read.
  const unsure = helperSilent(report) && !running && !model.following;
  const asking = unsure && !model.gaveUp;
  const tag = release.kind === "available" || release.kind === "replaceable" ? release.tag : "";
  const canStart = (release.kind === "available" || release.kind === "replaceable") && report.can_update && !running && !asking && !model.following;
  const lastRun = report.run && run.kind === "quiet" ? report.run : null;
  // Just updated to the latest release: the success says both.
  const replacing = confirming === "replace";
  const justUpdated = run.kind === "succeeded" && !run.panelBehind && release.kind === "current";
  // The state first; where there is none to tell, the installed version leads.
  // A release this server just took back is not announced as ready again.
  const tookBack = run.kind === "problem" && release.kind === "available" && run.wentBack === release.tag;
  const headline = running || justUpdated || tookBack ? ""
    : release.kind === "available" ? `Sifruno ${release.tag} is ready`
    : release.kind === "current" ? report.installed.version === release.tag ? `Sifruno ${release.tag} is the newest` : "Sifruno is up to date"
    : "";

  return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="updates" data-release={release.kind} data-run={run.kind}>
    {problem && <ProblemAlert problem={{ ...problem, next: `${problem.next} The page below shows the last answer.` }} {...wayOn} testId="updates-problem" />}
    <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-label="Update status">
      <div className="flex flex-col gap-1">
        {headline ? <>
          <h2 className="wrap-anywhere">{headline}</h2>
          <div className="text-sm text-muted-foreground" data-testid="updates-installed">{installedSentence(report.installed)}.</div>
        </> : running && report.installed.version === run.tag ? <h2 data-testid="updates-installed">The update is not finished yet</h2>
          // The new panel answers before the update is over, so it is not called installed.
          : <h2 data-testid="updates-installed">{installedSentence(report.installed)}</h2>}
        {!report.installed.release && <>
          <div className="text-sm text-muted-foreground" data-testid="updates-development">{report.installed.version === "unknown"
            ? "This server runs a build that does not say which version it is, so Sifruno cannot tell whether a release is newer or older than it."
            : "This server runs a development build, one made from source rather than a published release, so Sifruno cannot tell whether a release is newer or older than it."}</div>
          <Disclosure label="Technical details" technical testId="updates-development-details">Build: {report.installed.version}{report.installed.commit ? `\nCommit: ${report.installed.commit}` : ""}</Disclosure>
        </>}
      </div>

      {run.kind === "running" && <UpdateProgress tag={run.tag} startedAt={run.startedAt} silentSince={model.silentSince} helper={helperSilent(report) ? report : undefined} gaveUp={model.gaveUp} panelChanged={model.panelChanged || report.installed.version === run.tag} onAskAgain={model.reload} />}
      {running && model.gaveUp && recoveryGuide}
      {run.kind === "succeeded" && <Alert variant="success" role="status" data-testid="update-succeeded">
        <CircleCheck aria-hidden="true" />
        <AlertTitle>Sifruno {run.tag} is installed</AlertTitle>
        <AlertDescription className="flex flex-col gap-3">
          <div>{run.panelBehind
            ? `The update finished${run.finishedAt ? ` ${formatDateTime(run.finishedAt, "auto")}` : ""}, but this panel still answers as ${report.installed.version}. It may still be restarting: reload the page in a minute.`
            : `The update finished${run.finishedAt ? ` ${formatDateTime(run.finishedAt, "auto")}` : ""}. Websites kept running.${justUpdated ? " Sifruno is up to date: it is the latest release." : ""}`}</div>
          {(model.panelChanged || run.panelBehind || justUpdated) && <div className="flex flex-wrap gap-2">
            {(model.panelChanged || run.panelBehind) && <Button variant="outline" size="sm" onClick={() => window.location.reload()} data-testid="update-reload"><RotateCw aria-hidden="true" data-icon="inline-start" />Reload the page</Button>}
            {justUpdated && <CheckAgain checking={model.checking} onCheck={() => void model.check()} />}
          </div>}
        </AlertDescription>
      </Alert>}
      {run.kind === "problem" && <div className="flex flex-col gap-3">
        <ProblemAlert problem={run.problem} testId="update-failed" />
        {!run.wentBack && recoveryGuide}
      </div>}
      {model.following && !model.followGaveUp && <Alert variant="info" role="status" data-testid="update-following">
        <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />
        <AlertTitle>An update is already running</AlertTitle>
        <AlertDescription>It was started before this press: by an earlier press, in another tab or on the server. Nothing else was started. This page follows it and shows how it went; websites keep running.</AlertDescription>
      </Alert>}
      {model.followGaveUp && <ProblemAlert problem={followProblem(model.followSince ?? new Date())} onRetry={model.reload} retrying={model.checking} retryLabel="Ask again" testId="update-follow-silent" />}
      {asking && <Alert variant="info" role="status" data-testid="update-helper-waiting">
        <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />
        <AlertTitle>{model.helperSince ? "Starting the Panel helper" : "Waiting for the Panel helper"}</AlertTitle>
        <AlertDescription>{model.helperSince ? "The panel restarts with it and may not answer for a minute or two. This page asks again by itself, and you can update once the helper answers. Websites keep running." : "It does not answer yet, so the panel cannot tell whether an update is running. It may still be starting. This page asks again by itself, and you can update once it answers. If it does not answer within 3 minutes, this page says what to do."}</AlertDescription>
      </Alert>}
      {unsure && model.gaveUp && <ProblemAlert problem={helperProblem(report, new Date(model.silentSince ?? Date.now()))} onRetry={model.reload} retrying={model.checking} retryLabel="Ask again" testId="update-helper-silent" />}
      {unsure && model.gaveUp && !running && <StartHelper canStart={report.can_start_helper === true} tried={model.helperSince} busy={model.askingHelper} refused={model.helperRefused} onStart={() => void model.startStopped()} />}

      {!running && !justUpdated && !model.following && <ReleaseAction report={report} release={release} checking={model.checking} onCheck={() => void model.check()} onUpdate={() => setConfirming(release.kind === "replaceable" ? "replace" : "update")} canStart={canStart} tookBack={tookBack} />}
      {model.startProblem && !running && run.kind !== "succeeded" && <ProblemAlert problem={model.startProblem} testId="update-start-problem" />}
    </section>

    <SettingRows label="Releases and going back" testId="updates-facts">
      <SettingRow level={2} title="Latest release" state={<div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span data-testid="updates-latest">
          {latest?.state === "found"
            ? <><span translate="no" className="font-medium text-foreground">{latest.tag}</span>, {formatDateTime(latest.published_at ?? "", "date")}. <a href={latest.notes_url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-primary underline-offset-4 hover:underline" data-testid="updates-notes">What's new<ExternalLink className="size-3.5 rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> (opens GitHub in a new tab)</span></a></>
            : latest?.state === "none" ? "None published yet"
            : latest ? "Not known right now" : "Not checked by this panel"}
        </span>
        {latest && <span>Checked <time dateTime={latest.checked_at} title={formatDateTime(latest.checked_at)}>{formatRelative(latest.checked_at)}</time>.</span>}
      </div>} />
      {lastRun && <SettingRow level={2} title="Last update" state={<span data-testid="updates-last-run">To <span translate="no">{lastRun.tag || "a release"}</span>, {lastRun.state === "succeeded" ? "finished" : lastRun.state === "failed" ? "failed" : "stopped"}{lastRun.finished_at ? ` ${formatDateTime(lastRun.finished_at, "auto")}` : ""}</span>} />}
      <SettingRow level={2} title="Going back" state={<>{rollbackWords} {rollbackLink}</>} />
    </SettingRows>

    <Disclosure label="How updates work" testId="updates-how">
      <p>Update now downloads the release from GitHub, checks it against its SHA-256 sums and runs its installer with the options this server was installed with. The update goes on while the panel restarts.</p>
      <p>Only a release newer than the running one is called an update. What the update printed is in <code translate="no">{updateLogPath}</code> on the server. To update from the command line, see {updateDocs}.</p>
    </Disclosure>

    <Dialog open={confirming !== null} onOpenChange={(open) => { if (!model.starting && !open) setConfirming(null); }}>
      <DialogContent className="sm:max-w-md" showCloseButton={false} initialFocus={cancelUpdate} data-testid="update-confirm">
        <DialogHeader>
          <DialogTitle>{replacing ? `Install Sifruno ${tag} instead of this development build?` : `Update Sifruno to ${tag}?`}</DialogTitle>
          <DialogDescription>{replacing
            ? `This replaces the development build on this server with release ${tag}, which may be older than this build: changes made since ${tag} would be gone. The server downloads Sifruno ${tag} from GitHub, checks it and installs it.`
            : `The server downloads Sifruno ${tag} from GitHub, checks it and installs it.`}</DialogDescription>
        </DialogHeader>
        <ul className="flex list-disc flex-col gap-1 ps-5 text-sm text-foreground">
          <li>The panel restarts and may not answer for a minute or two.</li>
          <li>Websites keep running.</li>
          <li>The release running now is kept. If the new one does not start, the server goes back to it by itself.</li>
          <li>This page shows how the update went when the panel is back.</li>
        </ul>
        {recoveryGuide}
        {model.startProblem && confirming !== null && <ProblemAlert problem={model.startProblem} testId="update-confirm-problem" />}
        <DialogFooter>
          <DialogClose ref={cancelUpdate} render={<Button type="button" variant="outline" />} disabled={model.starting} data-testid="update-cancel">Not now</DialogClose>
          <Button type="button" disabled={model.starting} focusableWhenDisabled onClick={() => { void model.start(tag, replacing).then((ok) => { if (ok) setConfirming(null); }); }} data-testid="update-confirm-start">
            {model.starting ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <CircleArrowUp aria-hidden="true" data-icon="inline-start" />}{model.starting ? "Starting…" : replacing ? `Install ${tag}` : "Update now"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
    <div aria-live="polite" className="sr-only" data-testid="updates-announcer">{model.announcement}</div>
  </div>;
}

// What to do about the latest release: update, nothing (up to date), wait
// for one, or fix what kept the panel from asking.
function CheckAgain({ checking, onCheck }: { checking: boolean; onCheck: () => void }) {
  return <Button type="button" variant="outline" size="sm" disabled={checking} focusableWhenDisabled onClick={onCheck} data-testid="updates-check">
    {checking ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <RefreshCw aria-hidden="true" data-icon="inline-start" />}{checking ? "Checking…" : "Check again"}
  </Button>;
}

function ReleaseAction({ report, release, checking, canStart, tookBack, onCheck, onUpdate }: { report: UpdatesReport; release: ReturnType<typeof releaseView>; checking: boolean; canStart: boolean; tookBack: boolean; onCheck: () => void; onUpdate: () => void }) {
  const checkAgain = <CheckAgain checking={checking} onCheck={onCheck} />;
  switch (release.kind) {
    case "available":
      if (!report.can_update) return <Alert variant="info" data-testid="updates-cli-only">
        <Info aria-hidden="true" />
        <AlertTitle>This panel cannot start the update</AlertTitle>
        <AlertDescription className="flex flex-col gap-1">
          <div>{report.run_problem ?? "This panel cannot start an update."}</div>
          <div><span className="font-medium">Next step:</span> Update from the command line on the server ({updateDocs}).</div>
        </AlertDescription>
      </Alert>;
      return <div className="flex flex-col gap-3" data-testid="updates-available">
        <div className="text-sm text-foreground">The panel restarts during the update and may not answer for a minute or two. Websites keep running, and the release running now is kept to go back to.</div>
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant={tookBack ? "outline" : "default"} disabled={!canStart} onClick={onUpdate} data-testid="update-now"><CircleArrowUp aria-hidden="true" data-icon="inline-start" />{tookBack ? "Try this update again" : "Update now"}</Button>
          {checkAgain}
        </div>
      </div>;
    case "replaceable":
      if (!report.can_update) return <Alert variant="info" data-testid="updates-cli-only">
        <Info aria-hidden="true" />
        <AlertTitle>Sifruno cannot tell whether {release.tag} is newer than this server</AlertTitle>
        <AlertDescription className="flex flex-col gap-1">
          <div>{report.run_problem ?? "This panel cannot start an update."}</div>
          <div><span className="font-medium">Next step:</span> To install {release.tag} anyway, do it from the command line on the server ({updateDocs}).</div>
        </AlertDescription>
      </Alert>;
      return <div className="flex flex-col gap-3" data-testid="updates-replaceable">
        <div className="flex flex-col gap-1 text-sm text-foreground">
          <div className="font-medium">No update is offered for a development build</div>
          <div>The latest release is <span translate="no" className="font-medium">{release.tag}</span>. Sifruno cannot tell whether it is newer or older than this build, so it is not called an update.</div>
          <div><span className="font-medium">Next step:</span> Keep this build, or install {release.tag} instead. The panel restarts during the install; websites keep running.</div>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="outline" disabled={!canStart} onClick={onUpdate} data-testid="update-replace"><CircleArrowUp aria-hidden="true" data-icon="inline-start" /><span>Install <span translate="no">{release.tag}</span> instead</span></Button>
          {checkAgain}
        </div>
      </div>;
    case "current":
      return <div className="flex flex-col items-start gap-3" data-testid="updates-current">
        {report.installed.version !== release.tag && <div className="text-sm text-foreground">This server runs {report.installed.version}; the latest published release is {release.tag}.</div>}
        {checkAgain}
      </div>;
    case "none":
      return <Alert variant="info" data-testid="updates-none">
        <Info aria-hidden="true" />
        <AlertTitle>No release of Sifruno has been published yet</AlertTitle>
        <AlertDescription className="flex flex-col gap-3">
          <div>When the first one is published on GitHub, it shows here with Update now.</div>
          <div>{checkAgain}</div>
        </AlertDescription>
      </Alert>;
    case "not-installable":
      return <Alert variant="warning" data-testid="updates-not-installable">
        <TriangleAlert aria-hidden="true" />
        <AlertTitle>The latest release cannot be installed from the panel</AlertTitle>
        <AlertDescription className="flex flex-col gap-3">
          <div>Its tag, <code translate="no">{release.tag}</code>, is not a version number such as v1.2.3, which the panel's update needs.</div>
          <div><span className="font-medium">Next step:</span> Update from the command line on the server ({updateDocs}), or check again once a numbered release is out.</div>
          <div>{checkAgain}</div>
        </AlertDescription>
      </Alert>;
    case "not-checked":
      return <Alert variant="info" data-testid="updates-not-checked">
        <Info aria-hidden="true" />
        <AlertTitle>This panel does not check for releases</AlertTitle>
        <AlertDescription>See {updateDocs} to update from the command line.</AlertDescription>
      </Alert>;
    case "problem":
      return <ProblemAlert problem={release.problem} onRetry={onCheck} retryLabel="Check again" retrying={checking} testId="updates-release-problem" />;
  }
}

// A helper that stays silent: the button that restarts the panel, and with it
// a stopped helper, and the commands that do it on the server. A helper that
// stopped again after the button needs its log read.
function StartHelper({ canStart, tried, busy, refused, onStart }: { canStart: boolean; tried?: Date; busy: boolean; refused?: Problem; onStart: () => void }) {
  return <div className="flex min-w-0 flex-col gap-3 text-sm" data-testid="update-helper-start">
    {tried && <div data-testid="update-helper-tried">It was started again {formatDateTime(tried.toISOString(), "auto")} and still does not answer. The second command below shows why.</div>}
    {canStart && !tried && <>
      <div>The panel restarts with it and does not answer for about a minute. Websites keep running.</div>
      <Button className="self-start pointer-coarse:min-h-11" disabled={busy} aria-busy={busy} onClick={onStart} data-testid="update-helper-start-button">
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <RotateCw aria-hidden="true" data-icon="inline-start" />}Start the Panel helper
      </Button>
    </>}
    {refused && <ProblemAlert problem={refused} testId="update-helper-refused" />}
    <div>{canStart && !tried ? "Or run this on the server" : "Run this on the server"}, signed in as root with SSH or with the console on your hosting company's website. If an update was started there, let it end first.</div>
    <CommandLine command={helperCommands.restart} testId="update-helper-restart" />
    <div>If it still does not answer after a minute, this shows why:</div>
    <CommandLine command={helperCommands.log} testId="update-helper-log" />
  </div>;
}

// An update on its way: the steps this page can see. The server does not
// report the installer's own steps, so the bar counts these.
function UpdateProgress({ tag, startedAt, silentSince, helper, gaveUp, panelChanged, onAskAgain }: { tag: string; startedAt?: string; silentSince?: number; helper?: UpdatesReport; gaveUp: boolean; panelChanged: boolean; onAskAgain: () => void }) {
  const restarting = silentSince !== undefined;
  const steps = [
    { label: `Update started${startedAt ? ` ${formatDateTime(startedAt, "auto")}` : ""}`, done: true },
    { label: `Downloading, checking and installing Sifruno ${tag}`, done: restarting || panelChanged },
    { label: "Restarting the panel", done: panelChanged && !restarting },
    { label: "Finishing", done: false },
  ];
  const done = steps.filter((step) => step.done).length;
  const current = steps.findIndex((step) => !step.done);
  if (gaveUp && helper) return <ProblemAlert problem={helperProblem(helper, new Date(silentSince ?? Date.now()))} onReload={onAskAgain} retryLabel="Ask again" testId="update-silent" />;
  if (gaveUp) return <ProblemAlert problem={{
    what: "The panel has not answered for 10 minutes",
    why: `The update to Sifruno ${tag} restarted the panel, and it has not come back.`,
    next: `On the server, run systemctl status sifruno and read ${updateLogPath}, then press Ask again.`,
    technical: `GET /api/v1/updates: no answer since ${new Date(silentSince ?? Date.now()).toISOString()}`, status: 0,
  }} onReload={onAskAgain} retryLabel="Ask again" testId="update-silent" />;
  return <div className="flex flex-col gap-4 border-t border-border pt-4" data-testid="update-running" data-restarting={String(restarting)}>
    <div className="flex flex-col gap-1">
      <h3 className="flex items-center gap-2"><LoaderCircle className="size-4 shrink-0 text-muted-foreground motion-safe:animate-spin" aria-hidden="true" /><span>Updating to Sifruno <span translate="no">{tag}</span>…</span></h3>
      <div className="text-sm text-muted-foreground">{restarting
        ? "The panel is restarting and does not answer yet. This page keeps asking; websites keep running."
        : "The panel restarts during the update and may not answer for a minute or two. Websites keep running."}</div>
    </div>
    <Progress value={done} max={steps.length} getAriaValueText={() => `${done} of ${steps.length} steps done`} data-testid="update-progress">
      <ProgressLabel>Update progress</ProgressLabel>
      <ProgressValue>{() => `${done} of ${steps.length} steps done`}</ProgressValue>
    </Progress>
    <ol className="flex flex-col gap-2 text-sm">
      {steps.map((step, i) => <li key={step.label} className="flex items-center gap-2" aria-current={i === current ? "step" : undefined}>
        {step.done ? <CircleCheck className="size-4 shrink-0 text-success" aria-hidden="true" />
          : i === current ? <LoaderCircle className="size-4 shrink-0 text-foreground motion-safe:animate-spin" aria-hidden="true" />
          : <span className="size-4 shrink-0 rounded-full border-2 border-muted-foreground/50" aria-hidden="true" />}
        <span className={step.done || i === current ? "text-foreground" : "text-muted-foreground"}>{step.label}</span>
        <span className="sr-only">{step.done ? " (done)" : i === current ? " (now)" : " (next)"}</span>
      </li>)}
    </ol>
  </div>;
}
