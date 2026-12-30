import { Meter as MeterPrimitive } from "@base-ui/react/meter"
import { cn } from "cn"

// Sifruno: how much of a limit is used, as a small bar beside the same words
// ("6.1 GB of 20 GB"). It is drawn like Progress, and fills from the inline
// start. From 80% of the limit the bar is in the warning colour and from 90%
// in the danger one; what that means is said in words by the screen, never by
// the colour alone.
//
// Name it with aria-labelledby or aria-label. The words beside it are read on
// their own, so the bar says only its percentage.
function Meter({ value, max, className, ...props }: Omit<MeterPrimitive.Root.Props, "min" | "children">) {
  const share = max && max > 0 ? Math.min(1, Math.max(0, value / max)) : 0
  const tone = share >= 0.9 ? "bg-destructive" : share >= 0.8 ? "bg-warning" : "bg-primary"
  return (
    <MeterPrimitive.Root
      render={<span />}
      value={share * 100}
      data-slot="meter"
      className={cn("inline-block w-32 shrink-0 align-middle", className)}
      {...props}
    >
      <MeterPrimitive.Track
        render={<span />}
        className="block h-2 w-full overflow-hidden rounded-full bg-border/50 forced-colors:border forced-colors:border-[CanvasText]"
      >
        <MeterPrimitive.Indicator
          render={<span />}
          className={cn("block h-full rounded-full forced-colors:bg-[Highlight]", tone)}
        />
      </MeterPrimitive.Track>
    </MeterPrimitive.Root>
  )
}

export { Meter }
