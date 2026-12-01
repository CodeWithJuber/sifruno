import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent, ReactNode, Ref } from "react";
import { CircleCheck, Clock, Plus, RefreshCw, Trash2 } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { bytesLabel, commandProblem, cronPresets, diskUse, getCron, getLog, getUsage, maxJobs, monthLabel, normalizeSchedule, saveCron, scheduleLabel, scheduleProblem, serverClock, serverZone, SiteToolsApiError } from "@/lib/site-tools-api";
import type { CronJob, LogKind, WebsiteCron, WebsiteLog } from "@/lib/site-tools-api";
import type { Website, WebsiteUsage } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
// The disk gauge's look (site-meter) lives with the wizard's progress styles.
import "./new-website.css";

// A website's Usage (on its Overview), Scheduled jobs and Logs (in its
// Settings, or tabs of their own in Advanced view). Each section reads on
// its own, so one that fails leaves the others usable. Errors use the
// shared ProblemAlert; controls size themselves.

const panel = "rounded-lg border border-border bg-card";

function problemFrom(error: unknown, what: string): Problem {
  if (error instanceof SiteToolsApiError) return { what: error.message, why: error.why, next: error.next, technical: error.technical, status: error.status };
  return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0 };
}

// One read, again on the shell's refresh and on Try again.
function useSectionRead<T>(load: (signal: AbortSignal) => Promise<T>, what: string, enabled = true) {
  const { revision } = useShell();
  const [data, setData] = useState<T>();
  const [problem, setProblem] = useState<Problem>();
  const [loading, setLoading] = useState(enabled);
  const [attempt, setAttempt] = useState(0);
  const loader = useRef(load);
  loader.current = load;
  useEffect(() => {
    if (!enabled) return;
    let live = true;
    const controller = new AbortController();
    setLoading(true);
    loader.current(controller.signal).then(
      (value) => { if (live) { setData(value); setProblem(undefined); setLoading(false); } },
      (error) => { if (live) { setProblem(problemFrom(error, what)); setLoading(false); } },
    );
    return () => { live = false; controller.abort(); };
  }, [revision, attempt, what, enabled]);
  return { data, problem, loading, retry: () => setAttempt((value) => value + 1), replace: (value: T) => { setData(value); setProblem(undefined); } };
}

function SectionHeading({ id, title, headingRef, children }: { id: string; title: string; headingRef?: Ref<HTMLHeadingElement>; children?: ReactNode }) {
  return <div className="flex flex-wrap items-center justify-between gap-2">
    <h2 ref={headingRef} id={id} tabIndex={-1} className="outline-none">{title}</h2>
    {children}
  </div>;
}

// ---- Usage --------------------------------------------------------------------

// Disk against the quota as a gauge, with the same words beside it.
export function DiskMeter({ usage, labelledBy }: { usage: WebsiteUsage; labelledBy?: string }) {
  const disk = diskUse(usage);
  if (disk.percent === undefined) return <span>{disk.used} <span className="text-muted-foreground">(no quota set)</span></span>;
  return <span className="inline-flex flex-wrap items-center gap-x-3 gap-y-1">
    <meter className="site-meter" min={0} max={usage.disk_limit_bytes} low={usage.disk_limit_bytes * 0.8} high={usage.disk_limit_bytes * 0.9} optimum={0} value={usage.disk_used_bytes} aria-labelledby={labelledBy} />
    <span>{disk.used} of {disk.limit} <span className="text-muted-foreground">({disk.percent}%)</span>{disk.full && <span className="text-destructive"> Full: new files cannot be written.</span>}</span>
  </span>;
}

export function trafficText(usage: WebsiteUsage): string {
  return `${bytesLabel(usage.traffic_bytes)} in ${monthLabel(usage.traffic_month)}${usage.traffic_complete ? "" : " so far (older log lines are still being counted)"}`;
}

// onRead tells the Overview's health checklist what this section read, so
// the usage is read once.
export function SiteUsageSection({ site, onRead }: { site: Website; onRead?: (usage: WebsiteUsage | undefined, failed: boolean) => void }) {
  const ids = useId();
  const { data, problem, loading, retry } = useSectionRead((signal) => getUsage(site.account_id, { signal }), "The usage could not be loaded.");
  useEffect(() => { onRead?.(data, Boolean(problem)); }, [data, problem, onRead]);
  return <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby={`${ids}-heading`} data-testid="site-usage">
    <SectionHeading id={`${ids}-heading`} title="Usage">
      <Button variant="ghost" size="sm" onClick={retry} disabled={loading} data-testid="usage-refresh"><RefreshCw data-icon="inline-start" aria-hidden="true" />Refresh<span className="sr-only"> usage</span></Button>
    </SectionHeading>
    {problem && <ProblemAlert problem={problem} onRetry={retry} testId="usage-problem" />}
    {!data && loading && <div aria-busy="true"><span className="sr-only">Loading usage</span><Skeleton className="h-12 w-full" /></div>}
    {data && <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-3 text-sm">
      <dt className="text-muted-foreground" id={`${ids}-disk`}>Disk</dt>
      <dd className="text-foreground" data-testid="usage-disk"><DiskMeter usage={data} labelledBy={`${ids}-disk`} /></dd>
      <dt className="text-muted-foreground">Traffic</dt>
      <dd className="flex flex-col gap-1 text-foreground" data-testid="usage-traffic">
        <span>{trafficText(data)}</span>
        <span className="text-xs text-muted-foreground">What the site sent to visitors, counted from its access log. Headers are not counted.</span>
      </dd>
    </dl>}
  </section>;
}

// ---- Scheduled jobs -----------------------------------------------------------

const customPreset = "custom";

type FieldName = "schedule" | "command";

export function SiteCronSection({ site, onRevision }: { site: Website; onRevision: (revision: number) => void }) {
  const ids = useId();
  const { data, problem, loading, retry, replace } = useSectionRead((signal) => getCron(site.account_id, { signal }), "The scheduled jobs could not be loaded.");
  const [preset, setPreset] = useState(cronPresets[0].id);
  const [schedule, setSchedule] = useState(cronPresets[0].schedule);
  const [command, setCommand] = useState("");
  // Field errors show once a field was changed and left, or after a submit.
  const [shown, setShown] = useState<Record<FieldName, boolean>>({ schedule: false, command: false });
  const [busy, setBusy] = useState<string>();
  const [failure, setFailure] = useState<Problem>();
  const [outcome, setOutcome] = useState("");
  const [announcement, setAnnouncement] = useState("");
  const edited = useRef<Record<FieldName, boolean>>({ schedule: false, command: false });
  const scheduleRef = useRef<HTMLInputElement>(null);
  const commandRef = useRef<HTMLInputElement>(null);
  const mounted = useRef(true);
  const announceTimer = useRef<number | undefined>(undefined);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; window.clearTimeout(announceTimer.current); }; }, []);
  const announce = useCallback((text: string, delayMs = 0) => {
    window.clearTimeout(announceTimer.current);
    setAnnouncement("");
    announceTimer.current = window.setTimeout(() => setAnnouncement(text), delayMs);
  }, []);

  const problems: Record<FieldName, string | undefined> = { schedule: scheduleProblem(schedule), command: commandProblem(command) };
  const revision = Math.max(site.revision, data?.revision ?? 0);
  const full = (data?.jobs.length ?? 0) >= maxJobs;

  const leave = (name: FieldName) => {
    if (!edited.current[name] || shown[name]) return;
    setShown((value) => ({ ...value, [name]: true }));
    const problem = problems[name];
    // A moment later, so it does not talk over the next field.
    if (problem) announce(`${name === "schedule" ? "Schedule" : "Command"}: ${problem}`, 500);
  };

  // Says whether the jobs were saved.
  async function save(jobs: CronJob[], done: string, action: string): Promise<boolean> {
    if (busy || !data) return false;
    setBusy(action); setFailure(undefined); setOutcome(""); announce("");
    try {
      const next = await saveCron(site.account_id, revision, jobs);
      if (!mounted.current) return false;
      replace(next);
      onRevision(next.revision);
      setOutcome(done); announce(done);
      if (action === "add") {
        setCommand(""); edited.current = { schedule: false, command: false }; setShown({ schedule: false, command: false });
      }
      return true;
    } catch (error) {
      if (mounted.current) setFailure(problemFrom(error, "The scheduled jobs were not saved."));
      return false;
    } finally {
      if (mounted.current) setBusy(undefined);
    }
  }

  const add = (event: FormEvent) => {
    event.preventDefault();
    if (!data) return;
    setShown({ schedule: true, command: true });
    if (problems.schedule || problems.command) {
      // Focus reads the first field's error.
      (problems.schedule ? scheduleRef : commandRef).current?.focus();
      return;
    }
    const job = { schedule: normalizeSchedule(schedule), command };
    void save([...data.jobs.map((j) => ({ schedule: j.schedule, command: j.command })), job], `Job added. It runs ${scheduleLabel(job.schedule)?.toLowerCase() ?? `on the schedule ${job.schedule}`}.`, "add");
  };
  // A remove asks first, in a dialog that names the job. Once it is gone,
  // focus goes to the section's heading rather than a button that is gone.
  const [removing, setRemoving] = useState<number>();
  const headingRef = useRef<HTMLHeadingElement | null>(null);
  const afterRemove = useRef<HTMLElement | null>(null);
  const remove = async (index: number) => {
    if (!data) return;
    afterRemove.current = null;
    const jobs = data.jobs.filter((_, i) => i !== index).map((j) => ({ schedule: j.schedule, command: j.command }));
    if (await save(jobs, `Job ${index + 1} removed.`, `remove-${index}`)) {
      afterRemove.current = headingRef.current;
      setRemoving(undefined);
    }
  };
  const removingJob = removing === undefined ? undefined : data?.jobs[removing];

  const fieldProps = (name: FieldName) => {
    const invalid = shown[name] && Boolean(problems[name]);
    return {
      "aria-invalid": invalid,
      "aria-describedby": [`${ids}-${name}-hint`, invalid ? `${ids}-${name}-error` : ""].filter(Boolean).join(" "),
      onBlur: () => leave(name),
    };
  };
  // Not an alert: the section's live region reads an error once, after the
  // person has left the field.
  const fieldError = (name: FieldName) => shown[name] && problems[name]
    ? <FieldError role={undefined} id={`${ids}-${name}-error`} data-testid={`cron-${name}-error`}><span className="sr-only">Error: </span>{problems[name]}</FieldError>
    : null;

  const zone = data ? serverZone(data.server_time) : "";
  return <section className={`${panel} @container flex flex-col gap-4 p-4 md:p-6`} aria-labelledby={`${ids}-heading`} data-testid="site-cron" data-busy={busy ?? ""}>
    <SectionHeading id={`${ids}-heading`} title="Scheduled jobs" headingRef={headingRef} />
    <div className="text-sm text-muted-foreground">
      Commands that run on a schedule as the site's own user, <code>{site.username}</code>, in its home folder, within its resource limits. Root never runs them. Their output is not kept: to keep it, add <code>&gt;&gt; ~/cron.log 2&gt;&amp;1</code> to the command.
    </div>
    {site.state === "suspended" && <div className="flex items-center gap-2 text-sm text-foreground" data-testid="cron-suspended"><Clock className="size-4 text-muted-foreground" aria-hidden="true" />The site is suspended, so its jobs do not run until it is resumed.</div>}
    {problem && <ProblemAlert problem={problem} onRetry={retry} testId="cron-problem" />}
    {!data && loading && <div aria-busy="true"><span className="sr-only">Loading scheduled jobs</span><Skeleton className="h-16 w-full" /></div>}
    {data && <>
      {data.jobs.length === 0
        ? <Empty className="border border-border py-6" data-testid="cron-empty">
          <EmptyHeader>
            <EmptyTitle>No scheduled jobs yet</EmptyTitle>
            <EmptyDescription>Add one below to run a command on a schedule, such as WordPress's own cron every 15 minutes.</EmptyDescription>
          </EmptyHeader>
        </Empty>
        : <CronTable cron={data} headingId={`${ids}-heading`} busy={busy} onRemove={(index) => { setFailure(undefined); setRemoving(index); }} />}
      {data.jobs.length > 0 && <div className="text-xs text-muted-foreground">Times are on the server's clock ({zone}), which is the clock cron uses.</div>}
      {outcome && <div className="flex items-start gap-2 text-sm text-foreground" data-testid="cron-outcome"><CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />{outcome}</div>}
      {failure && removing === undefined && <ProblemAlert problem={failure} onRetry={() => { setFailure(undefined); retry(); }} testId="cron-save-problem" />}
      <form className="flex flex-col gap-4 border-t border-border pt-4" onSubmit={add} noValidate aria-labelledby={`${ids}-add`} data-testid="cron-add-form">
        <h3 id={`${ids}-add`}>Add a job</h3>
        {full
          ? <div className="text-sm text-muted-foreground" data-testid="cron-full">This site has {maxJobs} jobs, the most it can have. Remove one to add another.</div>
          : <>
            <div className="flex flex-col gap-2">
              <FieldLabel htmlFor={`${ids}-preset`}>When</FieldLabel>
              <NativeSelect id={`${ids}-preset`} className="w-full max-w-sm" value={preset} disabled={Boolean(busy)} data-testid="cron-preset"
                onChange={(event) => {
                  setPreset(event.target.value);
                  const chosen = cronPresets.find((p) => p.id === event.target.value);
                  if (chosen) { setSchedule(chosen.schedule); setShown((value) => ({ ...value, schedule: false })); }
                  else scheduleRef.current?.focus();
                }}>
                {cronPresets.map((p) => <NativeSelectOption key={p.id} value={p.id}>{p.label}</NativeSelectOption>)}
                <NativeSelectOption value={customPreset}>Custom schedule</NativeSelectOption>
              </NativeSelect>
            </div>
            <div className="flex flex-col gap-2">
              <FieldLabel htmlFor={`${ids}-schedule`}>Schedule</FieldLabel>
              <FieldDescription id={`${ids}-schedule-hint`}>Five fields: minute, hour, day of month, month, day of week (0 or 7 is Sunday). For example <code>30 2 * * 1-5</code> is 02:30 on weekdays.</FieldDescription>
              <Input ref={scheduleRef} id={`${ids}-schedule`} className="max-w-sm font-mono" dir="ltr" autoComplete="off" spellCheck={false} maxLength={100} value={schedule} disabled={Boolean(busy)} data-testid="cron-schedule"
                onChange={(event) => { edited.current.schedule = true; setSchedule(event.target.value); setPreset(cronPresets.find((p) => p.schedule === normalizeSchedule(event.target.value))?.id ?? customPreset); }}
                {...fieldProps("schedule")} />
              {fieldError("schedule")}
            </div>
            <div className="flex flex-col gap-2">
              <FieldLabel htmlFor={`${ids}-command`}>Command</FieldLabel>
              <FieldDescription id={`${ids}-command-hint`}>One line, run with /bin/sh. Without %, which cron turns into a new line: put such a command in a script and run the script.</FieldDescription>
              <Input ref={commandRef} id={`${ids}-command`} className="font-mono" dir="ltr" autoComplete="off" spellCheck={false} value={command} disabled={Boolean(busy)} placeholder="php ~/public_html/wp-cron.php" data-testid="cron-command"
                onChange={(event) => { edited.current.command = true; setCommand(event.target.value); }}
                {...fieldProps("command")} />
              {fieldError("command")}
            </div>
            <Button type="submit" className="w-fit" disabled={Boolean(busy)} data-testid="cron-add">
              <Plus data-icon="inline-start" aria-hidden="true" />{busy === "add" ? "Adding…" : "Add job"}
            </Button>
          </>}
      </form>
    </>}
    {/* The safe action comes first, so it has focus when the dialog opens. */}
    <Dialog open={removing !== undefined} onOpenChange={(open) => { if (!open && !busy) setRemoving(undefined); }}>
      <DialogContent className="sm:max-w-md" showCloseButton={false} finalFocus={() => afterRemove.current ?? true} data-testid="cron-remove-dialog">
        <DialogHeader>
          <DialogTitle>Remove job {removing === undefined ? "" : removing + 1}?</DialogTitle>
          <DialogDescription>
            It stops running. <code dir="ltr" className="wrap-anywhere text-foreground">{removingJob?.schedule} {removingJob?.command}</code> You can add it again.
          </DialogDescription>
        </DialogHeader>
        {failure && removing !== undefined && <ProblemAlert problem={failure} testId="cron-save-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={Boolean(busy)} data-testid="cron-remove-cancel">Keep the job</DialogClose>
          <Button type="button" variant="destructive" disabled={Boolean(busy)} focusableWhenDisabled onClick={() => { if (removing !== undefined) void remove(removing); }} data-testid="cron-remove-confirm">
            <Trash2 data-icon="inline-start" aria-hidden="true" />{busy?.startsWith("remove") ? "Removing…" : "Remove job"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
    <div aria-live="polite" className="sr-only" data-testid="cron-announcer">{announcement}</div>
  </section>;
}

// A table while there is room; in a narrow container each row becomes a
// card, its header row hidden and each cell named from data-label.
const stacked = "@max-[40rem]:block";
const stackedCell = `${stacked} @max-[40rem]:grid @max-[40rem]:grid-cols-[6rem_minmax(0,1fr)] @max-[40rem]:items-start @max-[40rem]:gap-x-3 @max-[40rem]:px-0 @max-[40rem]:py-1 @max-[40rem]:before:content-[attr(data-label)] @max-[40rem]:before:text-muted-foreground`;

function CronTable({ cron, headingId, busy, onRemove }: { cron: WebsiteCron; headingId: string; busy?: string; onRemove: (index: number) => void }) {
  return <div className="overflow-x-auto" role="region" aria-labelledby={headingId} tabIndex={0}>
    <table className={`w-full caption-bottom text-sm ${stacked}`} data-testid="cron-table">
      <caption className="sr-only">Scheduled jobs, in the order they were added</caption>
      <TableHeader className="@max-[40rem]:hidden">
        <TableRow className="hover:bg-transparent">
          <TableHead scope="col">Schedule</TableHead>
          <TableHead scope="col">Command</TableHead>
          <TableHead scope="col">Next run</TableHead>
          <TableHead scope="col" className="text-end"><span className="sr-only">Actions</span></TableHead>
        </TableRow>
      </TableHeader>
      <tbody className={`${stacked} @max-[40rem]:flex @max-[40rem]:flex-col @max-[40rem]:gap-3`}>
        {cron.jobs.map((job, index) => {
          const label = scheduleLabel(job.schedule);
          return <TableRow key={`${index}-${job.schedule}-${job.command}`} data-testid="cron-row" className={`${stacked} @max-[40rem]:rounded-lg @max-[40rem]:border @max-[40rem]:border-border @max-[40rem]:p-3 @max-[40rem]:hover:bg-transparent`}>
            <th scope="row" className={`px-3 py-2 text-start align-top font-normal ${stacked} @max-[40rem]:px-0 @max-[40rem]:pt-0 @max-[40rem]:pb-2`}>
              <span className="flex flex-col gap-1">
                <code dir="ltr" className="w-fit whitespace-nowrap text-foreground" data-testid="cron-row-schedule">{job.schedule}</code>
                {label && <span className="text-xs text-muted-foreground">{label}</span>}
              </span>
            </th>
            <TableCell data-label="Command" className={`${stackedCell} align-top whitespace-normal`}>
              <code dir="ltr" className="block text-start wrap-anywhere text-foreground" data-testid="cron-row-command">{job.command}</code>
            </TableCell>
            <TableCell data-label="Next run" className={`${stackedCell} align-top`} data-testid="cron-row-next">{serverClock(job.next_run)}</TableCell>
            <TableCell className={`text-end align-top ${stacked} @max-[40rem]:px-0 @max-[40rem]:pt-2 @max-[40rem]:text-start`}>
              <Button variant="ghost" size="sm" disabled={Boolean(busy)} onClick={() => onRemove(index)} data-testid="cron-remove">
                <Trash2 data-icon="inline-start" aria-hidden="true" />{busy === `remove-${index}` ? "Removing…" : "Remove"}<span className="sr-only"> job {index + 1}, {job.schedule} {job.command}</span>
              </Button>
            </TableCell>
          </TableRow>;
        })}
      </tbody>
    </table>
  </div>;
}

// ---- Logs ---------------------------------------------------------------------

const logNames: Record<LogKind, string> = { access: "Access log", error: "Error log" };

export function SiteLogsSection({ site }: { site: Website }) {
  const ids = useId();
  const [kind, setKind] = useState<LogKind>("access");
  return <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby={`${ids}-heading`} data-testid="site-logs">
    <SectionHeading id={`${ids}-heading`} title="Logs" />
    <div className="text-sm text-muted-foreground">The end of the web server's logs for this site, newest line last. They hold what visitors sent, shown as plain text.</div>
    <Tabs value={kind} onValueChange={(value) => setKind(value as LogKind)}>
      <TabsList>
        <TabsTrigger value="access" data-testid="log-tab-access">{logNames.access}</TabsTrigger>
        <TabsTrigger value="error" data-testid="log-tab-error">{logNames.error}</TabsTrigger>
      </TabsList>
      <TabsContent value="access"><LogView site={site} kind="access" active={kind === "access"} /></TabsContent>
      <TabsContent value="error"><LogView site={site} kind="error" active={kind === "error"} /></TabsContent>
    </Tabs>
  </section>;
}

function LogView({ site, kind, active }: { site: Website; kind: LogKind; active: boolean }) {
  const ids = useId();
  const [opened, setOpened] = useState(active);
  useEffect(() => { if (active) setOpened(true); }, [active]);
  const { data, problem, loading, retry } = useSectionRead<WebsiteLog>((signal) => getLog(site.account_id, kind, { signal }), "The log could not be loaded.", opened);
  const name = logNames[kind];
  return <div className="flex flex-col gap-3 pt-2" data-testid={`log-${kind}`}>
    <div className="flex flex-wrap items-center justify-between gap-2">
      <div className="text-sm text-muted-foreground" id={`${ids}-summary`} data-testid="log-summary">
        {data ? (data.missing ? `There is no ${name.toLowerCase()} yet: the site has not had one written.`
          : data.lines.length === 0 ? `The ${name.toLowerCase()} is empty.`
          : `The last ${data.lines.length} ${data.lines.length === 1 ? "line" : "lines"}${data.truncated ? ` of a ${bytesLabel(data.size_bytes)} log` : ""}.`) : ""}
      </div>
      <Button variant="ghost" size="sm" onClick={retry} disabled={loading} data-testid={`log-refresh-${kind}`}><RefreshCw data-icon="inline-start" aria-hidden="true" />Refresh<span className="sr-only"> {name.toLowerCase()}</span></Button>
    </div>
    {problem && <ProblemAlert problem={problem} onRetry={retry} testId="log-problem" />}
    {!data && loading && <div aria-busy="true"><span className="sr-only">Loading the {name.toLowerCase()}</span><Skeleton className="h-40 w-full" /></div>}
    {data && data.lines.length > 0 && <div className="max-h-96 overflow-auto rounded-lg border border-border bg-muted" role="region" aria-label={`${name}, last ${data.lines.length} lines`} tabIndex={0} data-testid="log-lines">
      {/* Text only: React escapes it, and nothing in a line is a link or markup. */}
      <pre dir="ltr" className="m-0 p-3 text-start font-mono text-xs leading-relaxed whitespace-pre-wrap wrap-anywhere text-foreground">{data.lines.join("\n")}</pre>
    </div>}
  </div>;
}
