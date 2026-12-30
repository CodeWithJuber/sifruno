import type { ReactNode } from "react";
import { cn } from "cn";

// A section's first line: its name, at most one short sentence under it,
// and its buttons at the end. What takes more than a sentence belongs in a
// Disclosure below, or in the docs.
export function SectionHeader({ id, title, children, actions, level = 2, className, tabIndex, testId }: { id?: string; title: ReactNode; children?: ReactNode; actions?: ReactNode; level?: 2 | 3; className?: string; tabIndex?: number; testId?: string }) {
  const Heading = level === 3 ? "h3" : "h2";
  return <div className={cn("flex flex-wrap items-start justify-between gap-x-6 gap-y-3", className)} data-testid={testId}>
    <div className="min-w-0 flex-1 basis-64">
      <Heading id={id} tabIndex={tabIndex} className="wrap-anywhere outline-none">{title}</Heading>
      {children && <div className="mt-1 max-w-prose text-sm text-muted-foreground">{children}</div>}
    </div>
    {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
  </div>;
}
