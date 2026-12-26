import { useEffect, useId, useState } from "react";
import { Link } from "@tanstack/react-router";
import { ProblemAlert } from "@/components/problem-alert";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { formatDateTime, formatNumber } from "@/lib/format";
import {
  adminStep, chartHeight, chartLines, chartSentence, chartWidth, cpuText, customerStep, getResourceUse, limitEvents, memoryNear, memoryOf, memoryText, rangeWords, tableRows,
} from "@/lib/resource-use";
import type { Range, ResourceSeries, ResourceUse } from "@/lib/resource-use";
import { limitsAnchor } from "@/lib/site-limits";
import { hostLabel } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { useHostName, useRead } from "./state";

// The Overview's CPU and memory: what the website uses now against its
// limits, the last day and week as lines and as a table, and what to do when
// a limit held it back. What the words say is in lib/resource-use.ts.

const panel = "rounded-lg border border-border bg-card";
// The panel reads every website once a minute.
const rereadMs = 60_000;

export function ResourceUseSection({ accountId }: { accountId: string }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const ids = useId();
  const [range, setRange] = useState<Range>("day");
  const read = useRead(undefined, (signal) => getResourceUse(accountId, { signal }), "CPU and memory use could not be loaded.");
  const { retry } = read;
  useEffect(() => {
    const timer = window.setInterval(() => { if (document.visibilityState === "visible") retry(); }, rereadMs);
    return () => window.clearInterval(timer);
  }, [retry]);
  const use = read.data;
  const canLimits = !viewer.restricted && viewer.can("POST /api/v1/accounts/{id}/plan");

  return <section className={`${panel} flex min-w-0 flex-col gap-4 p-4 md:p-5`} aria-labelledby={`${ids}-heading`} data-testid="site-resources">
    <h3 id={`${ids}-heading`}>CPU and memory</h3>
    {read.problem && <ProblemAlert problem={read.problem} onRetry={read.retry} testId="resources-problem" />}
    {!use && !read.problem && <div aria-busy="true"><span className="sr-only">Loading CPU and memory use</span><Skeleton className="h-24 w-full" /></div>}
    {use && !use.available && <div className="text-sm text-foreground" data-testid="resources-unavailable">
      This server does not report CPU and memory use for each website, so none is shown. {viewer.restricted ? `Ask ${hostLabel(hostName)} about it.` : "It needs Linux with cgroup v2, as AlmaLinux 9 has by default."}
    </div>}
    {use?.available && <>
      <Now use={use} />
      <Tabs value={range} onValueChange={(value) => setRange(value as Range)} className="gap-3">
        <TabsList aria-label="Time shown">
          {(["day", "week"] as const).map((r) => <TabsTrigger key={r} value={r} data-testid={`resources-${r}`}>{rangeWords[r].label}</TabsTrigger>)}
        </TabsList>
        {(["day", "week"] as const).map((r) => <TabsContent key={r} value={r} className="flex flex-col gap-4">
          <History use={use} series={use[r]} range={r} host={hostLabel(hostName)} restricted={viewer.restricted} accountId={accountId} canLimits={canLimits} />
        </TabsContent>)}
      </Tabs>
      <details className="text-sm">
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">What is counted</summary>
        <div className="mt-2 flex flex-col gap-1 text-foreground" data-testid="resources-counted">
          <p>Counted: the website's PHP, its cron jobs and its SFTP sessions.</p>
          <p>Not counted: the web server sending pages and files, the database server, email and backups.</p>
          <p>Each website is read once a minute, so work that starts and ends in between can be missed.</p>
          <p>Memory leaves out file cache: copies of files the server keeps in memory and gives back when the website needs the room. The memory limit counts both.</p>
        </div>
      </details>
    </>}
  </section>;
}

function Now({ use }: { use: ResourceUse }) {
  const now = use.now;
  if (!now) return <div className="text-sm text-muted-foreground" data-testid="resources-no-reading">No reading yet. The panel reads each website once a minute.</div>;
  const none = " (no limit set)";
  return <div className="flex flex-col gap-2">
    <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
      <dt className="text-muted-foreground">CPU now</dt>
      <dd className="text-foreground tabular-nums" data-testid="resources-cpu" data-percent={now.cpu_percent ?? ""}>
        {now.cpu_percent === undefined ? "Measuring: ready in a minute" : <><bdi>{cpuText(now.cpu_percent, use.cpu_limit_percent)}</bdi>{!use.cpu_limit_percent && <span className="text-muted-foreground">{none}</span>}</>}
      </dd>
      <dt className="text-muted-foreground">Memory now</dt>
      <dd className="text-foreground tabular-nums" data-testid="resources-memory" data-bytes={now.memory_bytes}>
        <bdi>{memoryOf(now.memory_bytes, use.memory_limit_bytes)}</bdi>{!use.memory_limit_bytes && <span className="text-muted-foreground">{none}</span>}
        {now.cache_bytes >= 1 << 20 && <span className="block text-muted-foreground">plus {memoryText(now.cache_bytes)} of file cache</span>}
      </dd>
      <dt className="text-muted-foreground">Processes now</dt>
      <dd className="text-foreground tabular-nums" data-testid="resources-processes"><bdi>{formatNumber(now.processes)}{use.process_limit ? ` of ${formatNumber(use.process_limit)}` : ""}</bdi></dd>
    </dl>
    {!now.running && <div className="text-sm text-muted-foreground" data-testid="resources-idle">Nothing of this website is running right now.</div>}
    {now.held_back && <StatusLight tone="warning" label="Held back by its CPU limit just now" />}
    {memoryNear(use) && <StatusLight tone="warning" label="Close to its memory limit" />}
  </div>;
}

function History({ use, series, range, host, restricted, accountId, canLimits }: { use: ResourceUse; series: ResourceSeries; range: Range; host: string; restricted: boolean; accountId: string; canLimits: boolean }) {
  const events = limitEvents(series, range);
  // The server's own time of the answer is the newest point, so a browser
  // whose clock is off still draws the line up to the end.
  const newest = series.points.at(-1);
  const end = use.now ? Date.parse(use.now.at) : newest ? Date.parse(newest.start) + series.step_seconds * 1000 : Date.now();
  const rows = tableRows(series, range);
  return <>
    {events.length > 0 && <div className="flex flex-col gap-2 text-sm" data-testid="resources-events" role="status">
      {events.map((e) => <div key={e.id} data-testid={`resources-event-${e.id}`} className="flex flex-col gap-1">
        <StatusLight tone="warning" label={e.id === "cpu" ? "CPU limit reached" : "Out of memory"} />
        <span className="text-foreground">{e.text}</span>
      </div>)}
      <div className="text-foreground" data-testid="resources-next">
        {restricted ? customerStep(host) : adminStep(events)}
        {canLimits && <>{" "}<Link to="/websites/sites/$accountId/settings" params={{ accountId }} hash={limitsAnchor} className="text-primary underline underline-offset-4 hover:decoration-2">Change limits</Link></>}
      </div>
    </div>}
    <div className="grid gap-4 md:grid-cols-2">
      <Chart kind="cpu" title="CPU" series={series} range={range} end={end} limit={use.cpu_limit_percent} />
      <Chart kind="memory" title="Memory" series={series} range={range} end={end} limit={use.memory_limit_bytes} />
    </div>
    {rows.length > 0 && <details className="text-sm">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline" data-testid={`resources-numbers-${range}`}>Show the numbers</summary>
      <div className="mt-2 overflow-x-auto" tabIndex={0} role="region" aria-label={`CPU and memory ${rangeWords[range].over}, in numbers`}>
        <table className="w-full border-collapse text-xs tabular-nums sm:text-sm" data-testid={`resources-table-${range}`}>
          <caption className="sr-only">CPU and memory {rangeWords[range].over}: average and highest {range === "day" ? "each hour" : "each day"}, on this computer's clock</caption>
          <thead><tr className="border-b border-border text-muted-foreground">
            <th scope="col" className="py-1 pe-3 text-start font-medium">{range === "day" ? "Hour from" : "Day"}</th>
            <th scope="col" className="py-1 pe-3 text-start font-medium">CPU, average and highest</th>
            <th scope="col" className="py-1 pe-3 text-start font-medium">Memory, average and highest</th>
            <th scope="col" className="py-1 text-start font-medium">Limit</th>
          </tr></thead>
          <tbody>{rows.map((row) => <tr key={row.at.getTime()} className="border-b border-border align-top last:border-0">
            <th scope="row" className="py-1 pe-3 text-start font-normal text-foreground">{formatDateTime(row.at.toISOString(), range === "day" ? "time" : "date")}</th>
            <td className="py-1 pe-3"><bdi>{row.cpuAverage === undefined || row.cpuHighest === undefined ? "Not measured" : `${cpuText(row.cpuAverage)}, ${cpuText(row.cpuHighest)}`}</bdi></td>
            <td className="py-1 pe-3"><bdi>{memoryText(row.memoryAverage)}, {memoryText(row.memoryHighest)}</bdi></td>
            <td className="py-1">{[row.heldBack ? `held back ${formatNumber(row.heldBack)} min` : "", row.oomKills ? `${formatNumber(row.oomKills)} stopped` : ""].filter(Boolean).join(", ") || "Not reached"}</td>
          </tr>)}</tbody>
        </table>
      </div>
    </details>}
  </>;
}

// Time runs from the start of the line to now; in a right-to-left language
// that is from right to left, so the drawing is mirrored with the labels.
function Chart({ kind, title, series, range, end, limit }: { kind: "cpu" | "memory"; title: string; series: ResourceSeries; range: Range; end: number; limit?: number }) {
  const lines = chartLines(kind, series, range, end, limit);
  const sentence = chartSentence(kind, series, range, limit);
  return <figure className="m-0 flex min-w-0 flex-col gap-1" data-testid={`resources-chart-${kind}-${range}`}>
    <figcaption className="text-sm font-medium text-foreground">{title}</figcaption>
    <svg viewBox={`0 0 ${chartWidth} ${chartHeight}`} preserveAspectRatio="none" className="h-20 w-full overflow-visible border-b border-border rtl:-scale-x-100" aria-hidden="true">
      {lines.limit !== undefined && <line x1="0" x2={chartWidth} y1={lines.limit} y2={lines.limit} className="stroke-warning" strokeWidth="1.5" strokeDasharray="6 4" vectorEffect="non-scaling-stroke" />}
      <path d={lines.highest} fill="none" className="stroke-muted-foreground" strokeWidth="1" strokeDasharray="2 2" vectorEffect="non-scaling-stroke" />
      <path d={lines.average} fill="none" className="stroke-primary" strokeWidth="2" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
    </svg>
    <div className="flex justify-between text-xs text-muted-foreground" aria-hidden="true"><span>{range === "day" ? "24 hours ago" : "7 days ago"}</span><span>Now</span></div>
    <div className="text-sm text-foreground" data-testid={`resources-sentence-${kind}-${range}`}>{sentence}</div>
    <div className="text-xs text-muted-foreground" aria-hidden="true">Solid: average. Dotted: highest.{limit ? " Dashed: the limit." : ""}</div>
  </figure>;
}
