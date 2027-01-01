import { useCallback, useRef, useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { ProblemAlert } from "@/components/problem-alert";
import { RowItem, RowMenu } from "@/components/row-menu";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { getHostingServices, HostingServicesError, isDown, restartedWords, restartQuestion, restartRoute, restartService, serviceStops, servicesRoute, serviceTitle, whatFailed } from "@/lib/hosting-services";
import type { HostingService, HostingServices } from "@/lib/hosting-services";
import { useShell } from "@/shell/context";
import { BusyButton } from "@/websites/busy-button";
import { useChange, useRead } from "@/websites/state";

// Server health: what an admin can do with a service websites run on, beside
// its line in the list (Dashboard.tsx): start it again, and open its log
// (ServerLogs.tsx). The words and the requests are lib/hosting-services.ts.

export function useHostingServices() {
  const { viewer, refresh } = useShell();
  const allowed = viewer.can(servicesRoute);
  const load = useCallback((signal: AbortSignal) => getHostingServices({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<HostingServices>(undefined, load, whatFailed.read, allowed);
  const change = useChange<"restart">();
  const [asked, setAsked] = useState<HostingService>();
  const [busy, setBusy] = useState(false);
  const csrf = viewer.session?.csrf_token ?? "";
  const ask = (service: HostingService) => { change.reset(); setBusy(false); setAsked(service); };
  const restart = async () => {
    if (!asked) return;
    const anyway = busy;
    setBusy(false);
    const done = await change.run("restart", whatFailed.restart, () => restartService(asked.id, anyway, csrf).catch((error: unknown) => {
      setBusy(error instanceof HostingServicesError && error.busy);
      throw error;
    }), (now) => { replace(now); return restartedWords(asked); });
    if (done) setAsked(undefined);
    // The list of every service is read apart from this one.
    refresh();
  };
  return { data, problem, loading, retry, asked, ask, close: () => setAsked(undefined), restart, busy, change, mayRestart: viewer.can(restartRoute) };
}
export type HostingServicesModel = ReturnType<typeof useHostingServices>;

const logLink = (id: string) => ({ to: "/server/logs", search: { service: id } }) as const;

// A service's actions at the end of its line: two buttons, or one menu where
// the line is narrow.
export function ServiceActions({ service, model }: { service: HostingService; model: HostingServicesModel }) {
  const navigate = useNavigate();
  const title = serviceTitle(service.id);
  const verb = isDown(service.state) ? "Start…" : "Restart…";
  const restarts = service.restart && model.mayRestart;
  return <>
    <span className="hidden w-40 shrink-0 items-center justify-end gap-1 pe-4 @xl:flex">
      {restarts && <Button size="sm" variant={isDown(service.state) ? "outline" : "ghost"} onClick={() => model.ask(service)} data-testid={`service-restart-${service.id}`}>{verb}<span className="sr-only"> {title}</span></Button>}
      <Link {...logLink(service.id)} className={buttonVariants({ size: "sm", variant: "ghost" })} data-testid={`service-log-${service.id}`}>Log<span className="sr-only"> of {title}</span></Link>
    </span>
    <span className="shrink-0 pe-2 @xl:hidden"><RowMenu label={`Actions for ${title}`} testId={`service-menu-${service.id}`}>
      {restarts && <RowItem onClick={() => model.ask(service)} testId={`service-menu-restart-${service.id}`}>{verb}</RowItem>}
      <RowItem onClick={() => void navigate(logLink(service.id))} testId={`service-menu-log-${service.id}`}>See its log</RowItem>
    </RowMenu></span>
  </>;
}

export function RestartDialog({ model }: { model: HostingServicesModel }) {
  const { asked, change } = model;
  const cancel = useRef<HTMLButtonElement>(null);
  const working = change.busy !== undefined;
  const problem = change.failed("restart");
  const down = asked !== undefined && isDown(asked.state);
  return <Dialog open={asked !== undefined} onOpenChange={(open) => { if (!open && !working) model.close(); }}>
    {asked && <DialogContent className="sm:max-w-md" showCloseButton={false} initialFocus={cancel} data-testid="service-confirm">
      <DialogHeader>
        <DialogTitle>{restartQuestion(asked)}</DialogTitle>
        <DialogDescription>{down ? "It does not run now." : serviceStops(asked.id)}</DialogDescription>
      </DialogHeader>
      {problem && <ProblemAlert problem={problem} testId="service-problem">
        {!model.busy && <Link {...logLink(asked.id)} className={buttonVariants({ size: "sm", variant: "outline" })}>See its log</Link>}
      </ProblemAlert>}
      <DialogFooter>
        <DialogClose ref={cancel} render={<Button type="button" variant="outline" />} disabled={working} data-testid="service-cancel">{problem ? "Close" : "Not now"}</DialogClose>
        <BusyButton type="button" variant={model.busy ? "destructive" : "default"} busy={working} busyLabel={down ? "Starting…" : "Restarting…"} onClick={() => void model.restart()} data-testid="service-confirm-restart">{model.busy ? "Restart anyway" : problem ? "Try again" : down ? "Start" : "Restart"}</BusyButton>
      </DialogFooter>
    </DialogContent>}
  </Dialog>;
}
