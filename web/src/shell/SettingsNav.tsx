import { useCallback, useEffect } from "react";
import { Link, useLocation, useNavigate } from "@tanstack/react-router";
import { scrollBehavior, sectionById, sectionFrom } from "@/lib/settings-sections";
import type { SectionId, SettingsSection } from "@/lib/settings-sections";
import { cn } from "cn";

// Settings' list of its sections, and the jump to one. The list sits at
// the top of the page: on a wide screen a column that stays in view while
// the page scrolls, on a phone one or two short lines above the first
// section. /settings#alerts (a link, Back, a shared address) lands on that
// section with focus on its heading, so a screen reader reads from there;
// a reader who asked for less motion is moved at once. The sections and
// their words are lib/settings-sections.ts; this file is layout.

function jumpTo(id: SectionId) {
  const section = document.getElementById(id);
  const heading = document.getElementById(sectionById(id).heading);
  if (!section || !heading) return;
  const reduced = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  section.scrollIntoView({ block: "start", behavior: scrollBehavior(reduced) });
  heading.focus({ preventScroll: true });
}

// How long, in frames (about two seconds), the page watches its section
// after the jump: a part of Settings that loads late can hide the page for
// a moment (which drops the focus the jump gave), or grow above the section
// and push it out of view.
const watchFrames = 120;

// Jumps once the section's heading is shown; again if loading hid it and
// the focus fell to nothing (or to the page's main region, where the shell
// puts lost focus); and puts it back in view, at once, if what loaded above
// pushed it out once the scroll had stopped. Stops as soon as the person
// scrolls, types or touches, and never takes focus from a control they
// moved to.
function useJump(current: SectionId | undefined) {
  useEffect(() => {
    if (!current) return;
    let frame = 0;
    let left = watchFrames;
    let landed = false;
    let hidden = false;
    let lastY = -1;
    let stopped = false;
    const stop = () => { stopped = true; };
    const events = ["wheel", "touchstart", "keydown", "pointerdown"] as const;
    for (const name of events) window.addEventListener(name, stop, { passive: true, capture: true });
    const step = () => {
      if (stopped) return;
      const heading = document.getElementById(sectionById(current).heading);
      const shown = Boolean(heading?.checkVisibility());
      const active = document.activeElement;
      const lost = !active || active === document.body || active.id === "panel-main";
      if (shown && (!landed || (hidden && lost && active !== heading))) { jumpTo(current); landed = true; hidden = false; }
      else if (landed && !shown) hidden = true;
      else if (landed && shown && heading && active === heading && window.scrollY === lastY) {
        // The scroll has stopped: still in view below the top bar?
        const r = heading.getBoundingClientRect();
        const bar = document.querySelector("header")?.getBoundingClientRect().bottom ?? 0;
        if (r.top < bar - 1 || r.bottom > window.innerHeight) document.getElementById(current)?.scrollIntoView({ block: "start", behavior: "auto" });
      }
      lastY = window.scrollY;
      if (--left > 0) frame = window.requestAnimationFrame(step);
    };
    frame = window.requestAnimationFrame(step);
    return () => {
      window.cancelAnimationFrame(frame);
      for (const name of events) window.removeEventListener(name, stop, { capture: true });
    };
  }, [current]);
}

// The jump: on arrival and each time the address's hash names a section.
// Ctrl+K sends ?section=alerts (the shell passes a search part, not a hash);
// it becomes #alerts in place, so the address is the same either way.
export function useSectionJump(): SectionId | undefined {
  const hash = useLocation({ select: (location) => location.hash });
  const asked = useLocation({ select: (location) => (location.search as Record<string, unknown>).section });
  const navigate = useNavigate();
  const current = sectionFrom(hash);
  useEffect(() => {
    if (asked === undefined) return;
    const id = sectionFrom(asked);
    void navigate({ to: "/settings", search: {}, hash: id ?? "", replace: true });
  }, [asked, navigate]);
  useJump(current);
  return current;
}

export function SettingsNav({ sections, current }: { sections: readonly SettingsSection[]; current?: SectionId }) {
  // The section already in the address: the link changes nothing in it, so
  // jump here. The router marks the link of the section in the address as
  // the current one (aria-current).
  const again = useCallback((id: SectionId) => { if (id === current) jumpTo(id); }, [current]);
  return <nav aria-label="Settings sections" className="min-w-0 lg:sticky lg:top-20" data-testid="settings-nav">
    <p className="mb-1 text-xs font-medium text-muted-foreground lg:mb-2">On this page</p>
    <ul role="list" className="flex flex-wrap gap-x-1 gap-y-1 lg:flex-col">
      {sections.map((section) => <li key={section.id} className="min-w-0">
        <Link to="/settings" hash={section.id} activeOptions={{ includeHash: true }} onClick={() => again(section.id)} data-testid={`settings-nav-${section.id}`}
          className={cn("inline-flex min-h-8 items-center rounded-md px-2 text-sm wrap-anywhere text-muted-foreground transition-colors hover:bg-muted hover:text-foreground lg:flex lg:w-full lg:border-s-2 lg:border-transparent lg:rounded-none lg:rounded-e-md",
            section.id === current && "text-foreground lg:border-primary")}>
          {section.label}
        </Link>
      </li>)}
    </ul>
  </nav>;
}
