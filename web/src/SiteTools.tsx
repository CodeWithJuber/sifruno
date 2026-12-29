import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Clock, Plus, RefreshCw, Trash2 } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { formatBytes } from "@/lib/format";
import { commandProblem, cronPresets, diskUse, getLog, maxJobs, monthLabel, normalizeSchedule, scheduleLabel, scheduleProblem, serverClock, serverZone, usageWarningPercent } from "@/lib/site-tools-api";
import type { CronJob, LogKind, WebsiteCron, WebsiteLog } from "@/lib/site-tools-api";
import type { Website, WebsiteUsage } from "@/lib/websites-api";
import { onlyYourHostCan } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { useHostName, useRead } from "@/websites/state";
import { useSiteCron } from "@/websites/use-site-cron";
import { BusyButton, Outcome } from "./WebsitesPage";
import { ExplainErrors } from "@/websites/ExplainErrors";
import type { Changes } from "@/websites/SuggestedChange";
// The disk gauge's look (site-meter) lives with the wizard's progress styles.
import "./new-website.css";

// A website's disk gauge (header, Overview, the list), its Cron jobs tab and
// its Logs tab. Each tab reads on its own, so one that fails leaves the
// others usable.

const panel = "rounded-lg border border-border bg-card";

// ---- Usage --------------------------------------------------------------------

// Disk against its limit as a gauge, with the same words beside it. The
// gauge turns to the warning colour at usageWarningPercent of the limit,
// where the Overview starts to warn in words. wrap lets the words go under
// the gauge where the space is narrow; without it they stay on one line.
export function DiskMeter({ usage, labelledBy, wrap = false }: { usage: WebsiteUsage; labelledBy?: string; wrap?: boolean }) {
  const disk = diskUse(usage);
  if (disk.percent === undefined) return <span className="tabular-nums">{disk.used} <span className="text-muted-foreground">(no limit)</span></span>;
  return <span className={wrap ? "inline-flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1" : "inline-flex items-center gap-3 whitespace-nowrap"}>
    <meter className="site-meter" min={0} max={usage.disk_limit_bytes} low={usage.disk_limit_bytes * usageWarningPercent / 100} high={usage.disk_limit_bytes * 0.9} optimum={0} value={usage.disk_used_bytes} aria-labelledby={labelledBy} />
    <span className="tabular-nums">{disk.used} of {disk.limit}{disk.full && <span className="text-destructive"> Full</span>}</span>
  </span>;
}

export function trafficText(usage: WebsiteUsage): string {
  return `${formatBytes(usage.traffic_bytes)} in ${monthLabel(usage.traffic_month)}${usage.traffic_complete ? "" : " so far"}`;
}

// ---- Cron jobs ----------------------------------------------------------------

export function SiteCronSection({ site, onRevision }: { site: Website; onRevision: (revision: number) => void }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const ids = useId();
  const cron = useSiteCron(site, onRevision);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<number>();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const afterRemove = useRef<HTMLElement | null>(null);
  const failure = cron.failure;
  const removingJob = removing === undefined ? undefined : cron.jobs[removing];
  const zone = cron.cron ? serverZone(cron.cron.server_time) : "";

  const remove = async (index: number) => {
    afterRemove.current = null;
    if (await cron.remove(index)) { afterRemove.current = headingRef.current; setRemoving(undefined); }
  };

  return <section className={`${panel} @container flex flex-col gap-4 p-4 md:p-6`} aria-labelledby={`${ids}-heading`} data-testid="site-cron" data-busy={cron.busy ?? ""}>
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex min-w-0 flex-col gap-1">
        <h2 ref={headingRef} id={`${ids}-heading`} tabIndex={-1} className="outline-none">Cron jobs</h2>
        <div className="text-sm text-muted-foreground">Run as <code>{site.username}</code>{zone ? `, on the server's clock (${zone})` : ""}</div>
      </div>
      {cron.cron && !cron.full && <Button onClick={() => { cron.reset(); setAdding(true); }} data-testid="cron-open-add"><Plus data-icon="inline-start" aria-hidden="true" />Add cron job</Button>}
    </div>
    {site.state === "suspended" && <div className="flex items-center gap-2 text-sm text-foreground" data-testid="cron-suspended"><Clock className="size-4 text-muted-foreground" aria-hidden="true" />Suspended: its cron jobs do not run until it is resumed.{viewer.restricted ? ` ${onlyYourHostCan("resume it", hostName)}` : ""}</div>}
    {cron.problem && <ProblemAlert problem={cron.problem} onRetry={cron.retry} testId="cron-problem" />}
    {!cron.cron && cron.loading && <div aria-busy="true"><span className="sr-only">Loading cron jobs</span><Skeleton className="h-16 w-full" /></div>}
    {cron.cron && (cron.jobs.length === 0
      ? <Empty className="border border-dashed border-border py-6" data-testid="cron-empty">
        <EmptyHeader>
          <EmptyTitle>No cron jobs yet</EmptyTitle>
          <EmptyDescription>Run a command on a schedule, such as WordPress's own cron.</EmptyDescription>
        </EmptyHeader>
      </Empty>
      : <CronTable cron={cron.cron} headingId={`${ids}-heading`} busy={cron.busy} onRemove={(index) => { cron.reset(); setRemoving(index); }} />)}
    {cron.full && <div className="text-sm text-muted-foreground" data-testid="cron-full">{maxJobs} cron jobs is the most a website can have. Remove one to add another.</div>}
    {!adding && removing === undefined && <Outcome text={cron.notice} testId="cron-outcome" />}
    {failure && !adding && removing === undefined && <ProblemAlert problem={failure.problem} onRetry={async () => { await cron.retry(); cron.forget(failure); }} testId="cron-save-problem" />}
    <details className="text-sm">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">How cron jobs run</summary>
      <div className="mt-2 flex flex-col gap-1 text-muted-foreground">
        <span>Each command runs with /bin/sh in the home folder of <code>{site.username}</code>, within the website's resource limits. Root never runs them.</span>
        <span>Output is not kept. To keep it, add <code>&gt;&gt; ~/cron.log 2&gt;&amp;1</code> to the command.</span>
      </div>
    </details>

    <AddCronJob open={adding} onOpenChange={setAdding} busy={cron.busy === "add"} problem={cron.failed("add")}
      onAdd={async (job) => { if (await cron.add(job)) setAdding(false); }} />
    {/* The safe action comes first, so it has focus when the dialog opens. */}
    <Dialog open={removing !== undefined} onOpenChange={(open) => { if (!open && !cron.busy) setRemoving(undefined); }}>
      <DialogContent className="sm:max-w-md" showCloseButton={false} finalFocus={() => afterRemove.current ?? true} data-testid="cron-remove-dialog">
        <DialogHeader>
          <DialogTitle>Remove cron job {removing === undefined ? "" : removing + 1}?</DialogTitle>
          <DialogDescription>
            It stops running: <code dir="ltr" className="wrap-anywhere text-foreground">{removingJob?.schedule} {removingJob?.command}</code>
          </DialogDescription>
        </DialogHeader>
        {failure && removing !== undefined && <ProblemAlert problem={failure.problem} testId="cron-save-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={Boolean(cron.busy)} data-testid="cron-remove-cancel">Keep it</DialogClose>
          <BusyButton type="button" variant="destructive" busy={Boolean(cron.busy?.startsWith("remove"))} busyLabel="Removing…" onClick={() => { if (removing !== undefined) void remove(removing); }} data-testid="cron-remove-confirm">
            <Trash2 data-icon="inline-start" aria-hidden="true" />Remove cron job
          </BusyButton>
        </DialogFooter>
      </DialogContent>
    </Dialog>
    <div aria-live="polite" className="sr-only" data-testid="cron-announcer">{cron.announcement}</div>
  </section>;
}

const customPreset = "custom";

// When and what: a preset covers most schedules; Custom shows the five
// fields. A field's error shows once it was changed and left, or on submit.
function AddCronJob({ open, onOpenChange, busy, problem, onAdd }: { open: boolean; onOpenChange: (open: boolean) => void; busy: boolean; problem?: Parameters<typeof ProblemAlert>[0]["problem"]; onAdd: (job: CronJob) => void }) {
  const ids = useId();
  const [preset, setPreset] = useState(cronPresets[0].id);
  const [schedule, setSchedule] = useState(cronPresets[0].schedule);
  const [command, setCommand] = useState("");
  const [shown, setShown] = useState({ schedule: false, command: false });
  const scheduleRef = useRef<HTMLInputElement>(null);
  const commandRef = useRef<HTMLInputElement>(null);
  // Each opening starts from an empty form.
  useEffect(() => { if (open) { setPreset(cronPresets[0].id); setSchedule(cronPresets[0].schedule); setCommand(""); setShown({ schedule: false, command: false }); } }, [open]);
  const problems = { schedule: scheduleProblem(schedule), command: commandProblem(command) };
  const custom = preset === customPreset;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setShown({ schedule: true, command: true });
    if (problems.schedule || problems.command) { (problems.schedule ? scheduleRef : commandRef).current?.focus(); return; }
    onAdd({ schedule: normalizeSchedule(schedule), command });
  };
  const describe = (name: "schedule" | "command") => [`${ids}-${name}-hint`, shown[name] && problems[name] ? `${ids}-${name}-error` : ""].filter(Boolean).join(" ");
  const error = (name: "schedule" | "command") => shown[name] && problems[name]
    ? <FieldError id={`${ids}-${name}-error`} data-testid={`cron-${name}-error`}><span className="sr-only">Error: </span>{problems[name]}</FieldError> : null;

  return <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
    <DialogContent className="sm:max-w-lg" initialFocus={commandRef} data-testid="cron-add-dialog">
      <form className="contents" onSubmit={submit} noValidate data-testid="cron-add-form">
        <DialogHeader>
          <DialogTitle>Add cron job</DialogTitle>
          <DialogDescription>It runs on the server's clock.</DialogDescription>
        </DialogHeader>
        <Field>
          <FieldLabel htmlFor={`${ids}-command`}>Command</FieldLabel>
          <Input ref={commandRef} id={`${ids}-command`} className="font-mono" dir="ltr" autoComplete="off" spellCheck={false} value={command} disabled={busy} placeholder="php ~/public_html/wp-cron.php"
            aria-invalid={shown.command && Boolean(problems.command)} aria-describedby={describe("command")} data-testid="cron-command"
            onChange={(event) => setCommand(event.target.value)} onBlur={() => { if (command) setShown((value) => ({ ...value, command: true })); }} />
          <FieldDescription id={`${ids}-command-hint`}>One line, without %.</FieldDescription>
          {error("command")}
        </Field>
        <Field>
          <FieldLabel htmlFor={`${ids}-preset`}>When</FieldLabel>
          <NativeSelect id={`${ids}-preset`} className="w-full" value={preset} disabled={busy} data-testid="cron-preset"
            onChange={(event) => {
              setPreset(event.target.value);
              const chosen = cronPresets.find((p) => p.id === event.target.value);
              if (chosen) { setSchedule(chosen.schedule); setShown((value) => ({ ...value, schedule: false })); }
            }}>
            {cronPresets.map((p) => <NativeSelectOption key={p.id} value={p.id}>{p.label}</NativeSelectOption>)}
            <NativeSelectOption value={customPreset}>Custom schedule</NativeSelectOption>
          </NativeSelect>
        </Field>
        <Field hidden={!custom}>
          <FieldLabel htmlFor={`${ids}-schedule`}>Schedule</FieldLabel>
          <Input ref={scheduleRef} id={`${ids}-schedule`} className="font-mono" dir="ltr" autoComplete="off" spellCheck={false} maxLength={100} value={schedule} disabled={busy}
            aria-invalid={shown.schedule && Boolean(problems.schedule)} aria-describedby={describe("schedule")} data-testid="cron-schedule"
            onChange={(event) => setSchedule(event.target.value)} onBlur={() => setShown((value) => ({ ...value, schedule: true }))} />
          <FieldDescription id={`${ids}-schedule-hint`}>Minute, hour, day, month, weekday. <code>30 2 * * 1-5</code> is 02:30 on weekdays.</FieldDescription>
          {error("schedule")}
        </Field>
        {problem && <ProblemAlert problem={problem} testId="cron-save-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy}>Cancel</DialogClose>
          <BusyButton type="submit" busy={busy} busyLabel="Adding…" data-testid="cron-add"><Plus data-icon="inline-start" aria-hidden="true" />Add cron job</BusyButton>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

// A table while there is room; in a narrow container each row becomes a
// card, its header row hidden and each cell named from data-label.
const stacked = "@max-[40rem]:block";
const stackedCell = `${stacked} @max-[40rem]:grid @max-[40rem]:grid-cols-[6rem_minmax(0,1fr)] @max-[40rem]:items-start @max-[40rem]:gap-x-3 @max-[40rem]:px-0 @max-[40rem]:py-1 @max-[40rem]:before:content-[attr(data-label)] @max-[40rem]:before:text-muted-foreground`;

function CronTable({ cron, headingId, busy, onRemove }: { cron: WebsiteCron; headingId: string; busy?: string; onRemove: (index: number) => void }) {
  return <div className="overflow-x-auto" role="region" aria-labelledby={headingId} tabIndex={0}>
    <table className={`w-full caption-bottom text-sm ${stacked}`} data-testid="cron-table">
      <caption className="sr-only">Cron jobs, in the order they were added</caption>
      <TableHeader className="@max-[40rem]:hidden">
        <TableRow className="hover:bg-transparent">
          <TableHead scope="col">When</TableHead>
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
                <span className="text-foreground">{label ?? "Custom"}</span>
                <code dir="ltr" className="w-fit text-xs whitespace-nowrap text-muted-foreground" data-testid="cron-row-schedule">{job.schedule}</code>
              </span>
            </th>
            <TableCell data-label="Command" className={`${stackedCell} align-top whitespace-normal`}>
              <code dir="ltr" className="block text-start wrap-anywhere text-foreground" data-testid="cron-row-command">{job.command}</code>
            </TableCell>
            <TableCell data-label="Next run" className={`${stackedCell} align-top tabular-nums`} data-testid="cron-row-next">{serverClock(job.next_run)}</TableCell>
            <TableCell className={`text-end align-top ${stacked} @max-[40rem]:px-0 @max-[40rem]:pt-2 @max-[40rem]:text-start`}>
              <Button variant="ghost" size="icon-sm" disabled={Boolean(busy)} onClick={() => onRemove(index)} data-testid="cron-remove">
                <Trash2 aria-hidden="true" /><span className="sr-only">Remove cron job {index + 1}, {job.schedule} {job.command}</span>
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

export function SiteLogsSection({ site, changes }: { site: Website; changes: Changes }) {
  const ids = useId();
  const [kind, setKind] = useState<LogKind>("access");
  return <section className={`${panel} flex flex-col gap-3 p-4 md:p-6`} aria-labelledby={`${ids}-heading`} data-testid="site-logs">
    <div className="flex flex-col gap-1">
      <h2 id={`${ids}-heading`} tabIndex={-1} className="outline-none">Logs</h2>
      <div className="text-sm text-muted-foreground">The newest lines, last at the bottom</div>
    </div>
    <Tabs value={kind} onValueChange={(value) => setKind(value as LogKind)}>
      <TabsList>
        <TabsTrigger value="access" data-testid="log-tab-access">{logNames.access}</TabsTrigger>
        <TabsTrigger value="error" data-testid="log-tab-error">{logNames.error}</TabsTrigger>
      </TabsList>
      <TabsContent value="access"><LogView site={site} changes={changes} kind="access" active={kind === "access"} /></TabsContent>
      <TabsContent value="error"><LogView site={site} changes={changes} kind="error" active={kind === "error"} /></TabsContent>
    </Tabs>
  </section>;
}

function LogView({ site, changes, kind, active }: { site: Website; changes: Changes; kind: LogKind; active: boolean }) {
  const [opened, setOpened] = useState(active);
  useEffect(() => { if (active) setOpened(true); }, [active]);
  const { data, problem, loading, retry } = useRead<WebsiteLog>(undefined, (signal) => getLog(site.account_id, kind, { signal }), "The log could not be loaded.", opened);
  const name = logNames[kind];
  return <div className="flex flex-col gap-3 pt-2" data-testid={`log-${kind}`}>
    <div className="flex flex-wrap items-center justify-between gap-2">
      <div className="text-sm text-muted-foreground tabular-nums" data-testid="log-summary">
        {data ? (data.missing ? `No ${name.toLowerCase()} yet`
          : data.lines.length === 0 ? `The ${name.toLowerCase()} is empty`
          : `Last ${data.lines.length} ${data.lines.length === 1 ? "line" : "lines"}${data.truncated ? ` of ${formatBytes(data.size_bytes)}` : ""}`) : ""}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {kind === "error" && data && data.lines.length > 0 && <ExplainErrors site={site} active={active} changes={changes} />}
        <Button variant="ghost" size="sm" onClick={retry} disabled={loading} data-testid={`log-refresh-${kind}`}><RefreshCw data-icon="inline-start" aria-hidden="true" />Refresh<span className="sr-only"> {name.toLowerCase()}</span></Button>
      </div>
    </div>
    {problem && <ProblemAlert problem={problem} onRetry={retry} testId="log-problem" />}
    {!data && loading && <div aria-busy="true"><span className="sr-only">Loading the {name.toLowerCase()}</span><Skeleton className="h-40 w-full" /></div>}
    {data && data.lines.length > 0 && <div className="max-h-[32rem] overflow-auto rounded-lg border border-border bg-muted" role="region" aria-label={`${name}, last ${data.lines.length} lines`} tabIndex={0} data-testid="log-lines">
      {/* Text only: React escapes it, and nothing in a line is a link or markup. */}
      <pre dir="ltr" translate="no" className="m-0 w-max min-w-full p-3 text-start font-mono text-xs leading-relaxed whitespace-pre text-foreground">{data.lines.join("\n")}</pre>
    </div>}
  </div>;
}
