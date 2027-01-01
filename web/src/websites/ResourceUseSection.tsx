import { useEffect, useId, useState } from "react";
import type { ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { Meter } from "@/components/ui/meter";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { formatDateTime, formatNumber } from "@/lib/format";
import {
  chartFigures, chartHeight, chartLines, chartSentence, chartWidth, cpuText, getResourceUse, lastReading, limitEvents, memoryNear, memoryOf, memoryText, nextSteps, pollWhileUsed, rangeWords, rowEvents, tableRows,
} from "@/lib/resource-use";
import type { Range, ResourceSeries, ResourceUse } from "@/lib/resource-use";
import { limitsAnchor } from "@/lib/site-limits";
import { hostLabel } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { useHostName, useRead } from "./state";

// The Overview's CPU and memory: LiveUse is what the website uses now, as
// rows of the page's Usage card; ResourceHistorySection is the last day and
// week as lines and as a table, and what to do when a limit held the website
// back. Both read the one answer of useResourceUse. What the words say is in
// lib/resource-use.ts.

const panel = "rounded-lg border border-border bg-card";
// The panel reads every website once a minute.
const rereadMs = 60_000;

export type ResourceRead = ReturnType<typeof useResourceUse>;

export function useResourceUse(accountId: string, allowed: boolean) {
  const read = useRead(undefined, (signal) => getResourceUse(accountId, { signal }), "CPU and memory use could not be loaded.", allowed);
  const { retry } = read;
  useEffect(() => allowed ? pollWhileUsed(retry, { every: rereadMs, target: window, visible: () => document.visibilityState === "visible" }) : undefined, [allowed, retry]);
  return read;
}

// One line of the Usage card: what, how much of its limit, and the same as a
// gauge at the end, or under it where the card is narrow. The gauge turns to the warning colour at 80% of the
// limit; the words beside it never leave it to the colour.
export function UseRow({ label, words, value, limit, testId, children, ...data }: { label: string; words: ReactNode; value?: number; limit?: number; testId: string; children?: ReactNode } & Record<`data-${string}`, string | number>) {
  const id = useId();
  return <div className="flex flex-col gap-1 py-2 first:pt-0 last:pb-0">
    <div className="flex items-baseline gap-3">
      <dt id={id} className="w-20 shrink-0 text-muted-foreground">{label}</dt>
      <dd className="m-0 flex min-w-0 grow items-center justify-between gap-x-4 gap-y-2 text-foreground tabular-nums @max-[24rem]:flex-col @max-[24rem]:items-stretch" data-testid={testId} {...data}>
        <span className="min-w-0"><bdi>{words}</bdi></span>
        {limit !== undefined && limit > 0 && value !== undefined && <Meter value={value} max={limit} className="@max-[24rem]:w-full" aria-labelledby={id} />}
      </dd>
    </div>
    {children}
  </div>;
}

export function LiveUse({ read }: { read: ResourceRead }) {
  const use = read.data;
  if (read.problem && !use) return null;
  if (use && !use.available) return null;
  const now = use?.now;
  if (use && !now) {
    const last = lastReading(use);
    return <div className="py-2 text-sm text-muted-foreground" data-testid="resources-no-reading">
      {last ? <>No reading of CPU and memory since {formatDateTime(last, "auto")}. If this stays, restart the Sifruno panel.</> : "The first reading of CPU and memory comes within a minute."}
    </div>;
  }
  const wait = <span className="text-muted-foreground">Reading…</span>;
  return <>
    <UseRow label="Memory" testId="resources-memory" data-bytes={now?.memory_bytes ?? ""} words={now ? memoryOf(now.memory_bytes, use?.memory_limit_bytes) : wait} value={now?.memory_bytes} limit={use?.memory_limit_bytes}>
      {use && memoryNear(use) && <StatusLight tone="warning" label="Close to its memory limit" className="@min-[24rem]:ps-[5.75rem]" />}
    </UseRow>
    <UseRow label="CPU" testId="resources-cpu" data-percent={now?.cpu_percent ?? ""} words={!now ? wait : now.cpu_percent === undefined ? <span className="text-muted-foreground">Ready in a minute</span> : cpuText(now.cpu_percent, use?.cpu_limit_percent)} value={now?.cpu_percent} limit={use?.cpu_limit_percent}>
      {now?.held_back && <StatusLight tone="warning" label="Held back by its CPU limit just now" className="@min-[24rem]:ps-[5.75rem]" />}
    </UseRow>
    <UseRow label="Processes" testId="resources-processes" words={now ? `${formatNumber(now.processes)}${use?.process_limit ? ` of ${formatNumber(use.process_limit)}` : ""}` : wait} value={now?.processes} limit={use?.process_limit} />
  </>;
}

export function ResourceHistorySection({ accountId, read }: { accountId: string; read: ResourceRead }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const ids = useId();
  const [range, setRange] = useState<Range>("day");
  const use = read.data;
  const canLimits = !viewer.restricted && viewer.can("POST /api/v1/accounts/{id}/plan");

  return <section className={`${panel} min-w-0 p-4 md:p-5`} aria-labelledby={`${ids}-heading`} data-testid="site-resources">
    <Tabs value={range} onValueChange={(value) => setRange(value as Range)} className="gap-4">
      <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
        <h3 id={`${ids}-heading`}>CPU and memory over time</h3>
        {use?.available && <TabsList aria-label="Time shown">
          {(["day", "week"] as const).map((r) => <TabsTrigger key={r} value={r} data-testid={`resources-${r}`}>{rangeWords[r].label}</TabsTrigger>)}
        </TabsList>}
      </div>
      {read.problem && <ProblemAlert problem={read.problem} onRetry={read.retry} testId="resources-problem" />}
      {!use && !read.problem && <div aria-busy="true"><span className="sr-only">Loading CPU and memory use</span><Skeleton className="h-24 w-full" /></div>}
      {use && !use.available && <div className="text-sm text-foreground" data-testid="resources-unavailable">
        This server does not report CPU and memory use for each website, so none is shown. {viewer.restricted ? `Ask ${hostLabel(hostName)} about it.` : "It needs Linux with cgroup v2, as AlmaLinux 9 has by default."}
      </div>}
      {use?.available && (["day", "week"] as const).map((r) => <TabsContent key={r} value={r} className="flex flex-col gap-4">
        <History use={use} series={use[r]} range={r} host={hostLabel(hostName)} restricted={viewer.restricted} accountId={accountId} canLimits={canLimits} />
      </TabsContent>)}
    </Tabs>
    {use?.available && <Disclosure label="What is counted" className="mt-1">
      <div className="flex flex-col gap-2" data-testid="resources-counted">
        <p>Counted: the website's PHP, its cron jobs and its SFTP sessions, once a minute. Work that starts and ends in between can be missed.</p>
        <p>Not counted: the web server sending pages and files, the database server, email and backups.</p>
        <p>Memory leaves out copies of files that the server keeps in memory and gives back when the website needs the room{use.now && use.now.cache_bytes >= 1 << 20 ? ` (${memoryText(use.now.cache_bytes)} now)` : ""}. The memory limit counts both.</p>
      </div>
    </Disclosure>}
  </section>;
}

function History({ use, series, range, host, restricted, accountId, canLimits }: { use: ResourceUse; series: ResourceSeries; range: Range; host: string; restricted: boolean; accountId: string; canLimits: boolean }) {
  const events = limitEvents(use, range);
  const steps = nextSteps(events, { restricted, host });
  // The server's clock, so a browser whose clock is off still draws the
  // lines where they belong.
  const end = Date.parse(use.server_time);
  const rows = tableRows(series, range);
  return <>
    {events.length > 0 && <div className="flex flex-col gap-2 text-sm" data-testid="resources-events" role="status">
      {events.map((e) => <div key={e.id} data-testid={`resources-event-${e.id}`} className="flex flex-col gap-1">
        <StatusLight tone="warning" label={e.label} />
        <span className="text-foreground">{e.text}</span>
      </div>)}
      {steps.map((step) => <div key={step.text} className="text-foreground" data-testid="resources-next">
        {step.text}
        {step.limits && canLimits && <>{" "}<Link to="/websites/sites/$accountId/settings" params={{ accountId }} hash={limitsAnchor} className="text-primary underline underline-offset-4 hover:decoration-2">Change limits</Link></>}
      </div>)}
    </div>}
    <div className="grid gap-6 md:grid-cols-2">
      <Chart kind="cpu" title="CPU" series={series} range={range} end={end} limit={use.cpu_limit_percent} />
      <Chart kind="memory" title="Memory" series={series} range={range} end={end} limit={use.memory_limit_bytes} />
    </div>
    <Legend limit={Boolean(use.cpu_limit_percent || use.memory_limit_bytes)} />
    {rows.length > 0 && <Disclosure label={<span data-testid={`resources-numbers-${range}`}>Show the numbers</span>} bodyClassName="max-w-none ps-0 text-foreground">
      <div className="overflow-x-auto" tabIndex={0} role="region" aria-label={`CPU and memory ${rangeWords[range].over}, in numbers`}>
        <table className="w-full border-collapse text-xs tabular-nums sm:text-sm" data-testid={`resources-table-${range}`}>
          <caption className="sr-only">CPU and memory {rangeWords[range].over}: average and highest {range === "day" ? "each hour" : "each day"}, on this computer's clock</caption>
          <thead><tr className="border-b border-border text-muted-foreground">
            <th scope="col" className="py-1 pe-3 text-start font-medium">{range === "day" ? "Hour from" : "Day"}</th>
            <th scope="col" className="py-1 pe-3 text-start font-medium">CPU, average and highest</th>
            <th scope="col" className="py-1 pe-3 text-start font-medium">Memory, average and highest</th>
            <th scope="col" className="py-1 text-start font-medium">Held back or stopped</th>
          </tr></thead>
          <tbody>{rows.map((row) => <tr key={row.at.getTime()} className="border-b border-border align-top last:border-0">
            <th scope="row" className="py-1 pe-3 text-start font-normal text-foreground">{formatDateTime(row.at.toISOString(), range === "day" ? "time" : "date")}</th>
            <td className="py-1 pe-3"><bdi>{row.cpuAverage === undefined || row.cpuHighest === undefined ? "Not measured" : `${cpuText(row.cpuAverage)}, ${cpuText(row.cpuHighest)}`}</bdi></td>
            <td className="py-1 pe-3"><bdi>{memoryText(row.memoryAverage)}, {memoryText(row.memoryHighest)}</bdi></td>
            <td className="py-1">{rowEvents(row)}</td>
          </tr>)}</tbody>
        </table>
      </div>
    </Disclosure>}
  </>;
}

// Time runs from the start of the line to now; in a right-to-left language
// that is from right to left, so the drawing is mirrored with the labels.
function Chart({ kind, title, series, range, end, limit }: { kind: "cpu" | "memory"; title: string; series: ResourceSeries; range: Range; end: number; limit?: number }) {
  const lines = chartLines(kind, series, range, end, limit);
  const figures = chartFigures(kind, series);
  return <figure className="m-0 flex min-w-0 flex-col gap-2" data-testid={`resources-chart-${kind}-${range}`}>
    <figcaption className="flex flex-wrap items-baseline justify-between gap-x-4 text-sm">
      <span className="font-medium text-foreground">{title}</span>
      <span className="text-muted-foreground tabular-nums" aria-hidden="true">{figures}</span>
      <span className="sr-only" data-testid={`resources-sentence-${kind}-${range}`}>{chartSentence(kind, series, range, limit)}</span>
    </figcaption>
    <svg viewBox={`0 0 ${chartWidth} ${chartHeight}`} preserveAspectRatio="none" className="h-24 w-full overflow-visible border-b border-border rtl:-scale-x-100" aria-hidden="true">
      {lines.limit !== undefined && <line x1="0" x2={chartWidth} y1={lines.limit} y2={lines.limit} className="stroke-warning" strokeWidth="1.5" strokeDasharray="6 4" vectorEffect="non-scaling-stroke" />}
      <path d={lines.highest} fill="none" className="stroke-muted-foreground" strokeWidth="1" strokeDasharray="2 2" vectorEffect="non-scaling-stroke" />
      <path d={lines.average} fill="none" className="stroke-primary" strokeWidth="2" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
    </svg>
    <div className="flex justify-between text-xs text-muted-foreground" aria-hidden="true"><span>{range === "day" ? "24 hours ago" : "7 days ago"}</span><span>Now</span></div>
  </figure>;
}

// What the lines are, once for both charts, drawn as the lines are.
function Legend({ limit }: { limit: boolean }) {
  const items = [["Average", "stroke-primary", "2", undefined], ["Highest", "stroke-muted-foreground", "1", "2 2"], ...(limit ? [["Limit", "stroke-warning", "1.5", "6 4"]] : [])] as const;
  return <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground" aria-hidden="true">
    {items.map(([name, stroke, width, dash]) => <span key={name} className="inline-flex items-center gap-2">
      <svg viewBox="0 0 24 4" className="h-1 w-6"><line x1="0" x2="24" y1="2" y2="2" className={stroke} strokeWidth={width} strokeDasharray={dash} /></svg>{name}
    </span>)}
  </div>;
}
