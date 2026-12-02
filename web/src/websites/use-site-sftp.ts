import { useState } from "react";
import { getSftp, restoreKey, saveSftpKeys, SftpApiError, typeName, withKey, withoutKey } from "@/lib/ssh-keys";
import type { PublicKey, SftpKey, WebsiteSftp } from "@/lib/ssh-keys";
import type { Website } from "@/lib/websites-api";
import { useAnnouncer, useChange, useRead } from "./state";

// A website's SFTP access: where to connect, its keys, add one, remove one
// and put it back. The server replaces the whole set, so every change sends
// all the lines at the revision the section read; a change made meanwhile is
// refused (409) and the keys are read again, so nothing is lost.

export type SftpChange = "add" | "remove" | "undo";

// The name a key goes by: its comment, else its type.
export const keyName = (key: Pick<SftpKey, "type" | "comment">): string => key.comment || `the ${typeName(key.type)} key`;

export function useSiteSftp(site: Website) {
  const read = useRead<WebsiteSftp>(undefined, (signal) => getSftp(site.account_id, { signal }), "The SSH keys could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<SftpChange>(announcer);
  // The key the last change removed, with its place, while it can be put back.
  const [removed, setRemoved] = useState<{ key: SftpKey; index: number }>();
  const sftp = read.data;
  const lines = sftp?.keys.map((key) => key.line) ?? [];

  const save = (name: SftpChange, next: string[], failed: string, done: string, after: () => void) => {
    if (!sftp) return Promise.resolve(false);
    return change.run(name, failed, async () => {
      try { return await saveSftpKeys(site.account_id, sftp.revision, next); } catch (error) {
        // The set on the server is newer than this page, or no one can say
        // whether the change was made: show the keys as they are now.
        if (error instanceof SftpApiError && (error.status === 409 || error.status === 503 || error.status === 0)) read.retry();
        throw error;
      }
    }, (saved) => { read.replace(saved); after(); return done; });
  };

  const add = (key: PublicKey) => save("add", withKey(lines, key.line), "The SSH key was not added.",
    `Added ${keyName(key)}. It can sign in with SFTP now.`, () => setRemoved(undefined));
  const remove = (index: number) => {
    const key = sftp?.keys[index];
    if (!key) return Promise.resolve(false);
    return save("remove", withoutKey(lines, index), "The SSH key was not removed.",
      `Removed ${keyName(key)}. It can no longer sign in.`, () => setRemoved({ key, index }));
  };
  const undo = () => {
    if (!removed) return Promise.resolve(false);
    return save("undo", restoreKey(lines, removed.key.line, removed.index), "The SSH key was not put back.",
      `Put back ${keyName(removed.key)}. It can sign in again.`, () => setRemoved(undefined));
  };

  return {
    sftp, problem: read.problem, loading: read.loading, retry: read.retry, lines,
    full: (sftp?.keys.length ?? 0) >= (sftp?.max_keys ?? Infinity),
    removed: removed?.key, add, remove, undo, announcement, ...change,
  };
}
