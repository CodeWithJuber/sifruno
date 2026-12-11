import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"

// Sifruno: one alert, five tones. The icon, the title and the tone's colour
// say the same thing three ways, so colour is never the only signal. Tinted
// tones colour the title and icon and keep the description in the text
// colour; neutral ones keep a muted description.
const alertVariants = cva(
  "group/alert relative grid w-full grid-cols-[minmax(0,1fr)] gap-1 rounded-lg border p-4 text-start text-sm has-data-[slot=alert-action]:pe-16 has-[>svg]:grid-cols-[auto_minmax(0,1fr)] has-[>svg]:gap-x-3 *:[svg]:row-span-2 *:[svg]:translate-y-0.5 *:[svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        // A plain note on a card.
        default:
          "border-border bg-card text-foreground *:[svg]:text-muted-foreground",
        // Guidance: what happens next, a tip, context for a form.
        info: "border-border bg-muted text-foreground *:[svg]:text-foreground",
        success:
          "border-success/40 bg-success-surface text-foreground *:[svg]:text-success *:data-[slot=alert-title]:text-success *:data-[slot=alert-description]:text-foreground",
        warning:
          "border-warning/40 bg-warning-surface text-foreground *:[svg]:text-warning *:data-[slot=alert-title]:text-warning *:data-[slot=alert-description]:text-foreground",
        destructive:
          "border-destructive/40 bg-destructive-surface text-foreground *:[svg]:text-destructive *:data-[slot=alert-title]:text-destructive *:data-[slot=alert-description]:text-foreground",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  }
)

// A note that is on the page from the start must not be announced, so the
// default, info, success and warning variants carry no live role: opt in
// with role="status" for a result that appears after something the person
// did. The destructive variant is a failure that needs them now, so it is
// role="alert" unless the caller says otherwise; screens written before
// this rule rely on that.
function Alert({
  className,
  variant,
  role,
  ...props
}: React.ComponentProps<"div"> & VariantProps<typeof alertVariants>) {
  return (
    <div
      data-slot="alert"
      data-variant={variant ?? "default"}
      role={role ?? (variant === "destructive" ? "alert" : undefined)}
      className={cn(alertVariants({ variant }), className)}
      {...props}
    />
  )
}

function AlertTitle({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="alert-title"
      className={cn(
        "font-semibold group-has-[>svg]/alert:col-start-2",
        className
      )}
      {...props}
    />
  )
}

function AlertDescription({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="alert-description"
      className={cn(
        "text-sm text-pretty text-muted-foreground group-has-[>svg]/alert:col-start-2 [&_p:not(:last-child)]:mb-4",
        className
      )}
      {...props}
    />
  )
}

function AlertAction({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="alert-action"
      className={cn("absolute top-3 end-3", className)}
      {...props}
    />
  )
}

export { Alert, AlertTitle, AlertDescription, AlertAction, alertVariants }
