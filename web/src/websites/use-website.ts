import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AuthError } from "@/lib/auth-api";
import { listCustomers } from "@/lib/customers-api";
import type { CustomerList } from "@/lib/customers-api";
import { phpSettingsRoutes } from "@/lib/php-settings-api";
import { getSiteBackups } from "@/lib/site-backups-api";
import type { SiteBackups } from "@/lib/site-backups-api";
import type { SiteTabId } from "@/lib/site-page";
import { getUsage } from "@/lib/site-tools-api";
import { deletedSummary, getWebsite } from "@/lib/websites-api";
import type { WebsiteDeleted, WebsiteDetail, WebsiteUsage } from "@/lib/websites-api";
import { loginsOfWebsite } from "@/lib/website-customers";
import { headerFacts, websiteSections } from "@/lib/website-view";
import { openRoute } from "@/lib/terminal-api";
import { useShell } from "@/shell/context";
import type { PageId } from "@/shell/pages";
import { problemFrom, useAnnouncer, useRead } from "./state";
import type { Problem } from "./state";

// The shell's page for each tab.
export const tabPages: Record<SiteTabId, PageId> = { overview: "website", domains: "site-domains", files: "site-files", databases: "site-databases", backups: "site-backups", cron: "site-cron", logs: "site-logs", terminal: "site-terminal", settings: "site-settings" };

// One website's page: the website, its usage and its backups (the header
// shows all three on every tab), the sections it has for this login, whose
// website it is (for an admin), and what happens after a delete. The tabs
// this page draws itself report the website's read to the shell; the others
// report their own.

const ownTabs: readonly SiteTabId[] = ["overview", "settings", "cron", "logs", "terminal"];

// One customer login that can open the website. off: the login is turned
// off, so nobody can sign in with it now.
export interface WebsiteCustomer { username: string; off: boolean }
// Whose website it is, as the admin's page shows it. logins is undefined
// until the first read ends; failed: that read did not work, and the rest
// of the page is not affected.
export interface WebsiteCustomers { logins?: WebsiteCustomer[]; loading: boolean; failed: boolean; retry: () => Promise<void> }

export type PatchWebsite = (fields: Pick<WebsiteDetail, "php_versions" | "php_installable"> | Pick<WebsiteDetail, "revision" | "limits">) => void;

// Partial deletion keeps the account's last revision, so even a matching
// reply can describe an account that no longer exists.
function superseded(site: WebsiteDetail, revision: number) {
  return site.state === "partly_deleted" || revision < site.revision;
}

// siteActions: whether the viewer may use the Settings tab's own actions.
// A viewer without them that may read the website's PHP settings (a
// customer's login) still has the Settings tab, to read them there.
// customersAllowed: whether the viewer may read the customer logins (an
// admin that is not viewing as a customer). When it is false the logins are
// never asked for, and customers is undefined.
export function useWebsite(accountId: string, tab: SiteTabId, siteActions: boolean, customersAllowed = false) {
  const { viewer } = useShell();
  const readsPhpSettings = viewer.can(phpSettingsRoutes.read);
  const site = useRead<WebsiteDetail>(ownTabs.includes(tab) ? tabPages[tab] : undefined, (signal) => getWebsite(accountId, { signal }), "This website could not be loaded.");
  const live = Boolean(site.data) && site.data?.state !== "partly_deleted";
  const usage = useRead<WebsiteUsage>(undefined, (signal) => getUsage(accountId, { signal }), "The usage could not be loaded.", live);
  const backups = useRead<SiteBackups>(undefined, (signal) => getSiteBackups(accountId, { signal }), "The backups could not be loaded.", live);
  const logins = useRead<CustomerList>(undefined, (signal) => listCustomers({ signal }), "The customer logins could not be read.", customersAllowed);
  const loginItems = logins.data?.items;
  const customerLogins = useMemo(() => loginItems && loginsOfWebsite(loginItems, accountId).map((username): WebsiteCustomer => ({ username, off: loginItems.some((login) => login.username === username && login.disabled) })), [loginItems, accountId]);
  const customers: WebsiteCustomers | undefined = customersAllowed
    ? { logins: customerLogins, loading: logins.loading && !logins.data, failed: Boolean(logins.problem) && !logins.data, retry: logins.retry }
    : undefined;
  const [deleted, setDeleted] = useState<WebsiteDeleted>();
  const { text: announcement, announcer } = useAnnouncer();
  const onDeleted = useCallback((done: WebsiteDeleted) => setDeleted(done), []);

  // True once the person has moved between tabs: a tab then moves focus to
  // its first heading. On arrival the website's name has focus instead.
  const firstTab = useRef(tab);
  const movedOn = useRef(false);
  const navigated = movedOn.current || tab !== firstTab.current;
  useEffect(() => { if (tab !== firstTab.current) movedOn.current = true; }, [tab]);
  // Settings and limits can queue a success announcement in the same batch.
  useEffect(() => { if (site.data?.state === "partly_deleted") announcer.clear("status"); }, [site.data?.state, announcer]);
  // After a delete the dialog is gone: say what went.
  useEffect(() => { if (deleted) announcer.say("status", deletedSummary(deleted) || `${deleted.domain} was deleted.`, 100); }, [deleted, announcer]);

  // A late action must not roll back a newer website or clear its read error.
  const replace = (next: WebsiteDetail) => {
    const current = site.latest();
    if (current && superseded(current, next.revision)) return false;
    site.replace(next);
    return true;
  };
  const patch: PatchWebsite = (fields) => {
    const current = site.latest();
    if (!current || ("revision" in fields && superseded(current, fields.revision))) return;
    site.updateData({ ...current, ...fields });
  };
  const data = site.data;
  return {
    site: data, problem: site.problem, loading: site.loading, retry: site.retry, replace, patch,
    usage: usage.data, usageFailed: Boolean(usage.problem) && !usage.data, retryUsage: usage.retry,
    backups: backups.data, backupsFailed: Boolean(backups.problem) && !backups.data, backupsReading: backups.loading && !backups.data, retryBackups: backups.retry,
    facts: data ? headerFacts(data, backups.data, Boolean(backups.problem) && !backups.data) : [],
    sections: data ? websiteSections(data.state, siteActions, tab, readsPhpSettings, !viewer.restricted && viewer.can(openRoute)) : [],
    customers,
    deleted, onDeleted, navigated, announcement, announcer,
  };
}

// "View as customer" from a website's page: the shell asks the server to
// give this admin's session the customer's access and then opens the
// customer's Websites. busy is the username being opened; problem is why
// it did not open.
export function useViewAsCustomer() {
  const { viewAs } = useShell();
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<Problem>();
  const running = useRef(false);
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const open = useCallback(async (username: string) => {
    if (running.current) return;
    running.current = true;
    setBusy(username); setProblem(undefined);
    try {
      await viewAs(username);
    } catch (error) {
      const what = `The panel could not open ${username}'s view.`;
      // The sign-in client's error carries the server's own sentence.
      if (mounted.current) setProblem(error instanceof AuthError
        ? { what, why: error.message, next: "Reload the page and try again. The Customers page shows each login's state.", technical: `POST /api/v1/session/view-as: ${error.code}${error.status ? ` (HTTP ${error.status})` : ""}`, status: error.status }
        : problemFrom(error, what));
    } finally {
      running.current = false;
      if (mounted.current) setBusy("");
    }
  }, [viewAs]);
  return { busy, problem, open, dismiss: useCallback(() => setProblem(undefined), []) };
}
