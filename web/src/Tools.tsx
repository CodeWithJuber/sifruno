import { History, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { dateLabel, usd } from "@/lib/api";
import type { BudgetReport, TrailReport } from "@/lib/api";
import { panel, TechnicalDetails } from "@/Dashboard";

// Activity's recovery checkpoints (copies of website files taken before a
// change, so it can be undone; not the record of who changed what, which
// is shell/Activity.tsx) and Settings (the AI spending limit). Coloured text uses div or span: the base styles make
// <p> muted.

const card = `${panel} flex min-w-0 flex-col gap-4 p-4 md:p-6`;

export function Trail({ report }: { report: TrailReport }) {
  return <div className="flex w-full min-w-0 flex-col gap-4">
    <section className={card} aria-labelledby="trail-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="trail-heading">Recovery checkpoints</h2>
        <Badge variant="outline" className="tabular-nums">{report.items.length.toLocaleString()}</Badge>
      </div>
      <div className="-mt-2 text-sm text-muted-foreground">Encrypted copies of website files, kept before a change so it can be undone. For who changed what, see the list above.</div>
      {report.items.length ? <ul role="list" className="flex flex-col">
        {report.items.map((item) => <li key={item.id} className="flex flex-col gap-1 border-t border-border py-3 first:border-t-0 first:pt-0 last:pb-0">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-sm font-medium wrap-anywhere">{item.reason}</h3>
            <Badge variant="outline">{item.state}</Badge>
          </div>
          <div className="text-xs text-muted-foreground"><span translate="no">{item.actor}</span> · {dateLabel(item.created)} · {item.files.toLocaleString()} {item.files === 1 ? "file" : "files"}</div>
          <TechnicalDetails>{`Change ${item.id}\nParent ${item.parent || "none (first checkpoint)"}`}</TechnicalDetails>
        </li>)}
      </ul> : <Empty className="py-6">
        <EmptyHeader>
          <EmptyMedia variant="icon"><History aria-hidden="true" /></EmptyMedia>
          <EmptyTitle><h3>No checkpoints yet</h3></EmptyTitle>
          <EmptyDescription>Changes made with a checkpoint on the server show here.</EmptyDescription>
        </EmptyHeader>
      </Empty>}
    </section>
    <details className="text-sm">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">How undoing a change works</summary>
      <ul role="list" className="mt-2 flex max-w-2xl list-disc flex-col gap-1 ps-6 text-foreground marker:text-muted-foreground">
        <li>A checkpoint keeps an encrypted copy of each file before it changes, with who changed it and why.</li>
        <li>Undo checks the files as they are now and stops if they changed since.</li>
        <li>It covers the files chosen for the checkpoint only. It is not a backup.</li>
      </ul>
    </details>
  </div>;
}

// "2026-12" as "December 2026" in the reader's language.
function monthName(month: string): string {
  const [year, number] = month.split("-").map(Number);
  if (!year || !number) return month;
  return new Intl.DateTimeFormat(undefined, { month: "long", year: "numeric", timeZone: "UTC" }).format(new Date(Date.UTC(year, number - 1, 1)));
}

export function Budget({ report }: { report: BudgetReport }) {
  const allocated = report.spent_usd_micros + report.reserved_usd_micros;
  const ratio = report.cap_usd_micros > 0 ? Math.min(100, (allocated / report.cap_usd_micros) * 100) : 0;
  return <div className="flex w-full min-w-0 flex-col gap-4">
    {(report.over_cap || report.reconciliation_required) && <Alert variant="destructive">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>Paid AI work is stopped</AlertTitle>
      <AlertDescription>{report.over_cap ? "This month's spending reached its limit. It starts again next month." : "The spending record needs its costs checked before more paid work runs."}</AlertDescription>
    </Alert>}
    <section className={card} aria-labelledby="allowance-heading">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <h2 id="allowance-heading">{monthName(report.month)}</h2>
        <Badge variant="outline">{report.approval_required ? "An admin approves each paid task" : "Paid tasks run without approval"}</Badge>
      </div>
      <div className="flex flex-col gap-1">
        <span className="text-xs text-muted-foreground">Left this month</span>
        <strong className="font-mono text-2xl font-semibold tracking-tight tabular-nums text-foreground">{usd(report.remaining_usd_micros)}</strong>
        <span className="text-xs text-muted-foreground">of a {usd(report.cap_usd_micros)} limit</span>
      </div>
      <div className="h-2 overflow-hidden rounded-full bg-muted" role="meter" aria-label="Spent and reserved"
        aria-valuemin={0} aria-valuemax={report.cap_usd_micros} aria-valuenow={Math.min(allocated, report.cap_usd_micros)}
        aria-valuetext={`${usd(allocated)} spent or reserved of ${usd(report.cap_usd_micros)}`}>
        <span className="block h-full bg-primary" style={{ inlineSize: `${ratio}%` }} />
      </div>
      <dl className="grid grid-cols-2 gap-4">
        {([["Spent", report.spent_usd_micros], ["Reserved", report.reserved_usd_micros]] as const).map(([label, value]) => <div key={label} className="flex min-w-0 flex-col gap-1">
          <dt className="text-xs text-muted-foreground">{label}</dt>
          <dd className="font-mono text-lg font-semibold tabular-nums wrap-anywhere text-foreground">{usd(value)}</dd>
        </div>)}
      </dl>
    </section>
  </div>;
}
