import type { ComponentProps, ReactNode, Ref } from "react";
import { cn } from "cn";

// One card of settings, a row each, parted by a line. A row never gets a
// box of its own.
export function SettingRows({ children, label, labelledBy, className, testId, ...rest }: Omit<ComponentProps<"section">, "aria-label" | "aria-labelledby"> & { label?: string; labelledBy?: string; testId?: string }) {
  return <section className={cn("divide-y divide-border rounded-lg border border-border bg-card px-4 md:px-6", className)} aria-label={label} aria-labelledby={labelledBy} data-testid={testId} {...rest}>{children}</section>;
}

// One setting: its name and what it is now at the start, the way to change
// it at the end; they stack on a phone. What the change says and its form
// go in `below`, across the row's whole width.
//
// headingRef: for a row whose form gives focus back to its name.
export function SettingRow({ title, state, children, below, level = 3, headingId, headingRef, className, testId, ...rest }: Omit<ComponentProps<"div">, "title"> & { title: ReactNode; state?: ReactNode; below?: ReactNode; level?: 2 | 3; headingId?: string; headingRef?: Ref<HTMLHeadingElement>; testId?: string }) {
  const Heading = level === 2 ? "h2" : "h3";
  return <div className={cn("flex flex-col gap-4 py-4", className)} data-testid={testId} {...rest}>
    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
      <div className="flex min-w-0 grow basis-40 flex-col gap-1">
        <Heading id={headingId} ref={headingRef} tabIndex={headingRef ? -1 : undefined} className="text-sm font-medium wrap-anywhere outline-none">{title}</Heading>
        {state && <div className="max-w-prose text-sm text-muted-foreground wrap-anywhere">{state}</div>}
      </div>
      {children && <div className="flex flex-wrap items-center gap-2">{children}</div>}
    </div>
    {below}
  </div>;
}
