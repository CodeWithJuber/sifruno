import { useEffect, useRef, useState } from "react";
import { addDomain, addRedirect, alwaysHttpsOutcome, getSiteDomains, removeDomain, removeRedirect, setAlwaysHttps } from "@/lib/site-domains-api";
import type { SiteDomains, WebsiteRedirect } from "@/lib/site-domains-api";
import { addressFrom } from "@/lib/dns-help";
import type { Address } from "@/lib/dns-help";
import { useAnnouncer, useChange, useRead } from "./state";

// A website's Domains and SSL: its aliases and redirects with an add and a
// remove for each, and its "Always use HTTPS" switch. Each change answers
// with the website's domains as they are now, which become the page's read.
// While an alias's certificate is on its way, the page reads again by itself.

export type DomainChange = "add-domain" | "add-redirect" | `remove-domain:${string}` | `remove-redirect:${string}` | "always-https";

const pendingPollMs = 20000;
// About ten minutes of asking; issuing usually takes one or two.
const pendingPolls = 30;

export function useSiteDomains(accountId: string) {
  const read = useRead<SiteDomains>("site-domains", (signal) => getSiteDomains(accountId, { signal }), "This website's domains could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<DomainChange>(announcer);
  // The switch's position while its change is saved.
  const [httpsTarget, setHttpsTarget] = useState<boolean>();
  const site = read.data;

  const pending = Boolean(site?.aliases.some((alias) => alias.https === "pending"));
  const polls = useRef(0);
  useEffect(() => {
    if (!pending) { polls.current = 0; return; }
    if (polls.current >= pendingPolls) return;
    const timer = window.setTimeout(() => { polls.current += 1; read.retry(); }, pendingPollMs);
    return () => window.clearTimeout(timer);
  }, [pending, site, read.retry]);
  // Still on its way after the page stopped asking: the server keeps trying.
  const stillPending = pending && polls.current >= pendingPolls;

  const apply = async (name: DomainChange, failed: string, work: (current: SiteDomains) => Promise<SiteDomains>, done: (next: SiteDomains) => string) => {
    if (!site) return false;
    return change.run(name, failed, () => work(site), (next) => { read.replace(next); return done(next); });
  };
  const httpsNote = (domain: string, next: SiteDomains) => next.aliases.find((a) => a.name === domain)?.https === "off" ? "" : " Its certificate follows once its DNS points here.";

  return {
    site, problem: read.problem, loading: read.loading, reload: read.retry, announcement, announcer, ...change, httpsTarget, stillPending,
    addAlias: (domain: string) => apply("add-domain", "The domain was not added.", (s) => addDomain(s, domain), (next) => `Added ${domain}.${httpsNote(domain, next)}`),
    removeAlias: (domain: string) => apply(`remove-domain:${domain}`, "The domain was not removed.", (s) => removeDomain(s, domain), () => `Removed ${domain}.`),
    addRedirect: (from: string, to: string, status: 301 | 302) => apply("add-redirect", "The redirect was not added.", (s) => addRedirect(s, from, to, status), () => `Added the redirect from ${from.trim()}.`),
    removeRedirect: (r: WebsiteRedirect) => apply(`remove-redirect:${r.from}`, "The redirect was not removed.", (s) => removeRedirect(s, r.from), () => `Removed the redirect from ${r.from}.`),
    setHttps: async (on: boolean) => {
      setHttpsTarget(on);
      const ok = await apply("always-https", "Always use HTTPS did not change.", (s) => setAlwaysHttps(s, on), (next) => alwaysHttpsOutcome(next));
      setHttpsTarget(undefined);
      // It may have changed meanwhile: read it again, so the switch shows it as it is.
      if (!ok) read.retry();
      return ok;
    },
  };
}

// Where a just-made website's domains point, for the end of New website:
// one read of the website (GET /api/v1/websites/sites/{account_id}), for
// this server's address and the website's own names. Without an account
// id there is nothing to read, and the card says it could not read it.
export function usePointTo(accountId: string | undefined): { address: Address; names: string[] } {
  const [state, setState] = useState<{ address: Address; names: string[] }>({ address: { state: accountId ? "loading" : "unread" }, names: [] });
  useEffect(() => {
    if (!accountId) return;
    const controller = new AbortController();
    setState({ address: { state: "loading" }, names: [] });
    getSiteDomains(accountId, { signal: controller.signal }).then(
      (site) => setState({ address: addressFrom(site.point_to), names: site.aliases.map((alias) => alias.name) }),
      () => { if (!controller.signal.aborted) setState({ address: { state: "unread" }, names: [] }); },
    );
    return () => controller.abort();
  }, [accountId]);
  return state;
}
