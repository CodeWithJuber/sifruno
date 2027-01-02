import { Fragment, useId, useState } from "react";
import type { ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { Radio as RadioPrimitive } from "@base-ui/react/radio";
import { RadioGroup as RadioGroupPrimitive } from "@base-ui/react/radio-group";
import { ChevronDown, Info, Search, Server } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { useChartWidth } from "@/hooks/use-chart-width";
import type { ServerReport, ServerSample, ServiceItem, ServicesReport } from "@/lib/api";
import { dateLabel } from "@/lib/api";
import { formatBytes, formatDateTime, formatDuration, formatPercent } from "@/lib/format";
import { lastRestart, restartWords } from "@/lib/hosting-services";
import type { Tone } from "@/shell/home-model";
import { RestartDialog, ServiceActions, useHostingServices } from "@/shell/HostingServices";
import type { HostingServicesModel } from "@/shell/HostingServices";
import { meter, serviceReading, splitServices, uptimeReading, verdict } from "@/shell/server-model";
import { StatusLight } from "@/components/ui/status-light";

// Server (its first tab) and the pieces Home, Storage and Network share:
// figure tiles with a status light, the resource chart and the service
// list. Other areas import panel, bytes, Segments and TechnicalDetails from
// here. The base styles colour <p> outside Tailwind's layers, so coloured
// text uses div or span, as on the other new screens.

export const panel = "rounded-lg border border-border bg-card";

// A reading the server did not report reads "Unavailable"; the figures
// themselves go through the shared formatters.
export const percent = (value: number | null) => value === null ? "Unavailable" : formatPercent(value / 100, 1);
export const bytes = (value: number | null) => value === null ? "Unavailable" : formatBytes(value);
export const uptime = (value: number | null) => value === null ? "Unavailable" : formatDuration(value);
const time = (timestamp: string | number, seconds = false) => seconds
  ? new Intl.DateTimeFormat(globalThis.panelLocale, { timeStyle: "medium" }).format(new Date(timestamp))
  : formatDateTime(new Date(timestamp), "time");

// A one-of-a-few choice drawn as joined segments. It stays a radio group, as
// the old segmented control was: one tab stop, arrow keys move the choice.
// data-value keeps the hook the older browser checks select segments by.
export interface Segment { value: string; label: string; short?: string }
export function Segments({ label, value, onChange, options, testId }: { label: string; value: string; onChange: (value: string) => void; options: readonly Segment[]; testId?: string }) {
  return <RadioGroupPrimitive aria-label={label} value={value} onValueChange={(next) => onChange(String(next))} data-testid={testId}
    className="inline-flex h-9 shrink-0 items-center gap-1 rounded-lg bg-muted p-1 pointer-coarse:h-11">
    {options.map((option) => <RadioPrimitive.Root key={option.value} value={option.value} data-value={option.value} aria-label={option.short ? option.label : undefined}
      className="inline-flex h-full min-w-10 cursor-pointer items-center justify-center rounded-lg border border-transparent px-3 text-xs font-medium whitespace-nowrap text-muted-foreground transition-colors select-none hover:text-foreground data-checked:border-border data-checked:bg-card data-checked:text-foreground data-checked:shadow-sm">
      {option.short ?? option.label}
    </RadioPrimitive.Root>)}
  </RadioGroupPrimitive>;
}

export const rangeSegments: readonly Segment[] = [
  { value: "60", label: "1 minute", short: "1m" },
  { value: "300", label: "5 minutes", short: "5m" },
  { value: "600", label: "10 minutes", short: "10m" },
];

// One reading in a row of tiles. The row draws the lines between tiles.
export function MetricTile({ label, icon, children }: { label: string; icon: ReactNode; children: ReactNode }) {
  return <div className="flex min-h-28 min-w-0 flex-col gap-2 bg-card p-4">
    <div className="flex items-center gap-2 text-xs text-muted-foreground [&_svg]:size-4">{icon}<span>{label}</span></div>
    {children}
  </div>;
}
export const metricRow = "grid grid-cols-2 gap-px overflow-hidden rounded-lg border border-border bg-border @3xl:grid-cols-4";
export const metricValue = "block text-xl font-semibold tracking-tight tabular-nums text-foreground wrap-anywhere";
export const metricNote = "text-xs text-muted-foreground wrap-anywhere";

// A figure that matters, large, with its status light: Home's strip and the
// Server's health row. A figure with a page to go to is a link.
export interface FigureTileProps { label: string; value: string; tone?: Tone; word: string; to?: string; testId?: string; raw?: number | null }
export function FigureRow({ figures, label, testId, sampledAt }: { figures: readonly FigureTileProps[]; label: string; testId?: string; sampledAt?: string }) {
  return <div className="@container min-w-0" data-testid={testId} data-sampled-at={sampledAt}>
    <ul role="list" aria-label={label} className={metricRow}>
      {figures.map((f) => {
        const body = <>
          <span className="text-xs text-muted-foreground">{f.label}</span>
          <strong className={metricValue} data-testid={f.testId} data-metric-value={f.raw === undefined ? undefined : f.raw ?? "null"} translate="no">{f.value}</strong>
          {f.tone ? <StatusLight tone={f.tone} label={f.word} className="text-muted-foreground" /> : <span className="text-sm text-muted-foreground">{f.word}</span>}
        </>;
        const box = "flex h-full min-w-0 flex-col gap-1 bg-card p-4";
        return <li key={f.label} className="min-w-0">
          {f.to ? <Link to={f.to} className={`${box} transition-colors hover:bg-muted focus-visible:relative focus-visible:z-10 focus-visible:-outline-offset-2`}>{body}</Link> : <div className={box}>{body}</div>}
        </li>;
      })}
    </ul>
  </div>;
}

// Readings as lines that line up, label, number, what it means: Server,
// Storage and Network. The usual case is a word, not a badge; a reading that
// needs a look has its status light.
export function ReadingRows({ figures, label, testId, sampledAt }: { figures: readonly FigureTileProps[]; label: string; testId?: string; sampledAt?: string }) {
  return <dl aria-label={label} className={`${panel} min-w-0 divide-y divide-border px-4 md:px-6`} data-testid={testId} data-sampled-at={sampledAt}>
    {figures.map((f) => <div key={f.label} className="grid grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-4 gap-y-1 py-3 text-sm sm:grid-cols-[minmax(0,9rem)_minmax(0,6rem)_minmax(0,1fr)]">
      <dt className="min-w-0 text-muted-foreground">{f.to ? <Link to={f.to} className="underline-offset-4 hover:text-foreground hover:underline">{f.label}</Link> : f.label}</dt>
      <dd className="text-end font-medium tabular-nums wrap-anywhere text-foreground" data-testid={f.testId} data-metric-value={f.raw === undefined ? undefined : f.raw ?? "null"} translate="no">{f.value}</dd>
      <dd className="col-span-2 min-w-0 text-muted-foreground wrap-anywhere sm:col-span-1">{f.tone === "warning" || f.tone === "danger" ? <StatusLight tone={f.tone} label={f.word} /> : f.word}</dd>
    </div>)}
  </dl>;
}

// A reading that is partly or wholly missing. It is a state, not an error.
export function CollectorNotice({ children }: { children: ReactNode }) {
  return <div className="flex items-start gap-2 text-xs text-muted-foreground" role="status"><Info className="size-4 shrink-0" aria-hidden="true" /><span className="wrap-anywhere">{children}</span></div>;
}

export function TechnicalDetails({ children, summary = "Technical details" }: { children: ReactNode; summary?: string }) {
  return <Disclosure label={summary} technical>{children}</Disclosure>;
}

export function ChartLegend({ first, second }: { first: string; second: string }) {
  return <div className="flex items-center justify-center gap-6 text-xs text-muted-foreground">
    <span className="flex items-center gap-2"><i className="inline-block size-2 rounded-full bg-(--chart-primary)" aria-hidden="true" />{first}</span>
    <span className="flex items-center gap-2"><i className="inline-block size-2 rounded-full bg-(--chart-memory)" aria-hidden="true" />{second}</span>
  </div>;
}
export const chartGrid = "stroke-border";
export const chartText = "fill-muted-foreground text-xs";

// The server's own figures with what they mean: Server leads with them.
export function serverFigures(report: ServerReport): FigureTileProps[] {
  const cpu = report.cpu.available ? report.cpu.usage_percent : null;
  const memory = report.memory.available ? report.memory.used_percent : null;
  const disks = report.storage.available ? report.storage.disks.filter((d) => d.available && d.used_percent !== null) : [];
  const fullest = disks.reduce<(typeof disks)[number] | undefined>((top, d) => !top || (d.used_percent ?? 0) > (top.used_percent ?? 0) ? d : top, undefined);
  const disk = fullest?.used_percent ?? (report.storage.available ? report.storage.used_percent : null);
  const seconds = report.uptime.available ? report.uptime.seconds : null;
  const cpuMeter = meter("cpu", cpu), memoryMeter = meter("memory", memory), diskMeter = meter("disk", disk), up = uptimeReading(seconds);
  return [
    { label: "CPU", value: percent(cpu), tone: cpuMeter.tone, word: cpu === null ? report.cpu.reason || "First reading is collecting…" : cpuMeter.word, testId: "cpu-usage", raw: cpu },
    { label: "Memory", value: percent(memory), tone: memoryMeter.tone, word: memory === null ? report.memory.reason || "Not measured" : `${memoryMeter.word} · ${bytes(report.memory.used_bytes)} of ${bytes(report.memory.total_bytes)}`, testId: "memory-usage", raw: memory },
    { label: "Disk in use", value: percent(disk), tone: diskMeter.tone, word: disk === null ? report.storage.reason || "Not measured" : `${diskMeter.word} · ${bytes(fullest?.free_bytes ?? report.storage.free_bytes)} free`, to: "/server/storage", testId: "storage-usage", raw: disk },
    { label: "Uptime", value: uptime(seconds), tone: up.tone, word: seconds === null ? report.uptime.reason || "Not measured" : up.word, testId: "server-uptime", raw: seconds },
  ];
}

function paths(samples: ServerSample[], key: "cpu_usage_percent" | "memory_used_percent", x: (s: ServerSample) => number) {
  let open = false;
  return samples.map((sample) => {
    const value = sample[key];
    if (value === null) { open = false; return ""; }
    const command = open ? "L" : "M";
    open = true;
    return `${command}${x(sample).toFixed(2)},${(200 - value * 1.65).toFixed(2)}`;
  }).join(" ");
}

const sampleCount = new Intl.PluralRules();
export const samples = (n: number) => `${n.toLocaleString(globalThis.panelLocale)} ${sampleCount.select(n) === "one" ? "sample" : "samples"}`;

export function ResourceChart({ report, range, setRange }: { report: ServerReport; range: string; setRange: (v: string) => void }) {
  const [box, width] = useChartWidth();
  const compact = width < 480;
  const history = report.history;
  const start = history.length ? Date.parse(history[0].sampled_at) : Date.parse(report.sampled_at);
  const end = history.length ? Date.parse(history.at(-1)!.sampled_at) : start;
  const left = 44, right = width - 4;
  const x = (sample: ServerSample) => left + (end === start ? 0.5 : (Date.parse(sample.sampled_at) - start) / (end - start)) * (right - left);
  const chartTime = (timestamp: string | number) => time(timestamp, end - start < 120000);
  const hasValues = history.some((s) => s.cpu_usage_percent !== null || s.memory_used_percent !== null);
  const axis = new Intl.NumberFormat(globalThis.panelLocale, { style: "percent" });
  return <section className={`${panel} min-w-0`} aria-labelledby="activity-heading">
    <div className="flex flex-wrap items-center justify-between gap-3 p-4 md:px-6">
      <h2 id="activity-heading">CPU and memory</h2>
      <Segments label="Chart time range" value={range} onChange={setRange} options={rangeSegments} />
    </div>
    <div ref={box} className="px-4 md:px-6">
      {/* The chart's own coordinates are left-to-right; the page around it follows the reading direction. */}
      <svg className="block h-auto w-full [direction:ltr]" viewBox={`0 24 ${width} 210`} role="img" aria-labelledby="activity-title activity-description">
        <title id="activity-title">CPU and memory use</title>
        <desc id="activity-description">{samples(history.length)}, one every {report.collector.interval_seconds} seconds. {history.length ? `From ${chartTime(history[0].sampled_at)} to ${chartTime(history.at(-1)!.sampled_at)}.` : "History is collecting."} Gaps are readings that were not available.</desc>
        {[0, 25, 50, 75, 100].map((value) => <g key={value}>
          <line className={chartGrid} x1={left} x2={right} y1={200 - value * 1.65} y2={200 - value * 1.65} />
          <text className={chartText} x={left - 10} y={204 - value * 1.65} textAnchor="end">{axis.format(value / 100)}</text>
        </g>)}
        {[0, 1, 2, 3, 4].map((index) => <g key={index}>
          <line className={chartGrid} x1={left + index * (right - left) / 4} x2={left + index * (right - left) / 4} y1="35" y2="200" />
          {history.length > 1 && (!compact || index % 2 === 0) && <text className={chartText} x={left + index * (right - left) / 4} y="226" textAnchor={index === 0 ? "start" : index === 4 ? "end" : "middle"}>{chartTime(start + (end - start) * index / 4)}</text>}
        </g>)}
        <g data-testid="cpu-chart" className="text-(--chart-primary)">
          <path d={paths(history, "cpu_usage_percent", x)} fill="none" stroke="currentColor" strokeWidth="2" vectorEffect="non-scaling-stroke" />
          {history.map((s) => s.cpu_usage_percent === null ? null : <circle key={s.sampled_at} cx={x(s)} cy={200 - s.cpu_usage_percent * 1.65} r={history.length === 1 ? 3 : 2} fill="currentColor"><title>{chartTime(s.sampled_at)} · CPU {percent(s.cpu_usage_percent)}</title></circle>)}
        </g>
        <g data-testid="memory-chart" className="text-(--chart-memory)">
          <path d={paths(history, "memory_used_percent", x)} fill="none" stroke="currentColor" strokeWidth="2" vectorEffect="non-scaling-stroke" />
          {history.map((s) => s.memory_used_percent === null ? null : <circle key={s.sampled_at} cx={x(s)} cy={200 - s.memory_used_percent * 1.65} r={history.length === 1 ? 3 : 2} fill="currentColor"><title>{chartTime(s.sampled_at)} · Memory {percent(s.memory_used_percent)}</title></circle>)}
        </g>
        {!hasValues && <text x={(left + right) / 2} y="126" textAnchor="middle" className="fill-muted-foreground text-xs">Waiting for the first readings…</text>}
      </svg>
    </div>
    <ChartLegend first="CPU" second="Memory" />
    <div className="px-3 pt-2 pb-3 text-center text-xs text-muted-foreground">{samples(history.length)} since the panel started</div>
  </section>;
}

// Label and value in a details list: the label starts the row, the value ends it.
export function DetailRow({ label, icon, children }: { label: string; icon?: ReactNode; children: ReactNode }) {
  return <div className="flex items-start justify-between gap-3 border-t border-border py-3 text-sm">
    <dt className="flex items-center gap-2 text-muted-foreground [&_svg]:size-4 [&_svg]:text-foreground">{icon}{label}</dt>
    <dd className="max-w-[55%] text-end wrap-anywhere text-foreground">{children}</dd>
  </div>;
}

// A long name (a service, a volume) may wrap after its dots, dashes, slashes and
// underscores, not in the middle of a word.
export function breakable(text: string): ReactNode {
  return text.split(/(?<=[._/-])/).map((part, index) => <Fragment key={index}>{index > 0 && <wbr />}{part}</Fragment>);
}

const managerName = (manager: ServicesReport["manager"]) => manager === "windows-scm" ? "Windows service manager" : manager === "systemd" ? "systemd" : "service manager";
const startMode = (mode: ServiceItem["start_type"]) => ({ automatic: "Starts with the server", manual: "Starts when asked", disabled: "Turned off", unknown: "Not reported" })[mode];

// One service: the row is the button that opens its facts.
// model: what an admin can do with it, for a service the Panel helper knows.
function ServiceRow({ item, title, software, hosting, open, onToggle, sampledAt, manager, model }: { item: ServiceItem; title: string; software?: string; hosting: boolean; open: boolean; onToggle: () => void; sampledAt: string; manager: ServicesReport["manager"]; model?: HostingServicesModel }) {
  const detailId = useId();
  const state = serviceReading(item.status, hosting);
  const known = model?.data?.items.find((service) => service.unit === item.name);
  const last = known && model?.data && lastRestart(model.data, known.id);
  const facts: [string, ReactNode][] = [
    ["Unit", <span translate="no" className="font-mono">{item.name}</span>], ["Start", startMode(item.start_type)],
    ...(known?.since ? [["Running since", dateLabel(known.since)] as [string, ReactNode]] : []),
    ...(last ? [["Last restart from the panel", restartWords(last, dateLabel(last.at))] as [string, ReactNode]] : []),
    ["Read", <>{dateLabel(sampledAt)} from {managerName(manager)}</>],
  ];
  return <li className="min-w-0 border-t border-border" data-testid={hosting ? "hosting-service" : "service-row"} data-state={item.status}>
    <div className="flex min-w-0 items-center">
      <button type="button" onClick={onToggle} aria-expanded={open} aria-controls={detailId}
        className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-3 px-4 py-2 text-start text-sm transition-colors hover:bg-muted focus-visible:relative focus-visible:-outline-offset-2 pointer-coarse:min-h-11 md:px-6">
        <span className="flex min-w-0 flex-wrap items-baseline gap-x-2">
          <span className="font-medium wrap-break-word text-foreground">{hosting ? title : breakable(title)}</span>
          {software && <span className="text-xs text-muted-foreground" translate="no">{software}</span>}
        </span>
        {state.tone === "warning" || state.tone === "danger" ? <StatusLight tone={state.tone} label={state.word} /> : <span className="text-muted-foreground">{state.word}</span>}
        <ChevronDown className={`size-4 text-muted-foreground transition-transform ${open ? "rotate-180" : ""}`} aria-hidden="true" />
      </button>
      {model && known && <ServiceActions service={known} model={model} />}
    </div>
    <div id={detailId} hidden={!open} className="px-4 pb-3 md:px-6">
      <dl className="grid grid-cols-1 gap-3 rounded-lg bg-muted p-3 @sm:grid-cols-3" aria-label={`Facts for ${title}`}>
        {facts.map(([label, value]) => <div key={label} className="flex min-w-0 flex-col gap-1">
          <dt className="text-xs text-muted-foreground">{label}</dt><dd className="text-sm wrap-anywhere text-foreground">{value}</dd>
        </div>)}
      </dl>
    </div>
  </li>;
}

// The services websites run on, then every other unit of the server.
export function ServiceInventory({ report, query, setQuery, filter, setFilter }: { report: ServicesReport; query: string; setQuery: (q: string) => void; filter: string; setFilter: (f: string) => void }) {
  const [open, setOpen] = useState<string>();
  const [page, setPage] = useState(0);
  const { hosting, other } = splitServices(report.items);
  const toggle = (id: string) => setOpen((current) => current === id ? undefined : id);
  const model = useHostingServices();
  const filtered = other.filter((s) => (filter === "all" || s.status === filter) && `${s.name} ${s.display_name}`.toLowerCase().includes(query.toLowerCase().trim()));
  const pageSize = 25;
  const pageCount = Math.max(1, Math.ceil(filtered.length / pageSize));
  const currentPage = Math.min(page, pageCount - 1);
  const visible = filtered.slice(currentPage * pageSize, (currentPage + 1) * pageSize);
  const searching = Boolean(query.trim()) || filter !== "all";
  if (!report.available) return <Alert variant="warning">
    <Server aria-hidden="true" />
    <AlertTitle>The service list is not available</AlertTitle>
    <AlertDescription className="flex flex-col gap-2">
      <div className="text-foreground">The panel could not read this server's {managerName(report.manager)}. It asks again every 30 seconds.</div>
      {report.reason && <TechnicalDetails>{report.reason}</TechnicalDetails>}
    </AlertDescription>
  </Alert>;
  return <div className="@container flex min-w-0 flex-col gap-4" data-testid="service-inventory" data-sampled-at={report.sampled_at}>
    <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="hosting-services-heading">
      <h2 id="hosting-services-heading" className="px-4 py-3 md:px-6">Hosting services</h2>
      {model.change.notice && <div className="px-4 pb-3 md:px-6"><span data-testid="service-outcome"><StatusLight tone="success" label={model.change.notice} /></span></div>}
      {hosting.length ? <ul role="list">
        {hosting.map((h) => <ServiceRow key={h.item.id} item={h.item} title={h.title} software={h.software} hosting open={open === h.item.id} onToggle={() => toggle(h.item.id)} sampledAt={report.sampled_at} manager={report.manager} model={model} />)}
      </ul> : <div className="border-t border-border px-4 py-3 text-sm text-muted-foreground md:px-6">None of the usual hosting services is in the list.</div>}
      {model.problem && <div className="border-t border-border p-4 md:px-6"><ProblemAlert problem={model.problem} onRetry={model.retry} testId="hosting-services-problem" /></div>}
    </section>
    <RestartDialog model={model} />
    <div aria-live="polite" className="sr-only">{model.change.notice}</div>
    <Disclosure open={searching || undefined} className={`${panel} overflow-hidden [&>summary]:ms-0 [&>summary]:px-4 [&>summary]:py-3 md:[&>summary]:px-6`} bodyClassName="mt-0 max-w-none gap-0 ps-0 text-foreground"
      label={<h2 className="inline text-base text-foreground">Other services <span className="font-normal text-muted-foreground tabular-nums">{other.length.toLocaleString(globalThis.panelLocale)}</span></h2>}>
      <div className="flex flex-wrap items-center gap-3 border-t border-border p-4 md:px-6">
        <div className="relative min-w-0 flex-1 basis-56">
          <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <Input type="search" name="service-search" autoComplete="off" spellCheck={false} aria-label="Search services" placeholder="Search services…" className="ps-9" value={query} onChange={(e) => { setQuery(e.target.value); setPage(0); }} />
        </div>
        <Segments label="Service state" value={filter} onChange={(v) => { setFilter(v); setPage(0); }} options={[{ value: "all", label: "All" }, { value: "running", label: "Running" }, { value: "stopped", label: "Stopped" }]} />
      </div>
      {report.truncated && <div className="px-4 pb-3 md:px-6 text-sm text-muted-foreground">The service manager listed only its first {report.items.length.toLocaleString(globalThis.panelLocale)} services.</div>}
      {visible.length > 0 && <ul role="list" className="grid">
        {visible.map((s) => <ServiceRow key={s.id} item={s} title={s.display_name || s.name} hosting={false} open={open === s.id} onToggle={() => toggle(s.id)} sampledAt={report.sampled_at} manager={report.manager} />)}
      </ul>}
      {!filtered.length && <Empty className="border-t border-border py-8">
        <EmptyHeader>
          <EmptyTitle><h3>{other.length ? "No matching services" : "No other services"}</h3></EmptyTitle>
          {other.length > 0 && <EmptyDescription>Try another name, or choose All.</EmptyDescription>}
        </EmptyHeader>
        {other.length > 0 && <EmptyContent><Button variant="outline" onClick={() => { setQuery(""); setFilter("all"); setPage(0); }}>Clear the search</Button></EmptyContent>}
      </Empty>}
      {pageCount > 1 && <nav className="flex flex-wrap items-center justify-between gap-3 border-t border-border px-4 py-3 md:px-6 text-xs text-muted-foreground" aria-label="Service pages">
        <span className="tabular-nums">{(currentPage * pageSize + 1).toLocaleString(globalThis.panelLocale)}–{Math.min((currentPage + 1) * pageSize, filtered.length).toLocaleString(globalThis.panelLocale)} of {filtered.length.toLocaleString(globalThis.panelLocale)}</span>
        <span className="flex items-center gap-2">
          <Button size="sm" variant="ghost" disabled={currentPage === 0} onClick={() => setPage(currentPage - 1)}>Previous<span className="sr-only"> services</span></Button>
          <span className="tabular-nums">{currentPage + 1} / {pageCount}</span>
          <Button size="sm" variant="ghost" disabled={currentPage + 1 === pageCount} onClick={() => setPage(currentPage + 1)}>Next<span className="sr-only"> services</span></Button>
        </span>
      </nav>}
    </Disclosure>
  </div>;
}

// Server, its first tab: whether it is fine in one line, what needs a look,
// the readings, the hosting services, the rest folded away, and the CPU and
// memory chart. second is the second name server, where there is one.
export function ServerOverview({ report, services, second, range, setRange, query, setQuery, filter, setFilter }: { report?: ServerReport; services?: ServicesReport; second?: ReactNode; range: string; setRange: (v: string) => void; query: string; setQuery: (q: string) => void; filter: string; setFilter: (f: string) => void }) {
  const figures = report ? serverFigures(report) : [];
  const said = report && verdict(figures, services?.available ? splitServices(services.items).hosting : undefined, !services?.truncated);
  return <div className="flex min-w-0 flex-col gap-6">
    {said && <div className="flex min-w-0 flex-col gap-2" data-testid="server-verdict" data-tone={said.tone}>
      <h2 className="flex items-center gap-2"><StatusLight tone={said.tone} label={said.title} /></h2>
      {said.looks.length > 0 && <ul role="list" className={`${panel} divide-y divide-border px-4 md:px-6`} aria-label="What needs a look">
        {said.looks.map((look) => <li key={look.key} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-3 text-sm">
          <StatusLight tone={look.tone} label={look.text} />
          {look.to && <Link to={look.to} className="font-medium text-primary underline-offset-4 hover:underline">See the disks</Link>}
        </li>)}
      </ul>}
    </div>}
    {second}
    {report && <div className="flex flex-col gap-3">
      <ReadingRows figures={figures} label="This server's readings" testId="server-overview" sampledAt={report.sampled_at} />
      {report.collector.status !== "available" && <CollectorNotice>{report.collector.status === "partial" ? "Some readings are not available." : "No readings are available."} {report.collector.reasons.join(" ")}</CollectorNotice>}
    </div>}
    {services && <ServiceInventory report={services} query={query} setQuery={setQuery} filter={filter} setFilter={setFilter} />}
    {report && <ResourceChart report={report} range={range} setRange={setRange} />}
  </div>;
}
