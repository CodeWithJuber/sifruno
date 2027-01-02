import { useId, useState } from "react";
import { ChevronDown, HardDrive } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Progress } from "@/components/ui/progress";
import { bytes, chartGrid, ChartLegend, chartText, CollectorNotice, DetailRow, panel, ReadingRows, percent, rangeSegments, samples, Segments } from "@/Dashboard";
import type { FigureTileProps } from "@/Dashboard";
import { dateLabel } from "@/lib/api";
import type { ServerReport, ServerSample } from "@/lib/api";
import { useChartWidth } from "@/hooks/use-chart-width";
import { meter } from "@/shell/server-model";
import { StatusLight } from "@/components/ui/status-light";

// Server › Storage and Server › Network: the server's readings, each with
// what it means, in the same pieces as Home and the Server tab.

type Disk = ServerReport["storage"]["disks"][number];
const reading = (available: boolean, value: number | null) => available ? value : null;
const rate = (value: number | null) => value === null ? "Unavailable" : value > 0 && value < 1 ? `${value.toLocaleString(globalThis.panelLocale, { maximumSignificantDigits: 3 })}\u00a0B/s` : `${bytes(value)}/s`;
const diskName = (disk: Disk, index: number) => disk.label || `Disk ${index + 1}`;

// One disk: the row is the button that opens its facts.
function DiskRow({ disk, index, sampledAt, open, onToggle }: { disk: Disk; index: number; sampledAt: string; open: boolean; onToggle: () => void }) {
  const detailId = useId();
  const used = reading(disk.available, disk.used_percent);
  const state = meter("disk", used);
  const name = diskName(disk, index);
  return <li className="border-t border-border first:border-t-0" data-testid="volume-row" data-volume-id={disk.id}>
    <button type="button" onClick={onToggle} aria-expanded={open} aria-controls={detailId}
      className="grid w-full grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-2 px-4 py-3 md:px-6 text-start text-sm transition-colors hover:bg-muted focus-visible:relative focus-visible:-outline-offset-2 md:grid-cols-[minmax(0,12rem)_minmax(0,1fr)_auto_auto]">
      <span className="flex min-w-0 items-center gap-2 font-medium text-foreground"><HardDrive className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" /><span className="wrap-anywhere">{name}</span></span>
      <span className="col-span-2 row-start-2 flex min-w-0 flex-col gap-1 md:col-span-1 md:row-start-auto">
        {used !== null && <Progress value={used} aria-label={`${name} in use`} className={state.tone === "danger" ? "**:data-[slot=progress-indicator]:bg-destructive" : state.tone === "warning" ? "**:data-[slot=progress-indicator]:bg-warning" : undefined} />}
        <span className="text-xs text-muted-foreground tabular-nums">{used === null ? disk.reason || "Not measured" : `${percent(used)} of ${bytes(reading(disk.available, disk.total_bytes))} · ${bytes(reading(disk.available, disk.free_bytes))} free`}</span>
      </span>
      <StatusLight tone={state.tone} label={state.word} />
      <ChevronDown className={`hidden size-4 text-muted-foreground transition-transform md:block ${open ? "rotate-180" : ""}`} aria-hidden="true" />
    </button>
    <div id={detailId} hidden={!open} className="px-4 pb-3 md:px-6" data-testid="volume-details">
      <dl className="grid grid-cols-1 gap-3 rounded-lg bg-muted p-3 @sm:grid-cols-2 @2xl:grid-cols-4" aria-label={`Facts for ${name}`}>
        {([["Size", bytes(reading(disk.available, disk.total_bytes))], ["In use", bytes(reading(disk.available, disk.used_bytes))], ["Free", bytes(reading(disk.available, disk.free_bytes))],
          ["Read", <time dateTime={sampledAt}>{dateLabel(sampledAt)}</time>], ["Volume", <span translate="no" className="font-mono">{disk.id}</span>]] as const).map(([label, value]) => <div key={label} className="flex min-w-0 flex-col gap-1">
          <dt className="text-xs text-muted-foreground">{label}</dt><dd className="text-sm wrap-anywhere text-foreground tabular-nums">{value}</dd>
        </div>)}
      </dl>
    </div>
  </li>;
}

export function Storage({ report }: { report: ServerReport }) {
  const [open, setOpen] = useState<string>();
  const storage = report.storage;
  // The fullest disk first: that is the one to act on.
  const disks = storage.disks.map((disk, index) => ({ disk, index })).sort((a, b) => (reading(b.disk.available, b.disk.used_percent) ?? -1) - (reading(a.disk.available, a.disk.used_percent) ?? -1));
  const used = reading(storage.available, storage.used_percent);
  const figures: FigureTileProps[] = [
    { label: "In use, all disks", value: percent(used), ...((m) => ({ tone: m.tone, word: m.word }))(meter("disk", used)), testId: "storage-used", raw: reading(storage.available, storage.used_bytes) },
    { label: "Free, all disks", value: bytes(reading(storage.available, storage.free_bytes)), word: `of ${bytes(reading(storage.available, storage.total_bytes))}`, testId: "storage-free", raw: reading(storage.available, storage.free_bytes) },
  ];
  return <div className="@container flex min-w-0 flex-col gap-6" data-testid="storage-page" data-sampled-at={report.sampled_at}>
    <ReadingRows figures={figures} label="Disk space" />
    {(!storage.available || storage.reason) && <CollectorNotice>{storage.reason || "Disk readings are not available."}</CollectorNotice>}
    <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="volumes-heading">
      <h2 id="volumes-heading" className="px-4 pt-4 pb-3 md:px-6">Disks <span className="font-normal text-muted-foreground tabular-nums">{storage.disks.length}</span></h2>
      {disks.length ? <ul role="list" className="border-t border-border">
        {disks.map(({ disk, index }) => <DiskRow key={disk.id} disk={disk} index={index} sampledAt={report.sampled_at} open={open === disk.id} onToggle={() => setOpen((current) => current === disk.id ? undefined : disk.id)} />)}
      </ul> : <Empty className="border-t border-border py-8" role="status">
        <EmptyHeader>
          <EmptyTitle><h3>No disks reported</h3></EmptyTitle>
          <EmptyDescription>{storage.reason || "The server reported no disks."}</EmptyDescription>
        </EmptyHeader>
      </Empty>}
    </section>
  </div>;
}

type RateKey = "network_rx_bytes_per_second" | "network_tx_bytes_per_second";
function NetworkChart({ report, range, setRange }: { report: ServerReport; range: string; setRange: (v: string) => void }) {
  const [box, width] = useChartWidth();
  const left = 72, right = width - 4;
  const history = report.history;
  const start = history.length ? Date.parse(history[0].sampled_at) : Date.parse(report.sampled_at), end = history.length ? Date.parse(history.at(-1)!.sampled_at) : start;
  const values = history.flatMap((s) => [s.network_rx_bytes_per_second, s.network_tx_bytes_per_second]).filter((v): v is number => v !== null);
  const maximum = Math.max(1, ...values);
  const x = (s: ServerSample) => left + (end === start ? 0.5 : (Date.parse(s.sampled_at) - start) / (end - start)) * (right - left);
  const y = (v: number) => 172 - v / maximum * 156;
  const path = (key: RateKey) => {
    let open = false;
    return history.map((s) => { const value = s[key]; if (value === null) { open = false; return ""; } const command = open ? "L" : "M"; open = true; return `${command}${x(s).toFixed(2)},${y(value).toFixed(2)}`; }).join(" ");
  };
  const time = (v: number) => new Intl.DateTimeFormat(globalThis.panelLocale, { hour: "numeric", minute: "2-digit", second: "2-digit" }).format(new Date(v));
  return <section className={`${panel} min-w-0`} aria-labelledby="network-activity-heading">
    <div className="flex flex-wrap items-center justify-between gap-3 p-4 md:px-6"><h2 id="network-activity-heading">Traffic</h2><Segments label="Network chart time range" testId="network-range" value={range} onChange={setRange} options={rangeSegments} /></div>
    <div ref={box} className="px-4 md:px-6">
      {/* The chart's own coordinates are left-to-right; the page around it follows the reading direction. */}
      <svg className="block h-auto w-full [direction:ltr]" viewBox={`0 0 ${width} 208`} role="img" aria-labelledby="network-chart-title network-chart-description"><title id="network-chart-title">Received and sent traffic</title><desc id="network-chart-description">{samples(history.length)}. Gaps are readings that were not available. The scale follows the highest rate.</desc>
        {[0, 0.5, 1].map((fraction) => <g key={fraction}><line className={chartGrid} x1={left} x2={right} y1={y(maximum * fraction)} y2={y(maximum * fraction)} /><text className={chartText} x={left - 10} y={y(maximum * fraction) + 4} textAnchor="end">{rate(maximum * fraction)}</text></g>)}
        {history.length > 1 && [0, 0.5, 1].map((fraction) => <text className={chartText} key={fraction} x={left + fraction * (right - left)} y="198" textAnchor={fraction === 0 ? "start" : fraction === 1 ? "end" : "middle"}>{time(start + (end - start) * fraction)}</text>)}
        {(["network_rx_bytes_per_second", "network_tx_bytes_per_second"] as const).map((key, index) => <g key={key} className={index ? "text-(--chart-memory)" : "text-(--chart-primary)"} data-testid={index ? "network-tx-chart" : "network-rx-chart"}><path d={path(key)} fill="none" stroke="currentColor" strokeWidth="2" vectorEffect="non-scaling-stroke" />{history.map((s) => s[key] === null ? null : <circle key={s.sampled_at} cx={x(s)} cy={y(s[key])} r={history.length === 1 ? 3 : 2} fill="currentColor"><title>{time(Date.parse(s.sampled_at))} · {index ? "Sent" : "Received"} {rate(s[key])}</title></circle>)}</g>)}
        {!values.length && <text className="fill-muted-foreground text-xs" x={(left + right) / 2} y="100" textAnchor="middle">Waiting for the first rates…</text>}
      </svg>
    </div>
    <ChartLegend first="Received" second="Sent" />
    <div className="px-3 pt-2 pb-3 text-center text-xs text-muted-foreground">{samples(history.length)} since the panel started</div>
  </section>;
}

export function NetworkResources({ report, range, setRange }: { report: ServerReport; range: string; setRange: (v: string) => void }) {
  const network = report.network;
  const rx = reading(network.available, network.rx_bytes_per_second), tx = reading(network.available, network.tx_bytes_per_second), received = reading(network.available, network.bytes_received), sent = reading(network.available, network.bytes_sent);
  const live = (v: number | null) => v === null ? { tone: "neutral" as const, word: "Measuring…" } : { tone: "success" as const, word: "Now" };
  const figures: FigureTileProps[] = [
    { label: "Receiving", value: rate(rx), ...live(rx), testId: "network-rx-rate", raw: rx },
    { label: "Sending", value: rate(tx), ...live(tx), testId: "network-tx-rate", raw: tx },
    { label: "Received", value: bytes(received), word: "Since the server started", testId: "network-received", raw: received },
    { label: "Sent", value: bytes(sent), word: "Since the server started", testId: "network-sent", raw: sent },
  ];
  return <div className="@container flex min-w-0 flex-col gap-6" data-testid="network-page" data-sampled-at={report.sampled_at}>
    <div className="flex flex-col gap-3">
      <ReadingRows figures={figures} label="Network traffic" />
      {(!network.available || network.reason) && <CollectorNotice>{network.reason || "Network readings are not available."}</CollectorNotice>}
    </div>
    <NetworkChart report={report} range={range} setRange={setRange} />
    <Disclosure label="How these are measured" bodyClassName="ps-0">
      <dl className={`${panel} max-w-xl px-4`}>
        <DetailRow label="Scope">All network interfaces together</DetailRow>
        <DetailRow label="Reading every">{new Intl.NumberFormat(globalThis.panelLocale, { style: "unit", unit: "second", unitDisplay: "long" }).format(report.collector.interval_seconds)}</DetailRow>
        <DetailRow label="Readings kept">{report.history.length.toLocaleString(globalThis.panelLocale)}</DetailRow>
        <DetailRow label="Totals">From the server's start, not a billing month</DetailRow>
        <DetailRow label="Collector"><span translate="no">{report.collector.name} {report.collector.version}</span></DetailRow>
      </dl>
    </Disclosure>
  </div>;
}
