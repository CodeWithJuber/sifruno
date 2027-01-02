import { cn } from "cn"
import { formatDateTime } from "@/lib/format"
import { t } from "@/lib/i18n";

// Sifruno: the status light, the panel's signature for a live state (a
// service, a Website, a certificate): a small dot in the state's tone, then
// the state in words, then " · checked 16:26" when `at` is
// set. `lead` is the word before the time, chosen by the caller for the
// event the time belongs to ("checked", "since", "last backup"); "checked"
// when left out. The time is on the reader's clock, with its date when it
// is not today ("checked 24 Nov 2026, 16:26"), so an old time never passes
// for today's. The words carry the state; the dot only repeats it, so it is hidden
// from assistive technology. Each dot stands 3:1 or more against the card
// and the page in both themes; in Windows high contrast it takes the text
// colour. Neutral (off or unknown) is a ring, not a filled dot: in dark the
// muted tone sits too close to mint for colour alone to tell "Status
// unknown" from "Live", and an unlit light reads as off in any theme.
// The dot stays with the first line when the words take several.
type StatusTone = "success" | "warning" | "danger" | "info" | "neutral"

const dotTone: Record<StatusTone, string> = {
  success: "bg-success forced-colors:bg-[CanvasText]",
  warning: "bg-warning forced-colors:bg-[CanvasText]",
  danger: "bg-destructive forced-colors:bg-[CanvasText]",
  info: "bg-foreground forced-colors:bg-[CanvasText]",
  neutral: "border-2 border-muted-foreground forced-colors:border-[CanvasText]",
}

function StatusLight({ tone, label, at, lead = t("checked"), className }: { tone: StatusTone; label: React.ReactNode; at?: string | Date; lead?: string; className?: string }) {
  const when = at === undefined ? undefined : at instanceof Date ? at : new Date(at)
  const known = when !== undefined && !Number.isNaN(when.getTime())
  return (
    <span data-slot="status-light" data-tone={tone} className={cn("inline-flex min-w-0 items-start gap-2 text-sm text-foreground", className)}>
      <span aria-hidden="true" className={cn("mt-[calc((1lh-0.5rem)/2)] size-2 shrink-0 rounded-full", dotTone[tone])} />
      <span className="bidi-page min-w-0">
        <bdi>{label}</bdi>
        {known && <span className="bidi-page text-xs text-muted-foreground tabular-nums"> · <bdi>{lead} <time dir="auto" dateTime={when.toISOString()}>{formatDateTime(when, "auto")}</time></bdi></span>}
      </span>
    </span>
  )
}

export { StatusLight }
export type { StatusTone }
