import { Checkbox as CheckboxPrimitive } from "@base-ui/react/checkbox"
import { CheckIcon } from "lucide-react"
import { cn } from "cn"

// Sifruno: a square box (rounded-none), so it never reads as a radio button,
// which is a circle. Unticked it has the input border on the card colour;
// ticked it fills with the primary colour and shows a tick, so the state
// shows in shape as well as colour. Both stand 3:1 or more against the card
// and the page. Base UI renders a span with role="checkbox" and a hidden
// input beside it, so a wrapping <label>, or a <label htmlFor> that names
// the checkbox's id, labels it and toggles it; Space toggles it from the
// keyboard. aria-invalid turns the border red and 2px wide, as on Input.
function Checkbox({ className, ...props }: CheckboxPrimitive.Root.Props) {
  return (
    <CheckboxPrimitive.Root
      data-slot="checkbox"
      className={cn(
        "peer relative inline-flex size-4 shrink-0 items-center justify-center rounded-none border border-input bg-card text-primary-foreground transition-colors after:absolute after:-inset-x-3 after:-inset-y-2 aria-invalid:border-2 aria-invalid:border-destructive data-checked:border-primary data-checked:bg-primary data-disabled:cursor-not-allowed data-disabled:opacity-50 forced-colors:border-[CanvasText] forced-colors:data-checked:bg-[Highlight] forced-colors:data-checked:text-[HighlightText]",
        className
      )}
      {...props}
    >
      <CheckboxPrimitive.Indicator
        data-slot="checkbox-indicator"
        className="flex items-center justify-center [&>svg]:size-3"
      >
        <CheckIcon strokeWidth={3} aria-hidden="true" />
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  )
}

export { Checkbox }
