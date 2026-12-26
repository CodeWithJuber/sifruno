import { useCallback, useEffect, useRef, useState } from "react";
import { arrivalWords, getMailArrival, mailFinishFailed } from "@/lib/mail-finish";
import type { MailArrival } from "@/lib/mail-finish";
import { mailMoveProblem } from "@/lib/mail-move";
import type { MailMoveProblem } from "@/lib/mail-move";
import type { WebsiteEmail } from "@/lib/website-email-api";
import type { Announcer } from "@/websites/state";

// Where the domain's new mail arrives, for the steps of MailFinishPart.tsx:
// looked up when they first show, again after the MX record in the zone on
// this server changed, and whenever a person asks. at is when the answer came,
// by this browser's clock, which its age is measured with too. The last answer
// stays in sight while the next one is on its way, or did not come, but
// nothing is decided by it: known is the answer only while it holds.
export function useMailArrival(email: WebsiteEmail, shown: boolean, announcer: Announcer) {
  const { account_id: id, domain } = email;
  const [last, setLast] = useState<{ arrival: MailArrival; at: Date }>();
  const [problem, setProblem] = useState<MailMoveProblem>();
  const [looking, setLooking] = useState(false);
  const running = useRef<AbortController>(null);

  // say: a person pressed the button, and hears the answer.
  const look = useCallback(async (say = false) => {
    running.current?.abort();
    const mine = new AbortController();
    running.current = mine;
    setLooking(true);
    try {
      const next = await getMailArrival(id, { signal: mine.signal });
      if (mine.signal.aborted) return;
      setLast({ arrival: next, at: new Date() }); setProblem(undefined);
      if (say) { const { words, next: step } = arrivalWords(next, domain); announcer.say("mail-arrival", `${words} ${step}`.trim()); }
    } catch (error) {
      if (!mine.signal.aborted) setProblem(mailMoveProblem(error, mailFinishFailed.look));
    } finally {
      if (!mine.signal.aborted) setLooking(false);
    }
  }, [id, domain, announcer]);

  // The record as it stands in the zone on this server.
  const zone = JSON.stringify([email.dns.state, email.records.filter((r) => r.type === "MX").map((r) => [r.state, r.current])]);
  useEffect(() => { if (shown) void look(); }, [shown, zone, look]);
  useEffect(() => () => running.current?.abort(), []);

  return { arrival: last?.arrival, at: last?.at, known: looking || problem ? undefined : last?.arrival, problem, looking, look };
}
export type MailArriving = ReturnType<typeof useMailArrival>;
