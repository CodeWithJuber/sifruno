import { Switch as SwitchPrimitive } from "@base-ui/react/switch"
import { cn } from "cn"

// Sifruno: a pill track. Off is the input grey with a light thumb at the
// start; on is the primary colour with the thumb at the end, so the state
// shows in position as well as colour. Both tracks stand 3:1 or more against
// the card, and the thumb 3:1 or more against its track. Give it a visible
// label (FieldLabel) that says what turns on.
function Switch({
  className,
  size = "default",
  ...props
}: SwitchPrimitive.Root.Props & {
  size?: "sm" | "default"
}) {
  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      data-size={size}
      className={cn(
        "peer group/switch relative inline-flex shrink-0 items-center rounded-full border border-transparent transition-colors after:absolute after:-inset-x-3 after:-inset-y-2 aria-invalid:border-destructive data-[size=default]:h-5 data-[size=default]:w-9 data-[size=sm]:h-4 data-[size=sm]:w-7 data-checked:bg-primary data-unchecked:bg-input data-disabled:cursor-not-allowed data-disabled:opacity-50 forced-colors:border-[CanvasText] forced-colors:data-checked:bg-[Highlight]",
        className
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb
        data-slot="switch-thumb"
        className="pointer-events-none block rounded-full bg-background transition-transform motion-reduce:transition-none group-data-[size=default]/switch:size-4 group-data-[size=sm]/switch:size-3 group-data-[size=default]/switch:data-checked:translate-x-[calc(100%+1px)] rtl:group-data-[size=default]/switch:data-checked:-translate-x-[calc(100%+1px)] group-data-[size=sm]/switch:data-checked:translate-x-[calc(100%+1px)] rtl:group-data-[size=sm]/switch:data-checked:-translate-x-[calc(100%+1px)] data-unchecked:translate-x-px rtl:data-unchecked:-translate-x-px forced-colors:bg-[CanvasText]"
      />
    </SwitchPrimitive.Root>
  )
}

export { Switch }
