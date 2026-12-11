import type { ComponentProps } from "react";
import { Button } from "@/components/ui/button";

// A button that says it is working and cannot be pressed twice. It stays
// focusable while busy, so focus is not lost.
export function BusyButton({ busy, busyLabel, children, className = "", disabled, ...props }: ComponentProps<typeof Button> & { busy: boolean; busyLabel: string }) {
  return <Button {...props} className={className} disabled={busy || disabled} focusableWhenDisabled={busy}>
    {busy && <progress className="wizard-spinner" aria-hidden="true" />}
    {busy ? busyLabel : children}
  </Button>;
}
