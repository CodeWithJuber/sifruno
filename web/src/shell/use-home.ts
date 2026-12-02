import { useCallback, useEffect, useMemo, useState } from "react";
import type { ServerReport } from "@/lib/api";
import { passkeyLoginStatus } from "@/lib/auth-api";
import type { PasskeyStatus } from "@/lib/auth-api";
import { listCustomers } from "@/lib/customers-api";
import type { CustomerList } from "@/lib/customers-api";
import type { Reading } from "@/lib/get-started";
import { getBackupStorage } from "@/lib/site-backups-api";
import type { BackupStorage } from "@/lib/site-backups-api";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { listWebsiteJobs } from "@/lib/wordpress-api";
import type { WebsiteJob } from "@/lib/wordpress-api";
import { homeModel } from "@/shell/home-model";
import type { HomeModel } from "@/shell/home-model";

// Home's behaviour behind one call: it reads the five sources again when
// Home opens and on Refresh, folds them with the server's readings into
// what Home shows (home-model.ts), and offers the one thing Home changes:
// hiding Get started once it is complete. That choice is this browser's
// only; the list comes back if a step stops being done.

const hiddenKey = "sifruno-get-started-hidden";
function readHidden(): boolean {
  try { return localStorage.getItem(hiddenKey) === "1"; } catch { return false; }
}
function writeHidden() {
  try { localStorage.setItem(hiddenKey, "1"); } catch { /* A private window may refuse storage; the list then hides until reload. */ }
}

const loading = { loading: true } as const;
const failed = (error: unknown): { error: string } => ({ error: error instanceof Error ? error.message : "The panel could not read this. Refresh to try again." });

function useReading<T>(read: (signal: AbortSignal) => Promise<T>, revision: number): Reading<T> {
  const [reading, setReading] = useState<Reading<T>>(loading);
  useEffect(() => {
    const controller = new AbortController();
    read(controller.signal)
      .then((data) => { if (!controller.signal.aborted) setReading({ data }); })
      .catch((error: unknown) => { if (!controller.signal.aborted) setReading(failed(error)); });
    return () => controller.abort();
  }, [read, revision]);
  return reading;
}

// Module-level, so each reading's effect runs only when the revision changes.
const readAddress = (): Promise<PasskeyStatus> => passkeyLoginStatus();
const readWebsites = (signal: AbortSignal): Promise<Website[]> => listWebsites({ signal });
const readJobs = (signal: AbortSignal): Promise<WebsiteJob[]> => listWebsiteJobs({ signal });
const readBackups = (signal: AbortSignal): Promise<BackupStorage> => getBackupStorage({ signal });
const readCustomers = (signal: AbortSignal): Promise<CustomerList> => listCustomers({ signal });

export function useHome({ revision, server, origin }: { revision: number; server?: ServerReport; origin: string }): HomeModel & { hideSetup: () => void } {
  const address = useReading(readAddress, revision);
  const websites = useReading(readWebsites, revision);
  const jobs = useReading(readJobs, revision);
  const backups = useReading(readBackups, revision);
  const customers = useReading(readCustomers, revision);
  const [setupHidden, setSetupHidden] = useState(readHidden);
  const hideSetup = useCallback(() => { writeHidden(); setSetupHidden(true); }, []);
  const model = useMemo(() => homeModel({ address, websites, jobs, backups, customers, origin, server, setupHidden }), [address, websites, jobs, backups, customers, origin, server, setupHidden]);
  return { ...model, hideSetup };
}
