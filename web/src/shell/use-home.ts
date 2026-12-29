import { useCallback, useEffect, useMemo, useState } from "react";
import type { ServerReport } from "@/lib/api";
import { getAlerts } from "@/lib/alerts-api";
import type { AlertsState } from "@/lib/alerts-api";
import { makesWebsites, passkeyLoginStatus } from "@/lib/auth-api";
import type { PasskeyStatus } from "@/lib/auth-api";
import { listCustomers } from "@/lib/customers-api";
import type { CustomerList } from "@/lib/customers-api";
import type { Reading } from "@/lib/get-started";
import { getBackupStorage } from "@/lib/site-backups-api";
import type { BackupStorage } from "@/lib/site-backups-api";
import { listApiTokens } from "@/lib/tokens-api";
import type { TokenList } from "@/lib/tokens-api";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { listWebsiteJobs } from "@/lib/wordpress-api";
import type { WebsiteJob } from "@/lib/wordpress-api";
import { hostNameOf } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { customerHome, homeModel } from "@/shell/home-model";
import { pickWorkingSite, workingSiteKey } from "@/shell/tools";
import type { CustomerHomeModel, HomeModel } from "@/shell/home-model";
import { useRead } from "@/websites/state";
import { useRetry } from "@/hooks/use-retry";

// Home's behaviour behind one call. The admin's (useHome): it reads the five
// sources, and the server's checks and the API tokens when the viewer may, again when Home opens and on Refresh, folds them with the server's
// readings into what Home shows (home-model.ts), and offers the one thing
// Home changes: hiding Get started once it is complete. That choice is this
// browser's only; the list comes back if a step stops being done. A
// customer's (useCustomerHome): one read, of its own websites, each with its
// last backup.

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
// again: this reading's own "Try again" (useRetry).
function useReading<T>(read: (signal: AbortSignal) => Promise<T>, revision: number, allowed = true, again?: { attempt: number; settle: () => void }): Reading<T> {
  const attempt = again?.attempt, settle = again?.settle;
  const [reading, setReading] = useState<Reading<T>>(loading);
  useEffect(() => {
    if (!allowed) return;
    const controller = new AbortController();
    read(controller.signal)
      .then((data) => { if (!controller.signal.aborted) { setReading({ data }); settle?.(); } })
      .catch((error: unknown) => { if (!controller.signal.aborted) { setReading(failed(error)); settle?.(); } });
    return () => controller.abort();
  }, [read, revision, allowed, attempt, settle]);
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
export function useHome({ revision, server, origin, restricted = false, alerts: alertsAllowed = false, tokens: tokensAllowed = false }: { revision: number; server?: ServerReport; origin: string; restricted?: boolean; alerts?: boolean; tokens?: boolean }): HomeModel & { hideSetup: () => void; retryAlerts: () => void; alertsRetrying: boolean; retrySites: () => Promise<void> } {
  const address = useReading(readAddress, revision);
  const sitesAgain = useRetry();
  const websites = useReading(readWebsites, revision, true, sitesAgain);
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
  return { ...model, hideSetup, retryAlerts, alertsRetrying, retrySites: sitesAgain.retry };
}

// A customer's Home: the website list, read again on Refresh and on "Try
// again", folded into what Home shows (customerHome). The list carries each
// website's state, certificate, disk space, traffic and last backup, so the
// one answer decides everything Home lists, and the order of the websites
// with it. The list's read is reported to the shell as Home's, as every page
// that reads for itself does.
export function useCustomerHome(): CustomerHomeModel & { retry: () => void; reading: boolean; username?: string } {
  const { viewer, hostContact } = useShell();
  const session = viewer.session;
  const list = useRead("home", readWebsites, "Your websites could not be loaded.");
  // While an admin views as a customer, the login in question is that customer's.
  const username = session?.view_as ?? session?.username;
  // The host by its name in Home's sentences, when the admin set one.
  const hostName = hostNameOf(hostContact);
  // viewer.can answers from the session's routes, so the session is what the model depends on.
  const model = useMemo(() => customerHome({ websites: list.data, problem: list.problem, can: viewer.can, username, makes: makesWebsites(session), hostName }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [list.data, list.problem, session, username, hostName]);
  return { ...model, retry: list.retry, reading: list.loading, ...(username ? { username } : {}) };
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
