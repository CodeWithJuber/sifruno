import { cn } from "cn"

// Sifruno: a placeholder with the same 8px corner as the surface it stands
// for. It pulses only when the person allows motion. Give the
// loading region aria-busy="true", or a status line, so it is not silent.
function Skeleton({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="skeleton"
      className={cn("rounded-lg bg-border/50 motion-safe:animate-pulse", className)}
      {...props}
    />
  )
}

export { Skeleton }
