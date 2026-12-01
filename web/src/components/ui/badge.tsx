import { mergeProps } from "@base-ui/react/merge-props"
import { useRender } from "@base-ui/react/use-render"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"

// Sifruno: a badge is a pill (rounded-full), so it never reads as an 8px
// button. Status tones pair a tinted fill with a border and the tone's text
// colour; the word inside carries the meaning, colour only reinforces it.
const badgeVariants = cva(
  "group/badge inline-flex h-6 w-fit shrink-0 items-center justify-center gap-1 overflow-hidden rounded-full border px-2 text-xs font-medium whitespace-nowrap transition-colors has-data-[icon=inline-end]:pe-1 has-data-[icon=inline-start]:ps-1 [&>svg]:pointer-events-none [&>svg]:size-3!",
  {
    variants: {
      variant: {
        default: "border-transparent bg-primary text-primary-foreground [a]:hover:bg-primary-hover",
        secondary:
          "border-transparent bg-secondary text-secondary-foreground [a]:hover:bg-secondary-hover",
        outline:
          "border-border text-foreground [a]:hover:bg-muted",
        success: "border-success/40 bg-success-surface text-success",
        warning: "border-warning/40 bg-warning-surface text-warning",
        destructive:
          "border-destructive/40 bg-destructive-surface text-destructive",
        ghost:
          "border-transparent text-foreground hover:bg-muted",
        link: "border-transparent text-primary underline underline-offset-4",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  }
)

function Badge({
  className,
  variant = "default",
  render,
  ...props
}: useRender.ComponentProps<"span"> & VariantProps<typeof badgeVariants>) {
  return useRender({
    defaultTagName: "span",
    props: mergeProps<"span">(
      {
        className: cn(badgeVariants({ variant }), className),
      },
      props
    ),
    render,
    state: {
      slot: "badge",
      variant,
    },
  })
}

export { Badge, badgeVariants }
