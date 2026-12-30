import type { ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { cn } from "cn";

// Text a person opens when they want it: one look for every "How this
// works" and "Technical details" in the panel. What a person needs to do the
// job stays on the page; only what they may want to know goes in here.
//
// The arrow follows its own fold, also inside another that is open.
// onToggle: for a caller that opens it again later and has to know it was
// closed by hand.
// technical: the server's own words, in the mono stack and not translated.
export function Disclosure({ label, children, technical, open, onToggle, className, bodyClassName, testId }: { label: ReactNode; children: ReactNode; technical?: boolean; open?: boolean; onToggle?: (open: boolean) => void; className?: string; bodyClassName?: string; testId?: string }) {
  return <details className={cn("min-w-0 text-sm", className)} open={open} onToggle={onToggle && ((event) => onToggle(event.currentTarget.open))} data-testid={testId}>
    <summary className="-ms-1 flex w-fit max-w-full cursor-pointer list-none items-center gap-1 rounded-lg py-1 pe-1 text-muted-foreground transition-colors hover:text-foreground [&::-webkit-details-marker]:hidden pointer-coarse:min-h-11">
      <ChevronRight className="size-4 shrink-0 motion-safe:transition-transform rtl:rotate-180 [details[open]>summary>&]:rotate-90 rtl:[details[open]>summary>&]:rotate-90" aria-hidden="true" />
      <span className="min-w-0 wrap-anywhere">{label}</span>
    </summary>
    {technical
      ? <div translate="no" dir="ltr" className={cn("mt-2 rounded-lg border border-border bg-muted p-3 text-start font-mono text-xs wrap-anywhere whitespace-pre-wrap text-foreground", bodyClassName)}>{children}</div>
      : <div className={cn("mt-2 flex max-w-prose flex-col gap-2 ps-4 text-muted-foreground", bodyClassName)}>{children}</div>}
  </details>;
}
