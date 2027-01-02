import { Badge } from "@/components/ui/badge";
import { Disclosure } from "@/components/disclosure";
import { dateLabel } from "@/lib/api";
import type { TrailReport } from "@/lib/api";
import { panel, TechnicalDetails } from "@/Dashboard";

// Activity's recovery checkpoints: copies of website files taken before a
// change, so it can be undone. Not the record of who changed what, which is
// shell/Activity.tsx. Coloured text uses div or span: the base styles make <p>
// muted.

// A function, not a component, so it can be drawn folded or open.
const how = () => <Disclosure label="How undoing a change works">
  <ul role="list" className="flex list-disc flex-col gap-1 ps-4 text-foreground marker:text-muted-foreground">
    <li>A checkpoint keeps an encrypted copy of each file before it changes, with who changed it and why.</li>
    <li>Undo checks the files as they are now and stops if they changed since.</li>
    <li>It covers the files chosen for the checkpoint only. It is not a backup.</li>
  </ul>
</Disclosure>;

export function Trail({ report }: { report: TrailReport }) {
  // Most servers never make one, so an empty list is folded away.
  if (!report.items.length) return <Disclosure label="Recovery checkpoints">
    <div>No checkpoints yet. A change made with a checkpoint on the server shows here.</div>
    {how()}
  </Disclosure>;
  return <section className="flex w-full min-w-0 flex-col gap-3" aria-labelledby="trail-heading">
    <h2 id="trail-heading">Recovery checkpoints</h2>
    <div className="text-sm text-muted-foreground">Encrypted copies of website files, kept before a change so it can be undone.</div>
    <ul role="list" className={`${panel} flex flex-col px-4`}>
      {report.items.map((item) => <li key={item.id} className="flex min-w-0 flex-col gap-1 border-t border-border py-3 first:border-t-0">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="text-sm font-medium wrap-anywhere">{item.reason}</h3>
          {item.state !== "applied" && <Badge variant="outline">{item.state}</Badge>}
        </div>
        <div className="text-xs text-muted-foreground"><span translate="no">{item.actor}</span> · {dateLabel(item.created)} · {item.files.toLocaleString(globalThis.panelLocale)} {item.files === 1 ? "file" : "files"}</div>
        <TechnicalDetails>{`Change ${item.id}\nParent ${item.parent || "none (first checkpoint)"}`}</TechnicalDetails>
      </li>)}
    </ul>
    {how()}
  </section>;
}
