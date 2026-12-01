import * as React from "react"
import { Radio as RadioPrimitive } from "@base-ui/react/radio"
import { RadioGroup as RadioGroupPrimitive } from "@base-ui/react/radio-group"
import { cva, type VariantProps } from "class-variance-authority"
import { CircleIcon } from "lucide-react"
import { cn } from "cn"

// Sifruno: "default" is a column of round radio buttons, each beside its
// label. "segmented" draws one of a few short choices as joined segments,
// the look of the Tabs component's segmented control: a muted track, the
// chosen segment a raised card with a border, so the choice shows in shape
// as well as colour. It stays a radio group for assistive technology: one
// tab stop, the arrow keys move the choice, and each segment's text is its
// label. Name the group with aria-label or aria-labelledby.
const radioGroupVariants = cva("", {
  variants: {
    variant: {
      default: "grid w-full gap-3",
      segmented:
        "inline-flex h-9 w-fit max-w-full shrink-0 items-center gap-1 rounded-lg bg-muted p-1 pointer-coarse:h-11",
    },
  },
  defaultVariants: {
    variant: "default",
  },
})

type RadioGroupVariant = NonNullable<VariantProps<typeof radioGroupVariants>["variant"]>
const RadioGroupVariantContext = React.createContext<RadioGroupVariant>("default")

function RadioGroup({
  className,
  variant = "default",
  ...props
}: RadioGroupPrimitive.Props & VariantProps<typeof radioGroupVariants>) {
  const shown = variant ?? "default"
  return (
    <RadioGroupVariantContext.Provider value={shown}>
      <RadioGroupPrimitive
        data-slot="radio-group"
        data-variant={shown}
        className={cn(radioGroupVariants({ variant: shown }), className)}
        {...props}
      />
    </RadioGroupVariantContext.Provider>
  )
}

// In a segmented group the item is the segment and its children are its
// text; in the default group it is the round button and takes no children
// (its label is a Label beside it).
function RadioGroupItem({ className, children, ...props }: RadioPrimitive.Root.Props) {
  const variant = React.useContext(RadioGroupVariantContext)
  if (variant === "segmented") {
    return (
      <RadioPrimitive.Root
        data-slot="radio-group-item"
        data-variant="segmented"
        className={cn(
          "inline-flex h-full min-w-10 cursor-pointer items-center justify-center gap-2 rounded-lg border border-transparent px-3 text-sm font-medium whitespace-nowrap text-muted-foreground transition-colors select-none hover:text-foreground data-checked:border-border data-checked:bg-card data-checked:text-foreground data-checked:shadow-sm data-disabled:cursor-not-allowed data-disabled:opacity-50 forced-colors:data-checked:border-[Highlight] [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
          className
        )}
        {...props}
      >
        {children}
      </RadioPrimitive.Root>
    )
  }
  return (
    <RadioPrimitive.Root
      data-slot="radio-group-item"
      className={cn(
        "relative flex aspect-square size-4 shrink-0 rounded-full border border-input bg-card text-primary transition-colors disabled:cursor-not-allowed disabled:opacity-50 data-disabled:cursor-not-allowed data-disabled:opacity-50 aria-invalid:border-destructive data-checked:border-primary forced-colors:data-checked:border-[Highlight]",
        className
      )}
      {...props}
    >
      <RadioPrimitive.Indicator
        data-slot="radio-group-indicator"
        className="flex size-full items-center justify-center"
      >
        <CircleIcon className="size-2 fill-current" aria-hidden="true" />
      </RadioPrimitive.Indicator>
    </RadioPrimitive.Root>
  )
}

export { RadioGroup, RadioGroupItem, radioGroupVariants }
