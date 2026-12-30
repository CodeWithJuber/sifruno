import type { ReactNode } from "react";
import { createPortal } from "react-dom";
import { useShell } from "@/shell/context";

// A page's own buttons ("New website"), at the end of its heading's row, so
// the main thing to do on a page is in one place on every page: the one
// primary button last. On a phone they take the row under the heading.
export function PageActions({ children }: { children: ReactNode }) {
  const { actionsSlot } = useShell();
  return actionsSlot ? createPortal(children, actionsSlot) : null;
}
