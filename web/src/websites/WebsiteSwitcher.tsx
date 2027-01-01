import { useEffect, useId, useMemo, useRef, useState } from "react";
import { Autocomplete } from "@base-ui/react/autocomplete";
import { Popover } from "@base-ui/react/popover";
import { useNavigate } from "@tanstack/react-router";
import { ChevronsUpDown, Search } from "lucide-react";
import { Skeleton } from "@/components/ui/skeleton";
import { tabRoute, toolsOffFor } from "@/lib/site-page";
import type { SiteTabId } from "@/lib/site-page";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { showSwitcher, switchCacheFresh, switchChoices, switchCountText, switchTab, switchViewerKey } from "@/lib/website-switcher";
import type { SwitchCache, SwitchList, SwitchRow } from "@/lib/website-switcher";
import { useShell } from "@/shell/context";
import { problemFrom } from "@/websites/state";
import type { Problem } from "@/websites/state";
import { Disclosure } from "@/components/disclosure";
import { RetryButton } from "@/components/retry-button";
import { useRetry } from "@/hooks/use-retry";

// The website's name at the top of its panel's menu. Pressed, it lists the
// viewer's other websites, filtered by domain as it types; choosing one opens
// the same page of that website (its Overview when it has no such page). The
// list is the Websites
// list's own read (GET /api/v1/websites/sites), which answers a customer,
// and an admin viewing as one, with its own websites only. One read is kept
// for the page's life in this module, so moving between pages and websites
// does not read it again; the shell's refresh, another viewer, or a read
// older than a minute when the switcher opens, does.

const listRoute = "GET /api/v1/websites/sites";

let kept: { cache: SwitchCache; sites: readonly Website[] } | undefined;

// The website just switched to, so its page can say its name once it has
// read it: a page that puts focus on its own heading (Files) would otherwise
// leave the new name unsaid.
let switchedTo: string | undefined;
export const switchedHere = (accountId: string): boolean => switchedTo === accountId;
export function takeSwitched(accountId: string): boolean {
  const mine = switchedTo === accountId;
  if (mine) switchedTo = undefined;
  return mine;
}

function useSwitchList(open: boolean) {
  const { viewer, revision } = useShell();
  const allowed = viewer.can(listRoute);
  const key = switchViewerKey(viewer.session, viewer.restricted);
  const fresh = () => kept && switchCacheFresh(kept.cache, key, revision, Date.now()) ? kept.sites : undefined;
  const [list, setList] = useState<SwitchList>(() => {
    const sites = fresh();
    return sites ? { kind: "read", sites } : { kind: "reading" };
  });
  const [problem, setProblem] = useState<Problem>();
  const { attempt, retry, settle } = useRetry();
  const restricted = viewer.restricted;
  useEffect(() => {
    if (!allowed) return;
    const sites = fresh();
    if (sites) { setList({ kind: "read", sites }); setProblem(undefined); settle(); return; }
    const controller = new AbortController();
    let live = true;
    listWebsites({ signal: controller.signal }).then(
      (next) => {
        if (!live) return;
        kept = { cache: { viewer: key, revision, at: Date.now() }, sites: next };
        setList({ kind: "read", sites: next }); setProblem(undefined); settle();
      },
      (error: unknown) => {
        if (!live) return;
        setProblem(problemFrom(error, "Your websites could not be loaded.", restricted));
        // A read that worked before stays on screen; only a first read fails.
        setList((before) => before.kind === "read" ? before : { kind: "failed" });
        settle();
      },
    );
    return () => { live = false; controller.abort(); };
    // fresh() reads the module's copy; open is here so opening reads a stale list again.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [allowed, key, revision, attempt, open, restricted]);
  return { allowed, list, problem, retry };
}

// domain: undefined until the website is read. With no other website to go to
// the name is plain text.
export function WebsiteSwitcher({ accountId, domain, tab, siteActions }: { accountId: string; domain?: string; tab: SiteTabId; siteActions: boolean }) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const { viewer } = useShell();
  const { allowed, list, problem, retry } = useSwitchList(open);
  const navigate = useNavigate();
  const inputRef = useRef<HTMLInputElement>(null);
  const chose = useRef(false);
  const ids = useId();
  const sites = list.kind === "read" ? list.sites : undefined;
  const choices = useMemo(() => sites ? switchChoices(sites, accountId, open ? query : "") : undefined, [sites, accountId, query, open]);

  const name = domain ? <bdi translate="no" className="min-w-0 truncate" title={domain} data-testid="menu-website">{domain}</bdi>
    : <><span className="sr-only">Reading the website…</span><Skeleton className="h-4 w-32" /></>;
  if (!allowed || !showSwitcher(list, accountId)) return <div className="flex min-h-10 min-w-0 flex-1 items-center px-2 text-sm font-medium text-sidebar-foreground">{name}</div>;

  const choose = (row: SwitchRow) => {
    const next = sites?.find((site) => site.account_id === row.account_id);
    const target = switchTab(tab, next?.state ?? "active", siteActions, toolsOffFor(next, viewer.restricted));
    // The page that opens puts focus on the website's name, as on arrival from the list.
    chose.current = true;
    switchedTo = row.account_id;
    setOpen(false);
    // No search and no #: a folder path or an anchor belongs to the old website.
    void navigate({ to: tabRoute(target), params: { accountId: row.account_id }, search: {}, hash: "" });
  };

  return <Popover.Root open={open} onOpenChange={(next) => { setOpen(next); if (next) { chose.current = false; setQuery(""); } }}>
    <Popover.Trigger data-testid="website-switcher"
      className="flex min-h-10 min-w-0 flex-1 items-center justify-between gap-2 rounded-lg border border-sidebar-border bg-transparent px-2 text-start text-sm font-medium text-sidebar-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground data-popup-open:bg-sidebar-accent pointer-coarse:min-h-11">
      {name}<span className="sr-only">, switch website</span><ChevronsUpDown className="size-4 text-sidebar-muted-foreground" aria-hidden="true" />
    </Popover.Trigger>
    <Popover.Portal>
      <Popover.Positioner className="isolate z-50 outline-none" side="bottom" align="start" sideOffset={6} collisionPadding={8}>
        <Popover.Popup initialFocus={inputRef} finalFocus={() => !chose.current} aria-labelledby={`${ids}-title`} data-testid="website-switcher-popup"
          className="flex max-h-[min(28rem,calc(100dvh-6rem))] w-[min(22rem,calc(100vw-1rem))] flex-col overflow-hidden rounded-lg border border-border bg-popover text-popover-foreground shadow-lg outline-none">
          <Popover.Title id={`${ids}-title`} className="sr-only">Switch website</Popover.Title>
          {list.kind === "failed"
            ? <div className="flex flex-col items-start gap-3 p-3 text-sm" role="alert" data-testid="website-switcher-failed">
              <p className="m-0 text-foreground">{problem ? `${problem.what} ${problem.next}` : "Your websites could not be loaded. Try again."} This website's page is not affected.</p>
              {problem?.technical && <Disclosure label="Technical details" technical className="w-full">{problem.technical}</Disclosure>}
              <RetryButton onRetry={retry} data-testid="website-switcher-retry" />
            </div>
            : choices && <Autocomplete.Root open inline items={choices.rows} mode="none" value={query} onValueChange={(value) => setQuery(value)} autoHighlight="always" keepHighlight itemToStringValue={(row: SwitchRow) => row.domain}>
              <Autocomplete.InputGroup className="flex items-center gap-2 border-b border-border px-3 focus-within:outline-2 focus-within:-outline-offset-2 focus-within:outline-ring focus-within:outline-solid">
                <Search className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                <Autocomplete.Input ref={inputRef} aria-label="Find a website by its domain" aria-describedby={`${ids}-count`} placeholder="Type part of a domain…" data-testid="website-switcher-filter"
                  className="h-11 w-full min-w-0 border-0 bg-transparent text-sm text-foreground outline-none placeholder:text-muted-foreground" />
              </Autocomplete.InputGroup>
              <p id={`${ids}-count`} className="m-0 px-3 pt-2 pb-1 text-xs text-muted-foreground" aria-live="polite" data-testid="website-switcher-count">{switchCountText(choices, query)}</p>
              <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
                <Autocomplete.List className="py-1" data-testid="website-switcher-list">
                  {(row: SwitchRow) => <Autocomplete.Item key={row.account_id} value={row} onClick={() => choose(row)} data-testid="website-switcher-option" data-account-id={row.account_id}
                    className="mx-1 flex min-h-9 cursor-default flex-col justify-center gap-0.5 rounded-lg border-s-2 border-transparent px-3 py-1.5 text-sm outline-none select-none data-highlighted:border-primary data-highlighted:bg-secondary data-highlighted:text-foreground pointer-coarse:min-h-11">
                    <span className="flex min-w-0 items-baseline justify-between gap-3">
                      <bdi translate="no" className="min-w-0 wrap-anywhere">{row.domain}</bdi>
                      {row.state && <span className="shrink-0 text-xs text-muted-foreground" data-testid="website-switcher-state">{row.state}</span>}
                    </span>
                    {row.alias && <span className="min-w-0 text-xs wrap-anywhere text-muted-foreground">Also <bdi translate="no">{row.alias}</bdi></span>}
                  </Autocomplete.Item>}
                </Autocomplete.List>
              </div>
            </Autocomplete.Root>}
        </Popover.Popup>
      </Popover.Positioner>
    </Popover.Portal>
  </Popover.Root>;
}
