import { Progress as ProgressPrimitive } from "@base-ui/react/progress"
import { cn } from "cn"

// Sifruno: the bar fills with a transform (scaleX from the inline start),
// not by animating its width, so a moving bar never lays the page out again.
function Progress({
  className,
  children,
  value,
  min = 0,
  max = 100,
  ...props
}: ProgressPrimitive.Root.Props) {
  const fraction = value == null || max <= min ? null : Math.min(1, Math.max(0, (value - min) / (max - min)))
  return (
    <ProgressPrimitive.Root
      value={value}
      min={min}
      max={max}
      data-slot="progress"
      className={cn("flex flex-wrap gap-3", className)}
      {...props}
    >
      {children}
      <ProgressTrack>
        <ProgressIndicator fraction={fraction} />
      </ProgressTrack>
    </ProgressPrimitive.Root>
  )
}

function ProgressTrack({ className, ...props }: ProgressPrimitive.Track.Props) {
  return (
    <ProgressPrimitive.Track
      className={cn(
        "relative flex h-2 w-full items-center overflow-x-hidden rounded-full bg-border/50 forced-colors:border forced-colors:border-[CanvasText]",
        className
      )}
      data-slot="progress-track"
      {...props}
    />
  )
}

// fraction (0 to 1) draws the bar as a full-width fill scaled from the
// inline start; without it, Base UI's own width is used.
function ProgressIndicator({
  className,
  style,
  fraction,
  ...props
}: ProgressPrimitive.Indicator.Props & { fraction?: number | null }) {
  const scaled = fraction == null ? undefined : { width: "100%", transform: `scaleX(${fraction})` }
  return (
    <ProgressPrimitive.Indicator
      data-slot="progress-indicator"
      className={cn("h-full origin-left bg-primary transition-transform motion-reduce:transition-none rtl:origin-right forced-colors:bg-[Highlight]", className)}
      style={scaled && typeof style !== "function" ? { ...style, ...scaled } : style}
      {...props}
    />
  )
}

function ProgressLabel({ className, ...props }: ProgressPrimitive.Label.Props) {
  return (
    <ProgressPrimitive.Label
      className={cn("text-sm font-medium", className)}
      data-slot="progress-label"
      {...props}
    />
  )
}

function ProgressValue({ className, ...props }: ProgressPrimitive.Value.Props) {
  return (
    <ProgressPrimitive.Value
      className={cn(
        "ms-auto text-sm text-muted-foreground tabular-nums",
        className
      )}
      data-slot="progress-value"
      {...props}
    />
  )
}

export {
  Progress,
  ProgressTrack,
  ProgressIndicator,
  ProgressLabel,
  ProgressValue,
}
