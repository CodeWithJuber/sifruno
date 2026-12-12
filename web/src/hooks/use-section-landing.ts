import { useEffect } from "react";
import type { RefObject } from "react";
import { useLocation } from "@tanstack/react-router";

// The actions that end a landing: the reader has taken over the page.
const takeovers = ["wheel", "touchstart", "keydown", "pointerdown"] as const;
// How long a landing waits for the sections above to finish loading.
const landingMs = 4000;

// Arriving from a link to a section of a page (search's "PHP settings",
// a Home item's "Open Limits"): bring the section into view and move focus
// to its heading. The sections above it may still be loading. When they
// load and grow, they push the section down, and a browser keeps a section
// in place only after the page has been scrolled. So until the reader
// scrolls, types, clicks or touches, or for a few seconds, the section is
// brought back into view each time the page's height changes.
export function useSectionLanding(anchor: string, section: RefObject<HTMLElement | null>, heading: RefObject<HTMLElement | null>): void {
  const hash = useLocation({ select: (location) => location.hash });
  useEffect(() => {
    if (hash !== anchor) return;
    const target = section.current;
    if (!target) return;
    const land = () => target.scrollIntoView({ block: "start" });
    heading.current?.focus({ preventScroll: true });
    land();
    let done = false;
    const observer = new ResizeObserver(() => { if (!done) land(); });
    const stop = () => {
      if (done) return;
      done = true;
      observer.disconnect();
      window.clearTimeout(timer);
      for (const name of takeovers) window.removeEventListener(name, stop, true);
    };
    observer.observe(document.body);
    for (const name of takeovers) window.addEventListener(name, stop, { capture: true, passive: true });
    const timer = window.setTimeout(stop, landingMs);
    return stop;
  }, [hash, anchor, section, heading]);
}
