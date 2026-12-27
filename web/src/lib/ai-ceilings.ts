import { checkValue, normalizeValue, overLimit, ruleOf } from "./php-settings-api";
import type { Automatic, AutomaticLimit, LimitName } from "./aihelp-api";

// The ceilings an admin sets for AI help that raises a website's PHP limits
// by itself: which limits the form has a field for, what each starts with,
// and what a save sends. Pure functions; no React.

export type Ceilings = Partial<Record<LimitName, string>>;
type Limits = Pick<Automatic, "limits">;

// A limit that can go higher than it is, so that a ceiling means something.
export const canRise = (l: AutomaticLimit): boolean => l.now !== "" && l.most !== "" && overLimit(ruleOf(l.name), l.most, l.now);

// A ceiling as it can be saved now: the website may have less memory, or the
// server lower limits, than when it was set.
const held = (l: AutomaticLimit): string => l.ceiling && overLimit(ruleOf(l.name), l.ceiling, l.most) ? l.most : l.ceiling;

// What the fields start with. The first time, the most each limit can have.
// After that, what was agreed to the last time: a limit that was left empty is
// one AI help is to leave alone, also when it is turned on again.
export function startCeilings(a: Limits): Ceilings {
  const agreed = a.limits.some((l) => l.ceiling !== "");
  return Object.fromEntries(a.limits.filter(canRise).map((l) => [l.name, agreed ? held(l) : l.most]));
}

// The ceilings that have no field, because the limit cannot go higher now.
// They stay as they were set, and a save sends them along.
export function keptCeilings(a: Limits): Ceilings {
  return Object.fromEntries(a.limits.filter((l) => !canRise(l) && l.ceiling !== "" && l.most !== "").map((l) => [l.name, held(l)]));
}

// What a save sends, and why a field cannot be used, by its name. Nothing is
// sent while wrong has an entry.
export function ceilingsToSave(a: Limits, typed: Ceilings): { ceilings: Ceilings; wrong: Record<string, string> } {
  const ceilings = keptCeilings(a), wrong: Record<string, string> = {}, fields = a.limits.filter(canRise);
  for (const l of fields) {
    const rule = ruleOf(l.name), value = normalizeValue(rule, typed[l.name] ?? "");
    if (!value) continue;
    const problem = checkValue(rule, value) ?? (overLimit(rule, value, l.most) ? `The ceiling can be at most ${l.most} here.` : !overLimit(rule, value, l.now) ? `The website has ${l.now} already, so a ceiling must be higher. Leave it empty to keep AI help away from this limit.` : undefined);
    if (problem) wrong[l.name] = problem;
    ceilings[l.name] = value;
  }
  if (fields.length > 0 && Object.keys(ceilings).length === 0) wrong[fields[0].name] = "Enter a ceiling for at least one limit.";
  return { ceilings, wrong };
}
