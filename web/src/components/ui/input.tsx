import * as React from "react"
import { Input as InputPrimitive } from "@base-ui/react/input"
import { cn } from "cn"

// Sifruno: type="file" draws the file variant. A file picker is a button,
// not a text field, so it has no field box: the browser's "Choose file"
// button takes the outline Button's look at size sm (8px corner, card fill,
// muted on hover, 44px on a touch screen) and the chosen file's name, or
// the browser's "No file chosen", sits beside it in muted text. The base
// focus outline goes round both; aria-invalid turns the button's border red
// and 2px wide, as on a text field.
const inputClass =
  "h-9 w-full min-w-0 rounded-lg border border-input bg-card px-3 py-1 text-base text-foreground transition-colors placeholder:text-muted-foreground disabled:pointer-events-none disabled:cursor-not-allowed disabled:bg-muted disabled:opacity-50 aria-invalid:border-destructive aria-invalid:border-2 md:text-sm pointer-coarse:h-11"
const fileClass =
  "w-full min-w-0 cursor-pointer rounded-lg text-sm text-muted-foreground file:me-3 file:h-8 file:cursor-pointer file:rounded-lg file:border file:border-solid file:border-border file:bg-card file:px-3 file:text-sm file:font-medium file:text-foreground file:transition-colors hover:file:bg-muted disabled:cursor-not-allowed disabled:opacity-50 disabled:file:cursor-not-allowed aria-invalid:file:border-2 aria-invalid:file:border-destructive pointer-coarse:file:min-h-11"

// Sifruno: what is typed in Latin letters whatever the panel's language (an
// address, a domain, a password, a number; marked translate="no" or by its
// type or keyboard) reads from left to right. In a right-to-left page it
// still starts at the page's start side (index.css, "Right to left"). Words,
// and a search, which may be in either, take the direction of what is typed.
const latinTypes = ["email", "url", "tel", "number", "password"]
const latinKeyboards = ["email", "url", "tel", "numeric", "decimal"]
const latin = ({ type = "text", inputMode, translate }: React.ComponentProps<"input">) =>
  type !== "search" && type !== "file" && (latinTypes.includes(type) || latinKeyboards.includes(inputMode ?? "") || translate === "no")

function Input({ className, ...props }: React.ComponentProps<"input">) {
  const { type } = props
  return (
    <InputPrimitive
      dir={latin(props) ? "ltr" : undefined}
      data-slot="input"
      data-variant={type === "file" ? "file" : undefined}
      className={cn(type === "file" ? fileClass : inputClass, className)}
      {...props}
    />
  )
}

export { Input }
