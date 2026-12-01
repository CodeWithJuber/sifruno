import { useCallback, useEffect } from "react";
import { useBlocker } from "@tanstack/react-router";

// useLeaveGuard(when, message): while `when` is true (an unsaved draft, an
// upload in progress, a one-time token on screen), leaving asks first.
// - A link inside the panel, Back and Forward go through TanStack Router's
//   blocker, which asks with `message` and stays when the person cancels.
// - Closing the tab, reloading or typing another address fires the
//   browser's beforeunload, which shows the browser's own question
//   (browsers do not show a page's text there). The listener is the hook's
//   own, so it works with any router history.
// Call it in a component under the panel's RouterProvider. While `when` is
// false it does nothing.
export function useLeaveGuard(when: boolean, message: string): void {
  const shouldBlockFn = useCallback(() => !window.confirm(message), [message]);
  useBlocker({ shouldBlockFn, disabled: !when, enableBeforeUnload: false });
  useEffect(() => {
    if (!when) return;
    const stay = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = ""; };
    window.addEventListener("beforeunload", stay);
    return () => window.removeEventListener("beforeunload", stay);
  }, [when]);
}
