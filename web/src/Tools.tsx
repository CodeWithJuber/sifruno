import { GitBranch, LockKeyhole, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { dateLabel, usd } from "@/lib/api";
import type { BudgetReport, TrailReport } from "@/lib/api";

// Activity (the scoped file-recovery trail) and Settings (the AI spending
// limit). Coloured text uses div or span: the base styles make <p> muted.

const panel = "flex min-w-0 flex-col gap-4 rounded-lg border border-border bg-card p-4 md:p-6";

const principles = [
  { title: "Explain the change", text: "Each checkpoint carries its actor, reason and parent." },
  { title: "Keep the evidence", text: "Before-images stay encrypted; events have a signed hash chain." },
  { title: "Respect new edits", text: "Rollback checks current files and rejects content conflicts." },
] as const;

export function Trail({ report }: { report: TrailReport }) {
  return <div className="flex min-w-0 flex-col gap-6">
    <Alert variant="info" role={undefined}>
      <GitBranch aria-hidden="true" />
      <AlertTitle>Experimental scoped file recovery</AlertTitle>
      <AlertDescription>
        Encrypted before-images and signed change events cover explicitly
        selected local files. These records do not certify a server backup,
        database restore or cPanel migration.
      </AlertDescription>
    </Alert>
    <section className={panel} aria-labelledby="trail-heading">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 id="trail-heading">Recorded changes</h2>
          <p className="mt-1">Read from the local encrypted trail store.</p>
        </div>
        <Badge variant="outline">{report.items.length} {report.items.length === 1 ? "change" : "changes"}</Badge>
      </div>
      {report.items.length ? <ul role="list" className="flex flex-col">
        {report.items.map((item) => <li key={item.id} className="flex flex-col gap-2 border-t border-border py-4 first:border-t-0 first:pt-0 last:pb-0">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="wrap-anywhere">{item.reason}</h3>
            <Badge variant="outline">{item.state}</Badge>
          </div>
          <div className="text-xs text-muted-foreground">{item.actor} · {dateLabel(item.created)} · {item.files} {item.files === 1 ? "file" : "files"}</div>
          <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-1 text-xs">
            <dt className="text-muted-foreground">Change</dt><dd className="font-mono wrap-anywhere text-foreground">{item.id}</dd>
            <dt className="text-muted-foreground">Parent</dt><dd className="font-mono wrap-anywhere text-foreground">{item.parent || "First checkpoint"}</dd>
          </dl>
        </li>)}
      </ul> : <Empty>
        <EmptyHeader>
          <EmptyMedia variant="icon"><GitBranch aria-hidden="true" /></EmptyMedia>
          <EmptyTitle>No changes recorded</EmptyTitle>
          <EmptyDescription>
            Create and apply a scoped checkpoint through the local CLI, then
            refresh this view. A zero count is an empty history.
          </EmptyDescription>
        </EmptyHeader>
      </Empty>}
    </section>
    <section aria-labelledby="trail-principles-heading" className="flex flex-col gap-4">
      <h2 id="trail-principles-heading">How recovery keeps your files safe</h2>
      <ul role="list" className="grid gap-6 md:grid-cols-3">
        {principles.map((p) => <li key={p.title} className="flex flex-col gap-1">
          <h3>{p.title}</h3>
          <p>{p.text}</p>
        </li>)}
      </ul>
    </section>
  </div>;
}

export function Budget({ report }: { report: BudgetReport }) {
  const allocated = report.spent_usd_micros + report.reserved_usd_micros;
  const ratio = report.cap_usd_micros > 0 ? Math.min(100, (allocated / report.cap_usd_micros) * 100) : 0;
  return <div className="flex w-full max-w-4xl min-w-0 flex-col gap-6">
    {(report.over_cap || report.reconciliation_required) && <Alert variant="destructive">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>Spending needs attention</AlertTitle>
      <AlertDescription>{report.over_cap ? "The ledger reports spending or reservations above the monthly limit. Paid AI work stays stopped until next month." : "The ledger needs its costs checked before more paid work can run."}</AlertDescription>
    </Alert>}
    <section className={panel} aria-labelledby="allowance-heading">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 id="allowance-heading">Monthly allowance</h2>
          <p className="mt-1">{report.month}, in US dollars</p>
        </div>
        <Badge variant="outline">{report.approval_required ? "An admin approves each paid task" : "Paid tasks run without approval"}</Badge>
      </div>
      <div className="flex flex-col gap-1">
        <span className="text-xs text-muted-foreground">Available</span>
        <strong className="text-2xl font-semibold tracking-tight tabular-nums text-foreground">{usd(report.remaining_usd_micros)}</strong>
        <span className="text-xs text-muted-foreground">of {usd(report.cap_usd_micros)} monthly limit</span>
      </div>
      <div className="h-2 overflow-hidden rounded-full bg-muted" role="meter" aria-label="Spent and reserved allowance"
        aria-valuemin={0} aria-valuemax={report.cap_usd_micros} aria-valuenow={Math.min(allocated, report.cap_usd_micros)}
        aria-valuetext={`${usd(allocated)} spent or reserved of ${usd(report.cap_usd_micros)}`}>
        <span className="block h-full bg-primary" style={{ inlineSize: `${ratio}%` }} />
      </div>
      <dl className="grid grid-cols-3 gap-4">
        {([["Spent", report.spent_usd_micros], ["Reserved", report.reserved_usd_micros], ["Remaining", report.remaining_usd_micros]] as const).map(([label, value]) => <div key={label} className="flex min-w-0 flex-col gap-1">
          <dt className="text-xs text-muted-foreground">{label}</dt>
          <dd className="text-lg font-semibold tabular-nums wrap-anywhere text-foreground">{usd(value)}</dd>
        </div>)}
      </dl>
    </section>
    <Alert variant="info" role={undefined}>
      <LockKeyhole aria-hidden="true" />
      <AlertTitle>Read-only spending view</AlertTitle>
      <AlertDescription>
        This page reads the panel's spending record. Checking it against the AI
        provider's bill, and running paid AI work, need a separately verified
        connection. Nothing on this page sends a request to an AI model.
      </AlertDescription>
    </Alert>
  </div>;
}
