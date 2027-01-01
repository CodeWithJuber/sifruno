import { useEffect } from "react";
import type { RefObject } from "react";
import { useLocation } from "@tanstack/react-router";
import { readTimeoutMs as phpSettingsReadMs } from "@/lib/php-settings-api";

// The actions that end a landing: the reader has taken over the page.
const takeovers = ["wheel", "touchstart", "keydown", "pointerdown"] as const;
// How long a landing waits for the sections above to finish loading: the
// slowest of them is the PHP settings read (above Limits), which gives up
// after phpSettingsReadMs and then shows its problem, so a little longer.
const landingMs = phpSettingsReadMs + 2000;

// Brings a section into view and moves focus to its heading. The sections
// above it may still be loading. When they
// load and grow, they push the section down, and a browser keeps a section
// in place only after the page has been scrolled. So until the reader
// scrolls, types, clicks or touches, or until landingMs has passed, the
// section is brought back into view each time the page's height changes.
// Returns what ends it.
function land(target: HTMLElement, heading: HTMLElement | null): () => void {
  const show = () => target.scrollIntoView({ block: "start" });
  heading?.focus({ preventScroll: true });
  show();
  let done = false;
  const observer = new ResizeObserver(() => { if (!done) show(); });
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
}

// Arriving from a link to a section of a page (search's "PHP settings",
// a Home item's "Open Limits"), for a section that is on the page from the
// start.
export function useSectionLanding(anchor: string, section: RefObject<HTMLElement | null>, heading: RefObject<HTMLElement | null>): void {
  const hash = useLocation({ select: (location) => location.hash });
  useEffect(() => {
    if (hash !== anchor || !section.current) return;
    return land(section.current, heading.current);
  }, [hash, anchor, section, heading]);
}

// The same for every other part of a website's pages, which a tool on its
// Overview names by its id (shell/tools.ts): a part that comes once its page
// has read is waited for. One that never comes (the website has no such
// part) leaves the page as it opened. own: the parts that land by
// themselves, with the hook above.
export function useLateLanding(own: readonly string[]): void {
  const hash = useLocation({ select: (location) => location.hash });
  const pathname = useLocation({ select: (location) => location.pathname });
  useEffect(() => {
    if (!hash || own.includes(hash)) return;
    let stop: (() => void) | undefined;
    let again: number | undefined;
    const arrive = (): boolean => {
      const target = document.getElementById(hash);
      if (!target) return false;
      const heading = target.matches("h2, h3") ? target : target.querySelector<HTMLElement>("h2, h3");
      if (heading && !heading.hasAttribute("tabindex")) heading.tabIndex = -1;
      stop = land(target, heading);
      // The page may move focus to its own heading once it has read, which is
      // the same moment: the part named in the address has the last word.
      again = window.setTimeout(() => { if (document.activeElement !== heading) { stop?.(); stop = land(target, heading); } }, 50);
      return true;
    };
    if (arrive()) return () => { window.clearTimeout(again); stop?.(); };
    const observer = new MutationObserver(() => { if (arrive()) observer.disconnect(); });
    observer.observe(document.getElementById("panel-main") ?? document.body, { childList: true, subtree: true });
    const giveUp = window.setTimeout(() => observer.disconnect(), landingMs);
    return () => { observer.disconnect(); window.clearTimeout(giveUp); window.clearTimeout(again); stop?.(); };
    // A tool's link to another page of the same part name lands there too.
  }, [hash, pathname, own]);
}
