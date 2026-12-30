import { useCallback, useEffect, useRef } from "react";
import { Link, useLocation } from "@tanstack/react-router";
import { CircleCheck } from "lucide-react";
import { scrollBehavior, sectionById, sectionFrom } from "@/lib/settings-sections";
import type { SectionId, SettingsSection } from "@/lib/settings-sections";
import { cn } from "cn";

// Settings' list of its sections, and the jump to one. The list sits at
// the top of the page: on a wide screen a column that stays in view while
// the page scrolls, on a phone one line that scrolls sideways above the
// first section. /settings#alerts (a link, Back, a shared address) lands on that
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

// The jump: on arrival and each time the address's hash names a section
// (a link in the list, Back, a shared address, Ctrl+K).
export function useSectionJump(): SectionId | undefined {
  const hash = useLocation({ select: (location) => location.hash });
  const current = sectionFrom(hash);
  useJump(current);
  return current;
}

export function SettingsNav({ sections, current }: { sections: readonly SettingsSection[]; current?: SectionId }) {
  // The section already in the address: the link changes nothing in it, so
  // jump here. The router marks the link of the section in the address as
  // the current one (aria-current).
  const again = useCallback((id: SectionId) => { if (id === current) jumpTo(id); }, [current]);
  return <nav aria-label="Settings sections" className="min-w-0 lg:sticky lg:top-6" data-testid="settings-nav">
    <p className="sr-only lg:not-sr-only lg:mb-2 lg:px-3 lg:text-xs lg:font-medium lg:text-muted-foreground">On this page</p>
    <ul role="list" className="flex gap-1 overflow-x-auto p-1 lg:flex-col lg:overflow-visible lg:p-0">
      {sections.map((section) => <li key={section.id} className="shrink-0 lg:min-w-0">
        <Link to="/settings" hash={section.id} activeOptions={{ includeHash: true }} onClick={() => again(section.id)} data-testid={`settings-nav-${section.id}`}
          className={cn("flex min-h-8 items-center rounded-lg px-3 text-sm whitespace-nowrap text-muted-foreground transition-colors hover:bg-muted hover:text-foreground pointer-coarse:min-h-11 lg:border-s-2 lg:border-transparent lg:rounded-none lg:py-1 lg:whitespace-normal lg:wrap-anywhere",
            section.id === current && "bg-muted text-foreground lg:border-primary lg:bg-transparent")}>
          {section.label}
        </Link>
      </li>)}
    </ul>
  </nav>;
}

// A setting's form opens on press. It takes the focus when it opens, and
// gives it back to the button that opened it when it closes (unless the
// person has moved on, for one by opening another row's form).
export function useRowForm(open: boolean) {
  const form = useRef<HTMLFormElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const was = useRef(false);
  useEffect(() => {
    // Not the hidden input a Switch keeps for the form.
    if (open) form.current?.querySelector<HTMLElement>("input:not([disabled], [tabindex='-1']), select:not([disabled]), textarea:not([disabled]), button:not([disabled])")?.focus();
    else if (was.current && (!document.activeElement || document.activeElement === document.body)) button.current?.focus();
    was.current = open;
  }, [open]);
  return { form, button };
}

// What a change did, under its row. The element stays when it is empty, so a
// screen reader hears what is put into it.
export function SavedLine({ text, saved = true, testId }: { text: string; saved?: boolean; testId?: string }) {
  return <div role="status" className="flex min-w-0 items-start gap-2 text-sm text-foreground wrap-anywhere empty:sr-only" data-testid={testId}>
    {text && saved && <CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />}
    {text}
  </div>;
}
