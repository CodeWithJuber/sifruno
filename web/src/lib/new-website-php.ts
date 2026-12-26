import type { PhpStatus } from "./wordpress-api";

// The PHP version field of New website. The server's status says which
// versions it has; one it does not have is still a choice, because the
// setup installs it first. Without the status (it could not be read) the
// form offers today's list unmarked, and the server's own refusal of a
// missing version stays the safety net.

export type PhpState = "installed" | "installs-first" | "installing" | "unavailable" | "unknown";
export interface PhpOption { version: string; state: PhpState; label: string; disabled: boolean }

const marks: Record<PhpState, string> = {
  installed: "",
  unknown: "",
  "installs-first": " (installs first)",
  installing: " (installing now)",
  unavailable: " (cannot be installed here)",
};

function stateOf(version: string, status: PhpStatus | undefined): PhpState {
  if (!status) return "unknown";
  if (status.installed.includes(version)) return "installed";
  if (status.installing === version) return "installing";
  return status.installable.includes(version) ? "installs-first" : "unavailable";
}

export function phpOptions(offered: readonly string[], status: PhpStatus | undefined): PhpOption[] {
  return offered.map((version) => {
    const state = stateOf(version, status);
    return { version, state, label: `PHP ${version}${marks[state]}`, disabled: state === "unavailable" };
  });
}

// "8.10" is newer than "8.9".
const newer = (a: string, b: string) => {
  const [am, an] = a.split(".").map(Number), [bm, bn] = b.split(".").map(Number);
  return am - bm || an - bn;
};

// The version the form starts with: preferred (8.3) when the server has it,
// else the newest offered version it has, else preferred, which installs first.
export function defaultPhp(offered: readonly string[], status: PhpStatus | undefined, preferred: string): string {
  if (!status || status.installed.includes(preferred)) return preferred;
  const have = offered.filter((version) => status.installed.includes(version)).sort(newer);
  return have.at(-1) ?? preferred;
}

// The version the form holds once the status is known: the person's own
// choice (picked, or brought back by "Back to the form") while the form can
// still offer it, else the default.
export function settlePhp(current: string, chosen: boolean, offered: readonly string[], status: PhpStatus | undefined, preferred: string): string {
  if (!status) return current;
  const option = phpOptions(offered, status).find((o) => o.version === current);
  return chosen && option && !option.disabled ? current : defaultPhp(offered, status, preferred);
}

// What a reseller may choose: installing a version changes the server for
// everyone, so only one that is there. All of them, unmarked, while that could
// not be read: the server still refuses a missing one.
export const installedOnly = (options: readonly PhpOption[]) => options.filter((option) => option.state === "installed" || option.state === "unknown");

// The line under a reseller's field. checkFailed: the status could not be read.
export function installedHint(options: readonly PhpOption[], checkFailed: boolean, kind: "wordpress" | "php", askHost: string): string {
  if (options.length === 0) return `This server has no PHP version for websites yet. ${askHost}`;
  if (checkFailed) return "The versions on this server could not be checked. One it does not have is refused.";
  return phpHint(undefined, false, kind);
}

// The one line under the field. checkFailed: the status could not be read.
export function phpHint(option: PhpOption | undefined, checkFailed: boolean, kind: "wordpress" | "php"): string {
  if (option?.state === "installs-first") return "Not installed yet: the setup installs it first (a few minutes).";
  if (option?.state === "installing") return "Being installed now: the setup waits for it.";
  if (checkFailed) return "Installed versions could not be checked. A missing one installs first.";
  return kind === "wordpress" ? "8.3 suits most WordPress sites" : "You can change it later";
}
