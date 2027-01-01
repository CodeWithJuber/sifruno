import { useId, useState } from "react";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { useLanguage } from "@/hooks/use-language";
import { t } from "@/lib/i18n";
import { chooseLanguage, languages } from "@/lib/languages";

// The panel's language, on the account page of every role. It changes as soon
// as it is picked; the catalog is fetched then.
export function LanguageSetting() {
  const chosen = useLanguage();
  const heading = useId();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const choose = (code: string) => {
    setBusy(true);
    setFailed(false);
    void chooseLanguage(code).catch(() => setFailed(true)).finally(() => setBusy(false));
  };
  return <SettingRows labelledBy={heading} testId="account-language">
    <SettingRow level={2} headingId={heading} title={t("Language")} state={t("For this browser only.")}
      below={failed && <p className="text-sm text-destructive" role="alert">{t("The language was not changed: its words could not be loaded. Check your connection, then choose it again.")}</p>}>
      {/* Each language is named in its own words, so it is found by someone who reads only that one. */}
      <NativeSelect aria-labelledby={heading} value={chosen} aria-busy={busy} onChange={(event) => choose(event.target.value)} data-testid="language-select">
        {languages.map((language) => <NativeSelectOption key={language.code} value={language.code} lang={language.code} translate="no">{language.name}</NativeSelectOption>)}
      </NativeSelect>
    </SettingRow>
  </SettingRows>;
}
