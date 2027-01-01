import { useId, useMemo } from "react";
import { Link } from "@tanstack/react-router";
import { ExternalLink } from "lucide-react";
import { makesWebsites } from "@/lib/auth-api";
import { siteTab } from "@/lib/site-page";
import type { SiteTab, SiteTabId } from "@/lib/site-page";
import type { WebsiteDetail } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { pageById } from "@/shell/pages";
import { websiteToolGroups } from "@/shell/tools";
import type { ToolTile } from "@/shell/tools";

// Every tool of the website, under the headings people know from other
// panels (shell/tools.ts): a mark and a name, each opening the page that does
// it, or that part of it. One card, a row for each heading, so that all of
// them are in sight at once.

const segment = (tab: SiteTabId) => siteTab(tab).segment;
const accountNeeds = pageById("account").needs ?? [];

// sections: the pages this login has for the website, as its menu lists them.
// toolsOff: what the website's plan leaves out for it.
export function WebsiteTools({ site, sections, toolsOff }: { site: WebsiteDetail; sections: readonly SiteTab[]; toolsOff: readonly string[] }) {
  const { viewer } = useShell();
  const ids = useId();
  const groups = useMemo(() => websiteToolGroups({
    site, admin: !viewer.restricted, makes: makesWebsites(viewer.session), can: viewer.can, accountNeeds, segment, toolsOff,
    opensTab: (tab) => sections.some((t) => t.id === tab) && siteTab(tab).needs.every(viewer.can),
  }), [site, sections, toolsOff, viewer]);
  if (groups.length === 0) return null;
  return <div className="@container min-w-0 divide-y divide-border rounded-lg border border-border bg-card" data-testid="website-tools">
    {groups.map((group) => <section key={group.id} className="flex flex-col gap-2 px-3 py-4 md:px-4" aria-labelledby={`${ids}-${group.id}`} data-testid="website-tool-group" data-group={group.id}>
      <h3 id={`${ids}-${group.id}`} className="px-2">{group.label}</h3>
      <ul role="list" className="grid grid-cols-2 gap-1 @min-[30rem]:grid-cols-3 @min-[44rem]:grid-cols-4">
        {group.tiles.map((tile) => <li key={tile.tool.id} className="min-w-0"><Tile tile={tile} /></li>)}
      </ul>
    </section>)}
  </div>;
}

function Tile({ tile }: { tile: ToolTile }) {
  const Icon = tile.tool.icon;
  const className = "group flex min-h-12 min-w-0 items-center gap-3 rounded-lg p-2 text-sm font-medium text-foreground transition-colors hover:bg-muted focus-visible:-outline-offset-2";
  const body = <>
    <span className="inline-flex size-9 shrink-0 items-center justify-center rounded-lg bg-secondary text-primary"><Icon className="size-5" aria-hidden="true" /></span>
    <span className="min-w-0 wrap-anywhere">{tile.tool.label}</span>
  </>;
  // The line under the pointer says what the tool is for, and a screen reader
  // reads it after the name.
  const rest = { className, title: tile.tool.description, "data-testid": `website-tool-${tile.tool.id}` };
  if (tile.external) return <a href={tile.href} target="_blank" rel="noopener noreferrer" {...rest}>
    {body}<ExternalLink className="ms-auto size-4 text-muted-foreground rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> (opens in a new tab)</span>
  </a>;
  return <Link to={tile.href} hash={tile.section} {...rest}>{body}</Link>;
}
