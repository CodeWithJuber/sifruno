import { createContext, useContext } from "react";
import type { PlatformReport, Resource, ServerReport, ServicesReport } from "@/lib/api";
import type { AuthSession } from "@/lib/auth-api";
import type { Brand } from "@/lib/brand";
import type { HostContact } from "@/lib/host-contact";
import type { RestoreHandoff } from "@/lib/restoreHandoff";
import type { Website } from "@/lib/websites-api";
import type { PageId } from "@/shell/pages";
import type { WordPressAdmin } from "@/shell/use-wordpress-admin";

export interface SiteHandoff { requestId: number; siteId: string; siteName: string; restore?: RestoreHandoff }

// The website whose panel is open, as its layout has read it: the menu names
// it, and its tools open it. gone: the address's website is not there (it was
// deleted, or this login does not have it), so it has no menu.
export type PanelWebsite = (Pick<Website, "account_id" | "domain" | "state" | "kind" | "url" | "admin_url" | "plan"> & { gone?: undefined }) | { account_id: string; gone: true };

export type ShownBrand = Brand | "reading" | "unknown" | undefined;

export interface Shell {
  revision: number;
  refresh: () => void;
  server: Resource<ServerReport>;
  services: Resource<ServicesReport>;
  platform: Resource<PlatformReport>;
  // The charts' time range in seconds, kept in the address (?range=).
  range: string;
  setRange: (value: string) => void;
  // Pages with their own data report it here for the refresh button and the
  // "checked" time beside it.
  setPageResource: (id: PageId, value: Resource<unknown>) => void;
  // A website's panel says which website it shows once it knows, and clears
  // it (undefined) when it goes away.
  setWebsite: (website: PanelWebsite | undefined) => void;
  // Where a page's own buttons go: the end of its heading's row
  // (components/page-actions.tsx). Null until the row is on the page. A
  // website's panel draws its own heading, and hands its row over here.
  actionsSlot: HTMLElement | null;
  setActionsSlot: (slot: HTMLElement | null) => void;
  // Who is signed in. restricted: a customer's session, or an admin's while
  // it views the panel as a customer (viewAs). can: whether the viewer may
  // use an API route, named as the server's customer table names it; the
  // panel shows a control only when its route is allowed.
  viewer: { session: AuthSession | null; restricted: boolean; can: (route: string) => boolean };
  // website: the one to open as that customer; its Home without one. Going
  // back returns to the page it was started from.
  viewAs: (username: string, website?: string) => Promise<void>;
  endViewAs: () => Promise<void>;
  signOut: () => void;
  // Opens a website's WordPress admin in a new tab, signed in
  // (use-wordpress-admin.tsx; links use useWordPressAdminClick).
  wordPressAdmin: WordPressAdmin;
  // A sign-in made on a page (a customer's setup) hands its session here.
  setSession: (session: AuthSession) => void;
  // Shows the sign-in form in place of the page, for a page that opens
  // without a session (Home on the server itself).
  // The host's name and support contact (Settings, Your business), read
  // once per session; undefined until read, or when it could not be. An
  // admin's save hands the saved record here.
  hostContact: HostContact | undefined;
  setHostContact: (contact: HostContact) => void;
  // The brand this viewer sees in place of Sifruno (lib/brand.ts): "reading"
  // until it is known, "unknown" when it could not be read, undefined for
  // none. A reseller's change of its own asks for it again.
  brand: ShownBrand;
  reloadBrand: () => void;
  // How many other servers are saved, so that the sidebar lists Servers. The
  // Servers page hands a new number here.
  setOtherServers: (count: number) => void;
  // How many of the customers' requests wait for an answer, for the count
  // beside Requests in the menu. The Requests page hands a new number here.
  setOpenRequests: (count: number) => void;
}

export const ShellContext = createContext<Shell | null>(null);

export function useShell(): Shell {
  const shell = useContext(ShellContext);
  if (!shell) throw new Error("useShell must be used inside the panel shell");
  return shell;
}
