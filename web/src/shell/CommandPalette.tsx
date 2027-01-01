import { useId } from "react";
import { Autocomplete } from "@base-ui/react/autocomplete";
import { Dialog } from "@base-ui/react/dialog";
import { ExternalLink, Search } from "lucide-react";
import { Kbd } from "@/components/ui/kbd";
import { hostNameOf, onlyYourHostCan } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { asksForPlans, paletteMatch, plansHelp } from "@/shell/palette";
import { useLanguage } from "@/hooks/use-language";
import { t, tx } from "@/lib/i18n";

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

// Ctrl+K opens any page, website, action or tool of a website (plan, UX
// rule 8); Enter in the sidebar's search field opens it with the words
// already typed. Built from Base UI's Autocomplete and Dialog: shadcn's
// Command needs cmdk, which is not on the plan's approved dependency list.
// When nothing matches, it says what to try; asked for plans or packages,
// which Sifruno does not have, it says where a website's limits are.

export interface Command {
  id: string;
  label: string;
  hint: string;
  search: string;
  // It opens outside the panel, in a new tab (a website, WordPress's admin).
  external?: boolean;
  run: () => void;
}

export interface CommandGroup {
  value: string;
  items: Command[];
}

// query and onQueryChange: what is typed, so the shell can narrow long lists
// (2000 websites) before they reach the list, which draws every match.
// placeholder names what this person can find (a customer has tools).
export function CommandPalette({ open, onOpenChange, groups, query, onQueryChange, placeholder = msg("Search pages and actions…") }: { open: boolean; onOpenChange: (open: boolean) => void; groups: CommandGroup[]; query: string; onQueryChange: (query: string) => void; placeholder?: string }) {
  const helpId = useId();
  useLanguage();
  const { viewer, hostContact } = useShell();
  const plans = asksForPlans(query) ? plansHelp(viewer.restricted, onlyYourHostCan("change them", hostNameOf(hostContact))) : "";
  const choose = (command: Command) => {
    onOpenChange(false);
    command.run();
  };
  return <Dialog.Root open={open} onOpenChange={onOpenChange}>
    <Dialog.Portal>
      <Dialog.Backdrop className="fixed inset-0 z-50 bg-black/30 transition-opacity duration-150 data-ending-style:opacity-0 data-starting-style:opacity-0" />
      <Dialog.Viewport className="fixed inset-0 z-50 flex items-start justify-center overflow-hidden px-2 pt-24 pb-2">
        <Dialog.Popup aria-label={t("Search pages and actions")} className="relative flex max-h-[min(32rem,calc(100dvh-5rem))] w-[calc(100vw-1rem)] max-w-lg flex-col overflow-hidden rounded-lg border border-border bg-card text-foreground shadow-lg outline-none transition-[translate,opacity] duration-150 data-ending-style:-translate-y-2 data-ending-style:opacity-0 data-starting-style:-translate-y-2 data-starting-style:opacity-0">
          <Autocomplete.Root open inline items={groups} value={query} onValueChange={(value) => onQueryChange(value)} filter={(item: Command, typed) => paletteMatch(item.search, typed)} autoHighlight="always" keepHighlight itemToStringValue={(item: Command) => item.search}>
            <Autocomplete.InputGroup className="flex items-center gap-2 border-b border-border px-3 focus-within:outline-2 focus-within:-outline-offset-2 focus-within:outline-ring focus-within:outline-solid">
              <Search className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              <Autocomplete.Input data-slot="command-input" aria-label={t("Search pages and actions")} aria-describedby={helpId} placeholder={t(placeholder)} className="h-11 w-full border-0 bg-transparent text-sm text-foreground outline-none placeholder:text-muted-foreground" />
            </Autocomplete.InputGroup>
            <Dialog.Close className="sr-only">{t("Close search")}</Dialog.Close>
            <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
              <Autocomplete.Empty>{plans
                ? <div className="flex flex-col gap-2 px-4 py-6 text-sm" data-testid="search-empty-plans"><p>{tx("Nothing matches “{query}”.", { query: <bdi key="query">{query.trim()}</bdi> })}</p><p className="text-muted-foreground">{plans}</p></div>
                : <p className="px-4 py-8" data-testid="search-empty">{t("Nothing matches. Try a website’s domain, or a page such as “Backups”.")}</p>}</Autocomplete.Empty>
              <Autocomplete.List className="py-1">
                {(group: CommandGroup) => <Autocomplete.Group key={group.value} items={group.items} className="not-last:mb-1">
                  <Autocomplete.GroupLabel className="px-3 pt-2 pb-1 text-xs font-medium text-muted-foreground">{group.value}</Autocomplete.GroupLabel>
                  <Autocomplete.Collection>
                    {(command: Command) => <Autocomplete.Item key={command.id} value={command} onClick={() => choose(command)} data-testid={`command-${command.id}`}
                      className="mx-1 grid min-h-9 cursor-default grid-cols-[minmax(0,1fr)_auto] items-center gap-3 rounded-lg border-s-2 border-transparent px-3 text-sm outline-none select-none data-highlighted:border-primary data-highlighted:bg-secondary data-highlighted:text-foreground">
                      <span className="truncate">{command.label}{command.external && <><ExternalLink className="mx-1 inline size-3 align-baseline text-muted-foreground rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> {t("(opens in a new tab)")}</span></>}</span>
                      <span className="text-xs text-muted-foreground">{command.hint}</span>
                    </Autocomplete.Item>}
                  </Autocomplete.Collection>
                </Autocomplete.Group>}
              </Autocomplete.List>
            </div>
            <div className="flex items-center gap-2 border-t border-border px-3 py-2 text-xs text-muted-foreground">
              <span id={helpId} className="max-sm:sr-only">{tx("Press {enter} to open the highlighted item, {esc} to close.", { enter: <Kbd key="enter">Enter</Kbd>, esc: <Kbd key="esc">Esc</Kbd> })}</span>
            </div>
          </Autocomplete.Root>
        </Dialog.Popup>
      </Dialog.Viewport>
    </Dialog.Portal>
  </Dialog.Root>;
}
