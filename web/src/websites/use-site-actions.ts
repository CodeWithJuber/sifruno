import { useState } from "react";
import type { FormEvent } from "react";
import { adoptCurrentFolder, changePhpVersion, deleteWebsite, folderNotice, installPhpVersion, phpChange, phpInstall, setWebsiteState } from "@/lib/websites-api";
import type { WebsiteDeleted, WebsiteDetail } from "@/lib/websites-api";
import { reasonSaved } from "@/lib/suspend-reason";
import { useChange } from "./state";
import type { Announcer } from "./state";
import type { PatchWebsite } from "./use-website";

// A website's Settings: its PHP version, the folder notice, suspend (with
// the reason its customer reads) or resume, change the reason, and delete
// after the domain is typed. Each change sends the
// revision the page has; the server's answer becomes the page's newest read.

export type SiteAction = "folder" | "php" | "install" | "state" | "resuspend" | "reason" | "delete";

export interface SiteActionsProps {
  site: WebsiteDetail;
  onChanged: (site: WebsiteDetail) => boolean;
  onPatch: PatchWebsite;
  onDeleted: (done: WebsiteDeleted) => void;
  onReload: () => void;
  announcer: Announcer;
}

export function useSiteActions({ site, onChanged, onPatch, onDeleted, onReload, announcer }: SiteActionsProps) {
  const change = useChange<SiteAction>(announcer);
  const [version, setVersion] = useState("");
  const [installVersion, setInstallVersion] = useState("");
  const [confirming, setConfirming] = useState(false);
  const [typed, setTyped] = useState("");

  const php = phpChange(site);
  const install = phpInstall(site);
  const folder = folderNotice(site);
  const chosen = php.kind === "ready" ? (php.versions.includes(version) ? version : php.versions[0]) : "";
  const toInstall = install.kind === "ready" ? (install.versions.includes(installVersion) ? installVersion : install.versions[0]) : "";
  const suspended = site.state === "suspended";
  const partly = site.state === "partly_deleted";

  // Only announce a result that still describes the website.
  const applied = (next: WebsiteDetail, message: string) => onChanged(next) ? message : "";
  const changePhp = () => void change.run("php", "The PHP version was not changed.", () => changePhpVersion(site, chosen),
    (next) => applied(next, `${next.domain} now runs PHP ${next.php_version}.`));
  // The answer says what is installed now; the website itself did not change.
  const installPhp = () => void change.run("install", "The PHP version was not installed.", () => installPhpVersion(toInstall),
    (done) => { onPatch({ php_versions: done.installed, php_installable: done.installable }); return `PHP ${done.version} is installed. Choose it as the new version to use it here.`; });
  // A suspend carries the reason from the dialog (reasonBody); a resume none.
  // When the reason could not be kept, the website is still suspended: the
  // Settings row shows the answer's warning instead of the done mark.
  const toggleState = (body: { reason?: string } = {}) => void change.run("state", suspended ? "The website was not resumed." : "The website was not suspended.",
    () => setWebsiteState(site, suspended ? "active" : "suspended", suspended ? {} : body),
    (next) => applied(next, next.suspension_warning ? "" : next.state === "suspended" ? `${next.domain} is suspended.` : `${next.domain} is live again.`));
  // Change the reason: the suspension applied again with the new reason ("" removes it).
  const changeReason = (body: { reason?: string }) => void change.run("reason", "The reason was not changed.", () => setWebsiteState(site, "suspended", body),
    (next) => applied(next, next.suspension_warning ? "" : reasonSaved(next.domain, next.suspension?.reason ?? "")));
  const reapplySuspension = () => void change.run("resuspend", "The suspension was not applied again.", () => setWebsiteState(site, "suspended"),
    (next) => applied(next, `${next.domain} stays suspended. Its settings were written again.`));
  const adoptFolder = () => void change.run("folder", "The current public_html was not used.", () => adoptCurrentFolder(site),
    (next) => applied(next, `${next.domain} now uses the public_html in its hosting account.`));

  const matches = typed === site.domain;
  const removeSite = (event: FormEvent) => {
    event.preventDefault();
    if (!matches) return;
    // The deleted view announces the outcome once the dialog is gone.
    void change.run("delete", "The website was not deleted.", () => deleteWebsite(site, typed), (done) => { onDeleted(done); return ""; });
  };
  // Closing the dialog after a failed delete reads the website again: part
  // of it may be gone. A delete in progress keeps the dialog open.
  const setDialog = (open: boolean) => {
    if (change.busy === "delete") return;
    setConfirming(open);
    if (open) { setTyped(""); change.reset(); return; }
    if (change.failed("delete")) { change.reset(); onReload(); }
  };

  return {
    ...change, php, install, folder, chosen, setVersion, toInstall, setInstallVersion, suspended, partly,
    changePhp, installPhp, toggleState, changeReason, reapplySuspension, adoptFolder,
    confirming, setDialog, typed, setTyped, matches, removeSite,
  };
}
