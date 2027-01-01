import { useState } from "react";
import { changeSiteProtection, getSiteProtection, SiteProtectionApiError } from "@/lib/site-protection-api";
import type { FieldProblems, ProtectionChange, SiteProtection } from "@/lib/site-protection-api";
import { getWebsite } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { useAnnouncer, useChange, useRead } from "./state";

// A website's Protection: its protected folders with their users, and the
// addresses it refuses. Each change answers with the protection as it is now,
// which becomes the page's read. A password lives only in a form until its
// request is sent.

export type ProtectionAction = Exclude<ProtectionChange["change"], "unblock_address"> | `unblock:${string}`;

const nameOf = (change: ProtectionChange): ProtectionAction => change.change === "unblock_address" ? `unblock:${change.address}` : change.change;

function done(change: ProtectionChange): string {
  switch (change.change) {
    case "protect_folder": return "The folder asks for a user name and a password now.";
    case "add_user": return `Added ${change.user} to ${change.folder}.`;
    case "set_password": return `Changed the password of ${change.user} for ${change.folder}.`;
    case "remove_user": return `Removed ${change.user} from ${change.folder}.`;
    case "unprotect_folder": return `${change.folder} does not ask for a password any more.`;
    case "block_address": return `Blocked ${change.address.trim()}.`;
    case "unblock_address": return `Unblocked ${change.address}.`;
  }
}

export function useSiteProtection(accountId: string) {
  const read = useRead<{ site: Website; now: SiteProtection }>("site-protection", async (signal) => {
    const [site, now] = await Promise.all([getWebsite(accountId, { signal }), getSiteProtection(accountId, { signal })]);
    return { site, now };
  }, "The protected folders and blocked addresses could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<ProtectionAction>(announcer);
  // What the server said of single fields of the last change it refused.
  const [refused, setRefused] = useState<FieldProblems>();

  const save = (wanted: ProtectionChange): Promise<boolean> => {
    const data = read.data;
    if (!data) return Promise.resolve(false);
    setRefused(undefined);
    return change.run(nameOf(wanted), "The change was not made.", async () => {
      try { return await changeSiteProtection(data.now, wanted); } catch (error) {
        if (error instanceof SiteProtectionApiError) {
          if (Object.keys(error.fields).length > 0) setRefused(error.fields);
          // The lists are newer than this page, or no one can say whether
          // the change was made: show them as they are now.
          if ([0, 409, 503].includes(error.status) && !error.fields.confirm_own_address) void read.retry();
        }
        throw error;
      }
    }, (now) => { read.replace({ site: data.site, now }); return done(wanted); });
  };

  const reset = () => { setRefused(undefined); change.reset(); };
  return { data: read.data, problem: read.problem, loading: read.loading, reload: read.retry, announcement, announcer, ...change, refused, save, reset };
}
