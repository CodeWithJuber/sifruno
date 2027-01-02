import { useEffect, useRef } from "react";
import { getCron, maxJobs, runCron, saveCron, scheduleWords } from "@/lib/site-tools-api";
import type { CronJob, WebsiteCron } from "@/lib/site-tools-api";
import type { Website } from "@/lib/websites-api";
import { useAnnouncer, useChange, useRead } from "./state";

// A website's cron jobs: the list, add one, remove one, save them again. The whole list is
// saved each time with the revision the page has, so a change made meanwhile
// elsewhere is refused instead of lost. Run now starts one saved job; while
// any job runs, the list is read again every few seconds.

const runningPollMs = 3000;

export function useSiteCron(site: Website, onRevision: (revision: number) => void) {
  const read = useRead<WebsiteCron>(undefined, (signal) => getCron(site.account_id, { signal }), "The cron jobs could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<"add" | "again" | `remove-${number}` | `run-${number}`>(announcer);
  const jobs = read.data?.jobs ?? [];
  const revision = Math.max(site.revision, read.data?.revision ?? 0);
  const plain = (list: { schedule: string; command: string }[]): CronJob[] => list.map((j) => ({ schedule: j.schedule, command: j.command }));

  const save = (name: "add" | "again" | `remove-${number}`, next: CronJob[], done: string | ((saved: WebsiteCron) => string)) => change.run(name, "The cron jobs were not saved.", () => saveCron(site.account_id, revision, next),
    (saved) => { read.replace(saved); onRevision(saved.revision); return typeof done === "string" ? done : done(saved); });

  const add = (job: CronJob) => save("add", [...plain(jobs), job], `Cron job added. ${scheduleWords(job.schedule) ?? `Schedule: ${job.schedule}`}.`);
  const remove = (index: number) => save(`remove-${index}`, plain(jobs.filter((_, i) => i !== index)), `Cron job ${index + 1} removed.`);
  // The same list once more: the server then writes the jobs so that each
  // run's end is kept. Where it could not, the page's note says so, and
  // nothing here says that it worked.
  const again = () => save("again", plain(jobs), (saved) => saved.recorded ? "Cron jobs saved. How each one ends is kept from its next run on." : "");

  // The job's result shows under Last run, so what is said names where.
  const runNow = (index: number) => change.run(`run-${index}`, "The job was not started.", () => runCron(site.account_id, revision, jobs[index]?.id ?? ""),
    (answer) => {
      read.replace(answer); onRevision(answer.revision);
      return answer.jobs[index]?.running_since ? `Cron job ${index + 1} was started. Last run says how it goes.` : `Cron job ${index + 1} ran. See Last run.`;
    });

  // A run that goes on ends without the page being told: ask until none does.
  // A failed look says nothing and is tried again.
  const running = jobs.some((j) => j.running_since);
  const replace = useRef(read.replace);
  replace.current = read.replace;
  useEffect(() => {
    if (!running || change.busy) return;
    const controller = new AbortController();
    let timer: number | undefined;
    const look = () => {
      timer = window.setTimeout(() => getCron(site.account_id, { signal: controller.signal }).then(
        (value) => { if (!controller.signal.aborted) { replace.current(value); if (value.jobs.some((j) => j.running_since)) look(); } },
        () => { if (!controller.signal.aborted) look(); },
      ), runningPollMs);
    };
    look();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [running, change.busy, site.account_id]);

  return {
    cron: read.data, problem: read.problem, loading: read.loading, retry: read.retry,
    jobs, full: jobs.length >= maxJobs, tried: change.last === "again", add, again, remove, runNow, announcement, ...change,
  };
}
