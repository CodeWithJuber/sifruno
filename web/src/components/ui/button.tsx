import { Button as ButtonPrimitive } from "@base-ui/react/button"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"

// Sifruno: every value is a token from index.css (docs/design-system.md).
// Focus is the base layer's outline, so no variant hides it. On a touch
// screen every size but xs grows to a 44px target.
const variants = cva(
  "group/button inline-flex shrink-0 items-center justify-center gap-2 rounded-lg border border-transparent bg-clip-padding text-sm font-medium whitespace-nowrap transition-colors select-none active:not-aria-[haspopup]:translate-y-px disabled:pointer-events-none disabled:opacity-50 aria-disabled:pointer-events-none aria-disabled:opacity-50 aria-invalid:border-destructive [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        // Primary: the one main action on a screen or in a dialog.
        default: "bg-primary text-primary-foreground hover:bg-primary-hover",
        secondary:
          "bg-secondary text-secondary-foreground hover:bg-secondary-hover aria-expanded:bg-secondary-hover",
        outline:
          "border-border bg-card text-foreground hover:bg-muted aria-expanded:bg-muted",
        ghost:
          "text-foreground hover:bg-muted aria-expanded:bg-muted",
        // Danger: quiet until pointed at, then solid, so a destructive action
        // never looks like the page's main action.
        destructive:
          "border-destructive/40 bg-destructive-surface text-destructive hover:border-destructive hover:bg-destructive hover:text-destructive-foreground",
        link: "text-primary underline underline-offset-4 hover:decoration-2",
      },
      size: {
        xs: "h-6 gap-1 px-2 text-xs has-data-[icon=inline-end]:pe-1 has-data-[icon=inline-start]:ps-1 [&_svg:not([class*='size-'])]:size-3",
        sm: "h-8 px-3 has-data-[icon=inline-end]:pe-2 has-data-[icon=inline-start]:ps-2 pointer-coarse:min-h-11",
        default:
          "h-9 px-4 has-data-[icon=inline-end]:pe-3 has-data-[icon=inline-start]:ps-3 pointer-coarse:min-h-11",
        lg: "h-10 px-6 has-data-[icon=inline-end]:pe-4 has-data-[icon=inline-start]:ps-4 pointer-coarse:min-h-11",
        icon: "size-9 pointer-coarse:min-h-11 pointer-coarse:min-w-11",
        "icon-xs": "size-6 [&_svg:not([class*='size-'])]:size-3",
        "icon-sm": "size-8 pointer-coarse:min-h-11 pointer-coarse:min-w-11",
        "icon-lg": "size-10 pointer-coarse:min-h-11 pointer-coarse:min-w-11",
      },
    },
    // An icon-only outline button has no label to mark it as a control, so
    // its border takes the input tone (3:1 or more) instead of the card line.
    compoundVariants: [
      {
        variant: "outline",
        size: ["icon", "icon-xs", "icon-sm", "icon-lg"],
        className: "border-input",
      },
    ],
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  }
)

// The classes for a button, merged so a variant's or size's border wins
// over the base's transparent one. Links styled as buttons call this on its
// own; unmerged, both border colours reach the page and the transparent one,
// later in the stylesheet, hid an outline link's border.
function buttonVariants(props?: Parameters<typeof variants>[0]) {
  return cn(variants(props))
}

function Button({
  className,
  variant = "default",
  size = "default",
  ...props
}: ButtonPrimitive.Props & VariantProps<typeof variants>) {
  return (
    <ButtonPrimitive
      data-slot="button"
      className={buttonVariants({ variant, size, className })}
      {...props}
    />
  )
}

export { Button, buttonVariants }
