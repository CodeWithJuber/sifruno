import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowRight, CircleX, LoaderCircle, Plus } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { buttonVariants } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { makesWebsites, makeWebsiteRoute } from "@/lib/auth-api";
import { ownCustomers } from "@/lib/customers-api";
import type { CustomerLogin } from "@/lib/customers-api";
import { getPlans, planFailed } from "@/lib/plans-api";
import type { Plan } from "@/lib/plans-api";
import { allowanceFailed, allowanceLine, getAllowance, hasRoom, jobLines } from "@/lib/reseller-websites";
import type { Allowance } from "@/lib/reseller-websites";
import { listWebsiteJobs } from "@/lib/wordpress-api";
import { contactHost, onlyYourHostCan } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { useHostName, useRead } from "@/websites/state";
import { useLanguage } from "@/hooks/use-language";
import { t } from "@/lib/i18n";

// New website for a reseller that an admin lets make websites: what its form
// needs to know first, its number on the Websites page, and the websites being
// made for it. The words are in lib/reseller-websites.ts.

const panel = "rounded-lg border border-border bg-card";
const linkButton = (variant: "default" | "outline", size: "default" | "sm" = "default") => cn(buttonVariants({ variant, size }));

// How many websites the reseller has, may have, and is waiting for.
export const useAllowance = (enabled: boolean) => useRead<Allowance>(undefined, (signal) => getAllowance({ signal }), allowanceFailed, enabled);

// ---- The Websites page ------------------------------------------------------------

const jobsPollMs = 5000;

// The reseller's number and its own jobs, read again while one runs. When one
// that ran has ended, onEnded reads the websites again.
export function useMaking(enabled: boolean, onEnded: () => void) {
  const { data: allowance, problem, retry: count } = useAllowance(enabled);
  const { data: jobs, retry: read } = useRead(undefined, (signal) => listWebsiteJobs({ signal }), "The websites being made could not be read.", enabled);
  const lines = enabled && jobs ? jobLines(jobs) : [];
  const running = lines.filter((line) => line.running).map((line) => line.id).join(",");
  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(read, jobsPollMs);
    return () => window.clearInterval(timer);
  }, [running, read]);
  const before = useRef("");
  useEffect(() => {
    if (before.current && before.current !== running) { count(); onEnded(); }
    before.current = running;
  }, [running, count, onEnded]);
  return { allowance, failed: Boolean(problem), lines };
}

// New website, or in its place how many it has when there is no room for
// another. Nothing until the number was read; when it cannot be read the
// button is there, and the server decides.
export function MakeButton({ allowance, failed }: { allowance?: Allowance; failed: boolean }) {
  useLanguage();
  const hostName = useHostName();
  if (!allowance && !failed) return null;
  if (allowance && !hasRoom(allowance)) return <p className="text-sm wrap-anywhere text-foreground" data-testid="websites-limit">{allowanceLine(allowance, hostName)}</p>;
  return <Link to="/websites/new" className={linkButton("default")} data-testid="new-website-link"><Plus aria-hidden="true" />{t("New website")}</Link>;
}

export function OwnJobs({ lines }: { lines: ReturnType<typeof jobLines> }) {
  return <>{lines.map((line) => <div key={line.id} className={`${panel} flex flex-wrap items-center justify-between gap-x-3 gap-y-2 p-3 text-sm`} data-testid="website-being-made" data-job={line.id} data-state={line.running ? "running" : "failed"}>
    <span className="flex min-w-0 flex-1 basis-64 items-start gap-2">
      {line.running
        ? <LoaderCircle className="mt-0.5 size-4 shrink-0 text-primary motion-safe:animate-spin" aria-hidden="true" />
        : <CircleX className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />}
      <span className="min-w-0 wrap-anywhere text-foreground"><bdi translate="no">{line.domain}</bdi> {line.text}</span>
    </span>
    <Link to="/websites/jobs/$jobId" params={{ jobId: line.id }} className={linkButton("outline", "sm")} data-testid="website-being-made-link">
      {line.link}<span className="sr-only"> of {line.domain}</span><ArrowRight className="rtl:rotate-180" aria-hidden="true" data-icon="inline-end" />
    </Link>
  </div>)}</>;
}

// ---- Before the form ---------------------------------------------------------------

// Why there is no form, said in its place.
function NoForm({ title, children, testId }: { title: string; children: ReactNode; testId: string }) {
  return <Empty className={`${panel} max-w-2xl`} data-testid={testId}>
    <EmptyHeader>
      <EmptyTitle level={2}>{title}</EmptyTitle>
      <EmptyDescription className="wrap-anywhere">{children}</EmptyDescription>
    </EmptyHeader>
    <EmptyContent><Link to="/websites" className={linkButton("outline")}>Go to Websites</Link></EmptyContent>
  </Empty>;
}

// What a reseller's form is made of. customers is undefined when they could
// not be read: unread then says so where they would be chosen, and the website
// can be given to one afterwards.
export interface Maker { plans: readonly Plan[]; customers?: readonly CustomerLogin[]; unread?: { problem: Problem; retry: () => void; retrying: boolean }; line: string }

// The form, once there was room and a plan; from then on it stays.
function Settled({ room, maker, children }: { room: boolean; maker: Maker; children: (maker: Maker) => ReactNode }) {
  const hostName = useHostName();
  const open = room && maker.plans.length > 0;
  const [form, setForm] = useState(open);
  if (open && !form) setForm(true);
  if (form || open) return children(maker);
  return room
    ? <NoForm title="None of your plans is on this server any more" testId="new-website-no-plan">A website you make takes its limits from a plan. {onlyYourHostCan("give you another plan", hostName)} {contactHost(hostName)}</NoForm>
    : <NoForm title="You have as many websites as you may have" testId="new-website-full">{maker.line}</NoForm>;
}

// MakerGate reads what a reseller's form needs and shows it, or says why there
// is none. Once the form is there it stays, with what was typed: the server
// checks the number and the plan again.
export function MakerGate({ children }: { children: (maker: Maker) => ReactNode }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const mayRead = viewer.can(makeWebsiteRoute);
  const makes = makesWebsites(viewer.session);
  const allowance = useAllowance(makes);
  const plans = useRead(undefined, (signal) => getPlans({ signal }), planFailed.read, makes);
  const customers = useRead(undefined, (signal) => ownCustomers.list({ signal }), "Your customers could not be loaded.", makes);
  if (mayRead && !makes) return <NoForm title="Only the reseller can make a website here" testId="new-website-viewing">You are viewing the panel as this reseller. Go back to your own view: New website there makes one, and you can then give it to this reseller on the Customers page.</NoForm>;
  if (!makes) return <NoForm title="Your login does not make websites" testId="new-website-not-yours">{onlyYourHostCan("make a website for you", hostName)} {contactHost(hostName)}</NoForm>;
  // The website may still be given afterwards, so the customers do not hold
  // the form back when they cannot be read.
  if (allowance.data && plans.data && (customers.data || customers.problem)) return <Settled room={hasRoom(allowance.data)} maker={{ line: allowanceLine(allowance.data, hostName), plans: plans.data.plans, customers: customers.data?.items, unread: !customers.data && customers.problem ? { problem: { ...customers.problem, next: "Try again, or make the website now and give it to a customer when it is ready." }, retry: customers.retry, retrying: customers.loading } : undefined }}>{children}</Settled>;
  const failed = allowance.problem ?? plans.problem;
  if (failed) return <div className="w-full max-w-2xl"><ProblemAlert problem={failed} onRetry={() => Promise.all([allowance.retry(), plans.retry()])} testId="new-website-read-problem" /></div>;
  return <div className="flex w-full max-w-2xl flex-col gap-4" role="status" aria-label="Loading the form">
    <Skeleton className="h-8 w-60" /><Skeleton className="h-80 w-full" /><span className="sr-only">Loading the form</span>
  </div>;
}
