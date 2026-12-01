import { formatDateTime } from "@/shell/foundation";

// The panel's status light (the unslop signature): a dot in the state's
// tone, then the label, then " · checked 16:26" in monospace when it is a
// live reading. The words carry the state; the dot repeats it. Only for live
// states (websites, certificates, backups, services, disks), never as
// decoration. A stand-in with the props of the shared
// components/ui/status-light.tsx in root's "Reuse first" contract; the
// shell switches to that one when it lands.

export type StatusTone = "success" | "warning" | "danger" | "info" | "neutral";
const dot: Record<StatusTone, string> = { success: "bg-success", warning: "bg-warning", danger: "bg-destructive", info: "bg-primary", neutral: "bg-muted-foreground" };

export function StatusLight({ tone, label, at, className = "" }: { tone: StatusTone; label: string; at?: string | Date; className?: string }) {
  return <span className={`inline-flex min-w-0 items-center gap-2 text-xs text-foreground ${className}`} data-tone={tone}>
    <i className={`inline-block size-2 shrink-0 rounded-full ${dot[tone]}`} aria-hidden="true" />
    <span className="min-w-0 wrap-anywhere">{label}{at ? <span className="font-mono"> · checked <time dateTime={typeof at === "string" ? at : at.toISOString()}>{formatDateTime(at, "time")}</time></span> : null}</span>
  </span>;
}
