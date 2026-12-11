// The words the panel uses when it speaks to a customer about the person or
// business that runs the server (GLOSSARY: Your host), and what to say next
// by who is reading. A customer is never sent to a screen it cannot open:
// where only an admin can act, the panel says so and names the host. Pure
// pieces, so node tests check them without a browser.

export const yourHost = "your host";
export const contactYourHost = "Contact your host.";

// "Only your host can resume this website." The action starts with a verb
// in its plain form and has no full stop.
export function onlyYourHostCan(action: string): string {
  return `Only ${yourHost} can ${action.trim().replace(/\.+$/, "")}.`;
}

// The next step after a problem. restricted is the shell's viewer.restricted:
// a customer's session, or an admin viewing as a customer. The admin gets
// the step that names its own screens; a customer gets one it can take.
export function nextStepFor(restricted: boolean, adminStep: string, customerStep: string = contactYourHost): string {
  return restricted ? customerStep : adminStep;
}

// The host by its name when the admin set one (Settings, Your business):
// "HostLelo (your host)"; else the generic words. Only for text the panel
// writes itself; the name is user text, so a screen shows it in <bdi>.
export function hostLabel(name?: string): string {
  const shown = (name ?? "").trim();
  return shown ? `${shown} (${yourHost})` : yourHost;
}
