import { useCallback, useEffect, useId, useRef, useState } from "react";
import { CalendarClock, CircleAlert, Moon, Sun, TriangleAlert } from "lucide-react";
import { AccentLine, BrandMark } from "@/components/brand-mark";
import { RetryButton } from "@/components/retry-button";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { StatusLight } from "@/components/ui/status-light";
import { useLanguage } from "@/hooks/use-language";
import { getShownBrand, supportLink, tabIcon } from "@/lib/brand";
import type { Brand } from "@/lib/brand";
import { formatDateTime } from "@/lib/format";
import { t, tx } from "@/lib/i18n";
import { chooseLanguage, languages } from "@/lib/languages";
import { calledOff, groupNames, isFinished, messageTitle, newestFirst, noneKnown, readStatus, refreshMs, stateTones, stateWords, summaryOf } from "@/lib/status-page";
import type { Message, StatusRead, StatusView } from "@/lib/status-page";

// The status page (/status), which anyone can open: whether this server's
// services work now, and what its admin wrote about a problem or planned
// maintenance. It stands outside the panel's frame and asks for no sign-in;
// it names the host's brand, and nobody when there is none. The words, the
// rules and the request are lib/status-page.ts; StatusRoute.tsx decides
// whether there is a page at all.

const themeKey = "sifruno-theme";

// The theme chosen in this browser, else the one the device asks for.
function firstTheme(): "light" | "dark" {
  try {
    const kept = localStorage.getItem(themeKey);
    if (kept === "dark" || kept === "light") return kept;
  } catch { /* Storage refused: the device's. */ }
  return window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

// In the visitor's own locale, as the whole panel (lib/format.ts); dir keeps
// a date of a right-to-left one in its own order inside the sentence.
const time = (at: string) => <time key={at} dir="auto" dateTime={at} className="tabular-nums">{formatDateTime(at, "auto")}</time>;

// The admin's own words: text with its line breaks, in its own direction.
function Words({ text }: { text: string }) {
  return <div dir="auto" className="max-w-prose min-w-0 text-start whitespace-pre-line wrap-anywhere">{text}</div>;
}

function When({ message }: { message: Message }) {
  if (message.kind !== "maintenance" || !message.starts || !message.ends) return null;
  return <div className="text-sm font-medium">{tx("From {start} to {end}", { start: <time key="start" dir="auto" dateTime={message.starts} className="tabular-nums">{formatDateTime(message.starts)}</time>, end: <time key="end" dir="auto" dateTime={message.ends} className="tabular-nums">{formatDateTime(message.ends)}</time> })}</div>;
}

function Texts({ message }: { message: Message }) {
  return <ul role="list" className="flex min-w-0 flex-col gap-3">
    {newestFirst(message).map((entry, i) => <li key={i} className="flex min-w-0 flex-col gap-0.5">
      <Words text={entry.text} />
      <div className="text-xs text-muted-foreground">{time(entry.at)}</div>
    </li>)}
  </ul>;
}

function OpenMessage({ message }: { message: Message }) {
  const title = useId();
  const planned = message.state === "planned";
  const Icon = planned ? CalendarClock : TriangleAlert;
  return <Alert variant={planned ? "info" : "warning"} role="note" aria-labelledby={title} data-testid="status-message" data-state={message.state}>
    <Icon aria-hidden="true" />
    <AlertTitle id={title}>{t(messageTitle(message))}</AlertTitle>
    <AlertDescription className="flex min-w-0 flex-col gap-3 text-foreground"><When message={message} /><Texts message={message} /></AlertDescription>
  </Alert>;
}

function FinishedMessage({ message }: { message: Message }) {
  return <li className="flex min-w-0 flex-col gap-2 py-4" data-testid="status-message" data-state={message.state}>
    <h3 className="text-sm font-medium">{t(messageTitle(message))} <span className="font-normal text-muted-foreground">· {calledOff(message) ? tx("called off {when}", { when: time(message.closed_at ?? "") }) : tx("over since {when}", { when: time(message.closed_at ?? message.ends ?? "") })}</span></h3>
    <When message={message} />
    <div className="text-sm"><Texts message={message} /></div>
  </li>;
}

function Failure({ failed, retry }: { failed: "unreachable" | "busy" | "broken"; retry: () => Promise<unknown> }) {
  const words = {
    unreachable: [t("This page could not reach the server"), t("The whole server may be down, or this device may be offline. This page runs on the same server, so it is down when the server is.")],
    busy: [t("This page was not loaded"), t("Your network asked for it too often in a short time. Wait a minute, then try again.")],
    broken: [t("This page could not be read"), t("The server answered in a way this page does not understand. Try again in a minute; if it keeps happening, tell your host.")],
  }[failed];
  return <Alert variant="destructive" data-testid="status-failed">
    <CircleAlert aria-hidden="true" />
    <AlertTitle>{words[0]}</AlertTitle>
    <AlertDescription className="flex flex-col gap-3"><span>{words[1]}</span><div><RetryButton onRetry={retry}>{t("Try again")}</RetryButton></div></AlertDescription>
  </Alert>;
}

export default function StatusPage({ first, onOff }: { first: StatusRead; onOff: () => void }) {
  const language = useLanguage();
  const [view, setView] = useState<StatusView | undefined>("view" in first ? first.view : undefined);
  const [failed, setFailed] = useState("failed" in first ? first.failed : undefined);
  const [brand, setBrand] = useState<Brand>();
  const [theme, setTheme] = useState(firstTheme);
  const [languageFailed, setLanguageFailed] = useState(false);
  const off = useRef(onOff);
  off.current = onOff;

  const load = useCallback(async (signal?: AbortSignal) => {
    const read = await readStatus(signal);
    if (signal?.aborted) return;
    if ("off" in read) { off.current(); return; }
    if ("view" in read) { setView(read.view); setFailed(undefined); return; }
    // What was known a minute ago is not known now.
    setView((was) => was && { ...was, groups: noneKnown(was.groups) });
    setFailed(read.failed);
  }, []);
  // Asked again each minute while somebody looks at it, and at once when
  // they come back to it.
  useEffect(() => {
    const controller = new AbortController();
    const again = () => { if (document.visibilityState === "visible") void load(controller.signal); };
    const timer = window.setInterval(again, refreshMs);
    document.addEventListener("visibilitychange", again);
    return () => { controller.abort(); window.clearInterval(timer); document.removeEventListener("visibilitychange", again); };
  }, [load]);
  useEffect(() => {
    const controller = new AbortController();
    getShownBrand(false, controller.signal).then((read) => { if (read.name) setBrand(read); }, () => { /* The page then names nobody. */ });
    return () => controller.abort();
  }, []);
  useEffect(() => {
    document.documentElement.classList.toggle("dark", theme === "dark");
    const colour = getComputedStyle(document.documentElement).getPropertyValue("--background").trim();
    if (colour) document.querySelector('meta[name="theme-color"]')?.setAttribute("content", colour);
  }, [theme]);
  useEffect(() => { document.title = [t("Server status"), brand?.name].filter(Boolean).join(" · "); }, [language, brand]);
  useEffect(() => {
    if (brand) for (const icon of document.querySelectorAll<HTMLLinkElement>('link[rel="icon"]')) { icon.type = ""; icon.href = tabIcon(brand); }
  }, [brand]);

  const turn = () => {
    const next = theme === "dark" ? "light" : "dark";
    setTheme(next);
    try { localStorage.setItem(themeKey, next); } catch { /* It then lasts until reload. */ }
  };
  const choose = (code: string) => { setLanguageFailed(false); void chooseLanguage(code).catch(() => setLanguageFailed(true)); };
  const support = brand && supportLink(brand.support);
  const summary = view && summaryOf(view.groups);
  const open = view?.messages.filter((m) => !isFinished(m)) ?? [], finished = view?.messages.filter(isFinished) ?? [];
  const allWork = summary?.state === "works";

  return <main id="panel-main" className="relative flex min-h-dvh flex-col items-center bg-background px-4 py-8 text-foreground sm:py-12" data-testid="status-page">
    <AccentLine brand={brand} className="fixed" />
    <div className="flex w-full max-w-2xl min-w-0 flex-col gap-6">
      <header className="flex min-w-0 flex-col gap-3">
        {brand && <BrandMark name={brand.name} logo={brand.logo} dark={theme === "dark"} box="h-10" nameClass="text-xl" />}
        <h1 className="text-2xl font-semibold">{t("Server status")}</h1>
      </header>

      {failed && <Failure failed={failed} retry={() => load()} />}
      {open.map((message, i) => <OpenMessage key={i} message={message} />)}

      {view && summary && <section aria-labelledby="status-summary" className="rounded-lg border border-border bg-card px-4 md:px-6">
        <div className="flex flex-col gap-1 border-b border-border py-4">
          <h2 id="status-summary" className="text-lg font-semibold" role="status" data-testid="status-summary" data-state={summary.state}>{t(summary.words)}</h2>
          <p className="text-sm text-muted-foreground">{view.checked_at ? tx("Last checked {when}. This page looks again every minute.", { when: time(view.checked_at) }) : t("The services are being checked. This page looks again every minute.")}</p>
        </div>
        <ul role="list" className="divide-y divide-border">
          {view.groups.map((group) => <li key={group.id} className="flex flex-wrap items-center justify-between gap-x-6 gap-y-1 py-3" data-testid={`status-${group.id}`} data-state={group.state}>
            <span className="text-sm font-medium">{t(groupNames[group.id])}</span>
            <StatusLight tone={stateTones[group.state]} label={t(stateWords[group.state])} at={group.since} lead={t("since")} />
          </li>)}
        </ul>
      </section>}

      {finished.length > 0 && <section aria-labelledby="status-finished" className="flex min-w-0 flex-col gap-3">
        <h2 id="status-finished" className="text-base font-semibold">{t("The last 7 days")}</h2>
        <ul role="list" className="divide-y divide-border rounded-lg border border-border bg-card px-4 md:px-6">{finished.map((message, i) => <FinishedMessage key={i} message={message} />)}</ul>
      </section>}

      <div className="flex max-w-prose flex-col gap-2 text-sm text-muted-foreground">
        {allWork && <p>{t("Your website can still have a problem of its own that this page does not know about.")}</p>}
        <p>{t("Times are by the clock of your own device.")}</p>
        <p>{t("This page runs on the same server as the services, so it is down too when the whole server is.")}</p>
        {support && <p>{t("Need help?")} <a href={support.href} {...(support.mail ? {} : { target: "_blank", rel: "noopener noreferrer" })} className="text-primary underline-offset-4 wrap-anywhere hover:underline" data-testid="status-support"><bdi translate="no">{support.text}</bdi>{!support.mail && <span className="sr-only"> {t("(opens in a new tab)")}</span>}</a></p>}
      </div>

      <footer className="flex flex-wrap items-center gap-2 border-t border-border pt-4">
        {/* Each language is named in its own words, as on the Account page. */}
        <NativeSelect aria-label={t("Language")} value={language} onChange={(event) => choose(event.target.value)} data-testid="status-language">
          {languages.map((entry) => <NativeSelectOption key={entry.code} value={entry.code} lang={entry.code} translate="no">{entry.name}</NativeSelectOption>)}
        </NativeSelect>
        <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={turn} data-testid="status-theme">{theme === "light" ? <Moon aria-hidden="true" /> : <Sun aria-hidden="true" />}{theme === "light" ? t("Dark theme") : t("Light theme")}</Button>
        {languageFailed && <p className="w-full text-sm text-destructive" role="alert">{t("The language was not changed: its words could not be loaded. Check your connection, then choose it again.")}</p>}
      </footer>
    </div>
  </main>;
}
