import { getCron, maxJobs, saveCron, scheduleWords } from "@/lib/site-tools-api";
import type { CronJob, WebsiteCron } from "@/lib/site-tools-api";
import type { Website } from "@/lib/websites-api";
import { useAnnouncer, useChange, useRead } from "./state";

// A website's cron jobs: the list, add one, remove one, save them again. The whole list is
// saved each time with the revision the page has, so a change made meanwhile
// elsewhere is refused instead of lost.

export function useSiteCron(site: Website, onRevision: (revision: number) => void) {
  const read = useRead<WebsiteCron>(undefined, (signal) => getCron(site.account_id, { signal }), "The cron jobs could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<"add" | "again" | `remove-${number}`>(announcer);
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

  return {
    cron: read.data, problem: read.problem, loading: read.loading, retry: read.retry,
    jobs, full: jobs.length >= maxJobs, tried: change.last === "again", add, again, remove, announcement, ...change,
  };
}
