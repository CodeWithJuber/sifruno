import { useState } from "react";
import { Info } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { firewallRoutes, getSiteFirewall, getSiteFirewallEvents, maxRulesOff, parseRuleIds, setSiteFirewall } from "@/lib/firewall-api";
import type { FirewallEvent, SiteFirewall as SiteFirewallState } from "@/lib/firewall-api";
import { hostLabel, nextStepFor, onlyYourHostCan } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { BusyButton } from "@/websites/busy-button";
import { useAnnouncer, useChange, useHostName, useRead } from "@/websites/state";
import { FirewallEventList, Outcome } from "./events";

// One website's part of the web application firewall, on its Protection
// page: off or on for this website, the rules it leaves out, the WordPress
// exclusions, and the requests the firewall matched on it. An admin and the
// website's own customer see the same; the server's setting is the admin's
// alone, on the Security page.

const card = "flex min-w-0 scroll-mt-20 flex-col gap-4 rounded-lg border border-border bg-card p-4 md:p-6";
const typed = { autoComplete: "off", autoCapitalize: "none", autoCorrect: "off", spellCheck: false, translate: "no", dir: "ltr", inputMode: "numeric" } as const;

type Action = "off" | "wordpress" | "add" | `on:${number}`;
type Change = { off: boolean; rules_off: number[]; wordpress?: boolean };

export function SiteFirewall({ accountId, wordpressSite, live }: { accountId: string; wordpressSite: boolean; live: boolean }) {
  const { viewer } = useShell();
  if (!viewer.can(firewallRoutes.siteRead)) return null;
  return <SiteFirewallSection accountId={accountId} wordpressSite={wordpressSite} live={live}
    canChange={viewer.can(firewallRoutes.siteChange)} canEvents={viewer.can(firewallRoutes.siteEvents)} />;
}

function SiteFirewallSection({ accountId, wordpressSite, live, canChange, canEvents }: { accountId: string; wordpressSite: boolean; live: boolean; canChange: boolean; canEvents: boolean }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const setting = useRead<SiteFirewallState>(undefined, (signal) => getSiteFirewall(accountId, { signal }), "The firewall's setting could not be loaded.");
  const offered = setting.data?.offered === true;
  const events = useRead(undefined, (signal) => getSiteFirewallEvents(accountId, { signal }), "The blocked requests could not be loaded.", offered && canEvents);
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<Action>(announcer);
  const [typedIds, setTypedIds] = useState("");
  const [fieldError, setFieldError] = useState("");
  const heading = "firewall-heading", eventsHeading = "firewall-events-heading", ids = "site-firewall";

  const now = setting.data;
  // A website that is not set up for the firewall, or whose server has none,
  // shows nothing: there is nothing to change.
  if (now && !now.offered) return null;

  const save = (name: Action, wanted: Change, done: string): Promise<boolean> => {
    if (!now) return Promise.resolve(false);
    return change.run(name, "The firewall setting was not changed.", async () => {
      try { return await setSiteFirewall(accountId, now, wanted); } catch (error) {
        void setting.retry();
        throw error;
      }
    }, (next) => { setting.replace(next); return done; });
  };
  const base = (s: SiteFirewallState): Change => ({ off: s.off, rules_off: s.rules_off });
  const ruleOff = (ruleIds: number[]) => {
    if (!now) return Promise.resolve(false);
    const merged = [...new Set([...now.rules_off, ...ruleIds])].sort((a, b) => a - b);
    if (merged.length > maxRulesOff) { setFieldError(`A website can switch off at most ${maxRulesOff} rules. Switch one on again first.`); return Promise.resolve(false); }
    return save("add", { ...base(now), rules_off: merged }, ruleIds.length === 1 ? `Rule ${ruleIds[0]} is off for this website.` : `Rules ${ruleIds.join(", ")} are off for this website.`);
  };
  const addTyped = () => {
    const parsed = parseRuleIds(typedIds);
    if ("error" in parsed) { setFieldError(parsed.error); return; }
    if (parsed.ids.length === 0) { setFieldError("Write the rule’s six-digit ID, such as 942100."); return; }
    setFieldError("");
    void ruleOff(parsed.ids).then((ok) => { if (ok) setTypedIds(""); });
  };
  const fromEvent = (event: FirewallEvent) => { setFieldError(""); void ruleOff([event.rule_id]); };

  const region = <div aria-live="polite" className="sr-only" data-testid="site-firewall-announcer">{announcement}</div>;
  const header = <SectionHeader id={heading} title="Web application firewall" tabIndex={-1}>Checks each request to the website for attacks, such as SQL injection, before it reaches the website.</SectionHeader>;
  if (!now) return <section id="firewall" aria-labelledby={heading} className={card} data-testid="site-firewall">
    {header}
    {setting.problem
      ? <ProblemAlert problem={setting.problem} onRetry={setting.problem.status === 404 ? undefined : setting.retry} testId="site-firewall-problem" />
      : <div aria-busy="true"><span className="sr-only">Loading the firewall’s setting…</span><Skeleton className="h-16 w-full" /></div>}
  </section>;

  const can = canChange && live && now.can_change;
  const disabled = !can || Boolean(change.busy);
  const failed = change.failure?.problem;
  const serverState = !now.server_enabled
    ? nextStepFor(viewer.restricted, "The firewall is off for the whole server. What you set here holds once you turn it on on the Security page.", `The firewall is off for the whole server. What you set here holds once ${hostLabel(hostName)} turns it on.`)
    : !now.server_ready ? nextStepFor(viewer.restricted, "The firewall is on, but its files are missing from the server, so it checks no request. Turn it off on the Security page, or run the installer again with --waf.", `The firewall is on, but its files are missing from the server, so it checks no request. ${onlyYourHostCan("fix it", hostName)}`)
    : now.server_mode === "detect" ? "The server is in Detect only mode: requests the rules match are logged and let through." : "";
  const serverTitle = !now.server_enabled ? "Off for the server" : !now.server_ready ? "Not checking requests" : "Detect only";
  return <section id="firewall" aria-labelledby={heading} className={card} data-testid="site-firewall" data-off={String(now.off)} data-rules-off={now.rules_off.join(" ")} data-wordpress={String(now.wordpress)}
    data-server-enabled={String(now.server_enabled)} data-server-ready={String(now.server_ready)} data-can-change={String(now.can_change)} data-server-mode={now.server_mode}>
    {header}
    {setting.problem && <ProblemAlert problem={{ ...setting.problem, next: `${setting.problem.next} The setting shown is from the last successful read.` }} onRetry={setting.retry} testId="site-firewall-problem" />}
    {serverState && <Alert variant="info" data-testid="site-firewall-server">
      <Info aria-hidden="true" />
      <AlertTitle>{serverTitle}</AlertTitle>
      <AlertDescription>{serverState}</AlertDescription>
    </Alert>}
    {!now.can_change && <p className="text-sm text-muted-foreground" data-testid="site-firewall-locked">{`${onlyYourHostCan("change the firewall on this website now", hostName)} You can still see its setting and the requests it matched.`}</p>}
    <Field orientation="horizontal" data-disabled={disabled ? true : undefined}>
      <Switch id={`${ids}-on`} checked={change.busy === "off" ? now.off : !now.off} disabled={disabled} aria-busy={change.busy === "off"} aria-describedby={`${ids}-on-hint`}
        onCheckedChange={(on) => void save("off", { ...base(now), off: !on }, on ? "The firewall checks this website’s requests again." : "The firewall does not check this website’s requests now.")} data-testid="site-firewall-on" />
      <FieldContent>
        <FieldLabel htmlFor={`${ids}-on`}>Check this website’s requests</FieldLabel>
        <FieldDescription id={`${ids}-on-hint`}>{change.busy === "off" ? "Restarting the web server gently…" : now.off ? "Off for this website. Its requests are not checked or logged." : "On. Switch off single rules below if one refuses something the website needs."}</FieldDescription>
      </FieldContent>
    </Field>
    {(wordpressSite || now.wordpress) && <Field orientation="horizontal" data-disabled={disabled || now.off ? true : undefined}>
      <Switch id={`${ids}-wp`} checked={change.busy === "wordpress" ? !now.wordpress : now.wordpress} disabled={disabled || now.off} aria-busy={change.busy === "wordpress"} aria-describedby={`${ids}-wp-hint`}
        onCheckedChange={(on) => void save("wordpress", { ...base(now), wordpress: on }, on ? "The WordPress exclusions are on." : "The WordPress exclusions are off.")} data-testid="site-firewall-wordpress" />
      <FieldContent>
        <FieldLabel htmlFor={`${ids}-wp`}>WordPress exclusions</FieldLabel>
        <FieldDescription id={`${ids}-wp-hint`}>Lets WordPress’s own admin, editor and sign-in through. On by default for a WordPress website.</FieldDescription>
      </FieldContent>
    </Field>}
    <Outcome text={change.last === "off" || change.last === "wordpress" ? change.notice : ""} testId="site-firewall-notice" />
    {failed && (change.failure?.name === "off" || change.failure?.name === "wordpress") && <ProblemAlert problem={failed} testId="site-firewall-change-problem" />}

    {!now.off && <div className="flex min-w-0 flex-col gap-3" data-testid="site-firewall-rules">
      <SectionHeader id="firewall-rules-heading" level={3} title="Rules switched off">A rule switched off here still holds for the other websites.</SectionHeader>
      {now.rules_off.length === 0
        ? <p className="text-sm text-muted-foreground" data-testid="site-firewall-rules-empty">None</p>
        : <ul role="list" aria-labelledby="firewall-rules-heading" className="flex flex-col divide-y divide-border border-t border-border">
          {now.rules_off.map((id) => <li key={id} className="flex items-center gap-3 py-2 text-sm" data-testid="site-firewall-rule" data-rule={id}>
            <span className="grow">Rule <span translate="no" className="font-medium tabular-nums">{id}</span></span>
            {can && <BusyButton type="button" variant="ghost" size="sm" className="shrink-0 pointer-coarse:min-h-11" busy={change.busy === `on:${id}`} busyLabel="Switching on…" disabled={Boolean(change.busy)}
              onClick={() => void save(`on:${id}`, { ...base(now), rules_off: now.rules_off.filter((r) => r !== id) }, `Rule ${id} holds for this website again.`)} data-testid="site-firewall-rule-on">Switch on<span className="sr-only"> rule {id}</span></BusyButton>}
          </li>)}
        </ul>}
      {can && now.rules_off.length < maxRulesOff && <form className="flex flex-wrap items-start gap-2" noValidate onSubmit={(event) => { event.preventDefault(); addTyped(); }}>
        <Field data-invalid={fieldError ? true : undefined} className="min-w-0 max-w-xs grow basis-48">
          <FieldLabel htmlFor={`${ids}-rule`}>Rule ID</FieldLabel>
          <Input id={`${ids}-rule`} {...typed} maxLength={200} value={typedIds} placeholder="942100" aria-invalid={fieldError ? true : undefined}
            aria-describedby={fieldError ? `${ids}-rule-hint ${ids}-rule-error` : `${ids}-rule-hint`} onChange={(event) => { setTypedIds(event.target.value); if (fieldError) setFieldError(""); }} data-testid="site-firewall-rule-input" />
          <FieldDescription id={`${ids}-rule-hint`}>The number under a matched request below, or in its Technical details.</FieldDescription>
          {fieldError && <FieldError id={`${ids}-rule-error`} data-testid="site-firewall-rule-error">{fieldError}</FieldError>}
        </Field>
        <BusyButton type="submit" variant="outline" className="mt-6" busy={change.busy === "add"} busyLabel="Switching off…" disabled={Boolean(change.busy)} data-testid="site-firewall-rule-add">Switch off</BusyButton>
      </form>}
      <Outcome text={change.last === "add" || change.last?.startsWith("on:") ? change.notice : ""} testId="site-firewall-rules-notice" />
      {failed && (change.failure?.name === "add" || change.failure?.name.startsWith("on:")) && <ProblemAlert problem={failed} testId="site-firewall-rules-problem" />}
    </div>}

    {!live && <p className="text-sm text-muted-foreground" data-testid="site-firewall-not-live">{nextStepFor(viewer.restricted, "The setting can change again once the website runs.", `The setting can change again once the website runs. ${onlyYourHostCan("resume it", hostName)}`)}</p>}

    {canEvents && <div className="flex min-w-0 flex-col gap-3">
      <SectionHeader id={eventsHeading} level={3} title="Last matched requests">The most recent requests the rules matched on this website, newest first. Only recent matches are shown, up to 50.</SectionHeader>
      {events.problem && <ProblemAlert problem={events.problem} onRetry={events.retry} testId="site-firewall-events-problem" />}
      {events.data ? <FirewallEventList events={events.data.items} more={events.data.more} labelledBy={eventsHeading} onRuleOff={can && !now.off ? fromEvent : undefined} busy={Boolean(change.busy)} />
        : !events.problem && <div aria-busy="true"><span className="sr-only">Loading the matched requests…</span><Skeleton className="h-20 w-full" /></div>}
    </div>}
    {region}
  </section>;
}
