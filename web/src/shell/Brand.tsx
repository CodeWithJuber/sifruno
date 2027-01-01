import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { ChangeEvent, FormEvent } from "react";
import { ImageUp, LoaderCircle, RefreshCw, RotateCcw, X } from "lucide-react";
import { BrandMark } from "@/components/brand-mark";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { accentColour, accentProblem, BrandError, brandProblems, emptyValues, getBrand, readLogo, resetBrand, sameValues, saveBrand, supportLink, supportValue, trimValues, valuesOf, whatFailed } from "@/lib/brand";
import type { BrandField, BrandOwner, BrandValues, SavedBrand } from "@/lib/brand";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { useShell } from "@/shell/context";
import { useChange, useRead } from "@/websites/state";
import type { Problem } from "@/websites/state";
import { useLanguage } from "@/hooks/use-language";
import { t } from "@/lib/i18n";

// The brand customers see in place of Sifruno's: one form, which an admin has
// on Settings (the server's) and a reseller on Account (its own). The checks,
// the picture and the requests are lib/brand.ts; the logo's place in the panel
// is components/brand-mark.tsx; this file is layout.

// A problem's words in the chosen language, where they are the panel's own;
// what the server said stays as it said it.
const inWords = (p: Problem): Problem => ({ ...p, why: t(p.why), next: t(p.next) });

// The brand as the head of a customer's page shows it, in both themes.
function Preview({ name, logo, accent, testId }: { name: string; logo: string; accent: string; testId: string }) {
  const colour = accentColour(accent);
  return <div className="grid min-w-0 gap-3 sm:grid-cols-2" data-testid={testId}>
    {(["light", "dark"] as const).map((theme) => <div key={theme} className={`relative flex min-h-16 min-w-0 items-center overflow-hidden rounded-lg border border-border px-4 py-3 ${theme === "dark" ? "dark bg-card text-foreground" : "bg-[var(--sifruno-white)] text-[var(--sifruno-ink)]"}`}>
      {colour && <span aria-hidden="true" className="absolute inset-x-0 top-0 h-1" style={{ backgroundColor: colour }} />}
      <span className="sr-only">{theme === "dark" ? t("In the dark theme:") : t("In the light theme:")} </span>
      <BrandMark name={name} logo={logo} dark={theme === "dark"} />
    </div>)}
  </div>;
}

const order: readonly BrandField[] = ["name", "logo", "support", "accent"];

export function BrandSettings({ owner }: { owner: BrandOwner }) {
  useLanguage();
  const ids = useId();
  const { viewer, reloadBrand } = useShell();
  const load = useCallback((signal: AbortSignal) => getBrand(owner, signal), [owner]);
  const { data, problem, loading, retry, replace } = useRead<SavedBrand>(undefined, load, whatFailed.read);
  const [values, setValues] = useState<BrandValues>(emptyValues);
  // undefined: the saved logo stays; "": it goes.
  const [picked, setPicked] = useState<string>();
  const [logoWhy, setLogoWhy] = useState("");
  const [reading, setReading] = useState(false);
  const [shown, setShown] = useState<Partial<Record<BrandField, boolean>>>({});
  const [serverWhy, setServerWhy] = useState<{ field: BrandField; why: string }>();
  const [stale, setStale] = useState(false);
  const change = useChange<"save" | "reset">();
  const [open, setOpen] = useState(false);
  const focus = useRowForm(open);
  const refs = useRef<Partial<Record<BrandField, HTMLInputElement | null>>>({});
  const choose = useRef<HTMLButtonElement>(null);
  // The newest chosen file: an earlier one still being read is dropped.
  const choice = useRef(0);
  // The revision the form started from. A save names it, not the newest one
  // read, so another person's save is not written over unseen.
  const from = useRef(0);
  const own = owner === "mine";
  // An admin viewing the panel as the reseller reads its brand; the server
  // refuses a change.
  const readOnly = own && Boolean(viewer.session?.view_as);
  const saved = data && data.name ? data : undefined;
  const dirty = picked !== undefined || !sameValues(values, data ? valuesOf(data) : emptyValues);

  const fill = useCallback((brand: SavedBrand) => {
    from.current = brand.revision;
    choice.current += 1;
    setValues(valuesOf(brand)); setPicked(undefined); setLogoWhy(""); setReading(false); setShown({}); setServerWhy(undefined); setStale(false);
  }, []);
  // A new answer fills the form while it is closed; what is typed stays.
  useEffect(() => { if (data && !open) fill(data); }, [data, open, fill]);

  const trimmed = trimValues(values);
  const problems = brandProblems(trimmed);
  const why = (field: BrandField) => serverWhy?.field === field ? serverWhy.why : field === "logo" ? logoWhy : shown[field] ? problems[field] ?? "" : "";
  const logo = picked ?? data?.logo ?? "";
  const set = (field: keyof BrandValues, value: string) => { setValues((v) => ({ ...v, [field]: value })); setServerWhy((was) => was?.field === field ? undefined : was); };

  const pick = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = ""; // the same file can be chosen again
    if (!file) return;
    const mine = ++choice.current;
    setReading(true); setLogoWhy(""); setServerWhy((was) => was?.field === "logo" ? undefined : was);
    const result = await readLogo(file);
    if (mine !== choice.current) return;
    setReading(false);
    if (result.problem !== undefined) setLogoWhy(result.problem); else setPicked(result.logo);
  };

  // The pressed button goes with the form or the brand: the focus stays in
  // this row, unless it went elsewhere meanwhile. Without a place it is the
  // page's, or the shell has given it to the main part.
  const back = () => window.requestAnimationFrame(() => {
    const active = document.activeElement;
    if (!active || active === document.body || active.id === "panel-main") focus.button.current?.focus();
  });

  const attempt = async (name: "save" | "reset", work: () => Promise<SavedBrand>, done: (brand: SavedBrand) => string) => {
    setServerWhy(undefined); setStale(false);
    let refused: BrandField | undefined;
    const ok = await change.run(name, whatFailed[name], async () => {
      try { return await work(); } catch (error) {
        if (error instanceof BrandError) {
          if (error.field) { refused = error.field; setServerWhy({ field: error.field, why: error.why }); }
          setStale(error.stale);
        }
        throw error;
      }
    }, (brand) => {
      replace(brand); fill(brand); setOpen(false);
      if (own) reloadBrand();
      back();
      return done(brand);
    });
    if (!ok && refused) { const field = refused; window.requestAnimationFrame(() => (field === "logo" ? choose.current : refs.current[field])?.focus()); }
  };
  const csrf = viewer.session?.csrf_token ?? "";
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (change.busy || reading || !data) return;
    setValues(trimmed);
    setShown({ name: true, support: true, accent: true });
    const first = order.find((field) => problems[field]);
    if (first) { refs.current[first]?.focus(); return; }
    void attempt("save", () => saveBrand(owner, trimmed, picked, from.current, csrf), (brand) => t("Saved. Your customers now see {name}.", { name: brand.name }));
  };
  const reset = () => { if (!change.busy && data) void attempt("reset", () => resetBrand(owner, data.revision, csrf), () => t("Removed. Your customers see the panel's usual name and logo again.")); };
  const loadSaved = () => { change.reset(); setStale(false); setOpen(false); retry(); back(); };

  const headingId = own ? "your-brand-heading" : "brand-heading";
  const failure = change.failed("save") ?? change.failed("reset");
  const notice = change.said("save") || change.said("reset");
  const field = (name: keyof BrandValues, label: string, hint: string, props: { type?: string; placeholder?: string; autoComplete?: string }) => {
    const message = why(name);
    return <Field data-invalid={message ? true : undefined}>
      <FieldLabel htmlFor={`${ids}-${name}`}>{label}</FieldLabel>
      <div className="flex min-w-0 items-center gap-2">
        <Input ref={(node) => { refs.current[name] = node; }} id={`${ids}-${name}`} type={props.type ?? "text"} autoComplete={props.autoComplete ?? "off"} placeholder={props.placeholder} spellCheck={false}
          dir={name === "name" ? "auto" : "ltr"} value={values[name]} disabled={Boolean(change.busy)} required={name === "name"}
          aria-invalid={message ? true : undefined} aria-describedby={[`${ids}-${name}-hint`, message ? `${ids}-${name}-error` : ""].filter(Boolean).join(" ")}
          onChange={(event) => set(name, event.target.value)} onBlur={() => { if (values[name]) setShown((s) => ({ ...s, [name]: true })); }} data-testid={`brand-${name}`} />
        {name === "accent" && <input type="color" aria-label={t("Pick the accent colour")} disabled={Boolean(change.busy)} value={/^#[0-9a-f]{6}$/i.test(trimmed.accent) ? trimmed.accent.toLowerCase() : "#e8590c"}
          onChange={(event) => { set("accent", event.target.value); setShown((s) => ({ ...s, accent: true })); }}
          className="h-9 w-12 shrink-0 cursor-pointer rounded-lg border border-input bg-card p-1 pointer-coarse:h-11" data-testid="brand-accent-pick" />}
      </div>
      <FieldDescription id={`${ids}-${name}-hint`}>{hint}</FieldDescription>
      {message && <FieldError id={`${ids}-${name}-error`} data-testid={`brand-${name}-error`}><span className="sr-only">{t("Error:")} </span>{t(message)}</FieldError>}
    </Field>;
  };
  const link = supportLink(saved?.support ?? "");
  return <section id={own ? "your-brand" : "brand"} aria-labelledby={headingId} className={`flex scroll-mt-20 flex-col gap-3 ${own ? "pt-4" : ""}`} data-testid="brand">
    <SectionHeader id={headingId} title={own ? t("Your brand") : t("Brand customers see")} tabIndex={-1}>{own
      ? t("Your customers see this name and logo once they sign in. The sign-in page itself is your host's.")
      : t("Customers see this in place of Sifruno, and so does the sign-in page. You keep Sifruno, and a reseller can set its own for its customers.")}</SectionHeader>
    {problem && <ProblemAlert problem={inWords(problem)} onRetry={retry} retrying={loading} testId="brand-problem" />}
    {!data && !problem && <div role="status" aria-label={t("Loading the brand…")}><Skeleton className="h-16 w-full" /></div>}
    {data && <SettingRows labelledBy={headingId}>
      <SettingRow title={t("What your customers see")} state={saved
        ? !open && <span className="flex min-w-0 flex-col gap-1" data-testid="brand-saved"><bdi translate="no" className="font-medium text-foreground">{saved.name}</bdi>
          <span>{link ? <>{t("Help:")} <bdi translate="no" dir="ltr">{link.text}</bdi></> : t("No support link is set.")}</span></span>
        : <span data-testid="brand-not-set">{own ? t("Nothing is set yet: your customers see the panel's usual name and logo.") : t("Nothing is set yet: customers see Sifruno's name and logo.")}</span>} below={<>
        {saved && !open && <Preview name={saved.name} logo={saved.logo} accent={saved.accent} testId="brand-saved-preview" />}
        {open && <form ref={focus.form} className="flex min-w-0 flex-col gap-4" onSubmit={submit} noValidate data-testid="brand-form">
          <FieldGroup className="gap-4">
            {field("name", t("Name"), t("In the menu, on the browser's tab and in the email with a setup link."), { autoComplete: "organization" })}
            <Field data-invalid={why("logo") ? true : undefined}>
              <FieldLabel htmlFor={`${ids}-logo-button`}>{t("Logo")}</FieldLabel>
              <input ref={(node) => { refs.current.logo = node; }} type="file" accept="image/png,image/webp" tabIndex={-1} aria-hidden="true" className="sr-only" onChange={(event) => void pick(event)} data-testid="brand-logo-file" />
              <div className="flex flex-wrap items-center gap-2">
                <Button ref={choose} id={`${ids}-logo-button`} type="button" variant="outline" disabled={Boolean(change.busy) || reading} focusableWhenDisabled aria-describedby={`${ids}-logo-hint${why("logo") ? ` ${ids}-logo-error` : ""}`} onClick={() => refs.current.logo?.click()} data-testid="brand-logo-choose">
                  {reading ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <ImageUp aria-hidden="true" />}{logo ? t("Choose another picture") : t("Choose a picture")}</Button>
                {logo && <Button type="button" variant="ghost" disabled={Boolean(change.busy)} onClick={() => { choice.current += 1; setReading(false); setPicked(""); setLogoWhy(""); window.requestAnimationFrame(() => choose.current?.focus()); }} data-testid="brand-logo-remove"><X aria-hidden="true" />{t("Remove the logo")}</Button>}
              </div>
              <FieldDescription id={`${ids}-logo-hint`}>{t("PNG or WebP. A large one is made smaller here. A wide logo stands alone; beside a square one the panel writes the name.")}</FieldDescription>
              {why("logo") && <FieldError id={`${ids}-logo-error`} data-testid="brand-logo-error"><span className="sr-only">{t("Error:")} </span>{t(why("logo"))}</FieldError>}
            </Field>
            {field("support", t("Where customers get help"), t("A web page, or an email address. Leave it empty for none."), { placeholder: "help@example.com" })}
            {field("accent", t("Accent colour"), t("A thin line at the top of the page. Leave it empty for none."), { placeholder: "#e8590c" })}
          </FieldGroup>
          <div className="flex min-w-0 flex-col gap-2"><h4 className="text-sm text-muted-foreground">{t("How it will look")}</h4>
            <Preview name={trimmed.name || t("Your name")} logo={logo} accent={accentProblem(trimmed.accent) ? "" : trimmed.accent} testId="brand-preview" />
            {supportLink(supportValue(trimmed.support)) && <p className="text-sm text-muted-foreground">{t("Help:")} <bdi translate="no" dir="ltr" className="wrap-anywhere">{supportLink(supportValue(trimmed.support))?.text}</bdi></p>}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" disabled={Boolean(change.busy) || reading} focusableWhenDisabled data-testid="brand-save">
              {change.busy === "save" && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}{change.busy === "save" ? t("Saving…") : t("Save")}</Button>
            <Button type="button" variant="outline" disabled={Boolean(change.busy)} onClick={() => { fill(data); change.reset(); setOpen(false); }} data-testid="brand-cancel">{t("Cancel")}</Button>
          </div>
        </form>}
        {failure && !serverWhy && <ProblemAlert problem={inWords(failure)} testId="brand-save-problem">
          {stale && <Button type="button" variant="outline" size="sm" onClick={loadSaved} data-testid="brand-load-saved"><RefreshCw aria-hidden="true" />{t("Load what is saved now")}</Button>}
        </ProblemAlert>}
        <SavedLine testId="brand-status" saved={Boolean(notice && !open)} text={notice && !open ? notice : open && dirty ? t("Not saved yet.") : ""} />
      </>}>
        {!open && !readOnly && <>
          {saved && <Button type="button" variant="ghost" disabled={Boolean(change.busy)} focusableWhenDisabled onClick={reset} data-testid="brand-reset">
            {change.busy === "reset" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <RotateCcw aria-hidden="true" />}{t("Remove the brand")}</Button>}
          <Button ref={focus.button} type="button" variant="outline" onClick={() => { fill(data); change.reset(); setOpen(true); }} data-testid="brand-change">{saved ? t("Change the brand") : t("Add a brand")}</Button>
        </>}
      </SettingRow>
    </SettingRows>}
  </section>;
}
