import { useState } from "react";
import type { Problem } from "@/components/problem-alert";
import { doneWords, makeRows, oldRows, stoppedProblem, tickedRows } from "@/lib/old-forwards";
import type { MailMoveLook } from "@/lib/mail-move";
import type { WebsiteEmail } from "@/lib/website-email-api";
import type { Announcer } from "@/websites/state";

// The behaviour of the part "Forwarders on the old server"
// (OldForwardersPart.tsx): which rows are ticked, and making them. run is the
// card's own, which lets one thing happen at a time. take shows the page's
// list as a change answered it. here says whether the page is still there.
export function useOldForwards({ email, look, run, take, here, announcer, onMake }: {
  email: WebsiteEmail; look: MailMoveLook | undefined; run: (work: () => Promise<void>) => Promise<boolean>; take: (next: WebsiteEmail) => void; here: () => boolean; announcer: Announcer; onMake: () => void;
}) {
  const [own, setOwn] = useState<Record<string, boolean>>({});
  const [refused, setRefused] = useState<Record<string, string>>({});
  const [problem, setProblem] = useState<Problem>();
  const [progress, setProgress] = useState<{ done: number; total: number }>();
  const [said, setSaid] = useState("");
  const chosen = look ? tickedRows(oldRows(look, email), own, email) : [], rows = look ? oldRows(look, email, chosen) : [];
  const clear = () => { setRefused({}); setProblem(undefined); setSaid(""); };
  return {
    rows, chosen, refused, problem, progress, said, clear,
    tick: (name: string, on: boolean) => setOwn((all) => ({ ...all, [name]: on })),
    tickAll: (names: string[], on: boolean) => setOwn((all) => ({ ...all, ...Object.fromEntries(names.map((name) => [name, on])) })),
    make: () => run(async () => {
      if (!look || chosen.length === 0) return;
      clear(); onMake();
      const total = chosen.length;
      setProgress({ done: 0, total });
      try {
        const result = await makeRows(chosen, look, email, (next, done) => {
          if (!here()) return false;
          take(next); setProgress({ done, total });
          return true;
        });
        if (!here()) return;
        const words = doneWords(result, email.domain);
        setRefused(result.refused);
        if (result.problem) setProblem({ ...stoppedProblem(result.problem, result.made.length, total), status: result.problem.status }); else setSaid(words);
        announcer.say("old-forwards", result.problem ? result.problem.message : words);
      } finally {
        if (here()) setProgress(undefined);
      }
    }),
  };
}
export type OldForwards = ReturnType<typeof useOldForwards>;
