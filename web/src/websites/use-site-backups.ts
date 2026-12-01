import { useEffect, useRef, useState } from "react";
import { exportPollIntervalMs, getSiteBackups, getSiteExport, pollIntervalMs, shouldPoll, startBackup, startDrill, startExport, startRestore } from "@/lib/site-backups-api";
import type { RestoreWhat, SiteBackups, SiteExport, Snapshot } from "@/lib/site-backups-api";
import { useShell } from "@/shell/context";
import { useAnnouncer, useChange, useRead } from "./state";

// A website's Backups: back up now, test a restore, restore from one backup
// after the domain is typed. A job runs on the server; the page reads again
// every few seconds while one runs and says when it has ended.

export type BackupChange = "backup" | "drill" | "restore";

export function useSiteBackups(accountId: string) {
  const { viewer } = useShell();
  const read = useRead<SiteBackups>("site-backups", (signal) => getSiteBackups(accountId, { signal }), "The backups could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<BackupChange>(announcer);
  const data = read.data;
  const wasRunning = useRef(false);

  useEffect(() => {
    if (!shouldPoll(data)) {
      if (wasRunning.current && data) announcer.say("status", "The job has finished. Its result is shown.");
      wasRunning.current = false;
      return;
    }
    wasRunning.current = true;
    const timer = window.setTimeout(read.retry, pollIntervalMs);
    return () => window.clearTimeout(timer);
  }, [data, read.retry, announcer]);

  const begin = (kind: "backup" | "drill") => change.run(kind, kind === "backup" ? "The backup did not start." : "The restore test did not start.",
    () => (kind === "backup" ? startBackup : startDrill)(accountId), () => { read.retry(); return kind === "backup" ? "The backup has started." : "The restore test has started."; });

  return {
    data, problem: read.problem, loading: read.loading, reload: read.retry, announcement, announcer, ...change,
    // A customer's login sees its backups but takes, restores and tests none.
    can: {
      backUp: viewer.can("POST /api/v1/websites/sites/{account_id}/backups"),
      drill: viewer.can("POST /api/v1/websites/sites/{account_id}/backups/drill"),
      restore: viewer.can("POST /api/v1/websites/sites/{account_id}/backups/restore"),
      setUpStorage: viewer.can("POST /api/v1/websites/backup-storage"),
      export: viewer.can("POST /api/v1/websites/sites/{account_id}/backups/export"),
    },
    running: Boolean(data?.running) || Boolean(change.busy),
    backUpNow: () => begin("backup"),
    testRestore: () => begin("drill"),
    restore: (snapshot: Snapshot, what: RestoreWhat, typed: string) => data ? change.run("restore", "The restore did not start.", () => startRestore(accountId, data, snapshot, what, typed), () => { read.retry(); return "The restore has started."; }) : Promise.resolve(false),
  };
}

// "Download as a cPanel backup": the server makes cpmove-USER.tar.gz while
// the page shows how far it got, then offers it for one download. After a
// download the page reads again until the server has removed its copy.
export function useSiteExport(accountId: string) {
  const read = useRead<SiteExport>(undefined, (signal) => getSiteExport(accountId, { signal }), "The cPanel backup file's state could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<"start">(announcer);
  const [downloaded, setDownloaded] = useState<string>();
  const data = read.data;
  const waiting = Boolean(downloaded) && data?.state === "ready";
  const wasRunning = useRef(false);

  useEffect(() => {
    if (data?.state !== "running" && !waiting) {
      if (wasRunning.current && data) announcer.say("status", data.state === "ready" ? `${data.name} is ready to download.` : data.state === "failed" ? "The file could not be made. The reason is shown." : "");
      wasRunning.current = false;
      return;
    }
    wasRunning.current = data?.state === "running";
    const timer = window.setTimeout(read.retry, exportPollIntervalMs);
    return () => window.clearTimeout(timer);
  }, [data, waiting, read.retry, announcer]);

  const arrived = downloaded !== undefined && data?.state === "none";
  useEffect(() => { if (arrived) announcer.say("status", `${downloaded} has been downloaded; the server removed its copy.`); }, [arrived, downloaded, announcer]);

  return {
    data, problem: read.problem, reload: read.retry, announcement, ...change, downloaded, arrived,
    start: (includeKey: boolean) => change.run("start", "The cPanel backup file was not started.", async () => { setDownloaded(undefined); return startExport(accountId, includeKey && Boolean(data?.has_certificate)); },
      (next) => { read.replace(next); return "The file is being made."; }),
    markDownloaded: (name: string) => { setDownloaded(name); announcer.say("status", "The download has started.", 100); },
  };
}
