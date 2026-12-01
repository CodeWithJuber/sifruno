import { useCallback, useEffect, useRef, useState } from "react";
import { getSiteBackups } from "@/lib/site-backups-api";
import type { SiteBackups } from "@/lib/site-backups-api";
import type { SiteTabId } from "@/lib/site-page";
import { getUsage } from "@/lib/site-tools-api";
import { deletedSummary, getWebsite } from "@/lib/websites-api";
import type { WebsiteDeleted, WebsiteDetail, WebsiteUsage } from "@/lib/websites-api";
import { headerFacts, websiteSections } from "@/lib/website-view";
import { useShell } from "@/shell/context";
import type { PageId } from "@/shell/pages";
import { useAnnouncer, useRead } from "./state";

// The shell's page for each tab.
export const tabPages: Record<SiteTabId, PageId> = { overview: "website", domains: "site-domains", files: "site-files", databases: "site-databases", backups: "site-backups", cron: "site-cron", logs: "site-logs", settings: "site-settings" };

// One website's page: the website, its usage and its backups (the header
// shows all three on every tab), the sections it has for this login, and
// what happens after a delete. The tabs this page draws itself report the
// website's read to the shell; the others report their own.

const ownTabs: readonly SiteTabId[] = ["overview", "settings", "cron", "logs"];

// Whether the viewer may change the website's PHP, folder or state, or
// delete it: the Settings tab's own actions. A customer's login may not.
export const siteActionsFor = (can: (route: string) => boolean) => can("POST /api/v1/websites/sites/{account_id}/php") || can("POST /api/v1/websites/sites/{account_id}/folder")
  || can("POST /api/v1/websites/sites/{account_id}/state") || can("POST /api/v1/websites/sites/{account_id}/delete");

export function useWebsite(accountId: string, tab: SiteTabId) {
  const { viewer } = useShell();
  const site = useRead<WebsiteDetail>(ownTabs.includes(tab) ? tabPages[tab] : undefined, (signal) => getWebsite(accountId, { signal }), "This website could not be loaded.");
  const live = Boolean(site.data) && site.data?.state !== "partly_deleted";
  const usage = useRead<WebsiteUsage>(undefined, (signal) => getUsage(accountId, { signal }), "The usage could not be loaded.", live);
  const backups = useRead<SiteBackups>(undefined, (signal) => getSiteBackups(accountId, { signal }), "The backups could not be loaded.", live);
  const [deleted, setDeleted] = useState<WebsiteDeleted>();
  const { text: announcement, announcer } = useAnnouncer();
  const onDeleted = useCallback((done: WebsiteDeleted) => setDeleted(done), []);

  // True once the person has moved between tabs: a tab then moves focus to
  // its first heading. On arrival the website's name has focus instead.
  const firstTab = useRef(tab);
  const movedOn = useRef(false);
  const navigated = movedOn.current || tab !== firstTab.current;
  useEffect(() => { if (tab !== firstTab.current) movedOn.current = true; }, [tab]);
  // After a delete the dialog is gone: say what went.
  useEffect(() => { if (deleted) announcer.say("status", deletedSummary(deleted) || `${deleted.domain} was deleted.`, 100); }, [deleted, announcer]);

  const data = site.data;
  return {
    site: data, problem: site.problem, loading: site.loading, retry: site.retry, replace: site.replace,
    usage: usage.data, usageFailed: Boolean(usage.problem) && !usage.data, retryUsage: usage.retry,
    backups: backups.data, backupsFailed: Boolean(backups.problem) && !backups.data, backupsReading: backups.loading && !backups.data,
    facts: data ? headerFacts(data, backups.data, Boolean(backups.problem) && !backups.data) : [],
    sections: data ? websiteSections(data.state, siteActionsFor(viewer.can), tab) : [],
    siteActions: siteActionsFor(viewer.can),
    deleted, onDeleted, navigated, announcement, announcer,
  };
}
