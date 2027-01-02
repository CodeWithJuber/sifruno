// Settings, in sections: which sections a viewer gets for the short list at
// the top of the page, the section an address names (/settings#alerts), and
// how the page moves there. The sections themselves (id, label, heading,
// search words) are listed in shell/tools.ts, where Ctrl+K's search
// (shell/palette.ts) reads them too. Each section is a part of the page
// with its own component (Your business in HostContact.tsx, Brand
// customers see in Brand.tsx, Notice to customers in CustomerNotice.tsx,
// Status page in StatusPageSettings.tsx, Alerts in Alerts.tsx, Tell other
// programs in TellPrograms.tsx, AI help in AIHelp.tsx, AI assistants in
// Assistants.tsx, What customers may change in CustomersPhp.tsx, the switch of Terminals on websites in Terminals.tsx, AI
// spending and Other settings in views.tsx); its heading
// takes focus when the page lands there. Pure, so the rules are tested
// without a browser (settings-sections.test.mjs).

import { settingsSections } from "../shell/tools";
import type { SettingsSection, SettingsSectionId } from "../shell/tools";

export { settingsSections };
export type { SettingsSection };
export type SectionId = SettingsSectionId;

// The sections this viewer gets, in the page's order.
export function sectionsFor(can: (route: string) => boolean): SettingsSection[] {
  return settingsSections.filter((section) => !section.needs || can(section.needs));
}

// The section an address names: its hash ("#alerts" or "alerts"). Only an
// exact id counts; a long or odd value is simply not a section.
export function sectionFrom(value: unknown): SectionId | undefined {
  if (typeof value !== "string" || value.length > 40) return undefined;
  const id = value.startsWith("#") ? value.slice(1) : value;
  return settingsSections.find((section) => section.id === id)?.id;
}

export const sectionById = (id: SectionId): SettingsSection => settingsSections.find((section) => section.id === id)!;

// How the page moves to a section: at once for a reader who asked the
// system for less motion, smoothly otherwise.
export function scrollBehavior(reducedMotion: boolean): ScrollBehavior {
  return reducedMotion ? "auto" : "smooth";
}
