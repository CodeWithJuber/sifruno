import { useState } from "react";
import { createDatabaseUser, createSiteDatabase, deleteDatabaseUser, deleteSiteDatabase, listSiteDatabases, openPhpMyAdmin, setDatabaseUserPassword, startDatabaseDownload } from "@/lib/databases-api";
import type { MadeFor, NameKind, NewDatabaseUser, PhpMyAdminLink, SiteDatabases } from "@/lib/databases-api";
import { openWaitingTab } from "@/lib/new-tab";
import { saveFile } from "@/lib/save-file";
import { getWebsite } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { useAnnouncer, useChange, useRead } from "./state";

// A website's Databases: its databases and database users, creating each,
// a user's new password, deleting after the name is typed, and phpMyAdmin.
// A password lives only in a form until its request is sent; it is never
// read back, shown again or stored. Each change reads the lists again.

export type DatabaseChange = "database" | "user" | `password:${string}` | "delete" | "phpmyadmin" | "download";
export interface DeleteTarget { kind: NameKind; name: string; made?: MadeFor }

export function useSiteDatabases(accountId: string) {
  const read = useRead<{ site: Website; list: SiteDatabases }>("site-databases", async (signal) => {
    const [site, list] = await Promise.all([getWebsite(accountId, { signal }), listSiteDatabases(accountId, { signal })]);
    return { site, list };
  }, "The databases could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<DatabaseChange>(announcer);
  // The one-time link, when the browser opened no new tab for phpMyAdmin.
  const [blocked, setBlocked] = useState<PhpMyAdminLink>();
  const username = read.data?.site.username ?? "";

  const apply = <T,>(name: DatabaseChange, failed: string, work: () => Promise<T>, done: (value: T) => string) =>
    change.run(name, failed, work, (value) => { read.retry(); return done(value); });

  // The tab opens during the click, and gets its address when the panel answers.
  const openPma = async () => {
    setBlocked(undefined);
    const tab = openWaitingTab("Opening phpMyAdmin…");
    return change.run("phpmyadmin", "phpMyAdmin did not open.", async () => {
      try { return await openPhpMyAdmin(accountId); } catch (error) { tab?.close(); throw error; }
    }, (link) => {
      if (tab && !tab.closed) { tab.location.replace(link.url); return "phpMyAdmin opened in a new tab."; }
      setBlocked(link);
      return "";
    });
  };

  return {
    data: read.data, problem: read.problem, loading: read.loading, reload: read.retry, announcement, announcer, ...change, blocked, clearBlocked: () => setBlocked(undefined),
    createDatabase: (suffix: string) => apply("database", "The database was not created.", () => createSiteDatabase(accountId, username, suffix), (name) => `Created the database ${name}.`),
    createUser: (form: NewDatabaseUser) => apply("user", "The database user was not created.", () => createDatabaseUser(accountId, username, form), (name) => `Created the user ${name}. It can use everything in the database ${form.database}.`),
    changePassword: (user: string, password: string) => apply(`password:${user}`, "The password was not changed.", () => setDatabaseUserPassword(accountId, user, password), () => `Changed the password for ${user}.`),
    remove: (target: DeleteTarget, typed: string) => apply("delete", target.kind === "database" ? "The database was not deleted." : "The database user was not deleted.",
      () => (target.kind === "database" ? deleteSiteDatabase : deleteDatabaseUser)(accountId, target.name, typed),
      () => target.kind === "database" ? `Deleted the database ${target.name}. Its users were kept.` : `Deleted the database user ${target.name}.`),
    openPhpMyAdmin: openPma,
    download: (name: string) => change.run("download", "The download did not start.", () => startDatabaseDownload(accountId, name), ({ url, leftOut }) => {
      saveFile(url, "");
      const started = `The download of ${name} started. Your browser shows when it is complete.`;
      if (leftOut.length === 0) return started;
      return `${started} Views the database server cannot read are not in it: ${leftOut.join(", ")}.`;
    }),
  };
}
