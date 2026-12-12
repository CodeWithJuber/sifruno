import { useCallback, useEffect, useMemo, useState } from "react";
import type { ServerReport } from "@/lib/api";
import { getAlerts } from "@/lib/alerts-api";
import type { AlertsState } from "@/lib/alerts-api";
import { passkeyLoginStatus } from "@/lib/auth-api";
import type { PasskeyStatus } from "@/lib/auth-api";
import { listCustomers } from "@/lib/customers-api";
import type { CustomerList } from "@/lib/customers-api";
import type { Reading } from "@/lib/get-started";
import { getBackupStorage, getSiteBackups } from "@/lib/site-backups-api";
import type { BackupStorage, SiteBackups } from "@/lib/site-backups-api";
import { listApiTokens } from "@/lib/tokens-api";
import type { TokenList } from "@/lib/tokens-api";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { listWebsiteJobs } from "@/lib/wordpress-api";
import type { WebsiteJob } from "@/lib/wordpress-api";
import { backupNote } from "@/lib/website-view";
import type { BackupNote } from "@/lib/website-view";
import { hostLabel, hostNameOf } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { customerHome, homeModel } from "@/shell/home-model";
import { pickWorkingSite, workingSiteKey } from "@/shell/tools";
import type { CustomerHomeModel, HomeModel } from "@/shell/home-model";
import { useRead } from "@/websites/state";

// Home's behaviour behind one call. The admin's (useHome): it reads the five
// sources, and the server's checks and the API tokens when the viewer may, again when Home opens and on Refresh, folds them with the server's
// readings into what Home shows (home-model.ts), and offers the one thing
// Home changes: hiding Get started once it is complete. That choice is this
// browser's only; the list comes back if a step stops being done. A
// customer's (useCustomerHome): one read, of its own websites.

const hiddenKey = "sifruno-get-started-hidden";
function readHidden(): boolean {
  try { return localStorage.getItem(hiddenKey) === "1"; } catch { return false; }
}
function writeHidden() {
  try { localStorage.setItem(hiddenKey, "1"); } catch { /* A private window may refuse storage; the list then hides until reload. */ }
}

const loading = { loading: true } as const;
const failed = (error: unknown): { error: string } => ({ error: error instanceof Error ? error.message : "The panel could not read this. Refresh to try again." });

// allowed false: never asked for (a source this viewer may not read); the
// caller leaves the reading out.
function useReading<T>(read: (signal: AbortSignal) => Promise<T>, revision: number, allowed = true): Reading<T> {
  const [reading, setReading] = useState<Reading<T>>(loading);
  useEffect(() => {
    if (!allowed) return;
    const controller = new AbortController();
    read(controller.signal)
      .then((data) => { if (!controller.signal.aborted) setReading({ data }); })
      .catch((error: unknown) => { if (!controller.signal.aborted) setReading(failed(error)); });
    return () => controller.abort();
  }, [read, revision, allowed]);
  return reading;
}

// Module-level, so each reading's effect runs only when the revision changes.
const readAddress = (): Promise<PasskeyStatus> => passkeyLoginStatus();
const readWebsites = (signal: AbortSignal): Promise<Website[]> => listWebsites({ signal });
const readJobs = (signal: AbortSignal): Promise<WebsiteJob[]> => listWebsiteJobs({ signal });
const readBackups = (signal: AbortSignal): Promise<BackupStorage> => getBackupStorage({ signal });
const readCustomers = (signal: AbortSignal): Promise<CustomerList> => listCustomers({ signal });
const readTokens = (signal: AbortSignal): Promise<TokenList> => listApiTokens({ signal });

// The server's checks (GET /api/v1/alerts), for a viewer that may read them;
// never asked for otherwise. Read on its own, so a slow answer holds back
// nothing else on Home. "Try again" reads it once more.
// retrying: "Try again" was pressed and its answer has not come yet.
function useAlertsReading(allowed: boolean, revision: number): { reading?: Reading<AlertsState>; retry: () => void; retrying: boolean } {
  const [tries, setTries] = useState(0);
  const [reading, setReading] = useState<Reading<AlertsState>>(loading);
  const [retrying, setRetrying] = useState(false);
  useEffect(() => {
    if (!allowed) return;
    const controller = new AbortController();
    const done = (next: Reading<AlertsState>) => { if (!controller.signal.aborted) { setReading(next); setRetrying(false); } };
    getAlerts({ signal: controller.signal }).then((data) => done({ data }), (error: unknown) => done(failed(error)));
    return () => controller.abort();
  }, [allowed, revision, tries]);
  const retry = useCallback(() => { setReading(loading); setRetrying(true); setTries((n) => n + 1); }, []);
  return allowed ? { reading, retry, retrying } : { retry, retrying: false };
}

// The admin's Home. Four of its five sources are refused to a customer's
// login, so a restricted viewer gets useCustomerHome instead (Home.tsx);
// restricted is passed on so that no Get started step is ever worked out
// for one. tokens: whether the viewer may read the API tokens (viewer.can
// of their route); never asked for otherwise, and a read that fails only
// leaves their items out.
export function useHome({ revision, server, origin, restricted = false, alerts: alertsAllowed = false, tokens: tokensAllowed = false }: { revision: number; server?: ServerReport; origin: string; restricted?: boolean; alerts?: boolean; tokens?: boolean }): HomeModel & { hideSetup: () => void; retryAlerts: () => void; alertsRetrying: boolean } {
  const address = useReading(readAddress, revision);
  const websites = useReading(readWebsites, revision);
  const jobs = useReading(readJobs, revision);
  const backups = useReading(readBackups, revision);
  const customers = useReading(readCustomers, revision);
  const readsTokens = tokensAllowed && !restricted;
  const tokenReading = useReading(readTokens, revision, readsTokens);
  const tokens = readsTokens ? tokenReading : undefined;
  const { reading: alerts, retry: retryAlerts, retrying: alertsRetrying } = useAlertsReading(alertsAllowed && !restricted, revision);
  const [setupHidden, setSetupHidden] = useState(readHidden);
  const hideSetup = useCallback(() => { writeHidden(); setSetupHidden(true); }, []);
  const model = useMemo(() => homeModel({ address, websites, jobs, backups, customers, origin, server, setupHidden, restricted, ...(alerts ? { alerts } : {}), ...(tokens ? { tokens } : {}) }),
    [address, websites, jobs, backups, customers, origin, server, setupHidden, restricted, alerts, tokens]);
  return { ...model, hideSetup, retryAlerts, alertsRetrying };
}

// A customer's Home: the website list, read again on Refresh and on "Try
// again", folded into what Home shows (customerHome). The list carries each
// website's state, certificate, disk space and traffic; each website's
// backups (useWebsiteBackups) say whether its last backup failed. The
// list's read is reported to the shell as Home's, as every page that reads
// for itself does.
export function useCustomerHome(): CustomerHomeModel & { retry: () => void; reading: boolean; username?: string } {
  const { viewer, hostContact } = useShell();
  const session = viewer.session;
  const list = useRead("home", readWebsites, "Your websites could not be loaded.");
  const backups = useWebsiteBackups(list.data, viewer.can(siteBackupsRoute));
  // While an admin views as a customer, the login in question is that customer's.
  const username = session?.view_as ?? session?.username;
  // The host by its name in Home's sentences, when the admin set one.
  const hostName = hostNameOf(hostContact);
  // What each website's backups say, with the host named as Home names it.
  const notes = useMemo(() => backups && new Map([...backups].map(([id, reading]): [string, Reading<BackupNote>] =>
    [id, "data" in reading ? { data: backupNote(reading.data, hostLabel(hostName)) } : reading])), [backups, hostName]);
  // viewer.can answers from the session's routes, so the session is what the model depends on.
  const model = useMemo(() => customerHome({ websites: list.data, problem: list.problem, can: viewer.can, username, hostName, ...(notes ? { backups: notes } : {}) }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [list.data, list.problem, session, username, hostName, notes]);
  return { ...model, retry: list.retry, reading: list.loading, ...(username ? { username } : {}) };
}

// Each website's backups, the read its page's header makes, for a customer's
// Home to list a backup that failed. Read once each answer of the website
// list has arrived (so again on Refresh and "Try again"), at most
// backupReadsAtOnce at a time: each one lists the website's backups in the
// backup storage. A partly deleted website has no hosting account and is not
// read. allowed: the login may use the route; when it may not, nothing is
// read and the answer is undefined. Until a website's answer arrives, the
// one before it is kept, so an item does not blink on Refresh.
const siteBackupsRoute = "GET /api/v1/websites/sites/{account_id}/backups";
const backupReadsAtOnce = 2;
type BackupReadings = ReadonlyMap<string, Reading<SiteBackups>>;
function useWebsiteBackups(websites: readonly Website[] | undefined, allowed: boolean): BackupReadings | undefined {
  const [readings, setReadings] = useState<BackupReadings>(() => new Map());
  useEffect(() => {
    if (!allowed || !websites) return;
    const ids = websites.filter((site) => site.state !== "partly_deleted").map((site) => site.account_id);
    // Only the websites the list still has.
    setReadings((before) => new Map([...before].filter(([id]) => ids.includes(id))));
    const controller = new AbortController();
    const queue = [...ids];
    const done = (id: string, reading: Reading<SiteBackups>) => {
      if (!controller.signal.aborted) setReadings((before) => new Map(before).set(id, reading));
    };
    const worker = async () => {
      for (let id = queue.shift(); id !== undefined && !controller.signal.aborted; id = queue.shift()) {
        try { done(id, { data: await getSiteBackups(id, { signal: controller.signal }) }); }
        catch (error) { done(id, failed(error)); }
      }
    };
    for (let n = 0; n < Math.min(backupReadsAtOnce, queue.length); n++) void worker();
    return () => controller.abort();
  }, [websites, allowed]);
  return allowed ? readings : undefined;
}

// The website a customer's Home tools open, among the login's websites (ids,
// in the Home's order), and the way to pick another. The pick is this
// browser's only, kept for each login (an admin viewing as a customer keeps
// that customer's); a website the login no longer has falls back to the
// first.
function readPick(key: string | undefined): string | null {
  if (!key) return null;
  try { return localStorage.getItem(key); } catch { return null; }
}
function writePick(key: string | undefined, id: string) {
  if (!key) return;
  try { localStorage.setItem(key, id); } catch { /* A private window may refuse storage; the pick then lasts until reload. */ }
}

export function useWorkingSite(username: string | undefined, ids: readonly string[]): { picked: string | undefined; pick: (id: string) => void } {
  const key = username ? workingSiteKey(username) : undefined;
  const [choice, setChoice] = useState(() => ({ key, id: readPick(key) }));
  // Another login (view as another customer): its own pick.
  const stored = choice.key === key ? choice.id : readPick(key);
  const pick = useCallback((id: string) => { writePick(key, id); setChoice({ key, id }); }, [key]);
  return { picked: pickWorkingSite(ids, stored), pick };
}
