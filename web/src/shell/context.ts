import { createContext, useContext } from "react";
import type { PlatformReport, Resource, ServerReport, ServicesReport } from "@/lib/api";
import type { AuthSession } from "@/lib/auth-api";
import type { HostContact } from "@/lib/host-contact";
import type { RestoreHandoff } from "@/lib/restoreHandoff";
import type { PageId } from "@/shell/pages";

export interface SiteHandoff { requestId: number; siteId: string; siteName: string; restore?: RestoreHandoff }

// A page's own step in the breadcrumb, between its parent and its
// name: a website's tabs read "Websites › example.com › Domains and SSL".
// label is a name, such as a domain, so it is never translated; to is the
// address it links to.
export interface Crumb { label: string; to: string }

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
  // A page sets its breadcrumb step once it knows the name, and clears it
  // (undefined) when it goes away.
  setCrumb: (crumb: Crumb | undefined) => void;
  // Where a page's own buttons go: the end of its heading's row
  // (components/page-actions.tsx). Null until the row is on the page.
  actionsSlot: HTMLElement | null;
  // Who is signed in. restricted: a customer's session, or an admin's while
  // it views the panel as a customer (viewAs). can: whether the viewer may
  // use an API route, named as the server's customer table names it; the
  // panel shows a control only when its route is allowed.
  viewer: { session: AuthSession | null; restricted: boolean; can: (route: string) => boolean };
  viewAs: (username: string) => Promise<void>;
  endViewAs: () => Promise<void>;
  signOut: () => void;
  // A sign-in made on a page (a customer's setup) hands its session here.
  setSession: (session: AuthSession) => void;
  // Shows the sign-in form in place of the page, for a page that opens
  // without a session (Home on the server itself).
  // The host's name and support contact (Settings, Your business), read
  // once per session; undefined until read, or when it could not be. An
  // admin's save hands the saved record here.
  hostContact: HostContact | undefined;
  setHostContact: (contact: HostContact) => void;
  // How many other servers are saved, so that the sidebar lists Servers. The
  // Servers page hands a new number here.
  setOtherServers: (count: number) => void;
}

export const ShellContext = createContext<Shell | null>(null);

export function useShell(): Shell {
  const shell = useContext(ShellContext);
  if (!shell) throw new Error("useShell must be used inside the panel shell");
  return shell;
}
