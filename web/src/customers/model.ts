import { useCallback, useEffect, useMemo, useState } from "react";
import type { Problem } from "@/components/problem-alert";
import { allCustomers, ownCustomers, profileFieldFor, setReseller } from "@/lib/customers-api";
import type { CustomerList, CustomerLogin, CustomerSetupLink, ResellerGrant } from "@/lib/customers-api";
import { customerFieldFor, onlyLoginOf, websitesCount } from "@/lib/people";
import { endedLine, offWords, savedLine } from "@/lib/resellers";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { mergeSites } from "@/lib/customer-websites";

import { problemFrom, loginCount, sitesUnread, websitesUnread } from "@/customers/common";
import type { Change, Notice, Profile, Outcome } from "@/customers/common";
import type { PageId } from "@/shell/pages";

// The state and verbs of the Customers list and of one customer's page: the logins and the websites they can
// be given, loading and its problems, the last notice, which row is busy,
// and the changes. The screen below only lays them out.
export function useCustomers(mine: boolean, resource: PageId = "customers") {
  const api = mine ? ownCustomers : allCustomers;
  const shell = useShell();
  const { revision, setPageResource } = shell;
  const [list, setList] = useState<CustomerList>();
  const [sites, setSites] = useState<Website[]>([]);
  // False until the websites were read once: until then a login's websites
  // are a number, not names, and none is called removed.
  const [sitesRead, setSitesRead] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const [sitesProblem, setSitesProblem] = useState<Problem>();
  const [loading, setLoading] = useState(true);
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [attempt, setAttempt] = useState(0);
  const [sitesLoading, setSitesLoading] = useState(true);
  const [sitesAttempt, setSitesAttempt] = useState(0);
  const [said, setSaid] = useState<Notice>();
  const setNotice = (text: string, unowned = 0) => setSaid(text ? { text, unowned } : undefined);
  const [busy, setBusy] = useState("");

  // The logins and the websites are read apart, so each can fail and be read
  // again by itself.
  useEffect(() => {
    let live = true;
    const controller = new AbortController();
    setLoading(true);
    api.list({ signal: controller.signal }).then(
      (next) => { if (live) { setList(next); setProblem(undefined); setLoadedAt(new Date()); setLoading(false); } },
      (error: unknown) => { if (live) { setProblem(problemFrom(error, "The customer logins could not be loaded.")); setLoading(false); } },
    );
    return () => { live = false; controller.abort(); };
  }, [api, revision, attempt]);
  useEffect(() => {
    let live = true;
    const controller = new AbortController();
    setSitesLoading(true);
    listWebsites({ signal: controller.signal }).then(
      (next) => { if (live) { setSites(next); setSitesRead(true); setSitesProblem(undefined); setSitesLoading(false); } },
      (error: unknown) => { if (live) { setSitesProblem(sitesUnread(problemFrom(error, websitesUnread), mine)); setSitesLoading(false); } },
    );
    return () => { live = false; controller.abort(); };
  }, [mine, revision, sitesAttempt]);
  useEffect(() => {
    setPageResource(resource, { data: list, loading, error: problem?.what, loadedAt });
  }, [resource, list, loading, problem, loadedAt, setPageResource]);

  const reloadLogins = useCallback(() => setAttempt((value) => value + 1), []);
  const reloadSites = useCallback(() => setSitesAttempt((value) => value + 1), []);
  // How many changes were made here: each is one more line in Activity.
  const [changes, setChanges] = useState(0);
  const reload = useCallback(() => { reloadLogins(); reloadSites(); setChanges((value) => value + 1); }, [reloadLogins, reloadSites]);
  const byId = useMemo(() => new Map(sites.map((site) => [site.account_id, site])), [sites]);
  const siteOf = useCallback((id: string) => byId.get(id), [byId]);
  const domainOf = useCallback((id: string) => byId.get(id)?.domain, [byId]);
  // The websites only this login can open, by name where the list has them. A
  // reseller has every website its customers have, so none is left alone.
  const unownedAfter = useCallback((login: CustomerLogin) => mine ? [] : onlyLoginOf(login.username, list?.items ?? []).filter((id) => !sitesRead || byId.has(id)), [mine, list, sitesRead, byId]);

  const viewAs = async (login: CustomerLogin) => {
    setBusy(login.username); setProblem(undefined);
    try { await shell.viewAs(login.username); }
    catch (error) { setProblem(problemFrom(error, `The panel could not open ${login.username}'s view.`)); setBusy(""); }
  };
  const turnOn = async (login: CustomerLogin) => {
    setBusy(login.username); setProblem(undefined); setNotice("");
    try { await api.setDisabled(login.username, false); setNotice(`${login.username} can sign in again.`); reload(); }
    catch (error) { setProblem(problemFrom(error, "Sign-in was not turned on.")); }
    finally { setBusy(""); }
  };
  const create = async (username: string, websites: string[], profile: Profile): Promise<Outcome<CustomerSetupLink>> => {
    try {
      const link = await api.create(username, websites, profile);
      setNotice(""); reload();
      return { ok: true, value: link };
    } catch (error) {
      const next = problemFrom(error, "The login was not made.");
      return { ok: false, problem: next, field: profileFieldFor(next.status, next.technical) ?? customerFieldFor(next.status, next.technical) };
    }
  };
  // The name and contact email the admin keeps for a login; an empty one
  // clears it.
  const saveProfile = async (login: CustomerLogin, profile: Profile): Promise<Outcome<CustomerLogin>> => {
    try {
      const value = await api.setProfile(login.username, profile.name, profile.email);
      setNotice(`Saved the name and email of ${login.username}.`); reload();
      return { ok: true, value };
    } catch (error) {
      const next = problemFrom(error, "The name and email were not saved.");
      return { ok: false, problem: next, field: profileFieldFor(next.status, next.technical) };
    }
  };
  // The logins as they are now, read again just before a create (to see what
  // changed while the form was open) and after an unconfirmed one. The page's
  // list takes the answer too.
  const fresh = async (): Promise<CustomerLogin[] | undefined> => {
    try { const next = await api.list(); setList(next); setLoadedAt(new Date()); return next.items; }
    catch { return undefined; }
  };
  // A new setup link for a login this job has just made, whose first link
  // was lost on the way.
  const relink = async (username: string): Promise<Outcome<CustomerSetupLink>> => {
    try { const link = await api.newLink(username); setNotice(""); reload(); return { ok: true, value: link }; }
    catch (error) { return { ok: false, problem: problemFrom(error, "No setup link was made.") }; }
  };
  const apply = async ({ kind, login }: Change, websites: string[]): Promise<Outcome<CustomerLogin | CustomerSetupLink>> => {
    try {
      let value: CustomerLogin | CustomerSetupLink;
      if (kind === "websites") { const saved = await api.setWebsites(login.username, websites); value = saved; setNotice(`${login.username} now has ${websitesCount(saved.websites.length)}.`); }
      else if (kind === "link") { value = await api.newLink(login.username); setNotice(""); }
      else if (kind === "off") {
        value = await api.setDisabled(login.username, true);
        const { until, certain } = offWords(login, list?.items ?? []);
        setNotice(`${login.username} is signed out and cannot sign in until ${until}. ${certain && `${certain} `}${login.websites.length === 1 ? "Their website is not changed and keeps" : "Their websites are not changed and keep"} running.`);
      } else {
        const unowned = unownedAfter(login).length;
        value = await api.remove(login.username);
        setNotice(`Removed ${login.username}'s login. ${mine ? "Nothing was deleted, and the websites are still yours" : "Nothing on the server was deleted"}${unowned === 0 ? "." : unowned === 1 ? "; 1 website now has no customer." : `; ${unowned} websites now have no customer.`}`, unowned);
      }
      reload();
      return { ok: true, value };
    } catch (error) {
      const what = kind === "websites" ? "The websites were not changed." : kind === "link" ? (login.setup === "done" ? "Sign-in was not reset, and no link was made." : "No new setup link was made.") : kind === "off" ? "Sign-in was not turned off." : "The login was not removed.";
      return { ok: false, problem: problemFrom(error, what) };
    }
  };

  // Lets a customer have customers of its own, and make websites; without a
  // grant that ends. Answers what went wrong, if anything did.
  const saveReseller = async (login: CustomerLogin, grant?: ResellerGrant): Promise<Problem | undefined> => {
    try {
      await setReseller(login.username, grant);
      setNotice(grant ? savedLine(login.username, grant) : endedLine(login.username)); reload();
      return undefined;
    } catch (error) { return problemFrom(error, "The reseller was not changed."); }
  };

  // A website the server changed, as it answered (Suspend or Resume
  // websites), so its row shows the new state before the list is read again.
  const applySite = useCallback((site: Website) => { setSites((now) => mergeSites(now, [site])); setChanges((value) => value + 1); }, []);

  const count = !list ? 0 : mine ? list.items.length : loginCount(list);
  const full = list ? count >= list.capacity : false;
  return { api, applySite, changes, count, list, sites, sitesRead, loading, problem, sitesProblem, notice: said, busy, full, siteOf, domainOf, unownedAfter, reload, reloadLogins, reloadSites, sitesLoading, viewAs, turnOn, create, saveProfile, saveReseller, fresh, relink, apply };
}

export type CustomersModel = ReturnType<typeof useCustomers>;
