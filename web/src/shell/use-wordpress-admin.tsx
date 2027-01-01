import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { MouseEvent, ReactNode } from "react";
import type { Problem } from "@/components/problem-alert";
import type { AuthSession } from "@/lib/auth-api";
import { openWaitingTab } from "@/lib/new-tab";
import { openWordPressAdmin, opensSignedIn, whatFailed } from "@/lib/wordpress-login-api";
import type { WordPressSignIn, WordPressSite } from "@/lib/wordpress-login-api";
import { useShell } from "@/shell/context";
import { problemFrom } from "@/websites/state";

// "WordPress admin": one press opens a website's wp-admin in a new tab, signed
// in. The shell holds it, because the same button is in several places (a
// website's page, the Websites list, a customer's Home, the end of New
// website, the menu and the search). Most presses end in the new tab alone.
// The dialog is there for the rest: several administrators to choose from, a
// browser that opened no tab, and a sign-in that did not work.

// What the dialog says, for one website.
export type WordPressAdminAnswer =
  | (WordPressSignIn & { site: WordPressSite; address: string })
  | { kind: "failed"; site: WordPressSite; address: string; problem: Problem };

export interface WordPressAdmin {
  // Whether a press signs in; where it does not, the link goes to WordPress's
  // own sign-in page.
  signsIn: (site: WordPressSite) => boolean;
  // address: WordPress's own admin address, offered when this does not work.
  open: (site: WordPressSite, address: string, userId?: number) => void;
}

const WordPressAdminDialog = lazy(() => import("@/shell/WordPressAdminDialog"));

export function useWordPressAdminState(viewer: { session: AuthSession | null; restricted: boolean; can: (route: string) => boolean }, hostName: string | undefined): { wordPressAdmin: WordPressAdmin; view: ReactNode } {
  const [answer, setAnswer] = useState<WordPressAdminAnswer>();
  const [shown, setShown] = useState(false);
  const [said, setSaid] = useState("");
  const latest = useRef({ viewer, hostName });
  latest.current = { viewer, hostName };
  // The website whose sign-in is on its way: a second press waits for it.
  const running = useRef<{ accountId: string; controller: AbortController; tab: Window | undefined }>(undefined);

  // A sign-in asked for by one login is not given to the next: signing out,
  // or changing who the panel is seen as, drops it.
  const who = `${viewer.session?.username ?? ""} ${viewer.session?.view_as ?? ""}`;
  useEffect(() => () => {
    running.current?.controller.abort();
    running.current?.tab?.close();
    running.current = undefined;
    setShown(false); setAnswer(undefined); setSaid("");
  }, [who]);

  const open = useCallback((site: WordPressSite, address: string, userId?: number) => {
    const csrf = latest.current.viewer.session?.csrf_token;
    if (!csrf || running.current?.accountId === site.account_id) return;
    running.current?.controller.abort();
    running.current?.tab?.close();
    const tab = openWaitingTab(`Opening WordPress admin of ${site.domain}…`);
    const mine = { accountId: site.account_id, controller: new AbortController(), tab };
    running.current = mine;
    setShown(false);
    setSaid(`Opening WordPress admin of ${site.domain}…`);
    const show = (next: WordPressAdminAnswer) => { tab?.close(); setSaid(""); setAnswer(next); setShown(true); };
    openWordPressAdmin(site.account_id, csrf, userId, { signal: mine.controller.signal }).then((signIn) => {
      if (running.current !== mine) return;
      running.current = undefined;
      if (signIn.kind === "link" && tab && !tab.closed) {
        tab.location.replace(signIn.url);
        setSaid(`WordPress admin of ${site.domain} opened in a new tab.`);
      } else show({ ...signIn, site, address });
    }, (error: unknown) => {
      if (running.current !== mine) return;
      running.current = undefined;
      show({ kind: "failed", site, address, problem: problemFrom(error, whatFailed, latest.current.viewer.restricted, latest.current.hostName) });
    });
  }, []);
  const signsIn = useCallback((site: WordPressSite) => Boolean(latest.current.viewer.session) && opensSignedIn(site, latest.current.viewer), []);

  return {
    wordPressAdmin: useMemo(() => ({ signsIn, open }), [signsIn, open]),
    view: <>
      <div className="sr-only" role="status" aria-live="polite" data-testid="wordpress-admin-announcer">{said}</div>
      {answer && <Suspense fallback={null}><WordPressAdminDialog answer={answer} open={shown} onOpenChange={setShown} onOpen={open} /></Suspense>}
    </>,
  };
}

// The onClick of a link to a website's WordPress admin. The link keeps
// WordPress's own address, so that it can be opened or copied as it is; a plain
// press signs in instead.
export function useWordPressAdminClick(): (site: WordPressSite, address: string) => ((event: MouseEvent) => void) | undefined {
  const { wordPressAdmin } = useShell();
  return (site, address) => !wordPressAdmin.signsIn(site) ? undefined : (event) => {
    if (event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    wordPressAdmin.open(site, address);
  };
}
