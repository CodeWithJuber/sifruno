// The words the panel uses when it speaks to a customer about the person or
// business that runs the server (GLOSSARY: Your host), and what to say next
// by who is reading. A customer is never sent to a screen it cannot open:
// where only an admin can act, the panel says so and names the host. Pure
// pieces, so node tests check them without a browser.
//
// name is the host's name as the admin set it (Settings, Your business),
// already checked (contactView in host-contact.ts). Every helper takes it as
// its last argument and keeps the generic words without it, so a sentence
// means the same with or without a name.

export const yourHost = "your host";
export const contactYourHost = "Contact your host.";

// The host by its name when the admin set one (Settings, Your business):
// "HostLelo (your host)"; else the generic words. Only for text the panel
// writes itself; the name is user text, so a screen shows it in <bdi>.
export function hostLabel(name?: string): string {
  const shown = (name ?? "").trim();
  return shown ? `${shown} (${yourHost})` : yourHost;
}

// The name to use from the host's record (GET /api/v1/host-contact), or
// undefined when none is set or it fails the server's check for a name:
// no control character, no blank space at either end, at most 80 bytes.
// The same rule as contactView in host-contact.ts (a test holds them
// together); kept here because this module imports nothing, so every
// module that speaks of the host can use it.
export function hostNameOf(contact: { name?: unknown } | undefined): string | undefined {
  const name = contact?.name;
  // The length first, so the checks below only ever read a short name.
  if (typeof name !== "string" || name === "" || name.length > 80 || new TextEncoder().encode(name).length > 80) return undefined;
  if (/[\u0000-\u001f\u007f-\u009f]/.test(name)) return undefined;
  if (name.replace(/^[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+|[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+$/g, "") !== name) return undefined;
  return name;
}

// The same at the start of a sentence: "HostLelo (your host) has …",
// "Your host has …".
export function hostLabelStart(name?: string): string {
  const label = hostLabel(name);
  return label === yourHost ? `${yourHost[0].toUpperCase()}${yourHost.slice(1)}` : label;
}

// "Contact HostLelo (your host)."; "Contact your host." without a name.
export function contactHost(name?: string): string {
  return `Contact ${hostLabel(name)}.`;
}

// "Only your host can resume this website." The action starts with a verb
// in its plain form and has no full stop.
export function onlyYourHostCan(action: string, name?: string): string {
  return `Only ${hostLabel(name)} can ${action.trim().replace(/\.+$/, "")}.`;
}

// A server's reason as a customer reads it. Where only an admin can act, the
// server hands the step to "whoever runs this server", after the sentence
// that says what happened; to a customer that is the host, by its name when
// the admin set one: "Ask your host to free space.", "Your host can resume
// it." Only that phrase changes; the rest is the server's own words.
export function serverWordsForCustomer(text: string, name?: string): string {
  return text.replace(/\b([Ww])hoever runs this server\b/g, (_, w: string) => w === "W" ? hostLabelStart(name) : hostLabel(name));
}

// The next step after a problem. restricted is the shell's viewer.restricted:
// a customer's session, or an admin viewing as a customer. The admin gets
// the step that names its own screens; a customer gets one it can take.
export function nextStepFor(restricted: boolean, adminStep: string, customerStep: string = contactYourHost): string {
  return restricted ? customerStep : adminStep;
}
