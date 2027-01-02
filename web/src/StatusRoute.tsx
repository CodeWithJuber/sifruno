import { lazy, Suspense, useEffect, useState } from "react";
import { useRouterState } from "@tanstack/react-router";
import { AppShell } from "@/shell/AppShell";
import { chooseLanguage, visitorLanguage } from "@/lib/languages";
import { pagePath, readStatus } from "@/lib/status-page";
import type { StatusRead } from "@/lib/status-page";

const StatusPage = lazy(() => import("@/StatusPage"));

// Every address but one is the panel's (AppShell), which asks who is there.
// /status is the status page, for anyone, while an admin has it on; while it
// is off, the server says so as for an address that does not exist, and the
// panel answers as it does for one: with the sign-in page, or "Page not
// found" for somebody signed in.
export function StatusRoute() {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  return pathname.replace(/\/+$/, "") === pagePath ? <StatusOrPanel /> : <AppShell />;
}

function StatusOrPanel() {
  const [first, setFirst] = useState<StatusRead>();
  useEffect(() => {
    const controller = new AbortController();
    void readStatus(controller.signal).then(async (read) => {
      // The words wait for their language, so the page does not show English
      // first; without its catalog the page is in English.
      if (!("off" in read)) await chooseLanguage(visitorLanguage(), false).catch(() => {});
      if (!controller.signal.aborted) setFirst(read);
    });
    return () => controller.abort();
  }, []);
  if (!first) return <main className="min-h-dvh bg-background" aria-busy="true" />;
  if ("off" in first) return <AppShell />;
  return <Suspense fallback={<main className="min-h-dvh bg-background" aria-busy="true" />}><StatusPage first={first} onOff={() => setFirst({ off: true })} /></Suspense>;
}
