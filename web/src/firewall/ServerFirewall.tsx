import { Info } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { firewallRoutes, getFirewall, getFirewallEvents, setFirewall } from "@/lib/firewall-api";
import type { Firewall, FirewallMode } from "@/lib/firewall-api";
import { useShell } from "@/shell/context";
import { useAnnouncer, useChange, useRead } from "@/websites/state";
import { FirewallEventList, Outcome } from "./events";

// The web application firewall on the Security page, for an admin: on or off
// for the whole server, Detect only or Block, and the requests it matched
// last on every website. A website's own setting is on its Protection page.

const card = "flex min-w-0 scroll-mt-20 flex-col gap-4 rounded-lg border border-border bg-card p-4 md:p-6";
const modes: readonly { value: FirewallMode; label: string; about: string }[] = [
  { value: "detect", label: "Detect only", about: "Requests the rules match are logged and let through. Start here, and look at what it matches for a few days." },
  { value: "block", label: "Block", about: "Requests the rules match are refused with an error page (403) and logged." },
];

type Action = "enabled" | "mode" | "customers";
const missingFiles = "the Panel helper's check: /usr/local/lsws/modules/mod_security.so, /etc/sifruno/waf/sifruno-waf.conf, the rule set's crs-setup.conf and rules folder, or the WordPress exclusion plugin's files are missing, or not root's alone";

export function ServerFirewall() {
  const { viewer } = useShell();
  if (!viewer.can(firewallRoutes.read)) return null;
  return <ServerFirewallSection canChange={viewer.can(firewallRoutes.change)} canEvents={viewer.can(firewallRoutes.events)} />;
}

function ServerFirewallSection({ canChange, canEvents }: { canChange: boolean; canEvents: boolean }) {
  const setting = useRead<Firewall>(undefined, (signal) => getFirewall({ signal }), "The firewall's setting could not be loaded.");
  const live = setting.data?.offered === true;
  const events = useRead(undefined, (signal) => getFirewallEvents({ signal }), "The blocked requests could not be loaded.", live && canEvents);
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<Action>(announcer);
  const heading = "firewall-heading", eventsHeading = "firewall-events-heading";

  const save = (name: Action, enabled: boolean, mode: FirewallMode, customersMayChange?: boolean) => {
    const now = setting.data;
    if (!now) return;
    void change.run(name, "The firewall setting was not changed.", async () => {
      try { return await setFirewall(now, enabled, mode, { customersMayChange }); } catch (error) {
        // The setting is newer than this page, or no one can say whether the
        // change was made: show it as it is now.
        void setting.retry();
        throw error;
      }
    }, (next) => {
      setting.replace(next);
      void events.retry();
      if (name === "enabled") return next.enabled ? `The firewall is on, in ${next.mode === "block" ? "Block" : "Detect only"} mode.` : "The firewall is off. Visitors' requests are not checked.";
      if (name === "customers") return next.customers_may_change ? "Customers can change the firewall on their websites again." : "Only admins can change the firewall on a website now. Customers still see its setting and matched requests.";
      return next.mode === "block" ? "The firewall refuses the requests its rules match now." : "The firewall logs the requests its rules match and lets them through now.";
    });
  };

  const region = <div aria-live="polite" className="sr-only" data-testid="firewall-announcer">{announcement}</div>;
  const header = <SectionHeader id={heading} title="Web application firewall" tabIndex={-1}>Checks each request to the websites on this server against the OWASP Core Rule Set, and can refuse attacks such as SQL injection.</SectionHeader>;
  const now = setting.data;
  if (!now) return <section id="firewall" aria-labelledby={heading} className={card} data-testid="server-firewall">
    {header}
    {setting.problem
      ? <ProblemAlert problem={setting.problem} onRetry={setting.retry} testId="firewall-problem" />
      : <div aria-busy="true"><span className="sr-only">Loading the firewall’s setting…</span><Skeleton className="h-16 w-full" /></div>}
  </section>;

  const ids = "server-firewall";
  const failed = change.failure?.problem;
  const mode = modes.find((m) => m.value === now.mode) ?? modes[0];
  // Turning on needs the files; turning off never does.
  const disabled = !canChange || Boolean(change.busy);
  const switchDisabled = disabled || (!now.ready && !now.enabled);
  const modeDisabled = disabled || !now.ready;
  return <section id="firewall" aria-labelledby={heading} className={card} data-testid="server-firewall" data-enabled={String(now.enabled)} data-mode={now.mode} data-offered={String(now.offered)} data-ready={String(now.ready)} data-customers={String(now.customers_may_change)}>
    {header}
    {setting.problem && <ProblemAlert problem={{ ...setting.problem, next: `${setting.problem.next} The setting shown is from the last successful read.` }} onRetry={setting.retry} testId="firewall-problem" />}
    {!now.offered ? <Alert variant="info" data-testid="firewall-not-set-up">
      <Info aria-hidden="true" />
      <AlertTitle>Not set up on this server</AlertTitle>
      <AlertDescription>The server was installed without the firewall. Run the installer again with <code translate="no">--waf</code> to add it. It stays off until you turn it on here.</AlertDescription>
    </Alert> : <>
      {!now.ready && <ProblemAlert testId="firewall-missing" problem={now.enabled ? {
        what: "The firewall is on, but it protects no website",
        why: "The web server’s firewall module or part of its rule set is missing from the server, or can be changed by someone other than root. The panel leaves the firewall out of the web server’s configuration until they are back, so website changes keep working.",
        next: "Turn the firewall off here, or run the installer again with --waf. The setting here is kept.", technical: missingFiles, status: 0,
      } : {
        what: "The firewall’s files are missing",
        why: "The web server’s firewall module or part of its rule set is not on the server, or can be changed by someone other than root, so the firewall cannot check requests.",
        next: "Run the installer again with --waf. The setting here is kept.", technical: missingFiles, status: 0,
      }} />}
      <Field orientation="horizontal" data-disabled={switchDisabled ? true : undefined}>
        <Switch id={`${ids}-enabled`} checked={change.busy === "enabled" ? !now.enabled : now.enabled} disabled={switchDisabled} aria-busy={change.busy === "enabled"} aria-describedby={`${ids}-enabled-hint`}
          onCheckedChange={(on) => save("enabled", on, now.mode)} data-testid="firewall-enabled" />
        <FieldContent>
          <FieldLabel htmlFor={`${ids}-enabled`}>Check visitors’ requests</FieldLabel>
          <FieldDescription id={`${ids}-enabled-hint`}>{change.busy === "enabled" ? "Restarting the web server gently…" : now.enabled ? now.ready ? "On for every website, except those whose Protection page turns it off." : "On, but nothing is checked until the firewall’s files are back." : "Off. Nothing is checked or logged."}</FieldDescription>
        </FieldContent>
      </Field>
      <div className="flex flex-col gap-2" data-testid="firewall-mode">
        <span id={`${ids}-mode-label`} className="text-sm font-medium">When a rule matches</span>
        <RadioGroup variant="segmented" name="firewall-mode" aria-labelledby={`${ids}-mode-label`} aria-describedby={`${ids}-mode-about`} value={now.mode} disabled={modeDisabled}
          onValueChange={(value) => { if ((value === "detect" || value === "block") && value !== now.mode) save("mode", now.enabled, value); }} className="w-full max-w-md">
          {modes.map((choice) => <label key={choice.value} htmlFor={`${ids}-mode-${choice.value}`} className="contents">
            <RadioGroupItem id={`${ids}-mode-${choice.value}`} value={choice.value} className="min-w-0 flex-1 px-2" data-testid={`firewall-mode-${choice.value}`}>{choice.label}</RadioGroupItem>
          </label>)}
        </RadioGroup>
        <p id={`${ids}-mode-about`} className="max-w-prose text-sm text-muted-foreground">{change.busy === "mode" ? "Restarting the web server gently…" : mode.about}</p>
      </div>
      <Field orientation="horizontal" data-disabled={disabled ? true : undefined}>
        <Switch id={`${ids}-customers`} checked={change.busy === "customers" ? !now.customers_may_change : now.customers_may_change} disabled={disabled} aria-busy={change.busy === "customers"} aria-describedby={`${ids}-customers-hint`}
          onCheckedChange={(on) => save("customers", now.enabled, now.mode, on)} data-testid="firewall-customers" />
        <FieldContent>
          <FieldLabel htmlFor={`${ids}-customers`}>Customers may change the firewall on their websites</FieldLabel>
          <FieldDescription id={`${ids}-customers-hint`}>{now.customers_may_change
            ? "A customer or reseller can turn it off for their own website, or switch rules off there, on its Protection page."
            : "Off. Customers and resellers see the setting and the matched requests on a website’s Protection page, but only admins change them."}</FieldDescription>
        </FieldContent>
      </Field>
      <Outcome text={change.notice} testId="firewall-notice" />
      {failed && <ProblemAlert problem={failed} testId="firewall-change-problem" />}
      <p className="text-xs text-muted-foreground" data-testid="firewall-rule-set">Rule set: <span translate="no">{now.rule_set}</span>. A website’s own exceptions, and the rules it switches off, are on its Protection page.</p>
      {canEvents && <div className="flex min-w-0 flex-col gap-3">
        <SectionHeader id={eventsHeading} level={3} title="Last matched requests">The most recent requests the rules matched on every website, newest first. Only recent matches are shown, up to 100.</SectionHeader>
        {events.problem && <ProblemAlert problem={events.problem} onRetry={events.retry} testId="firewall-events-problem" />}
        {events.data ? <FirewallEventList events={events.data.items} more={events.data.more} websites labelledBy={eventsHeading} />
          : !events.problem && <div aria-busy="true"><span className="sr-only">Loading the matched requests…</span><Skeleton className="h-20 w-full" /></div>}
      </div>}
    </>}
    {region}
  </section>;
}
