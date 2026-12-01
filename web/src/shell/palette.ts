import type { Page } from "./pages";

// What Ctrl+K offers: the actions people come to do, each website by its
// domain (and its Files and Backups), every page, and the server's services.
// Pure, so the lists and their search words are tested without a browser
// (home-model.test.mjs). The palette matches what is typed against `search`.

export interface PaletteCommand {
  id: string;
  label: string;
  hint: string;
  search: string;
  // Where it goes, or a verb the shell runs.
  to?: string;
  run?: "theme" | "refresh" | "sign-out";
}
export interface PaletteGroup { value: string; items: PaletteCommand[] }

export interface PaletteInput {
  pages: readonly Page[];
  // The parent page's label, for "Server › Storage".
  parentLabel: (page: Page) => string | undefined;
  admin: boolean;
  signedIn: boolean;
  theme: "light" | "dark";
  websites: readonly { account_id: string; domain: string; aliases?: readonly { name: string }[] }[];
  services: readonly { id: string; name: string; display_name: string }[];
  // What is typed. Websites show once something is typed, at most siteLimit
  // of them, so search stays quick on a server with 2000 websites.
  query?: string;
}

export const siteLimit = 8;

// Whether a command matches what is typed: every typed word appears in its
// search words, a plural also as its singular ("logins" finds "login"), in
// any order ("disk usage" finds "disk space usage").
export function paletteMatch(search: string, query: string): boolean {
  const text = search.toLowerCase();
  return query.toLowerCase().split(/\s+/).filter(Boolean).every((word) => text.includes(word) || (word.length > 3 && word.endsWith("s") && text.includes(word.slice(0, -1))));
}

export function paletteGroups(input: PaletteInput): PaletteGroup[] {
  const can = (page: string) => input.pages.some((p) => p.id === page);
  const actions: PaletteCommand[] = [
    ...(can("new-website") ? [{ id: "new-website", label: "New website", hint: "Action", search: "new website create add site wordpress php", to: "/websites/new" }] : []),
    ...(can("move-website") ? [{ id: "move-website", label: "Move a website here", hint: "Action", search: "move a website here cpanel copy migrate bring", to: "/websites/move" }] : []),
    ...(input.admin && can("customers") ? [{ id: "customer-login", label: "Give a customer a login", hint: "Action", search: "give a customer a login customer login setup link new customer", to: "/customers" }] : []),
    ...(input.admin && can("api-tokens") ? [{ id: "api-token", label: "Create an API token", hint: "Action", search: "create an api token whmcs billing key", to: "/security/api-tokens" }] : []),
    ...(input.admin && can("backup-storage") ? [{ id: "backups", label: "Set up or check backups", hint: "Action", search: "backups backup storage restore test", to: "/server/backups" }] : []),
    { id: "theme", label: input.theme === "light" ? "Switch to dark theme" : "Switch to light theme", hint: "Action", search: "theme dark light appearance", run: "theme" },
    { id: "refresh", label: "Refresh data", hint: "Action", search: "refresh reload update data", run: "refresh" },
    ...(input.signedIn ? [{ id: "sign-out", label: "Sign out", hint: "Action", search: "sign out log out logout", run: "sign-out" as const }] : []),
  ];
  const word = (input.query ?? "").trim().toLowerCase().split(/\s+/)[0] ?? "";
  const names = (site: PaletteInput["websites"][number]) => [site.domain, ...(site.aliases ?? []).map((a) => a.name)];
  const matching = word ? input.websites.filter((site) => names(site).some((name) => name.toLowerCase().includes(word))) : [];
  const sites = [...matching].sort((a, b) => a.domain.localeCompare(b.domain)).slice(0, siteLimit).flatMap((site) => {
    const words = names(site).join(" ");
    const base = `/websites/sites/${site.account_id}`;
    return [
      { id: `site-${site.account_id}`, label: site.domain, hint: "Website", search: `${words} website site`, to: base },
      { id: `site-${site.account_id}-files`, label: `${site.domain} › Files`, hint: "Website", search: `${words} files file manager`, to: `${base}/files` },
      { id: `site-${site.account_id}-backups`, label: `${site.domain} › Backups`, hint: "Website", search: `${words} backups restore`, to: `${base}/backups` },
    ];
  });
  const pageCommands = input.pages.map((p) => {
    const parent = input.parentLabel(p);
    const label = parent ? `${parent} › ${p.label}` : p.label;
    return { id: `page-${p.id}`, label, hint: "Page", search: `${label} ${p.keywords ?? ""}`.trim(), to: p.path };
  });
  const services = input.services.map((s) => ({ id: `service-${s.id}`, label: s.display_name || s.name, hint: "Service", search: `${s.name} ${s.display_name} service`, to: "/server" }));
  return [
    { value: "Actions", items: actions },
    ...(sites.length ? [{ value: "Websites", items: sites }] : []),
    { value: "Pages", items: pageCommands },
    ...(services.length ? [{ value: "Services", items: services }] : []),
  ];
}
