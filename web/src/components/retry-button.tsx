import { useState } from "react";
import type { ComponentProps, ReactNode } from "react";
import { LoaderCircle, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { t } from "@/lib/i18n";

// "Try again", everywhere in the panel: until there is an answer or an error
// it shows a spinner, keeps the focus, and a second press starts nothing. It
// has to be told how long that is, so the type asks for one of the two:
// onRetry returns a promise that ends with the answer (hooks/use-retry.ts
// makes one for a read in an effect), or retrying is true meanwhile. What
// holds the button stays on the page until then. It takes the mouse meanwhile:
// a press that went through it to what is behind would take the focus away.
export type Retry =
  | { onRetry: () => Promise<unknown>; retrying?: boolean }
  | { onRetry: () => unknown; retrying: boolean };

export function RetryButton({ onRetry, retrying = false, children = t("Try again"), className, ...props }: Retry & { children?: ReactNode } & Omit<ComponentProps<typeof Button>, "onClick" | "disabled" | "focusableWhenDisabled" | "children">) {
  const [pending, setPending] = useState(false);
  const busy = retrying || pending;
  const press = () => {
    if (busy) return;
    const result = onRetry();
    if (result instanceof Promise) {
      setPending(true);
      void result.catch(() => undefined).finally(() => setPending(false));
    }
  };
  return <Button type="button" variant="outline" size="sm" {...props} className={cn("aria-disabled:pointer-events-auto", className)} disabled={busy} focusableWhenDisabled onClick={press}>
    {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}{children}
  </Button>;
}
