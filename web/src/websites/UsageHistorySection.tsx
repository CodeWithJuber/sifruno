import { useId, useState } from "react";
import { cn } from "cn";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { formatBytes } from "@/lib/format";
import { chartSentence, chartTop, chartWords, getUsageHistory, recordedSince, slots, slotWords, usageHistoryFailed, usageRanges } from "@/lib/usage-history";
import type { Kind, Slot, UsageRange } from "@/lib/usage-history";
import { useRead } from "./state";

// The Overview's disk use and traffic, a bar for each day or month: how much
// the website sent and how its disk use grew. The words are in
// lib/usage-history.ts.

const ranges: UsageRange[] = ["days", "months"];

export function UsageHistorySection({ accountId }: { accountId: string }) {
  const ids = useId();
  const [range, setRange] = useState<UsageRange>("days");
  const { data, problem, retry } = useRead(undefined, (signal) => getUsageHistory(accountId, { signal }), usageHistoryFailed);
  const recorded = Boolean(data && (data.days.length > 0 || data.months.length > 0));
  return <section className="min-w-0 rounded-lg border border-border bg-card p-4 md:p-5" aria-labelledby={`${ids}-heading`} data-testid="usage-history">
    <Tabs value={range} onValueChange={(value) => setRange(value as UsageRange)} className="gap-4">
      <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
        <h3 id={`${ids}-heading`}>Disk and traffic over time</h3>
        {recorded && <TabsList aria-label="Time shown for disk and traffic">
          {ranges.map((r) => <TabsTrigger key={r} value={r} data-testid={`usage-history-${r}`}>{usageRanges[r].label}</TabsTrigger>)}
        </TabsList>}
      </div>
      {problem && <ProblemAlert problem={problem} onRetry={retry} testId="usage-history-problem" />}
      {!data && !problem && <div aria-busy="true"><span className="sr-only">Loading disk use and traffic by day</span><Skeleton className="h-24 w-full" /></div>}
      {data && !recorded && <div className="text-sm text-foreground" data-testid="usage-history-empty">Nothing is recorded yet. The server is asked every 15 minutes, and today shows here after the first answer.</div>}
      {data && recorded && ranges.map((r) => <TabsContent key={r} value={r} className="flex flex-col gap-4">
        <Charts list={slots(data, r)} since={data.since} range={r} />
      </TabsContent>)}
    </Tabs>
    {recorded && <Disclosure label="What is counted" className="mt-1">
      <div className="flex flex-col gap-2" data-testid="usage-history-counted">
        <p>Traffic is what the website sent to its visitors: pages, pictures and downloads. Email, backups and SFTP are not in it.</p>
        <p>The server is asked every 15 minutes, and its clock says which day it is. Disk used is the day's last reading, and the month's highest. What is sent after the last time it was asked in a month is missing: minutes as a rule, more if the panel was off then.</p>
      </div>
    </Disclosure>}
  </section>;
}

function Charts({ list, since: first, range }: { list: Slot[]; since?: string; range: UsageRange }) {
  // The day under the pointer, in both charts at once.
  const [active, setActive] = useState<string>();
  const since = recordedSince(list, first);
  const rows = list.filter((s) => s.disk !== undefined).reverse();
  return <>
    <div className="grid gap-6 md:grid-cols-2" onPointerLeave={() => setActive(undefined)}>
      <Bars kind="traffic" title="Traffic" list={list} range={range} active={active} onActive={setActive} />
      <Bars kind="disk" title="Disk used" list={list} range={range} active={active} onActive={setActive} />
    </div>
    {since && <div className="text-sm text-muted-foreground" data-testid="usage-history-since">{since}</div>}
    <Disclosure label={<span data-testid={`usage-history-numbers-${range}`}>Show the numbers</span>} bodyClassName="max-w-none ps-0 text-foreground">
      <div className="overflow-x-auto" tabIndex={0} role="region" aria-label={`Disk use and traffic ${usageRanges[range].over}, in numbers`}>
        <table className="w-full border-collapse text-xs tabular-nums sm:text-sm" data-testid={`usage-history-table-${range}`}>
          <caption className="sr-only">Disk use and traffic {usageRanges[range].over}, newest first</caption>
          <thead><tr className="border-b border-border text-muted-foreground">
            <th scope="col" className="py-1 pe-3 text-start font-medium">{usageRanges[range].column}</th>
            <th scope="col" className="py-1 pe-3 text-start font-medium">Traffic</th>
            <th scope="col" className="py-1 text-start font-medium">{range === "days" ? "Disk used" : "Disk used, highest"}</th>
          </tr></thead>
          <tbody>{rows.map((s) => <tr key={s.key} className="border-b border-border align-top last:border-0">
            <th scope="row" className="py-1 pe-3 text-start font-normal text-foreground">{s.long}</th>
            <td className="py-1 pe-3">{s.traffic === undefined ? "Not recorded" : <><bdi>{formatBytes(s.traffic)}</bdi>{s.note && <span className="text-muted-foreground">, {s.note}</span>}</>}</td>
            <td className="py-1"><bdi>{formatBytes(s.disk ?? 0)}</bdi></td>
          </tr>)}</tbody>
        </table>
      </div>
    </Disclosure>
  </>;
}

// One row of bars from 0 up. The pointer's day takes the place of the sum in
// the words above; the table below has every number without a pointer.
function Bars({ kind, title, list, range, active, onActive }: { kind: Kind; title: string; list: Slot[]; range: UsageRange; active?: string; onActive: (key: string) => void }) {
  const top = chartTop(list, kind);
  const pointed = list.find((s) => s.key === active);
  return <figure className="m-0 flex min-w-0 flex-col gap-2" data-testid={`usage-history-chart-${kind}-${range}`}>
    <figcaption className="flex flex-wrap items-baseline justify-between gap-x-4 text-sm">
      <span className="font-medium text-foreground">{title}</span>
      <span className="text-muted-foreground tabular-nums" aria-hidden="true" data-testid={`usage-history-words-${kind}-${range}`}>{pointed ? slotWords(pointed, kind) : chartWords(list, kind, range)}</span>
      <span className="sr-only">{chartSentence(list, kind, range)}</span>
    </figcaption>
    <div className="flex flex-col gap-1" aria-hidden="true">
      <span className="text-xs leading-none text-muted-foreground tabular-nums">{formatBytes(top)}</span>
      <div className="flex h-24 border-y border-border">
        {list.map((s) => {
          const value = s[kind];
          return <div key={s.key} className="flex h-full min-w-0 flex-1 items-end justify-center px-px" onPointerEnter={() => onActive(s.key)} onPointerDown={() => onActive(s.key)}>
            {value !== undefined && value > 0 && <div className={cn("min-h-0.5 w-full max-w-6 rounded-t-[4px] bg-primary forced-colors:bg-[Highlight]", pointed && pointed !== s && "opacity-40")} style={{ height: `${Math.min(100, value / top * 100)}%` }} />}
          </div>;
        })}
      </div>
      <div className="flex justify-between text-xs text-muted-foreground"><span>{list[0]?.label}</span><span>{usageRanges[range].end}</span></div>
    </div>
  </figure>;
}
