import { cn } from "cn"
import { formatDateTime } from "@/lib/format"

// Sifruno: the status light, the panel's signature for a live state (a
// service, a Website, a certificate): a small dot in the state's tone, then
// the state in words, then " · checked 16:26" in the mono stack when `at` is
// set. The words carry the state; the dot only repeats it, so it is hidden
// from assistive technology. Each dot stands 3:1 or more against the card
// and the page in both themes; in Windows high contrast it takes the text
// colour.
type StatusTone = "success" | "warning" | "danger" | "info" | "neutral"

const dotTone: Record<StatusTone, string> = {
  success: "bg-success",
  warning: "bg-warning",
  danger: "bg-destructive",
  info: "bg-foreground",
  neutral: "bg-muted-foreground",
}

function StatusLight({ tone, label, at, className }: { tone: StatusTone; label: string; at?: string | Date; className?: string }) {
  const when = at === undefined ? undefined : at instanceof Date ? at : new Date(at)
  const known = when !== undefined && !Number.isNaN(when.getTime())
  return (
    <span data-slot="status-light" data-tone={tone} className={cn("inline-flex min-w-0 items-center gap-2 text-sm text-foreground", className)}>
      <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-full forced-colors:bg-[CanvasText]", dotTone[tone])} />
      <span className="min-w-0">
        {label}
        {known && <span className="font-mono text-xs text-muted-foreground"> · checked <time dateTime={when.toISOString()}>{formatDateTime(when, "time")}</time></span>}
      </span>
    </span>
  )
}

export { StatusLight }
export type { StatusTone }
