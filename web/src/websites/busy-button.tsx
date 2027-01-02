import type { ComponentProps } from "react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

// A button that says it is working and cannot be pressed twice. It stays
// focusable while busy, so focus is not lost; and it takes the mouse then: a
// press that went through it to what is behind would take the focus away.
export function BusyButton({ busy, busyLabel, children, className = "", disabled, focusableWhenDisabled, ...props }: ComponentProps<typeof Button> & { busy: boolean; busyLabel: string }) {
  return <Button {...props} className={cn("aria-disabled:pointer-events-auto", className)} disabled={busy || disabled} focusableWhenDisabled={busy || focusableWhenDisabled}>
    {busy && <progress className="wizard-spinner" aria-hidden="true" />}
    {busy ? busyLabel : children}
  </Button>;
}
