import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useLocation } from "@tanstack/react-router";
import { Disclosure } from "@/components/disclosure";
import { SettingRow } from "@/components/setting-row";
import { Settings2, TriangleAlert, Unplug, Upload } from "lucide-react";
import { useSectionLanding } from "@/hooks/use-section-landing";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import type { StatusTone } from "@/components/ui/status-light";
import { Switch } from "@/components/ui/switch";
import { ProblemAlert } from "@/components/problem-alert";
import { formatDateTime, formatNumber, formatRelative } from "@/lib/format";
import { pollWhileUsed } from "@/lib/resource-use";
import {
  automaticHint, automaticUnavailable, automaticWaits, blankSource, cleanSource, connectGit, deployGit, deployLeftOut, deploySummary, disconnectGit, getSiteGit, gitRoute, GitApiError, gitSourceProblems, inTheWay,
  keySteps, needsKey, replacingMeans, sameSource, setGitAutomatic, setGitPreviews, shortCommit,
} from "@/lib/site-git";
import type { GitAutomatic, GitDeployed, GitProblems, GitRun, GitSource, SiteGit as SiteGitState } from "@/lib/site-git";
import { previewsMoving } from "@/lib/git-previews";
import { t } from "@/lib/i18n";
import type { Website } from "@/lib/websites-api";
import { serverWordsForCustomer } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { Outcome } from "../WebsitesPage";
import { BusyButton } from "./busy-button";
import { CopyFact } from "./CopyFact";
import { GitPreviews } from "./GitPreviews";
import { usePlanToolsOff } from "./plan-tools";
import type { Problem } from "./state";
import { useAnnouncer, useChange, useHostName, useRead } from "./state";

// Deploy from Git, a section of a website's Files page: connect one branch
// of a repository, show the key a private one needs, deploy on a press or
// have the panel do it for each new commit, and ask before files that did not
// come from Git are replaced. The words and the requests are in
// lib/site-git.ts; this file is the layout.

// The section's address on the page (#git).
export const gitAnchor = "git";
type Change = "connect" | "deploy" | "automatic" | "previews" | "disconnect";
// How often the page reads again while automatic deploys or previews are on,
// and while a preview is being made or removed.
const readAgainMs = 30_000;
const readSoonMs = 10_000;

// onDeployed is called when a deploy changed files, for the list above.
export function SiteGit({ site, onDeployed }: { site: Website; onDeployed: () => void }) {
  const ids = useId();
  const { viewer } = useShell();
  const hostName = useHostName();
  const read = useRead<SiteGitState>(undefined, (signal) => getSiteGit(site.account_id, { signal }), "The Git settings could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<Change>(announcer);
  const [dialog, setDialog] = useState<"settings" | "disconnect">();
  // What the last deploy of this visit did; its question when files are in
  // the way, or what it left out.
  const [run, setRun] = useState<GitRun>();
  const sectionRef = useRef<HTMLElement>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const openRef = useRef<HTMLButtonElement>(null);
  const deployRef = useRef<HTMLButtonElement>(null);
  const questionRef = useRef<HTMLDivElement>(null);
  useSectionLanding(gitAnchor, sectionRef, headingRef);
  const git = read.data;
  // What is connected folds under the row. It starts open while there is
  // something to do there: no deploy yet (the key), or automatic deploys
  // that wait or fail.
  const hash = useLocation({ select: (location) => location.hash });
  const [shown, setShown] = useState<boolean | undefined>(hash === gitAnchor ? true : undefined);
  useEffect(() => { if (hash === gitAnchor) setShown(true); }, [hash]);
  const more = Boolean(git?.connected) && (shown ?? Boolean(!git?.last || git.automatic.waiting || git.automatic.problem || git.previews.problem));
  const stopped = run && !run.placed ? run : undefined;
  const canFiles = !usePlanToolsOff().includes("files");
  const leftOut = run?.placed ? deployLeftOut(run, canFiles) : undefined;
  // The question takes focus when it appears: it is what the deploy ended in.
  // Once it is answered with a deploy, focus goes back to the button above.
  const asked = useRef(false);
  useEffect(() => {
    if (stopped) questionRef.current?.focus();
    else if (asked.current && run) deployRef.current?.focus();
    asked.current = Boolean(stopped);
  }, [stopped, run]);

  // While automatic deploys are on, the page follows them as long as someone
  // is at it; the list above is read again when one put files in place.
  const automatic = Boolean(git?.automatic.on);
  const moving = git ? previewsMoving(git.previews) : false;
  const follow = automatic || moving || Boolean(git?.previews.on);
  const retry = read.retry;
  useEffect(() => {
    if (!follow || change.busy) return;
    return pollWhileUsed(retry, { every: moving ? readSoonMs : readAgainMs, target: window, visible: () => document.visibilityState === "visible" });
  }, [follow, moving, change.busy, retry]);
  const deployed = git?.last?.deployed;
  const lastDeployed = useRef<string>(undefined);
  const told = useRef(onDeployed);
  told.current = onDeployed;
  const loaded = Boolean(git);
  useEffect(() => {
    if (!loaded) return;
    if (automatic && lastDeployed.current !== undefined && deployed !== undefined && deployed !== lastDeployed.current) told.current();
    lastDeployed.current = deployed ?? "";
  }, [loaded, automatic, deployed]);

  const may = (action: Change) => site.state === "active" && viewer.can(gitRoute(action));
  const status: { tone: StatusTone; label: string } | undefined = !git ? undefined
    : !git.connected ? { tone: "neutral", label: "Off: no repository yet" }
    : !git.last ? { tone: "neutral", label: "Connected: nothing deployed yet" }
    : { tone: "success", label: `Deployed ${formatRelative(git.last.deployed)}` };

  // No one can say how a change without an answer ended, and a refused one
  // may mean that this page is behind: show what the server has now.
  const reading = async <T,>(work: Promise<T>): Promise<T> => {
    try { return await work; } catch (error) {
      if (error instanceof GitApiError && (error.status === 409 || error.status === 0 || error.status >= 500)) read.retry();
      throw error;
    }
  };
  const connect = async (source: GitSource) => {
    const ok = await change.run("connect", "The Git settings were not saved.", () => reading(connectGit(site.account_id, source)), (next) => {
      read.replace(next); setRun(undefined); setShown(true);
      return needsKey(next.source) ? "Saved. For a private repository, add this website's key to it first. Then deploy." : "Saved. Deploy to put the files on the website.";
    });
    if (ok) setDialog(undefined);
  };
  // replace answers the question of a deploy that stopped. The server asks
  // again when other files are in the way by then.
  const deploy = async (replace: string) => {
    if (!replace) setRun(undefined);
    // The first deploy does not fold away what was open.
    setShown(more);
    await change.run("deploy", "The deploy did not finish.", () => reading(deployGit(site.account_id, replace)), (done: GitDeployed) => {
      read.replace(done.git); setRun(done.run);
      if (!done.run.placed) return "";
      // The list above is read again here, and not a second time for the new
      // time of the last deploy.
      lastDeployed.current = done.git.last?.deployed;
      onDeployed();
      return deploySummary(done);
    });
  };
  const setAutomatic = (on: boolean) => void change.run("automatic", "Automatic deploys were not changed.", () => reading(setGitAutomatic(site.account_id, on)), (next) => {
    read.replace(next);
    return on ? "Automatic deploys are on." : "Automatic deploys are off. Deploy with the button from now on.";
  });
  const setPreviews = (on: boolean) => void change.run("previews", t("Previews were not changed."), () => reading(setGitPreviews(site.account_id, on)), (next) => {
    read.replace(next);
    return on ? t("Previews are on. The first ones are here in a few minutes.") : t("Previews are off. The ones there were are being removed.");
  });
  const keepFiles = () => { setRun(undefined); change.reset(); deployRef.current?.focus(); };
  const disconnect = async () => {
    const ok = await change.run("disconnect", "Git was not disconnected.", () => reading(disconnectGit(site.account_id)), (next) => {
      read.replace(next); setRun(undefined);
      return "Git is disconnected. The website's files stay as they are.";
    });
    if (ok) setDialog(undefined);
  };
  const open = (which: "settings" | "disconnect") => { change.reset(); setRun(undefined); setDialog(which); };

  return <section ref={sectionRef} id={gitAnchor} className="@container flex min-w-0 scroll-mt-20 flex-col gap-3 pb-4 empty:hidden" aria-labelledby={`${ids}-heading`} data-testid="site-git" data-busy={change.busy ?? ""}>
    <SettingRow level={2} className="pb-0"
      title={<span ref={headingRef} id={`${ids}-heading`} tabIndex={-1} className="scroll-mt-24 outline-none">Deploy from Git</span>}
      state={status
        ? <div data-testid={git?.connected ? undefined : "git-empty"}>
          <span data-testid="git-status" data-tone={status.tone}><StatusLight tone={status.tone} label={status.label} /></span>
          {!git?.connected && !may("connect") && <p>This website does not take its files from Git.</p>}
        </div>
        : read.loading ? <span aria-busy="true"><span className="sr-only">Loading the Git settings</span><Skeleton className="h-4 w-40" /></span> : undefined}>
      {git && !git.connected && may("connect") && <Button ref={openRef} variant="outline" size="sm" onClick={() => open("settings")} data-testid="git-open-connect">Connect a repository</Button>}
      {git?.connected && <>
        {may("deploy") && <BusyButton ref={deployRef} variant="outline" size="sm" busy={change.busy === "deploy"} busyLabel="Deploying…" disabled={Boolean(stopped)} onClick={() => void deploy("")} data-testid="git-deploy"><Upload data-icon="inline-start" aria-hidden="true" />Deploy now</BusyButton>}
        <Button variant="ghost" size="sm" aria-expanded={more} aria-controls={more ? `${ids}-more` : undefined} onClick={() => setShown(!more)} data-testid="git-toggle">{more ? "Close" : "Details"}<span className="sr-only"> of Git deploys</span></Button>
      </>}
    </SettingRow>
    {read.problem && <ProblemAlert problem={read.problem} onRetry={read.retry} testId="git-problem" />}

    {git?.connected && more && <div id={`${ids}-more`} className="flex min-w-0 flex-col gap-3">
      <dl className="flex flex-col gap-1">
        <Fact label="Repository" value={git.source.url} testId="git-url" />
        <Fact label="Branch" value={git.source.branch} testId="git-branch" />
        {git.source.folder && <Fact label="Folder of the repository" value={git.source.folder} testId="git-folder" />}
        <Fact label="Website folder" value={git.source.into} testId="git-into" />
      </dl>
      {needsKey(git.source) && <PublicKey git={git} />}
      <LastDeploy git={git} />
      {git.automatic.available
        ? <Automatic auto={git.automatic} suspended={site.state === "suspended"} saving={change.busy === "automatic"} disabled={!may("automatic")} locked={Boolean(change.busy)} problem={change.failed("automatic")} onChange={setAutomatic} />
        : <p className="text-sm text-muted-foreground" data-testid="git-automatic-unavailable">{automaticUnavailable(viewer.restricted, hostName)}</p>}
      <GitPreviews previews={git.previews} suspended={site.state === "suspended"} saving={change.busy === "previews"} may={may("previews")} locked={Boolean(change.busy)} problem={change.failed("previews")} onChange={setPreviews} />
      <div className="flex flex-wrap gap-2">
        {may("connect") && <Button ref={openRef} variant="outline" size="sm" disabled={Boolean(change.busy)} onClick={() => open("settings")} data-testid="git-settings"><Settings2 data-icon="inline-start" aria-hidden="true" />Change settings</Button>}
        {may("disconnect") && <Button variant="ghost" size="sm" disabled={Boolean(change.busy)} onClick={() => open("disconnect")} data-testid="git-open-disconnect"><Unplug data-icon="inline-start" aria-hidden="true" />Disconnect Git</Button>}
      </div>
    </div>}

    <div role="status" className="text-sm text-muted-foreground empty:hidden" data-testid="git-busy">{change.busy === "deploy" ? "Fetching the branch and putting its files in place. A large repository takes some minutes. The deploy goes on when you leave this page." : ""}</div>
    {stopped && git && <Alert ref={questionRef} variant="warning" tabIndex={-1} className="outline-none" data-testid="git-in-the-way">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>Files are in the way, so nothing was changed</AlertTitle>
      <AlertDescription className="flex flex-col gap-3">
        {inTheWay(stopped).map((group) => <div key={group.text} className="flex flex-col gap-1">
          <p>{group.text}</p>
          <ul className="flex list-disc flex-col gap-1 ps-5">
            {group.names.map((name) => <li key={name}><code className="font-mono text-xs wrap-anywhere" dir="ltr" translate="no">{name}</code></li>)}
            {group.more > 0 && <li>and {formatNumber(group.more)} more</li>}
          </ul>
        </div>)}
        <p>{replacingMeans(stopped)}</p>
        <div className="flex flex-wrap gap-2">
          <BusyButton variant="destructive" size="sm" busy={change.busy === "deploy"} busyLabel="Deploying…" onClick={() => void deploy(stopped.question)} data-testid="git-replace">Replace them and deploy</BusyButton>
          <Button variant="outline" size="sm" disabled={change.busy === "deploy"} onClick={keepFiles} data-testid="git-keep">Keep them</Button>
        </div>
      </AlertDescription>
    </Alert>}
    <Outcome text={dialog ? "" : change.notice} testId="git-outcome" />
    {leftOut && <Alert variant="warning" data-testid="git-left-out"><TriangleAlert aria-hidden="true" /><AlertTitle>Not everything came along</AlertTitle><AlertDescription>{leftOut}</AlertDescription></Alert>}
    {change.failed("deploy") && <ProblemAlert problem={change.failed("deploy")!} testId="git-deploy-problem">
      <Button variant="outline" size="sm" onClick={() => { change.reset(); deployRef.current?.focus(); }}>Dismiss</Button>
    </ProblemAlert>}
    {git && <SettingsDialog open={dialog === "settings"} onOpenChange={(next) => setDialog(next ? "settings" : undefined)} git={git} busy={change.busy === "connect"} problem={change.failed("connect")}
      finalFocus={() => openRef.current ?? headingRef.current ?? true} onSave={(source) => void connect(source)} />}
    <Dialog open={dialog === "disconnect"} onOpenChange={(next) => { if (!next && change.busy !== "disconnect") setDialog(undefined); }}>
      <DialogContent className="sm:max-w-md" finalFocus={() => headingRef.current ?? true} data-testid="git-disconnect-dialog">
        <DialogHeader>
          <DialogTitle>Disconnect Git?</DialogTitle>
          <DialogDescription>The website's files stay as they are. Its settings, its last deploy and its key are deleted, and its previews of pull requests are removed. Connecting again makes a new key, so the old one can be removed from your Git host.</DialogDescription>
        </DialogHeader>
        {change.failed("disconnect") && <ProblemAlert problem={change.failed("disconnect")!} testId="git-disconnect-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={change.busy === "disconnect"}>Cancel</DialogClose>
          <BusyButton variant="destructive" busy={change.busy === "disconnect"} busyLabel="Disconnecting…" onClick={() => void disconnect()} data-testid="git-disconnect">Disconnect Git</BusyButton>
        </DialogFooter>
      </DialogContent>
    </Dialog>
    <div aria-live="polite" className="sr-only" data-testid="git-announcer">{announcement}</div>
  </section>;
}

function Fact({ label, value, testId }: { label: string; value: string; testId: string }) {
  return <div className="flex min-w-0 flex-col sm:flex-row sm:items-baseline sm:gap-4">
    <dt className="text-sm text-muted-foreground sm:w-32 sm:shrink-0">{label}</dt>
    <dd className="min-w-0"><code className="font-mono text-sm wrap-anywhere text-foreground" translate="no" dir="ltr" data-testid={testId}>{value}</code></dd>
  </div>;
}

// The key that opens a private repository, and where it goes. Until the
// first deploy the steps are open; later they fold away.
function PublicKey({ git }: { git: SiteGitState }) {
  return <div className="flex min-w-0 flex-col gap-1" data-testid="git-key-section">
    <dl><CopyFact label="This website's key" value={git.public_key} testId="git-key" /></dl>
    <Disclosure label="Where to add this key" open={!git.last} testId="git-key-steps">
      <p>{keySteps(git.source)}</p>
      <p>It only lets this website read that repository. The secret half stays on the server.</p>
      {git.host_key && <p>The Git server's own key: <code className="font-mono text-xs wrap-anywhere" dir="ltr" translate="no" data-testid="git-host-key">{git.host_key}</code>. A deploy stops when the server shows another one.</p>}
    </Disclosure>
  </div>;
}

function LastDeploy({ git }: { git: SiteGitState }) {
  const last = git.last;
  if (!last) return null;
  return <div className="flex min-w-0 flex-col gap-1 border-t border-border pt-3 text-sm" data-testid="git-last">
    <span className="text-xs text-muted-foreground">Last deploy</span>
    <p className="min-w-0 wrap-anywhere text-foreground">
      <code className="font-mono text-xs" dir="ltr" translate="no" title={last.commit}>{shortCommit(last.commit)}</code>
      {last.subject && <> <bdi translate="no" data-testid="git-last-subject">{last.subject}</bdi></>}
    </p>
    <p className="text-muted-foreground">
      {last.author && <>By <bdi translate="no">{last.author}</bdi>. </>}Deployed {formatDateTime(last.deployed)}. {formatNumber(last.files)} {last.files === 1 ? "file" : "files"} from Git.
    </p>
    {!sameSource(last.source, git.source) && <p className="text-foreground" data-testid="git-changed-since">The settings were changed after this deploy. Deploy now to use them.</p>}
  </div>;
}

// The switch for automatic deploys, when the panel last looked, and what
// stops it: files in the way, or a failure it tries again after. locked is
// for the time of a change: the switch keeps the keyboard's focus then.
function Automatic({ auto, suspended, saving, disabled, locked, problem, onChange }: { auto: GitAutomatic; suspended: boolean; saving: boolean; disabled: boolean; locked: boolean; problem?: Problem; onChange: (on: boolean) => void }) {
  const ids = useId();
  const { viewer } = useShell();
  const hostName = useHostName();
  const why = auto.problem && (viewer.restricted ? serverWordsForCustomer(auto.problem.detail, hostName) : auto.problem.detail);
  return <div className="flex min-w-0 flex-col gap-3 border-t border-border pt-3" data-testid="git-automatic" data-on={String(auto.on)}>
    <Field orientation="horizontal" data-disabled={disabled ? true : undefined} className="gap-3">
      <FieldContent>
        <FieldLabel htmlFor={`${ids}-switch`}>Deploy new commits automatically</FieldLabel>
        <FieldDescription id={`${ids}-hint`} data-testid="git-automatic-hint">{automaticHint(auto, suspended)}</FieldDescription>
      </FieldContent>
      <Switch id={`${ids}-switch`} checked={saving ? !auto.on : auto.on} disabled={disabled} readOnly={locked} aria-busy={saving} aria-describedby={`${ids}-hint`} onCheckedChange={(on) => { if (!locked) onChange(on); }} data-testid="git-automatic-switch" />
    </Field>
    {auto.waiting && <Alert variant="warning" data-testid="git-automatic-waiting">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>A new commit waits for you</AlertTitle>
      <AlertDescription>{automaticWaits(auto.waiting)}</AlertDescription>
    </Alert>}
    {auto.problem && <ProblemAlert problem={{ what: `Automatic deploys have failed since ${formatDateTime(auto.problem.since)}`, why: `${why} The panel goes on trying by itself, at least once an hour.`, next: "", technical: auto.problem.technical, status: 0 }} testId="git-automatic-problem" />}
    {problem && <ProblemAlert problem={problem} testId="git-automatic-change-problem" />}
  </div>;
}

const fields: { name: keyof GitSource; label: string; hint: string; placeholder: string }[] = [
  { name: "url", label: "Repository address", hint: "https://… for a repository that anyone can read. git@… for a private one: this page then shows a key to add to it.", placeholder: "git@github.com:owner/repository.git" },
  { name: "branch", label: "Branch", hint: "The website gets the newest commit of this branch.", placeholder: "main" },
  { name: "into", label: "Website folder", hint: "Where the files go. Visitors see what is in public_html.", placeholder: "public_html" },
  { name: "folder", label: "Folder of the repository (optional)", hint: "Only when the website is in a folder of the repository, such as public. Leave it empty for the whole repository.", placeholder: "" },
];

function SettingsDialog({ open, onOpenChange, git, busy, problem, finalFocus, onSave }: { open: boolean; onOpenChange: (open: boolean) => void; git: SiteGitState; busy: boolean; problem?: Problem; finalFocus: () => HTMLElement | boolean; onSave: (source: GitSource) => void }) {
  const ids = useId();
  const [draft, setDraft] = useState<GitSource>(blankSource);
  // Problems show from the first press of the button on, not before: one
  // that appeared as the pointer went to it would move the button away.
  const [pressed, setPressed] = useState(false);
  const inputs = useRef<Partial<Record<keyof GitSource, HTMLInputElement | null>>>({});
  const first = useRef<HTMLInputElement>(null);
  // Each opening starts from what is saved. Read once: an answer that
  // arrives while the form is open does not take what is being typed.
  const saved = useRef(git);
  saved.current = git;
  useEffect(() => { if (open) { setDraft(saved.current.connected ? saved.current.source : blankSource); setPressed(false); } }, [open]);
  const source = cleanSource(draft);
  const problems: GitProblems = gitSourceProblems(source);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setPressed(true);
    const wrong = fields.find((f) => problems[f.name]);
    if (wrong) { inputs.current[wrong.name]?.focus(); return; }
    onSave(source);
  };
  return <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
    <DialogContent className="sm:max-w-lg" initialFocus={first} finalFocus={finalFocus} data-testid="git-settings-dialog">
      <form className="contents" onSubmit={submit} noValidate data-testid="git-settings-form">
        <DialogHeader>
          <DialogTitle>{git.connected ? "Change Git settings" : "Connect a repository"}</DialogTitle>
          <DialogDescription>Saving changes no file of the website. The files come with a deploy.</DialogDescription>
        </DialogHeader>
        {fields.map((f) => {
          const error = pressed ? problems[f.name] : undefined;
          return <Field key={f.name} data-invalid={error ? true : undefined}>
            <FieldLabel htmlFor={`${ids}-${f.name}`}>{f.label}</FieldLabel>
            <Input ref={(el) => { inputs.current[f.name] = el; if (f.name === "url") first.current = el; }} id={`${ids}-${f.name}`} name={`git-${f.name}`} value={draft[f.name]} disabled={busy} dir="ltr" translate="no"
              autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} placeholder={f.placeholder} required={f.name !== "folder"}
              aria-invalid={error ? true : undefined} aria-describedby={`${ids}-${f.name}-hint${error ? ` ${ids}-${f.name}-error` : ""}`} data-testid={`git-input-${f.name}`}
              onChange={(event) => { const value = event.currentTarget.value; setDraft((d) => ({ ...d, [f.name]: value })); }} />
            <FieldDescription id={`${ids}-${f.name}-hint`}>{f.hint}</FieldDescription>
            {error && <FieldError id={`${ids}-${f.name}-error`} data-testid={`git-error-${f.name}`}><span className="sr-only">Error: </span>{error}</FieldError>}
          </Field>;
        })}
        {problem && <ProblemAlert problem={problem} testId="git-settings-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy}>Cancel</DialogClose>
          <BusyButton type="submit" busy={busy} busyLabel="Saving…" data-testid="git-save">{git.connected ? "Save settings" : "Connect"}</BusyButton>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}
